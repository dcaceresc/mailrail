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
| Binario del visor de la TUI sin `MAILRAIL_RENDERER` | **Funciona**: orden de búsqueda documentado | `internal/renderclient/resolve_test.go` fija las tres reglas en directorios temporales: la variable de entorno gana, una ruta inexistente o no ejecutable se descarta y sigue la búsqueda, el hermano `mailrail-renderer.exe` del ejecutable de Mailrail se encuentra, el release del árbol de trabajo `mailrail-renderer-poc/target/release/render-poc.exe` es el último recurso y sin ninguna ruta ejecutable no hay binario. En Windows un archivo regular solo cuenta como ejecutable con sufijo `.exe`, `.cmd`, `.bat` o `.com`: `exec.LookPath` acepta un `.txt` existente cuando la ruta lleva separadores y no sirve como única prueba. En este árbol el release existe (`render-poc.exe`, 20 673 024 bytes) en la ruta de la tercera regla, relativa al directorio de trabajo |
| Enlazador MSVC | **No disponible en esta máquina** | Visual Studio 2022 está instalado sin el componente C++; se usa GNU |
| Target MSVC | **Pendiente** | Sin probar |
| Tamaño de celda en Windows | **No se obtiene, y no por falta de consola ni de consultas** | `TIOCGWINSZ` es de Unix. El visor prueba dos consultas en orden explícito y nombra en su línea de estado la que responde: el área de cliente de la ventana entre la rejilla (`GetClientRect` + `GetConsoleScreenBufferInfo`) y, si esa no da nada, el tamaño de fuente de la consola (`GetCurrentConsoleFontEx`, `dwFontSize`). Medido aquí en una ventana real de Windows Terminal 1.25.3131.0 y en una consola propia (`CREATE_NEW_CONSOLE`): las dos son pseudoconsolas —clase `PseudoConsoleWindow`, `GetClientRect` 0×0 con rejillas de 120×40 y 120×30— y `GetCurrentConsoleFontEx` responde `ok=1`, `err=0`, `dwFontSize=0×22`, cara `Consolas`. El alto llega y el ancho es cero, así que la cifra se rechaza por implausible y el visor imprime `no cell metrics: 1:1 css px`. Sin consola asociada `GetConsoleWindow` devuelve 0 y el resultado es el mismo |

Blitz compila, se enlaza y **renderiza en Windows**, no solo compila sus tipos. El tamaño de celda del terminal sigue sin obtenerse —de ahí que las imágenes se dibujen a 1:1— porque esta máquina hostea toda consola por ConPTY: el área de cliente es 0×0 y el tamaño de fuente llega con el ancho a cero. SIXEL sí está verificado en Windows Terminal, y desde la detección por `WT_SESSION` también se elige solo con `-graphics=auto`; Kitty queda fuera de alcance. Los enlaces se emiten con OSC 8 y el terminal los consume: falta el clic humano (ver abajo).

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
| OSC 8 | **Emitido**: `ESC ] 8 ; ; <url> ST` antes del texto de cada enlace y `ESC ] 8 ; ; ST` al terminarlo, con color, subrayado y el vídeo inverso del foco dentro. Un frame con cuatro enlaces lleva 13 aperturas y 13 cierres. Windows Terminal 1.25.3131.0 lo consume sin cambiar el texto visible (cuerpo idéntico píxel a píxel antes y después); que sea clicable necesita un clic humano |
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

### Segunda ruta: el tamaño de fuente de la consola (C.9)

El visor prueba ahora dos consultas en orden explícito y la línea de estado nombra la que respondió: primero el área de cliente entre la rejilla, después `GetCurrentConsoleFontEx` (`dwFontSize`) y, si ninguna informa de una cifra plausible, `no cell metrics: 1:1 css px`. Una cifra solo cuenta como medida si el ancho cae entre 4 y 40 px y el alto entre 8 y 80 —límites inclusivos, en `measuredCell`— y viene con el nombre de su consulta; así una división absurda o un tamaño que no describe una celda nunca se convierten en una medida por el hecho de ser positivos.

Medición en esta máquina, con una sonda que llama a las mismas funciones que el visor dentro de las dos consolas:

| Dato | Ventana real de Windows Terminal | Consola propia (`CREATE_NEW_CONSOLE`) |
| --- | --- | --- |
| Clase de la ventana de consola | `PseudoConsoleWindow` | `PseudoConsoleWindow` |
| `GetClientRect` | 0×0 | 0×0 |
| `GetConsoleScreenBufferInfo` | 120×40 celdas | 120×30 celdas |
| `GetCurrentConsoleFont` | `ok=1`, `dwFontSize=0×22` | `ok=1`, `dwFontSize=0×22` |
| `GetCurrentConsoleFontEx` | `ok=1`, `err=0`, `struct_size=84`, `nFont=0`, `dwFontSize=0×22`, cara `Consolas`, familia `0x4` | `ok=1`, `err=0`, `struct_size=84`, `nFont=0`, `dwFontSize=0×22`, cara `Consolas`, familia `0x4` |

