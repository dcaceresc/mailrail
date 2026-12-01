# Plan: mostrar correos con imágenes y estilos dentro de la terminal

**Decisión:** conservar el lector de texto actual como opción predeterminada y como respaldo. Probar una vista gráfica opcional que dibuje **solo el cuerpo** del correo en el panel que ya existe. El objetivo no es incorporar un navegador a Mailrail: es que las imágenes y la maquetación se parezcan más al correo original sin salir de la terminal.

## Qué cambia respecto del plan anterior

- **No reemplazar el lector con Markdown.** El lector actual ya interpreta HTML legible, conserva parte del CSS y recurre a texto plano cuando hace falta. Markdown podría conservar referencias a imágenes, pero no reproduce columnas, fondos ni tablas de maquetación. No resuelve el problema de fidelidad y no elimina la necesidad de dibujar imágenes en la terminal.
- **No abrir un navegador externo ni guardar el correo en archivos HTML temporales.** Si falta soporte gráfico, falla el motor o tarda demasiado, se conserva la vista de texto. No se añade ningún motor ni dependencia al ejecutable de Mailrail en esta etapa.
- **Separar el dibujo del renderizado.** El panel recibe píxeles, no una ventana embebida. Bubble Tea sigue controlando la interfaz y la navegación; el motor auxiliar solo convierte HTML, CSS e imágenes locales en un raster. La lista, los encabezados y los atajos siguen siendo parte de la TUI.

## 1. Probar SIXEL antes de elegir un motor

**Rama:** `spike/sixel`. El commit `f41ff4e` agrega una prueba aislada con imágenes sintéticas. Generar secuencias en una prueba automatizada no confirma cómo se dibujan en Windows Terminal. Además, el prototipo usa Bubble Tea para los eventos, pero dibuja con un único escritor y desactiva su renderer predeterminado; todavía no prueba la integración con el renderer de Mailrail.

En Windows Terminal y desde esa rama, ejecutar `go run ./cmd/sixel-spike` y verificar:

- [ ] La imagen aparece solo en el cuerpo; la lista, los encabezados y el pie siguen visibles.
- [ ] `↑`/`↓` desplazan la imagen; `n` cambia de mensaje y reinicia el desplazamiento. Ninguna acción deja píxeles del frame anterior.
- [ ] Redimensionar recompone la imagen. Un panel demasiado pequeño, `t` para volver a texto y `q` para salir no dejan residuos.
- [ ] Registrar versión de Windows Terminal, fuente y tamaño si hay diferencias. Si la prueba pasa, repetir esos escenarios en el panel real de Mailrail antes de dar por resuelta la integración. Mantener una única vía de escritura para evitar que los frames de texto y SIXEL se intercalen.

**Criterio de avance:** si SIXEL no se puede dibujar y limpiar de forma fiable dentro del panel, mantener el modo texto. Cambiar de motor HTML no corrige ese problema. Kitty, iTerm2 y la detección de otros protocolos quedan fuera de esta primera prueba.

## 2. Comparar motores fuera del lector

Usar la misma colección de correos sintéticos: una newsletter con CSS, un recibo con tablas y un correo con imágenes MIME `cid:`. Mantener las mismas dimensiones, fuentes y política sin red. Comparar fidelidad visual, tiempo hasta la primera vista en frío y en caliente, y pico de RAM del árbol completo de procesos; no asumir que un motor es ligero por su nombre o arquitectura.

| Opción | Qué probar |
| --- | --- |
| `spike/servo` | Ejecutar `servoshell` como proceso auxiliar en modo headless con salida a imagen. Medir compatibilidad y consumo en Windows antes de considerar una integración con Go. |
| `spike/litehtml` | Evaluar si su subconjunto HTML/CSS reproduce esos correos y cuánto cuesta aportar el backend de dibujo de texto e imágenes que requiere. No es un navegador completo. |
| Chromium headless | Usarlo solo como referencia de fidelidad y medición. No incorporarlo por defecto ni mantenerlo abierto al iniciar Mailrail. |
| Ladybird | Revisarlo más adelante. No es candidato para la primera prueba en Windows. |

**Criterio de avance:** elegir un motor solo si la mejora visual se demuestra con el corpus y el costo en memoria, latencia y distribución resulta aceptable. No integrar un motor solo porque produce una captura.

## 3. Integrar el modo gráfico solo si ambas pruebas pasan

- **Cuerpo y recursos MIME.** Reutilizar la extracción actual donde sirva y ampliarla para resolver imágenes embebidas `cid:` dentro del mismo mensaje (`multipart/related`). El extractor actual no entrega esos recursos. Las imágenes embebidas deben funcionar sin red; las externas quedan bloqueadas.
- **Aislamiento.** Tratar HTML y CSS como contenido no confiable. No permitir JavaScript, acceso a archivos locales, apertura de enlaces ni solicitudes externas (no solo imágenes). No guardar correos en HTML o PNG en claro. La carga remota voluntaria, si se considera, queda fuera de esta primera integración y requiere una decisión separada.
- **Render bajo demanda.** Pedir solo el área visible, no una captura completa del correo, y fijar límites de tiempo, píxeles y memoria. Cancelar o descartar resultados de otro mensaje, cuenta, tamaño o modo para que un render tardío nunca pinte el correo anterior. Al fallar, limpiar el área gráfica y continuar en texto.
- **Caché solo si aporta.** Si las mediciones la justifican, usar una caché acotada en memoria, separada por cuenta, ID del proveedor, versión del mensaje, tamaño efectivo, área visible y política de privacidad. Invalidar al refrescar el mensaje o cambiar de cuenta.

**Siguiente paso:** validar visualmente `spike/sixel` en Windows Terminal y registrar el resultado antes de comprometer cambios al lector principal.
