# Fase 2 — Validación e integración del renderizador de Mailrail

## 1. Contexto y decisión preliminar

Utilizar `renderer-evaluation.md` como fuente de referencia para los resultados existentes.

Tomar como punto de partida el commit `14b1189` de la rama `experiment/rust-renderer`, que contiene el PoC con Blitz y Servo, las mediciones de rendimiento y 59 pruebas automatizadas aprobadas.

Blitz queda establecido como candidato principal para el visor HTML de Mailrail.

Servo mediante `servoshell` 0.8.0 queda descartado como backend de producción en su implementación actual debido a sus resultados de rendimiento, seguridad y falta de capacidades interactivas.

No confundir esta decisión con un descarte definitivo de Servo como biblioteca embebida.

### 1.1. Resultados medidos

| Métrica | Blitz | Servo | Objetivo |
|---|---:|---:|---:|
| Arranque en frío | 30 ms | 207,9 ms | <500 ms |
| Renderizado | 22,3 ms | 211,6 ms | <100 ms |
| Memoria base | 4,73 MB | 5,27 MB | <50 MB |
| Memoria pico | 27,2 MB | 339,3 MB | <100 MB |
| Objetivos cumplidos | 4/4 | 2/4 | 4/4 |

Los resultados corresponden al banco experimental, no al consumo total de Mailrail con el visor integrado.

Verificar que las métricas denominadas renderizado en caliente representen operaciones dentro de procesos persistentes. Si algún backend inicia un proceso nuevo por renderizado, documentarlo explícitamente.

### 1.2. Comparativa funcional

| Característica | Blitz | Servo mediante servoshell |
|---|---|---|
| Bloqueo de JavaScript | Verificado en fixture | No cumple |
| Bloqueo de recursos remotos | Verificado en fixture | No cumple |
| Resolución de imágenes CID | Disponible en el PoC | No disponible en la integración probada |
| Geometría de texto | Disponible | No disponible |
| Geometría de imágenes | Disponible | No disponible |
| Geometría de enlaces | Disponible mediante cálculo derivado | No disponible |
| Fidelidad visual | Parcial | Parcial |
| Integración TUI | Pendiente | Descartada en su implementación actual |
| Compatibilidad Windows | Pendiente | No prioritaria |

### 1.3. Evidencias de seguridad

Las pruebas realizadas demuestran que:

- Blitz no ejecutó el JavaScript del fixture de control.
- Servo ejecutó el JavaScript del fixture de control.
- Blitz bloqueó los recursos remotos del boletín.
- Servo descargó las nueve imágenes remotas.
- La integración actual mediante servoshell no ofrece los mecanismos necesarios para aplicar las políticas de seguridad de Mailrail.

Estas pruebas justifican descartar el backend actual de Servo, pero no constituyen una auditoría completa de seguridad de Blitz.

### 1.4. Limitaciones conocidas de Blitz

- Fidelidad visual parcial respecto a Chromium.
- Ausencia de marcadores de imágenes bloqueadas.
- Diferencias en la representación de la fila social.
- Rectángulos de enlaces derivados de las tiradas de texto y cajas de imágenes.
- Problemas de concurrencia en `blitz-paint`.
- Diagnósticos de `blitz-html` escritos en `stdout`.
- Integración interactiva con Bubble Tea pendiente.
- Compatibilidad con Windows pendiente.

## 2. Objetivo

Construir un visor HTML experimental para Mailrail utilizando Blitz que permita validar:

- Fidelidad visual suficiente para correos electrónicos reales.
- Interactividad mediante teclado y ratón.
- Selección y copia de texto.
- Visualización de imágenes.
- Bajo consumo de recursos.
- Seguridad frente a contenido no confiable.
- Compatibilidad con Linux y Windows.

Mantener la aplicación principal en Go y Bubble Tea durante esta fase.

No migrar Mailrail a Rust ni adoptar definitivamente Blitz hasta finalizar la validación interactiva.

## 3. Diagnóstico de fidelidad visual

### 3.1. Corregir las condiciones de comparación

Las comparaciones visuales anteriores no utilizaron políticas equivalentes de acceso a recursos.

Servo descargó imágenes remotas mientras Blitz las bloqueó.

Por tanto, no atribuir automáticamente las diferencias visuales al soporte HTML/CSS del motor.

