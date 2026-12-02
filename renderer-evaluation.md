# Evaluación de renderizadores HTML para Mailrail

**Recomendación:** seguir con **Blitz** y **descartar Servo** para el visor interactivo. Ninguno está validado para adopción. La decisión ya no es solo de rendimiento: con `servoshell` 0.8.0, **Servo ejecuta JavaScript y descarga los recursos remotos**, y no existe opción para desactivar ninguna de las dos cosas. Eso incumple dos reglas del visor. Además incumple dos de los cuatro objetivos de recursos en la medición propia: **339 MB** de pico frente a 100 MB y **212 ms** de render frente a 100 ms. Blitz cumple los cuatro objetivos y respeta ambas reglas, aunque pierde los marcadores de las imágenes bloqueadas y deriva sus rectángulos de enlaces. Antes de adoptar Blitz falta probar el flujo real en la TUI y verificar la compilación para Windows.

## 1. Estado actual de las pruebas

| Característica | litehtml 0.10 + Cairo | Blitz | Servo 0.8.0 |
| --- | --- | --- | --- |
| Fidelidad visual | Parcial: cambia el salto del título y colapsa imágenes bloqueadas. | Parcial: mantiene el título en una línea, el botón y los enlaces; pierde marcadores y la fila social. | Parcial: respeta el texto y varias cajas, pero el marcador grande desplaza el contenido y deja el pie fuera del encuadre. |
| Memoria | **34,7 MiB** de pico por proceso en cinco ejecuciones medidas del CLI Go/cgo hasta PNG. | **4,7 MB base y 27,2 MB de pico** medidos por el banco del PoC el 1 de diciembre (`VmHWM`). Cumple 50 MB y 100 MB. | **5,3 MB base y 339,3 MB de pico** del árbol de procesos, medido por el mismo banco. La base cumple; el pico **triplica** el objetivo de 100 MB. |
| Arranque y renderizado | **61 ms** de mediana hasta PNG en cinco ejecuciones nuevas del binario del CLI, sin vaciar cachés. Histórica: 95 ms en caliente. | **33 ms** de mediana hasta PNG en cinco ejecuciones nuevas del binario `release`. Banco interno: 30 ms en frío, 22,3 ms de render tibio. Cumple los 100 ms. | **207,9 ms** en frío y **211,6 ms** de render medidos ahora, frente a 238 ms históricos. Supera el objetivo de 100 ms. |
| Extracción de geometría | La integración Go expone PNG, no geometría. | Sí, con matices: tiradas de texto con fuente y color, cajas de imágenes, y rectángulos de enlaces **derivados** de las tiradas y las imágenes porque un `<a>` en línea no tiene caja. | `servoshell` no expone geometría: el backend del PoC la declarará no disponible. |
| Interactividad en la TUI | No validada. | No validada: se prueban coordenadas, desplazamiento y cambio de tamaño, no clics ni teclado en la TUI. | No validada. |
| JavaScript y recursos remotos | No aplica: el contenedor no ejecuta scripts ni resuelve recursos, pero tampoco expone geometría. | **Cumple**: sin motor de scripts, scripts desactivados en el analizador, y un proveedor de red que rechaza toda petición y registra las imágenes bloqueadas. | **Incumple ambas**: con `js-control.html` pinta rojo (el script corrió) y dibuja las nueve imágenes remotas del boletín. `servoshell` 0.8.0 no ofrece opción para desactivarlo. |
| Candidato principal | No por ahora. | **Sí, para continuar la evaluación de la TUI**; no para adopción inmediata. | **No** para el visor: incumple las reglas de seguridad y dos objetivos de recursos. Se conserva solo como referencia visual. |

Los números históricos no usan un protocolo común verificado: no forman una clasificación de velocidad. En el muestreo nuevo se arrancó un proceso por intento con el mismo HTML, a 525 × 958, y se midió hasta salir tras escribir el PNG. El RSS es el mayor pico de un hijo directo (`getrusage(RUSAGE_CHILDREN)` en Linux), no del árbol. Son binarios independientes, no Mailrail ejecutando el visor.

| Muestreo local hasta PNG | Cinco tiempos de pared (ms), en orden de ejecución | Mediana |
| --- | --- | --- |
| litehtml Go/cgo, 1 de diciembre | 61 / 65 / 60 / 61 / 64 | **61 ms** |
| Blitz `render-poc` `release`, 1 de diciembre | 37 / 34 / 32 / 33 / 33 | **33 ms** |

Banco del PoC sobre `newsletter.html` a 525 × 958, ejecutado por el padre el 1 de diciembre:

| Motor | Frío (ms) | Render (ms) | Base (MB) | Pico (MB) | Objetivos |
| --- | --- | --- | --- | --- | --- |
| Blitz | 30,0 | 22,3 | 4,73 | 27,2 | **4 de 4** |
| Servo | 207,9 | 211,6 | 5,27 | 339,3 | 2 de 4: falla memoria y render |

