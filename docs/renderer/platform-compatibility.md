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
| Tamaño de celda en Windows | **No se obtiene, y no por falta de consola** | `TIOCGWINSZ` es de Unix. Medido aquí con el visor dentro de una consola propia (`CREATE_NEW_CONSOLE`) y en Windows Terminal 1.25.3131.0: `GetConsoleWindow` devuelve un HWND de clase `PseudoConsoleWindow`, `GetClientRect` informa 0×0 mientras `GetConsoleScreenBufferInfo` informa una rejilla de 120×30, y el visor imprime `no cell metrics: 1:1 css px`. Sin consola asociada `GetConsoleWindow` devuelve 0 y el resultado es el mismo. No hay ninguna ventana de clase `ConsoleWindowClass` en la sesión |

Blitz compila, se enlaza y **renderiza en Windows**, no solo compila sus tipos. El tamaño de celda del terminal sigue sin obtenerse —de ahí que las imágenes se dibujen a 1:1— porque esta máquina hostea toda consola por ConPTY y el área de cliente que la medida necesita es 0×0. SIXEL sí está verificado en Windows Terminal, y desde la detección por `WT_SESSION` también se elige solo con `-graphics=auto`; Kitty queda fuera de alcance y OSC 8 todavía no se emite (ver abajo).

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
| SIXEL en Windows Terminal | **Funciona**: verificado visualmente en Windows Terminal 1.25.3131.0, con `-graphics=auto` y la detección por `WT_SESSION` |
| Kitty Graphics Protocol | No probado; fuera de alcance por decisión del usuario |
| OSC 8 | **El visor no emite OSC 8**: un enlace se dibuja con color, subrayado `ESC[4m` y vídeo inverso `ESC[7m` al enfocarlo, y un frame con cuatro enlaces no contiene ningún byte `ESC ]`. Sin secuencia que enviar, no hay nada que verificar en el terminal todavía |
| Ratón | No probado |
| Texto plano | Funciona siempre; es el respaldo obligatorio |

## Verificación en Windows de la medida de celda y de SIXEL

Windows 11 Pro, versión 10.0.26300, sesión de consola interactiva, Windows Terminal 1.25.3131.0. La medida de celda se probó con un frame sin interfaz (`-snapshot`) dentro de un proceso con consola propia; SIXEL, con el visor interactivo dentro de Windows Terminal.

Medida de celda, con el visor lanzado por un ayudante fuera del repositorio que crea el proceso con `CREATE_NEW_CONSOLE` (`stdout` y `stderr` a archivo; la medida lee `CONOUT$`, así que la redirección no la invalida):

```text
render-viewer.exe -renderer mailrail-renderer-poc\target\release\render-poc.exe -snapshot -cols 100 -rows 40 mailrail-renderer-poc\fixtures\cid-image.eml
```

Lo que imprimió en `stderr`, sin ninguna línea `cell WxH px (GetClientRect and GetConsoleScreenBufferInfo)`:

```text
viewport: 550x836 css px for 100x38 cells (layout 5.5 px/cell x 22.0 px/cell, no cell metrics: 1:1 css px)
```

La causa medida, con una sonda que llama a las mismas funciones: `GetConsoleWindow` devuelve un HWND distinto de 0 y visible, pero su clase es `PseudoConsoleWindow`, `GetWindowRect` y `GetClientRect` informan 0×0 —también tras 1,5 s de espera y tras escribir en la consola— y `GetConsoleScreenBufferInfo` informa una rejilla de 120×30. En la sesión no hay ninguna ventana de clase `ConsoleWindowClass`: todas las consolas son `PseudoConsoleWindow`. Sin consola, `GetConsoleWindow` devuelve 0.

SIXEL, con el visor interactivo en Windows Terminal:

```text
wt.exe --pos 60,60 --size 140,45 --title mailrail-sixel2 cmd.exe /c run.cmd
```

donde `run.cmd` ejecuta `render-viewer.exe -renderer mailrail-renderer-poc\target\release\render-poc.exe -graphics=sixel mailrail-renderer-poc\fixtures\cid-image.eml`. La barra de estado de esa ventana, leída del propio buffer de la terminal:

```text
blitz · 550x689 css · scroll 0/0 · 0 links · 1 images · 1 sixel · per-image bytes · no cell metrics: 1:1 css px · frame 43ms
```