Establecer una comparación controlada utilizando:

- El mismo documento HTML.
- Las mismas fuentes.
- Las mismas dimensiones.
- Los mismos recursos.
- La misma escala.
- JavaScript desactivado en la referencia.
- Políticas equivalentes de acceso a imágenes.
- Recursos locales previamente preparados.

Utilizar Chromium como referencia visual principal.

No utilizar capturas de Servo con acceso libre a Internet como referencia equivalente a un documento renderizado sin red.

### 3.2. Variantes de prueba

Generar cuatro variantes del mismo correo:

1. Imágenes remotas bloqueadas.
2. Imágenes originales disponibles localmente.
3. Imágenes sustituidas por marcadores con dimensiones equivalentes.
4. HTML sin imágenes.

Comparar cada variante de Blitz con Chromium.

Cuando sea necesario, utilizar un servidor HTTP local controlado para proporcionar recursos idénticos sin depender de servicios externos.

### 3.3. Investigación de diferencias

Determinar:

- Si Blitz representa correctamente las nueve imágenes cuando están disponibles localmente.
- Si la fila social reaparece al proporcionar los recursos.
- Si las imágenes bloqueadas conservan sus dimensiones.
- Si el texto alternativo puede representarse correctamente.
- Si existen errores reales en tablas anidadas.
- Si existen diferencias en márgenes, padding, interlineado y tipografías.
- Si las diferencias provienen del motor, del gestor de recursos o del backend de pintura.

No modificar el motor antes de identificar la causa concreta.

### 3.4. Marcadores de imágenes bloqueadas

Implementar, cuando sea necesario, una política propia de Mailrail para imágenes bloqueadas.

Los marcadores deben:

- Conservar las dimensiones declaradas cuando sea posible.
- Mostrar texto alternativo.
- Evitar desplazamientos innecesarios del contenido.
- Indicar visualmente que el recurso está bloqueado.
- Permitir cargar el recurso mediante autorización explícita.

No realizar solicitudes remotas para determinar las dimensiones de una imagen bloqueada.

Cuando las dimensiones sean desconocidas, utilizar un comportamiento de fallback documentado.

### 3.5. Corpus de pruebas

Ampliar el corpus con correos reales anonimizados y fixtures sintéticos identificados.

Incluir:

- Boletines informativos.
- Recibos y facturas.
- Correos de recuperación de contraseña.
- Correos de texto sencillo.
- Tablas anidadas.
- Imágenes CID.
- Imágenes remotas.
- Imágenes Base64.
- HTML inválido.
- CSS inline.
- Diseños responsive.
- Correos extensos.
- Enlaces de múltiples líneas.
- Caracteres Unicode y emojis.

Incorporar `receipt.eml` del corpus principal.

No inventar correos reales de proveedores externos.

### 3.6. Evidencias

Generar por fixture y configuración:

- `reference.png`
- `render.png`
- `diff.png`
- `layout.json`
- `metrics.json`
- `capabilities.json`

Utilizar SSIM, diferencias de píxeles e inspección manual.

No utilizar SSIM como único criterio de aceptación.

Diferenciar errores de fidelidad de decisiones deliberadas de seguridad o representación.

## 4. Arquitectura experimental

Mantener Go y Bubble Tea como tecnologías de la aplicación principal.

Utilizar Rust exclusivamente para el componente de renderizado durante esta fase.

```text
Mailrail
├── Go
│   ├── Bubble Tea
│   ├── Gestión de correo
│   ├── Autenticación
│   ├── Almacenamiento
│   ├── Gestor de recursos
│   └── Cliente IPC
│
└── mailrail-renderer
    ├── Rust
    ├── Servidor IPC
    ├── Renderer Trait
    ├── Blitz Backend
    ├── Layout Manager
    └── Image Manager
```

Mantener una interfaz independiente del motor para permitir sustituciones futuras.

No incorporar Servo como dependencia de producción.

Conservar su backend experimental y sus resultados exclusivamente dentro del laboratorio.

### 4.1. Ciclo de vida

Implementar:

- Inicio bajo demanda.
- Proceso persistente.
- Reutilización entre correos.
- Liberación de documentos anteriores.
- Cierre por inactividad configurable.
- Reinicio ante fallos.
- Cancelación de solicitudes obsoletas.
- Timeouts.
- Fallback a texto plano.