La memoria de Blitz es la de un proceso (`/proc/self/status VmHWM`); la de Servo es la mayor suma muestreada de `VmHWM` sobre el árbol de `servoshell` cada ~2 ms, así que es una cota inferior. El arranque en frío se lee del tiempo de vida del proceso, con la resolución de 10 ms del reloj del sistema. Ninguna cifra incluye la TUI de Go.

## 2. Prueba visual: cuatro capturas del mismo correo

Se compararon lado a lado cuatro PNG de **525 × 958** del mismo [`prueba.html`](testdata/renderer/prueba.html), un boletín con tablas anidadas, CSS en línea e imágenes remotas. El HTML de las dos ramas históricas y el de esta rama tienen el mismo blob (`81733d19c54ea50cd13ebbd81e55f01ef411ff10`). Chromium actúa como referencia visual, no como dependencia candidata. La comparación fue manual, no una prueba de igualdad de píxeles.

| Captura | Hallazgo |
| --- | --- |
| Chromium | Título en una línea, botón naranja, enlaces subrayados y marcadores con texto alternativo. La fila social y el pie quedan visibles. |
| litehtml | Conserva tablas, botón y enlaces, pero el título ocupa dos líneas, cambian el ancho útil y el interlineado y desaparecen los marcadores de las imágenes y la fila social. |
| Blitz | Conserva el título en una línea, el botón y los enlaces. Las zonas de imágenes se ven vacías y la fila social no aparece; la composición queda más compacta. |
| Servo | Conserva el título, el salto de líneas del párrafo, las tablas y el botón. Usa iconos en vez del texto alternativo: el marcador central es mucho más alto que el de Chromium y desplaza el resto del correo. La fila social y el pie no se ven en el PNG; esto no demuestra que falten del documento. |

El segundo caso del corpus es [`receipt.eml`](testdata/renderer/receipt.eml): un recibo `multipart/related` con una imagen `cid:`. No hay una comparativa visual común para este archivo. El PoC de Blitz sí prueba la resolución local de `cid:` con su propio [`cid-image.eml`](mailrail-renderer-poc/fixtures/cid-image.eml), no con el recibo del corpus principal.

## 3. Qué se probó por motor

### litehtml

- [Experimento original](testdata/renderer/README.md): litehtml 0.10 con Cairo, **95 ms en caliente** frente a **364 ms** de Chromium. No documenta una medición en frío ni el RSS. Esa cifra no se atribuye al binario Go actual.
- [Integración Go/cgo](internal/litehtml/README.md): API ráster para Linux. La [suite](internal/litehtml/litehtml_test.go) cubre render del boletín, dimensiones inválidas, HTML inválido y repetibilidad. No compara contra Chromium ni prueba selección o navegación. Los cinco PNG del CLI Go/cgo fueron idénticos entre sí, no al archivo histórico; la inspección del nuevo PNG confirmó las mismas diferencias principales frente a Chromium.

### Blitz

- [Probe `blitz-png`](renderer/README.md): render por CPU, sin ventana ni GPU. La [suite](renderer/tests/blitz_png.rs) cubre dimensiones, contenido no trivial, geometría de texto/enlaces/imágenes y salida PNG del ejecutable. Los cinco PNG del muestreo local fueron idénticos entre sí y a la captura anterior.
- [PoC independiente](mailrail-renderer-poc), presente en este árbol de trabajo pero aún no versionado: pruebas de salida y errores del CLI, PNG determinista, desplazamiento, cambio de tamaño, geometría, resolución de imágenes `cid:` y rechazo de recursos externos. La [suite de costes](mailrail-renderer-poc/tests/costs.rs) comprueba medición y procedencia; no certifica que se cumplan los presupuestos.
- Medición separada del PoC **`debug`** sobre su boletín sintético: **497,3 y 460,9 ms** en dos renders internos en caliente, sin codificar PNG; el visor informó **45,28 MB** según `VmHWM`. Superó el objetivo de **<100 ms** en esa ejecución. No es comparable con los 33 ms del binario `release`: cambian el ejecutable, la compilación, el HTML y lo que se cronometra. El banco `release` del 1 de diciembre mide 28,4 ms tibio y 27,3 MB de pico, y es la cifra que debe citarse.
- Rectángulos de enlaces **derivados**: Blitz no da caja para `<a>` en línea, así que el PoC las une a partir de las tiradas de texto y las cajas de imagen. Sirve para la TUI, pero no es geometría del motor y debe citarse como cálculo propio.
- Pintar en paralelo es **inseguro**: los contadores de capas de `blitz-paint` son globales y en modo debug revientan con desbordamiento aritmético. El PoC serializa los renders.
- `blitz-html` imprime los diagnósticos de análisis en **stdout** (`ERROR: Unexpected token` en el boletín). El JSON del `outline` queda como última línea; quien parsee stdout debe tolerar el ruido o el motor debe ejecutarse aparte.
- El [binario de protocolo Go↔Rust](renderer/README.md) sigue siendo de texto. La geometría del PoC no equivale a integración con la TUI de Mailrail.

