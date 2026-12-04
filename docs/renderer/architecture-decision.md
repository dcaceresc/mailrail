# Decisión arquitectónica: motor de renderizado HTML para Mailrail

Este documento cierra la fase 2. Responde a una pregunta: **qué motor renderiza el correo HTML y con qué condiciones se adopta**.

## La decisión

**Blitz se adopta como motor de renderizado**, detrás de un contrato de IPC versionado, con tres condiciones que impiden llamarlo terminado:

1. Confinamiento en Windows (AppContainer), hoy solo resuelto en Linux.
2. Integración en la TUI de `main.go`, hoy fuera: el visor es `cmd/render-viewer`.
3. Imágenes remotas autorizadas: no hay cliente HTTP, por diseño.

Ninguna de las tres se compensa con puntuaciones. La seguridad es requisito obligatorio (§12.1) y no se negocia con buenos números de rendimiento.

**La decisión es reversible por construcción**: Mailrail es Go y Bubble Tea; el motor habla por tuberías con un protocolo documentado en `docs/renderer/ipc-protocol.md`. Cambiar de motor no toca la aplicación.

## Por qué no Servo

Servo se descartó con mediciones, no con opiniones:

| Hecho | Blitz | Servo |
| --- | --- | --- |
| Memoria | 28 MB de pico | 339 MB |
| Render | 25–50 ms | 212 ms |
| Scripts | nunca los ejecuta | los ejecuta |
| Recursos remotos | nunca los descarga | los descarga |
| Geometría | publica texto, enlaces y cajas | solo raster |

La razón decisiva no es el coste: es que **Servo ejecuta JavaScript y descarga imágenes remotas sin una opción para impedirlo**. En un cliente de correo eso no es un ajuste, es la superficie de ataque entera.

## Por qué no litehtml por cgo

litehtml funciona y dibuja bien, pero **cgo no compila en cruz para Windows**, y Windows es objetivo de primera clase del proyecto. Queda suspendido como experimento local, no como candidato.

## Puntuación ponderada (§12.2)

Solo se puntúa lo medido. Donde una funcionalidad está pendiente, la puntuación es provisional y así se marca.

| Criterio | Peso | Nota | Evidencia | Estado |
| --- | ---: | ---: | --- | --- |
| Fidelidad visual | 30 % | 9 | SSIM 0.938 con imágenes locales, 0.939 sin imágenes, 0.923 con marcadores, 0.716 con imágenes bloqueadas (`visual-fidelity.md`) | Medido en el motor |
| Interactividad | 25 % | 9 | Enlaces con confirmación, selección con copia por OSC 52, scroll, redimensionamiento y ratón | Medido |
| Consumo de memoria | 15 % | 9 | 28 MB de pico frente a 100 MB de objetivo (`benchmark-results.md`) | Medido en el motor |
| Rendimiento | 15 % | 8 | Arranque 30–60 ms, render 25–50 ms frente a 500 y 100 ms | Medido en el motor |
| Compatibilidad multiplataforma | 10 % | 7 | Compila, enlaza y renderiza en Windows con la cadena GNU; la terminal Windows no está verificada | Parcial |
| Integración y mantenimiento | 5 % | 6 | Contrato IPC documentado y 171 pruebas de Rust; el visor no está en `main.go` | Parcial |

**Puntuación ponderada: 8,5 / 10.**

La nota de compatibilidad no es un 9 porque de las tres comprobaciones de Windows siguen sin observarse dos —el tamaño de celda, que ConPTY deja en 0×0, y el clic real de un enlace OSC 8, que necesita una persona—, mientras SIXEL y la emisión de OSC 8 ya están verificados en Windows Terminal, y la de integración no es más alta porque un visor que no está en la aplicación todavía no está integrado.

## Los cuatro modos, y cuál se usa

| Modo | Qué es | Decisión |
| --- | --- | --- |
| Híbrido | Geometría con texto nativo e imágenes gráficas | **Es el modo de producción** |
| Visual | Raster completo dibujado en la terminal | Capacidad declarada y modo de diagnóstico; no se mantiene como producción |
| Solo marcadores | Sin imágenes, con marcadores | Se usa cuando la terminal no tiene gráficos |
| Texto plano | Sin HTML | Reserva cuando el motor no puede confinar |

El modo visual pierde selección y enlaces sin aportar nada que el híbrido no tenga: mantener dos implementaciones de producción no se justifica (§5.3).

## Condiciones que se exigieron al motor, y cómo se cumplieron

| Requisito | Cómo se cumple |
| --- | --- |
| No ejecutar scripts | Verificado con contenido activo que nunca corre |
| No salir a la red | Sin cliente HTTP, y con seccomp que lo impide aunque se intentara |
| No leer fuera de la raíz | Landlock en Linux, medido; fallo cerrado con código 3 |
| No sobrevivir al cliente | Job Object en Windows, muerte del hijo verificada en Linux |
| Entorno limpio | 4 de 92 variables en el hijo |
| No confiar en el motor | El cliente valida versión, ids, digest e IHDR del PNG, geometría, esquemas de enlace y pesos |

Ese último punto es el que hace el diseño robusto: **el cliente no cree al motor**, comprueba lo que le entrega.

## Qué haría cambiar esta decisión

- Que Windows no pueda confinarse sin reescribir el lanzamiento del proceso.
- Que la fidelidad caiga por debajo de lo aceptable en correos reales, no sintéticos.
- Que la integración en la TUI obligue a reescribir el visor en lugar de envolverlo.
- Que aparezca un motor con la fidelidad de Blitz, geometría estructurada y confinamiento en ambas plataformas sin coste mayor.

## Consecuencias

- Mailrail **no se migra a Rust**. El motor es una pieza; la aplicación sigue en Go con Bubble Tea.
- El protocolo IPC pasa a ser contrato público: cualquier cambio incompatible lleva versión nueva.
- El visor se integrará en `main.go` cuando las tres condiciones estén cerradas, y entonces §8.4 tendrá medición completa.