Evitar iniciar un proceso nuevo por cada correo.

### 4.2. Protocolo IPC

Diseñar un protocolo versionado que permita operaciones equivalentes a:

```text
initialize
load_document
render
get_layout
get_links
get_images
hit_test
resize
scroll
load_resources
release_document
get_metrics
shutdown
```

Cada solicitud debe incluir un identificador y cada respuesta debe asociarse a su solicitud correspondiente.

Separar:

- Mensajes del protocolo.
- Diagnósticos.
- Logs.
- Datos binarios.

Evitar Base64 para transferencias grandes cuando exista una alternativa binaria más eficiente.

Aplicar límites al tamaño de mensajes y respuestas.

### 4.3. Contaminación de stdout

Resolver los diagnósticos que `blitz-html` escribe en `stdout`.

Evaluar:

- Redirección a `stderr`.
- Canal IPC independiente.
- Parche mínimo a la dependencia.
- Transporte dedicado.

No utilizar la última línea de stdout como solución definitiva.

Verificar que documentos HTML inválidos no puedan corromper el protocolo.

### 4.4. Concurrencia

Debido a los problemas detectados en `blitz-paint`:

- Serializar las operaciones de pintura.
- Utilizar una cola de solicitudes.
- Priorizar el documento visible.
- Cancelar solicitudes obsoletas.
- Evitar renderizados innecesarios durante la navegación rápida.
- Aplicar debounce al redimensionamiento cuando corresponda.

No habilitar pintura paralela hasta validar la seguridad de las operaciones concurrentes.

## 5. Integración interactiva

Crear un visor experimental en Bubble Tea que consuma la geometría generada por Blitz.

Implementar dos modos de representación independientes.

### 5.1. Modo híbrido

Este modo debe representar el contenido utilizando:

- Texto nativo de terminal.
- Colores ANSI TrueColor.
- Estilos compatibles con la terminal.
- Imágenes mediante Kitty Graphics Protocol.
- Hipervínculos OSC 8.
- Posicionamiento basado en la geometría del documento.

Implementar:

- Selección y copia de texto.
- Navegación mediante teclado.
- Apertura de enlaces mediante ratón.
- Enfoque de enlaces.
- Scroll vertical.
- Redimensionamiento.
- Recorte de imágenes.
- Carga autorizada de imágenes remotas.
- Resolución de imágenes CID.

Evaluar las limitaciones de convertir coordenadas en píxeles a celdas de terminal.

Investigar especialmente la representación de fuentes proporcionales, tablas, alineaciones y elementos superpuestos.

### 5.2. Modo visual

Representar el correo mediante una imagen generada por Blitz, acompañada de una capa de interacción.

Implementar:

- Kitty Graphics Protocol.
- Renderizado por viewport.
- Scroll vertical.
- Detección de enlaces mediante coordenadas.
- Apertura de enlaces mediante ratón y teclado.
- Selección lógica de texto utilizando la geometría.
- Copia de texto.
- Redimensionamiento.
- Recorte de contenido fuera del viewport.

Evitar generar imágenes completas de dimensiones excesivas para correos extensos.

La interacción con enlaces no debe requerir ejecutar comandos externos manualmente.

### 5.3. Comparación de modos

Comparar ambos modos utilizando los mismos documentos.

Modo **híbrido**: geometría estructurada con texto nativo e imágenes gráficas. Modo **visual**: el raster completo del motor dibujado en la terminal.

