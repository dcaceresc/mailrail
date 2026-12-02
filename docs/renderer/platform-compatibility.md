# Compatibilidad de plataformas

Estado verificado del crate `mailrail-renderer-poc` y de la vía Go/cgo. Toda fila pendiente lo está por falta de ejecución, no por estimación.

## Rust + Blitz

| Comprobación | Resultado | Evidencia |
| --- | --- | --- |
| Compilación nativa Linux | **Funciona** | `cargo build --release`, binario de 14 MB |
| Compilación nativa Windows | **Funciona** | toolchain `stable-x86_64-pc-windows-gnu` con MinGW-w64 y Python 3.13; binario release de 20,7 MB |
| Pruebas en Windows | **153 en verde** | `cargo test --locked`: 12 suites, incluida la de 1.000 renders en un proceso persistente |
| Medición de memoria en Windows | **Funciona** | conjunto de trabajo vía `K32GetProcessMemoryInfo`: 30,9 MB al inicio, 34,4 MB al final de 1.000 renders |
| Visor de Go contra el renderizador de Windows | **Funciona** | primera vista en 141 ms; 14 tiradas de texto, enlaces y cajas de imagen en marcador |
| Enlazador MSVC | **No disponible en esta máquina** | Visual Studio 2022 está instalado sin el componente C++; se usa GNU |
| Target MSVC | **Pendiente** | Sin probar |
| Tamaño de celda en Windows | **Pendiente** | `TIOCGWINSZ` es de Unix; el visor cae a 1:1 y lo declara en la barra de estado |

Blitz compila, se enlaza y **renderiza en Windows**, no solo compila sus tipos. Lo que sigue sin verificarse en esa plataforma es el tamaño de celda del terminal —de ahí que las imágenes se dibujen a 1:1— y los protocolos gráficos en Windows Terminal.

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