### Servo

- `spike/servo` (`0ca5337`) documenta el uso de `servoshell` precompilado y conserva la captura. Los **238 ms** y los **~334 MB por proceso** eran datos históricos sin método detallado.
- Ahora medido en el PoC con el binario oficial v0.8.0, sin compilación local: **207,9 ms** en frío, **211,6 ms** de render y **339,3 MB** de pico del árbol, con **5,27 MB** de base. Falla los objetivos de memoria del visor y de tiempo de render.
- **Dos incumplimientos de seguridad medidos, no estimados:** con el fixture `js-control.html`, que pinta un bloque verde y otro rojo mediante un script, Blitz deja el píxel en `srgba(0,255,0,1)` y Servo en `srgba(255,0,0,1)`: el script se ejecutó. Y el boletín muestra sus nueve imágenes remotas descargadas (1 215 píxeles de color en la fila social frente a 1 en Blitz, que las bloquea). No hay opción en `servoshell` 0.8.0 para desactivar scripts ni red.
- `servoshell` tampoco resuelve referencias `cid:`: en el recibo, el PoC informa `cid_resolved: false` y dibuja un marcador en lugar de la imagen.
- `outline --engine servo` no ejecuta el binario: devuelve `geometry.available: false` con las limitaciones declaradas, en lugar de inventar geometría.
- Consecuencia: Servo no sirve como visor de correo no confiable. Si se quisiera conservar como referencia de fidelidad, tendría que ejecutarse fuera del camino de lectura y sin contenido del usuario, lo que ya no responde al objetivo del visor.

## 4. Reproducir la revisión local

Desde la raíz del repositorio:

```sh
out=$(mktemp -d)
git show 871c486:testdata/renderer/reference/prueba-chromium.png > "$out/chromium.png"
git show 871c486:testdata/renderer/reference/prueba-litehtml-0.10.png > "$out/litehtml.png"
git show 0ca5337:testdata/renderer/reference/prueba-servo-0.8.0.png > "$out/servo.png"

cargo build --locked --release --manifest-path renderer/Cargo.toml --bin blitz-png
renderer/target/release/blitz-png testdata/renderer/prueba.html "$out/blitz.png" 525 958
go build -o "$out/litehtmlpng" ./internal/litehtml/cmd/litehtmlpng
"$out/litehtmlpng" -width 525 -height 958 -o "$out/litehtml-cgo.png" testdata/renderer/prueba.html
identify "$out"/*.png

# Fuentes históricas de los tiempos y de la memoria:
git show 871c486:testdata/renderer/README.md
git show 0ca5337:testdata/renderer/README.md
```

Pruebas automatizadas de los componentes disponibles:

| Suite | Resultado observado |
| --- | --- |
| litehtml Go/cgo | **4 de 4** pruebas aprobadas, incluidos los subcasos de entrada inválida. |
| Blitz `blitz_png` | **4 de 4** pruebas aprobadas. |
| PoC independiente de Blitz | **40 de 40** con `cargo test --offline --locked` en **6,5 s**, exit 0, verificado por el padre el 1 de diciembre: 10 unitarias, 9 de CLI, 4 de costes, 14 de geometría y 3 de ráster. El atasco descrito antes en `eml_image_box_matches_the_pixels_it_draws` **no se reproduce** con el lockfile; queda registrado como observación previa no confirmada, no como defecto actual. |

```sh
go test -count=1 -v ./internal/litehtml
cargo test --offline --locked --manifest-path renderer/Cargo.toml --test blitz_png
cargo test --offline --locked --manifest-path mailrail-renderer-poc/Cargo.toml
```

## 5. Qué falta para decidir

1. Comparar todos los motores sobre el mismo corpus y tamaños, sin red y con scripts desactivados. Añadir el recibo CID y acordar cómo deben verse las imágenes bloqueadas antes de evaluar fidelidad.
2. Medir por separado arranque en frío, render en caliente y tiempo hasta la primera vista. Registrar versiones, muestras y pico simultáneo de RSS del árbol de procesos. Comprobar el presupuesto en Mailrail, no solo en los ejecutables de prueba.
3. Validar con Blitz un flujo real en la TUI: desplazamiento, cambio de tamaño, enfoque de enlaces por teclado y apertura explícita. Si no satisface fidelidad y coste, evaluar de nuevo las alternativas antes de elegir un motor.
4. Completar la medición de Servo en el mismo PoC (raster, tiempo y pico de RSS del árbol) para sustituir la cifra histórica.
5. Verificar la compilación para Windows del crate Rust: falta el target `x86_64-pc-windows-gnu`. Es el argumento decisivo frente a la vía Go/cgo, que no puede cross-compilar.