| Criterio | Modo híbrido | Modo visual |
|---|---|---|
| Fidelidad visual | Medido en el motor: SSIM 0.938 con imágenes locales, 0.923 con marcadores y 0.716 con imágenes bloqueadas (`visual-fidelity.md`) | Sin medir en la terminal: el motor produce el mismo raster, pero la pérdida que introduce la codificación SIXEL no está medida. Requeriría comparar la captura de la terminal contra la referencia |
| Selección de texto | Cumple: texto real con selección y copia por OSC 52 (commit `4244730`) | No: son píxeles, no hay texto que seleccionar. Recuperarlo exigiría el modo híbrido |
| Interacción con enlaces | Cumple: rectángulos de la geometría, enfoque por teclado y confirmación explícita | No implementado: haría falta hit-testing sobre la imagen, que el motor no publica en modo raster |
| Memoria | Medido el motor (25/50 MB de §8.3 son presupuesto, ver `benchmark-results.md`); el visor completo sigue sin medir | Igual que el híbrido más el búfer del PNG por cuadro; sin medir |
| Latencia | Medido el motor; la latencia del visor completo sigue sin medir (§8.4) | Igual, más la codificación de la imagen por cuadro; sin medir |
| Fluidez del scroll | Cumple: desplazamiento por geometría con rebanado de líneas, sin repintar el documento | Sin medir: obliga a recodificar y redibujar la imagen visible en cada desplazamiento |
| Compatibilidad | Depende de la geometría y del texto; funciona en toda terminal, con o sin gráficos | Depende de SIXEL o Kitty: en una terminal sin gráficos no hay modo visual |
| Complejidad | Mayor: dos caminos de dibujo, selección, enfoque y validación de geometría | Menor en la terminal, pero exige conservar el motor completo y no aporta selección ni enlaces |

**Conclusión de la comparación.** El modo visual no aporta nada que el híbrido no tenga y pierde selección y enlaces, así que no se justifica mantenerlo como segunda implementación de producción. Se conserva como capacidad declarada (`RasterOnly`) para motores que solo publican imagen, y como modo de diagnóstico para comparar fidelidad.

Determinar si Mailrail debe utilizar un único modo o permitir ambos.

No mantener dos implementaciones de producción si una de ellas no aporta beneficios suficientes.

## 6. Validación de geometría

Los rectángulos de enlaces generados por Blitz son derivados, no proporcionados directamente por el motor.

Validar:

- Enlaces de una línea.
- Enlaces de múltiples líneas.
- Enlaces que contienen imágenes.
- Enlaces con elementos anidados.
- Enlaces adyacentes.
- Enlaces parcialmente visibles.
- Enlaces dentro de tablas.
- Enlaces después de realizar scroll.
- Enlaces después de redimensionar la terminal.

Conservar múltiples rectángulos por enlace cuando sea necesario.

Evitar cajas envolventes que incluyan zonas ajenas al enlace.

Validar la transformación entre:

- Coordenadas del documento.
- Coordenadas del viewport.
- Coordenadas en píxeles.
- Coordenadas en celdas de terminal.

Comprobar que el área interactiva coincida con el contenido realmente visible.

## 7. Gestión de imágenes

Implementar un gestor de recursos independiente del motor HTML.

Mailrail debe controlar la autorización y obtención de recursos. El renderizador debe recibir únicamente los recursos autorizados.

Soportar:

- Imágenes CID.
- Imágenes Base64.
- Imágenes remotas HTTPS autorizadas.
- Marcadores de imágenes bloqueadas.
- Caché de imágenes.
- Límites de tamaño.
- Límites de dimensiones.
- Cancelación de descargas.
- Timeouts.
- Validación de formatos.

### 7.1. Imágenes remotas

Mantenerlas bloqueadas por defecto.

Permitir autorización explícita para el correo seleccionado.

Evaluar posteriormente autorizaciones persistentes por remitente o dominio.

Informar que cargar imágenes remotas puede revelar información al remitente mediante mecanismos de seguimiento.

No permitir que el motor realice solicitudes de red directamente.

### 7.2. Integración con Kitty

Validar:

- Transferencia de imágenes.
- Posicionamiento.
- Recorte.
- Eliminación de imágenes anteriores.
- Scroll.
- Redimensionamiento.
- Reutilización de identificadores.
- Liberación de recursos gráficos.
- Restauración de la terminal al cerrar Mailrail.

Evitar imágenes residuales al cambiar de correo o cerrar el visor.

## 8. Rendimiento

### 8.1. Metodología

Utilizar las mediciones existentes como línea base.

No repetir innecesariamente la comparación completa con Servo, salvo que cambie la metodología o exista una nueva implementación que justifique evaluarlo.

- Compilar en modo `release`.
- Utilizar lockfiles.
- Ejecutar al menos 30 iteraciones por fixture.
- Diferenciar procesos nuevos de procesos persistentes.
- Registrar las características del equipo y sistema operativo.
- Separar layout, pintura, codificación y transferencia cuando sea posible.
- Registrar mediana, p95 y máximo.

### 8.2. Línea base de Blitz