El mismo comando con la salida capturada en un proceso sin interfaz emite el DCS de SIXEL con un ráster de 182×44 píxeles y la paleta `#30` (0,100,0), `#35` (0,100,100) y `#185` (100,0,100). En la captura de la ventana de Windows Terminal esas tres entradas aparecen con 2173, 2214 y 2214 píxeles exactos, en una caja de 163×41 píxeles en (43,115) de la ventana, tanto por captura de pantalla como por `PrintWindow`; con `-graphics=none`, una ventana del mismo tamaño y el mismo fixture, esa caja no tiene ningún píxel de la paleta —`PrintWindow` devuelve 0 en toda la ventana y la captura de pantalla 85 en total, todos en una caja de 19×5 en (578,855), fuera de la imagen—. Las capturas (`screen-sixel.png`, `printwindow-sixel.png`, `screen-nographics.png`, `printwindow-nographics.png`) quedaron fuera del repositorio, en el directorio temporal de la prueba.

### Detección por `WT_SESSION` y `-graphics=auto` (C.10)

Windows Terminal declara SIXEL con `WT_SESSION`, y una ventana suya recibe esa variable del propio terminal: lo volcó un `cmd /c set` dentro de una ventana creada con `wt.exe`, que mostró `WT_SESSION=03266355-bb75-4942-9322-b74b78f2f9fc` y `WT_PROFILE_ID={fa0cbd47-833b-4a22-a068-e5c150bc3dce}`, distintos de los de la sesión que lanzó la ventana. `sixelEnvironment` la reconoce desde este cambio; los casos de tabla de `internal/tui/renderviewer/graphics_test.go` fijan que, sin `WT_SESSION`, ni `WT_PROFILE_ID` ni `TERM_PROGRAM` encienden los gráficos.

La ventana se creó con `wt.exe -w -1 --pos 32,40 --size 140,45 --title mailrail-c10-auto cmd.exe /c run-auto.cmd`, donde `run-auto.cmd` no toca el entorno y ejecuta:

```text
render-viewer.exe -renderer mailrail-renderer-poc\target\release\render-poc.exe -graphics=auto mailrail-renderer-poc\fixtures\cid-image.eml
```

La barra de estado de esa ventana, leída del buffer de consola del proceso del visor:

```text
blitz · 550x689 css · scroll 0/0 · 0 links · 1 images · 1 sixel · per-image bytes · no cell metrics: 1:1 css px · frame 41ms
```

La captura de la ventana con `PrintWindow` (1309×910 px) contiene 2173 px de `0,255,0` (registro `#30`, DCS `0;100;0`), 2214 px de `0,255,255` (`#35`) y 2214 px de `255,0,255` (`#185`), en una caja de 163×41 px en (43,115). El mismo fixture con `-graphics=none` y una ventana del mismo tamaño no deja ningún píxel de esos tres colores en los 1309×910 px, y su barra de estado no tiene segmento de gráficos:

```text
blitz · 550x689 css · scroll 0/0 · 0 links · 1 images · frame 43ms · first frame 43ms · document 1 · eml
```

El DCS que emite el visor para esa imagen, por `-snapshot`, empieza en `\x1bP0;1;0q"1;1;182;44#30;2;0;100;0#30!122?...` y cierra con `\x1b\\`: el ráster de 182×44 px que el terminal coloca en la caja de 163×41 px de la captura.

### OSC 8: qué emite hoy el visor

Ningún byte. Con `-snapshot` sobre `mailrail-renderer-poc/fixtures/multi-line-links.html` (cuatro enlaces), el frame de 1.624 bytes no contiene ni una aparición de `ESC ]` (`0x1b 0x5d`), ni de OSC 8 ni de OSC 52; el enlace se distingue por atributos: `ESC[38;2;20;80;143m` + `ESC[4m` antes del texto y `ESC[0m` al final de la tirada, y `ESC[7m` cuando el enlace está enfocado. Por eso la mitad OSC 8 de C.10 sigue pendiente: falta que el visor genere `ESC ] 8 ; ; <href> ST` alrededor de cada enlace, y después una comprobación con un clic humano, porque la clicabilidad real no se puede medir desde aquí.

## Qué falta para cerrar la etapa

1. Instalar el enlazador mingw y ejecutar `cargo build --target x86_64-pc-windows-gnu`.
2. Ejecutar el `render-poc` compilado en Windows real o virtualizado y comparar el PNG con el de Linux.
3. Sustituir la medición de memoria basada en `/proc` por una equivalente en Windows.
4. Implementar OSC 8 en los enlaces del visor y comprobarlo con un clic humano en Windows Terminal; SIXEL ya está verificado en esta máquina y Kitty queda fuera de alcance.
