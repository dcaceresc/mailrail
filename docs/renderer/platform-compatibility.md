# Compatibilidad de plataformas

Estado verificado del crate `mailrail-renderer-poc` y de la vía Go/cgo. Toda fila pendiente lo está por falta de ejecución, no por estimación.

## Rust + Blitz

| Comprobación | Resultado | Fecha y comando |
| --- | --- | --- |
| Compilación nativa Linux | **Funciona** | `cargo build --release`, binario de 14 MB |
| Tipos para Windows GNU | **Funciona** | `rustup target add x86_64-pc-windows-gnu` y `cargo check --offline --locked --target x86_64-pc-windows-gnu`, 26 s, exit 0 |
| Enlace para Windows GNU | **Pendiente** | `cargo check` no enlaza: falta el enlazador `x86_64-w64-mingw32-gcc` |
| Ejecución en Windows real | **Pendiente** | Requiere una máquina o VM con Windows |
| Target MSVC | **Pendiente** | Sin probar |
| Medición de memoria en Windows | **Pendiente** | El banco lee `/proc/self/status`; Windows necesita otra API |

`cargo check` demuestra que las dependencias de Blitz —stylo, taffy, parley, vello_cpu— compilan para Windows. **No** demuestra que el binario se enlace, arranque ni renderice con las fuentes del sistema en Windows. No se presenta como compatibilidad verificada.

## Go + cgo con litehtml

| Comprobación | Resultado |
| --- | --- |
| Linux | Funciona: render en proceso de `prueba.html` a PNG |
| Windows | **Imposible con cgo**: el paquete está marcado `linux && cgo` y el resto de plataformas recibe un stub con `Available() == false`. `GOOS=windows go build ./...` pasa porque el stub no enlaza C++ |

Esta es la razón por la que el componente de renderizado sigue en Rust y no en cgo: la distribución para Windows no se puede resolver con litehtml enlazado.

## Terminales

| Capacidad | Estado |
| --- | --- |
| SIXEL en Linux | Verificado en `foot` 1.28.0 (rama `spike/sixel`) |
| SIXEL en Windows Terminal | Pendiente de prueba visual en esa plataforma |
| Kitty Graphics Protocol | No probado |
| OSC 8 | No probado; la demo de enlaces usó una lista separada porque SIXEL no recibe clics |
| Ratón | No probado |
| Texto plano | Funciona siempre; es el respaldo obligatorio |

## Qué falta para cerrar la etapa

1. Instalar el enlazador mingw y ejecutar `cargo build --target x86_64-pc-windows-gnu`.
2. Ejecutar el `render-poc` compilado en Windows real o virtualizado y comparar el PNG con el de Linux.
3. Sustituir la medición de memoria basada en `/proc` por una equivalente en Windows.
4. Probar Kitty y OSC 8 en `foot` y en Windows Terminal antes de diseñar el visor interactivo.