| Métrica | Resultado actual |
|---|---:|
| Arranque en frío | 30 ms |
| Renderizado | 22,3 ms |
| Memoria base | 4,73 MB |
| Memoria pico | 27,2 MB |

Utilizar estos resultados para detectar regresiones durante la integración.

### 8.3. Presupuestos

| Métrica | Ideal | Objetivo de aceptación |
|---|---:|---:|
| Memoria base del motor | 25 MB | 50 MB |
| Memoria pico del motor | 50 MB | 100 MB |
| Arranque en frío | 250 ms | 500 ms |
| Renderizado en caliente | 30 ms | 100 ms |
| Redimensionamiento | 16 ms | 50 ms |
| Latencia IPC sin imágenes | 2 ms | 10 ms |
| Memoria total de Mailrail con visor activo | 100 MB | 150 MB |
| Primera representación visible en caliente | 100 ms | 250 ms |

Los presupuestos de integración son objetivos de diseño, no resultados previamente medidos.

### 8.4. Medición del visor completo

Medir:

- Mailrail sin visor HTML.
- Mailrail con renderizador iniciado.
- Mailrail con un correo HTML visible.
- Mailrail con imágenes CID.
- Mailrail con imágenes remotas autorizadas.
- Mailrail durante scroll.
- Mailrail durante redimensionamiento.
- Mailrail después de cambiar repetidamente de correo.
- Mailrail después de liberar el documento.
- Mailrail después de cerrar el renderizador.

Registrar memoria simultánea del árbol de procesos.

En Linux, utilizar PSS como métrica complementaria cuando sea posible.

Diferenciar el consumo de Mailrail del consumo adicional del emulador de terminal provocado por las imágenes.

### 8.5. Estabilidad

Ejecutar al menos 1.000 renderizados consecutivos dentro de un proceso persistente.

Alternar documentos y dimensiones.

Evaluar:

- Crecimiento de memoria.
- Liberación de documentos.
- Liberación de imágenes.
- Crecimiento de cachés.
- Panics.
- Bloqueos.
- Degradación del rendimiento.
- Recuperación ante documentos inválidos.
- Cancelación de solicitudes.
- Reinicio del renderizador.

No considerar una única medición favorable como prueba suficiente de estabilidad.

## 9. Seguridad

Tratar todos los correos HTML como contenido no confiable.

Las pruebas existentes de Blitz son favorables, pero deben ampliarse antes de considerar seguro el visor.

### 9.1. Contenido activo

Bloquear:

- JavaScript.
- Event handlers HTML.
- Iframes no autorizados.
- Plugins.
- Formularios activos.
- Redirecciones automáticas.
- Navegación automática.
- Descargas automáticas.

### 9.2. Acceso a recursos

- Bloquear conexiones externas por defecto.
- Restringir acceso a archivos locales.
- Bloquear rutas arbitrarias `file://`.
- Validar protocolos y URLs.
- Evitar solicitudes a servicios locales y redes privadas.
- Validar redirecciones HTTP.
- Aplicar límites de tamaño y tiempo.
- No transmitir credenciales al renderizador.
- No utilizar cookies externas.

Verificar también recursos solicitados mediante CSS, incluyendo `url()`, `@import` y fuentes externas.

Evaluar mecanismos de aislamiento del proceso renderizador.

### 9.3. Seguridad de terminal

Sanitizar todo contenido procedente del correo antes de enviarlo a la terminal.

Bloquear secuencias de control no autorizadas:

- ANSI.
- OSC.
- DCS.
- APC.
- Modificación del portapapeles.
- Modificación del título de la terminal.

Las secuencias utilizadas para imágenes, estilos e hipervínculos deben ser generadas exclusivamente por Mailrail.

Validar los destinos de enlaces antes de generar secuencias OSC 8.

### 9.4. Pruebas automatizadas

Conservar las pruebas existentes y agregar casos que verifiquen:

- JavaScript bloqueado.
- Event handlers bloqueados.
- Ausencia de solicitudes remotas no autorizadas.
- Resolución CID sin acceso a red.
- Bloqueo de recursos externos mediante CSS.
- Restricciones de archivos locales.
- Restricciones de redes privadas.
- Validación de redirecciones.
- Límites de memoria y dimensiones.
- Sanitización de secuencias de terminal.
- Recuperación ante documentos inválidos.

Utilizar servidores HTTP locales controlados para comprobar las solicitudes.