La consulta no falla: responde, y lo que informa es un ancho de cero con un alto de 22 px. Un ancho de cero no es una celda, así que la cifra se rechaza y el visor sigue dibujando 1:1. Las dos consolas se midieron con la misma orden de frame sin interfaz, con el visor construido desde este árbol:

```text
render-viewer.exe -renderer mailrail-renderer-poc\target\release\render-poc.exe -snapshot -cols 100 -rows 40 mailrail-renderer-poc\fixtures\cid-image.eml
```

En la ventana de Windows Terminal 1.25.3131.0 —creada con `Start-Process wt.exe -ArgumentList '-w','-1','--pos','40,40','--size','120,40','--title','mailrail-c9','cmd.exe','/c','run-c9.cmd'`, donde `run-c9.cmd` ejecuta la sonda y después el visor con su salida a archivo— la barra de estado del frame dice:

```text
blitz · 550x689 css · scroll 0/0 · 0 links · 1 images · 1 sixel · per-image bytes · no cell metrics: 1:1 css px · frame 43ms · first frame 43ms · document 1 · eml
```

y `stderr` añade `viewport: 550x836 css px for 100x38 cells (layout 5.5 px/cell x 22.0 px/cell, no cell metrics: 1:1 css px)`. En la consola propia, creada por un ayudante con `CREATE_NEW_CONSOLE` y la salida a archivo, la barra de estado dice:

```text
blitz · 550x689 css · scroll 0/0 · 0 links · 1 images · frame 1.014s · first frame 1.014s · document 1 · eml
```

con la misma línea `viewport` y el mismo `no cell metrics: 1:1 css px`. Ninguna de las dos ejecuciones imprime una línea `cell WxH px (...)`: no hubo medida que informar. Los archivos de esas ejecuciones (sonda, visor, `run-c9.cmd` y el ayudante) quedaron en el directorio temporal de la prueba y se borraron al terminar.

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

`ESC ] 8 ; ; <url> ST` alrededor del texto de cada enlace, con el cierre
`ESC ] 8 ; ; ST` antes del `ESC[0m` de fin de tirada. Con `-snapshot` sobre
`mailrail-renderer-poc/fixtures/multi-line-links.html` (cuatro enlaces) el frame
mide ahora 2.342 bytes, antes 1.624, y lleva 26 apariciones de `ESC ]`: 13
aperturas con URL y 13 cierres, porque un enlace partido en cuatro tiradas emite
la suya en cada una. El color `ESC[38;2;20;80;143m` y el subrayado `ESC[4m`
siguen ahí, y el `ESC[7m` del foco cae dentro de la misma secuencia. El destino
se valida antes de escribirlo —solo `http`, `https` y `mailto`, sin C0, DEL, C1,
espacios ni barra invertida, revisado antes y después de normalizarlo—, y las dos
secuencias son de ancho cero, así que el texto visible, el recorte y el cursor no
cambian.

Comprobación en Windows Terminal 1.25.3131.0, en una ventana creada con `wt.exe
-w -1 --pos 40,40 --size 120,42 --title mailrail-osc8-check cmd.exe /c
run-osc8.cmd`, donde `run-osc8.cmd` ejecuta el visor interactivo sobre el mismo
fixture. La captura `PrintWindow` de la ventana (1129×853 px) muestra el texto
del fixture sin ningún byte de la secuencia: ni `]8;;` ni la URL en pantalla, y
la barra de estado dice `4 links`. La misma ventana y el mismo fixture con el
binario anterior al cambio dan **0 píxeles distintos** en el cuerpo (las filas
45–729 de la captura); las únicas diferencias están en la barra de estado y en
la línea de pista, que llevan tiempos (`41ms` frente a `44ms`) y un aviso de
ratón de la ventana nueva, no el hipervínculo.

Lo que no se puede medir desde aquí es el clic: que el terminal abra la URL al
pulsarla necesita una persona con el ratón delante de la ventana.

## Qué falta para cerrar la etapa

1. Instalar el enlazador mingw y ejecutar `cargo build --target x86_64-pc-windows-gnu`.
2. Ejecutar el `render-poc` compilado en Windows real o virtualizado y comparar el PNG con el de Linux.
3. Sustituir la medición de memoria basada en `/proc` por una equivalente en Windows.
4. Comprobar con un clic humano que un enlace con OSC 8 abre la URL en Windows Terminal; la secuencia ya se emite y el terminal la consume (SIXEL está verificado en esta máquina y Kitty queda fuera de alcance).
5. Medir el tamaño de celda en una consola clásica (ventana de clase `ConsoleWindowClass`, sin ConPTY): las dos consultas del visor ya están ordenadas y probadas, pero aquí solo hay pseudoconsolas, donde el área de cliente es 0×0 y el tamaño de fuente llega con el ancho a cero. En una consola clásica la primera consulta tiene que responder; hasta entonces C.9 sigue en `[~]`.