No utilizar servicios externos como mecanismo principal de validación.

## 10. Compatibilidad multiplataforma

Linux y Windows son plataformas objetivo.

La compatibilidad con Windows constituye una de las tareas pendientes prioritarias.

### 10.1. Linux

Validar:

- Compilación nativa.
- Ejecución del renderizador.
- IPC.
- Kitty Graphics Protocol.
- Ratón y teclado.
- Medición de memoria.
- Distribución de binarios.

### 10.2. Windows

Investigar y validar:

- Target `x86_64-pc-windows-gnu`.
- Target `x86_64-pc-windows-msvc`.
- Dependencias nativas de Blitz.
- Compilación nativa.
- Compilación cruzada.
- Comunicación IPC.
- Compatibilidad con terminales.
- Ratón y teclado.
- Medición de memoria.
- Distribución de binarios.

Comenzar verificando la compilación del crate Rust para Windows.

No considerar la compilación cruzada como evidencia suficiente de compatibilidad.

Ejecutar posteriormente las pruebas en Windows real o virtualizado.

No asumir que las APIs de medición de memoria utilizadas en Linux están disponibles en Windows.

### 10.3. Compatibilidad de terminales

Detectar las capacidades disponibles.

Evaluar:

- Kitty Graphics Protocol.
- Sixel.
- ANSI TrueColor.
- OSC 8.
- Eventos de ratón.
- Dimensiones de celdas.
- Representación mediante bloques Unicode.
- Texto plano.

El cliente debe continuar siendo funcional aunque la terminal no soporte imágenes.

## 11. Tratamiento de motores alternativos

### Blitz

Candidato principal.

Concentrar el desarrollo y las pruebas interactivas en este motor.

### Servo

Descartado como backend de producción mediante `servoshell` 0.8.0.

Motivos:

- Incumplimiento del presupuesto de memoria.
- Incumplimiento del presupuesto de renderizado.
- Ejecución de JavaScript no autorizado.
- Descarga de recursos remotos no autorizados.
- Ausencia de geometría en la integración probada.
- Ausencia de resolución CID en la integración probada.

Conservar:

- Backend experimental.
- Fixtures.
- Resultados.
- Capturas.
- Evidencias de seguridad.

No incluir su directorio `vendor/` ni sus binarios en la distribución de Mailrail.

No ejecutar Servo sobre correos reales no confiables con acceso libre a red.

Solo reconsiderar Servo si una integración embebida demuestra que puede resolver las limitaciones anteriores.

### litehtml

Suspender temporalmente su investigación.

Conservar resultados históricos y código experimental.

### Chromium y Firefox

Utilizar exclusivamente como referencias visuales y herramientas de prueba.

No incorporarlos como dependencias de producción.

### WebKitGTK y Chawan

Mantener como alternativas futuras.

No comenzar nuevas investigaciones mientras Blitz continúe cumpliendo los requisitos y no exista un bloqueo técnico demostrado.

## 12. Criterios de aceptación

### 12.1. Requisitos obligatorios

Blitz no podrá aprobarse definitivamente hasta validar:

- Fidelidad visual suficiente.
- Representación de tablas anidadas.
- Imágenes CID.
- Imágenes remotas autorizadas.
- Marcadores de imágenes bloqueadas.
- Interacción con enlaces.
- Selección y copia de texto.
- Scroll.
- Redimensionamiento.
- Seguridad.
- Estabilidad.
- Integración real con Mailrail.
- Compatibilidad con Linux y Windows.

### 12.2. Evaluación ponderada

| Criterio | Peso |
|---|---:|
| Fidelidad visual | 30 % |
| Interactividad | 25 % |
| Consumo de memoria | 15 % |
| Rendimiento | 15 % |
| Compatibilidad multiplataforma | 10 % |
| Facilidad de integración y mantenimiento | 5 % |

Evaluar cada criterio de 0 a 10 utilizando evidencias reproducibles.

No asignar puntuaciones definitivas a funcionalidades pendientes.

La seguridad es un requisito obligatorio y no puede compensarse mediante puntuaciones favorables de rendimiento.

## 13. Entregables

Mantener actualizado el informe principal `renderer-evaluation.md`.

Generar documentación adicional cuando aporte información que no esté cubierta por el informe principal.

```text
docs/renderer/
├── renderer-evaluation.md
├── visual-fidelity.md
├── benchmark-results.md
├── ipc-protocol.md
├── interactive-viewer.md
├── security-validation.md
├── platform-compatibility.md
└── architecture-decision.md
```

Mantener los resultados reproducibles dentro del laboratorio.

```text
mailrail-renderer-poc/
├── fixtures/
├── src/
├── tests/
├── benchmarks/
├── scripts/
└── results/
    ├── blitz/
    ├── servo/
    ├── litehtml/
    └── chromium/
```

Cada resultado debe identificar:

- Motor.
- Versión.
- Commit.
- Fixture.
- Configuración.
- Sistema operativo.
- Hardware.
- Comando de ejecución.
- Resultados medidos.
- Limitaciones.
- Evidencias generadas.

Evitar duplicar documentación y resultados innecesariamente.

## 14. Orden de ejecución

El desglose en subetapas, con estado y evidencia de cada una, vive en [phase2-stages.md](phase2-stages.md). Este apartado mantiene el orden de etapas; ese documento dice qué falta dentro de cada una.

### Etapa A — Compatibilidad y diagnóstico

Prioridad alta.

- Verificar compilación de Blitz para Windows.
- Corregir las condiciones de comparación visual.
- Evaluar imágenes locales.
- Investigar la fila social.
- Implementar marcadores de imágenes bloqueadas.
- Ampliar el corpus.

### Etapa B — Estabilización del renderizador

- Resolver contaminación de stdout.
- Implementar IPC persistente.
- Validar serialización de renders.
- Validar geometría derivada.
- Implementar ciclo de vida.
- Ejecutar pruebas de estabilidad.

### Etapa C — Visor experimental

- Implementar una integración mínima con Bubble Tea.
- Validar representación visual mediante Kitty.
- Validar enlaces mediante coordenadas.
- Implementar scroll y redimensionamiento.
- Implementar selección lógica de texto.
- Implementar modo híbrido.
- Comparar ambos modos.

### Etapa D — Seguridad y portabilidad

- Ampliar las pruebas de seguridad.
- Validar gestión de recursos.
- Validar Linux.
- Validar Windows.
- Implementar fallbacks de terminal.
- Medir consumo total de Mailrail.

### Etapa E — Decisión arquitectónica

- Evaluar requisitos obligatorios.
- Comparar modos de representación.
- Evaluar presupuestos de rendimiento.
- Calcular puntuaciones ponderadas.
- Seleccionar el modo de representación.
- Documentar la decisión definitiva.

## 15. Decisión final

Mantener Go y Bubble Tea durante la Fase 2.

Utilizar Blitz como candidato principal mediante un componente Rust independiente.

No migrar Mailrail a Rust únicamente porque Blitz esté escrito en Rust.

Si Blitz cumple los requisitos de fidelidad, interactividad, seguridad, rendimiento y compatibilidad, adoptarlo como motor de producción.

Si Blitz presenta un bloqueo técnico que no pueda resolverse razonablemente, reconsiderar:

1. Servo embebido.
2. WebKitGTK.
3. Chawan.

No repetir investigaciones de motores descartados sin una justificación técnica concreta.

La decisión entre Go + Bubble Tea y Rust + Ratatui deberá basarse en ventajas demostradas por la integración real.

## 16. Reglas de investigación

- Mantener los experimentos en `experiment/rust-renderer`.
- Partir del commit `14b1189`.
- Conservar las 59 pruebas existentes.
- No introducir regresiones.
- No modificar innecesariamente la aplicación principal.
- No presentar estimaciones como mediciones.
- No presentar funcionalidades pendientes como implementadas.
- No confundir limitaciones del motor con limitaciones de su integración.
- No ocultar pruebas fallidas.
- No eliminar resultados históricos.
- No introducir dependencias de producción sin justificación.
- No ejecutar correos no confiables con motores que incumplan las políticas de seguridad.
- Mantener pruebas reproducibles.
- Actualizar `renderer-evaluation.md` al finalizar cada etapa.
- Realizar commits en español siguiendo Conventional Commits, incluyendo una descripción del cambio.

El objetivo final no es construir un navegador web dentro de la terminal, sino un visor HTML de correo ligero, seguro, interactivo, multiplataforma y suficientemente fiel al documento original.
