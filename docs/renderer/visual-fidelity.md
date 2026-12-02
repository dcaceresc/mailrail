# Fidelidad visual del renderizador — Fase 2, Etapa A

Este documento responde a la sección 3 del plan (`phase2-plan.md`, apartados 3.1 a 3.6)
con mediciones, no con impresiones. Cada número de aquí se puede reproducir con los
comandos del apartado [Reproducción](#reproducción) y queda guardado en
`mailrail-renderer-poc/results/`.

Regla que se respeta en todo el documento: lo que no se midió se dice, y lo que está
pendiente se dice. No hay estimaciones presentadas como mediciones.

## 1. Qué se corrigió de las comparaciones anteriores

Las comparaciones de la fase 1 no usaban las mismas condiciones: Servo descargaba las
nueve imágenes remotas del boletín mientras Blitz las bloqueaba. Cualquier diferencia
visual de esa tabla mezclaba dos causas distintas.

Ahora cada comparación se ejecuta así:

| Condición | Cómo se garantiza |
| --- | --- |
| Mismo documento | Un solo texto HTML se entrega a los dos motores. Se guarda byte a byte en `document.html` de cada directorio de evidencia, con su `document_sha256` en el manifiesto. |
| Mismos recursos | Los bytes salen de un `ResourceMap` (directorio o archivo de mapeo). Blitz los lee del disco con su propio proveedor; Chromium los descarga del servidor HTTP local del mismo mapeo. Ningún motor abre otra cosa. |
| Sin Internet | Blitz no tiene cliente HTTP en el binario. Chromium se ejecuta con `--host-resolver-rules="MAP * ~NOTFOUND, EXCLUDE 127.0.0.1"`, de modo que ningún nombre de host resuelve salvo el servidor local. |
| Mismo tamaño | Los dos rasterizados son exactamente `WxH` y la comparación falla si Chromium devuelve otro tamaño; no se compara un recorte con otro. |
| Misma escala | `--force-device-scale-factor=1` en la referencia y escala 1.0 en Blitz. |
| JavaScript apagado | Blitz no enlaza ningún motor de script. Chromium se ejecuta con la preferencia `profile.default_content_setting_values.javascript = 2`. Medido con `render-poc probe`: el div del fixture de control queda verde con la política de referencia y rojo cuando la política se activa. |
| Misma política de imágenes | Según la configuración: bloqueadas en los dos lados (`blocked`), disponibles en los dos lados desde el mismo mapeo (`local`), sustituidas por marcadores en el documento (`placeholders`) o inexistentes (`no-images`). |
| Mismas fuentes | Los dos motores leen la misma colección de fuentes del sistema. Se verificó que no hay diferencia de métricas cuando la familia declarada existe: `fixtures/font-metrics.html` da el mismo ancho de tinta en las siete líneas (apartado 7.6). |

Una diferencia que no se puede igualar y por eso se declara: **Chromium no resuelve
referencias `cid:`**. Un mensaje que incrusta sus imágenes no es una pareja de igualdad
para esas imágenes; la comparación de `cid-image.eml` lo mide y lo informa así.

## 2. Las cuatro variantes

`fixtures/variants/` contiene cuatro derivados de `fixtures/newsletter.html`. No son
copias editadas a mano: los genera `render-poc variants` a partir del documento del
corpus, y `cargo test --test variants` vuelve a generarlos y falla si un byte cambió.

| Archivo | Cómo se produjo |
| --- | --- |
| `newsletter.blocked.html` | El documento del corpus, sin cambios: conserva sus nueve URL `https://`. |
| `newsletter.local.html` | Cada `src` remoto se reescribe a `{{RESOURCE_ORIGIN}}/img/…`, una URL que el mapeo y el servidor local responden. El token se sustituye en ejecución, así que el archivo es reproducible. |
| `newsletter.placeholders.html` | Cada `<img>` se sustituye por un marcador de Mailrail: dimensiones declaradas, texto alternativo visible y `data-mailrail-blocked-src` con la URL original. Es la misma política que aplica `render --blocked-images=markers`. |
| `newsletter.no-images.html` | Cada elemento `<img>` se elimina. |

Los bytes de la variante `local` son **imágenes generadas**, no el material original: el
documento apunta a nueve imágenes del Internet público y este laboratorio no descarga
nada. Cada sustituto se dibuja de forma determinista a partir de la URL y tiene las
dimensiones que declara el marcado (logo `100x30`, héroe `560` de ancho, elemento de
lista `50x50` dos veces, iconos sociales `44x44` cada uno, píxel de seguimiento `1x1`).
Donde el marcado solo declara el ancho, el sustituto usa una proporción 2:1 documentada,
porque la proporción real es justamente lo que no se conoce sin los bytes. Consecuencia,
declarada en cada manifiesto: la variante `local` mide geometría de cajas, espaciado y
pintura, **no** la obra gráfica de imágenes que no están disponibles.

## 3. La referencia Chromium

Binario: `/usr/bin/chromium`, `Chromium 158.0.8127.88 Omarchy`, descubierto por `PATH` o
por `MAILRAIL_CHROMIUM`.

Línea de comandos exacta de una ejecución real (está en `command.txt` de cada
directorio, y en `manifest.json`):

```text
/usr/bin/chromium --headless=new --disable-gpu --force-device-scale-factor=1 \
  --hide-scrollbars --window-size=525,958 \
  --user-data-dir=<tmp>/profile \
  "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1" \
  --disable-background-networking --disable-component-update --disable-default-apps \
  --disable-sync --disable-extensions --disable-features=Translate,MediaRouter \
  --no-first-run --no-default-browser-check --metrics-recording-only \
  --safebrowsing-disable-auto-update --run-all-compositor-stages-before-draw \
  --screenshot=<tmp>/work/reference.png \
  http://127.0.0.1:<puerto>/document.html
```

La política no viaja en la línea de comandos sino en el perfil:

```json
{"profile":{"default_content_setting_values":{"javascript":2,"images":1}}}
```

`2` bloquea, `1` permite. En la configuración `blocked` el valor de `images` es `2`; en
`local` y `no-images` es `1`; en `placeholders` es `2` porque el documento ya no tiene
imágenes que cargar.

### 3.1 Por qué no se usa `--blink-settings=scriptEnabled=false`

Es el interruptor que parece obvio y no sirve: con esa bandera, Chromium headless
termina con código `0` **sin escribir la captura**. Se comprobó con el mismo documento y
el mismo resto de argumentos; el archivo simplemente no aparece, y por eso
`render-poc compare` trata una captura ausente como error, nunca como una imagen vacía.
La preferencia del perfil sí funciona y es el mismo control que un usuario cambia en los
ajustes de contenido del navegador.

### 3.2 La prueba de que JavaScript está apagado

`render-poc probe` mide, en el fixture de control (un div verde que un script vuelve
rojo) y a 240x160:

| Motor / política | Píxel (100,50) | ¿Corrió el script? |
| --- | --- | --- |
| Blitz | `rgba(0,255,0,255)` | no |
| Chromium con la política de referencia (`javascript: 2`) | `rgba(0,255,0,255)` | no |
| Chromium con JavaScript activado (control) | `rgba(255,0,0,255)` | sí |

El control importa: demuestra que la prueba **detecta** un script cuando lo hay, así que
el verde del caso de referencia no es un falso negativo.

## 4. Evidencias

Cada comparación escribe el mismo juego en los dos árboles de motores:

```text
mailrail-renderer-poc/results/
├── blitz/<fixture>/<config>/<anchoxalto>/
│   ├── document.html      texto exacto que recibieron los dos motores
│   ├── render.png         raster de Blitz (RGBA, alfa incluido)
│   ├── reference.png      captura de Chromium
│   ├── diff.png           diferencia por píxel amplificada ×4
│   ├── layout.json        geometría de Blitz
│   ├── metrics.json       todas las medidas de la comparación
│   ├── capabilities.json  qué puede y qué no puede cada motor, con el método
│   ├── manifest.json      motor, versión, commit, fixture, configuración, SO,
│   │                      hardware, comando, resultados, limitaciones y evidencias
│   └── command.txt        línea de comandos de Chromium, código de salida y duración
└── chromium/<fixture>/<config>/<anchoxalto>/   (el mismo juego, byte a byte)
```

En el directorio de Chromium `layout.json` no inventa cajas: dice
`geometry.available: false` y explica por qué (el modo captura exporta un raster, no un
layout). Las copias de `render.png` y `reference.png` son idénticas en los dos
directorios, y el manifiesto lo dice, para que cualquiera de los dos explique la
comparación por sí solo.

El viewport forma parte del camino porque no es lo mismo medir el mismo fixture a 958 px
que a 1600 px, y las dos mediciones existen para el boletín.

## 5. Herramientas de medida

Todas las medidas de comparación las calcula el propio binario
(`mailrail-renderer-poc 0.1.0`), y `metrics.json` lo declara en el campo `tool`:

- **Diferencia de píxeles**: exacta, cualquier canal RGBA, y también «más allá del
  ruido» (canal con diferencia > 8, que sobrevive al antialiasing).
- **SSIM**: sobre el plano de luminancia, ventanas de 8x8, `C1 = (0.01·255)²`,
  `C2 = (0.03·255)²`, media de las ventanas.
- **Perfiles de tinta**: umbral de luminancia 160; correlación de Pearson de las sumas
  por fila y por columna, y desplazamiento (búsqueda ±16 px) que maximiza cada una.
- **Regiones**: color medio y diferencia absoluta media dentro de la caja de cada
  imagen.
- **Extensiones de tinta por tirada**: ancho y alto de la tinta dentro de la caja que
  Blitz reporta, en los dos rasterizados; es la forma de comparar métricas de fuente sin
  que Chromium exporte su layout.

Las dos rasterizaciones se componen sobre **blanco opaco** antes de medir, porque Blitz
deja el lienzo transparente cuando el documento no declara fondo y Chromium lo pinta
blanco: el lector ve la composición, y el número de píxeles transparentes de cada lado
queda registrado aparte (`composite` en `metrics.json`).

Comprobación independiente: `ImageMagick 7.1.2-34` (`compare -metric SSIM` y
`-metric AE`). Su `SSIM` es una distorsión (0 = idénticas), no el índice de la literatura;
ordena las cuatro variantes igual que la medida propia y no se usa como criterio de
aceptación.

## 6. Medidas por fixture y configuración

Viewport `525x958` salvo donde se indica. Todas las cifras son de esta máquina
(Omarchy, Linux 7.2.15, Intel i5-1235U, 12 hilos, 31,0 GB de RAM), una ejecución por
fila.

| Fixture | Configuración | Viewport | SSIM | Píxeles distintos | Superan el ruido | Corr. filas | Corr. columnas | Desplaz. vertical | Δ densidad de tinta | Ancho de tinta (Blitz/Chromium) |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| newsletter.blocked | blocked | 525x958 | 0.7163 | 68.917 (13,70 %) | 65.603 | 0.341 | 0.958 | +16 | 0.0468 | 429/428 |
| newsletter.blocked | blocked | 525x1600 | 0.8298 | 68.917 (8,20 %) | 65.603 | 0.393 | 0.958 | +16 | 0.0468 | 429/428 |
| newsletter.local | local | 525x958 | 0.9379 | 31.425 (6,25 %) | 28.371 | 0.995 | 0.950 | 0 | 0.0015 | 429/429 |
| newsletter.local | local | 525x1600 | 0.8114 | 249.089 (29,65 %) | 242.052 | 0.513 | 0.656 | 0 | 0.0015 | 429/429 |
| newsletter.placeholders | placeholders | 525x958 | 0.9231 | 35.788 (7,12 %) | 28.781 | 0.950 | 0.948 | 0 | 0.0095 | 487/487 |
| newsletter.no-images | no-images | 525x958 | 0.9391 | 30.503 (6,06 %) | 26.216 | 0.989 | 0.959 | 0 | 0.0005 | 432/432 |
| cid-image.eml | local | 525x500 | 0.7540 | 44.561 (16,98 %) | 43.043 | 0.437 | 0.711 | −2 | 0.1301 | 392/392 |
| complex-tables | blocked | 525x958 | 0.7000 | 105.578 (20,99 %) | 100.488 | 0.320 | 0.880 | 0 | 0.1008 | 476/476 |
| password-reset | blocked | 525x700 | 0.7399 | 58.159 (15,83 %) | 55.503 | 0.142 | 0.994 | +9 | 0.1424 | 417/395 |
| plain-text.eml | blocked | 525x700 | 0.9441 | 19.296 (5,25 %) | 16.001 | 0.863 | 0.989 | +1 | 0.0122 | 474/474 |
| base64-images | local | 525x500 | 0.8656 | 33.511 (12,77 %) | 30.388 | 0.697 | 0.977 | −1 | 0.0269 | 457/457 |
| invalid-html | blocked | 525x800 | 0.8049 | 34.782 (8,28 %) | 33.066 | 0.350 | 0.974 | −5 | 0.1002 | 353/353 |
| responsive-css | blocked | 525x958 | 0.7440 | 137.545 (27,35 %) | 134.816 | −0.038 | 0.971 | +12 | 0.0700 | 420/n/d |
| responsive-css | blocked | 400x700 | 0.6538 | 160.754 (57,41 %) | 156.925 | −0.112 | 0.863 | +13 | 0.0631 | 344/n/d |
| font-metrics | blocked | 525x400 | 0.9971 | 15.733 (7,49 %) | 10.328 | 0.999 | 0.993 | 0 | 0.0013 | 450/450 |
| long-message | blocked | 525x958 | 0.4674 | 126.632 (25,18 %) | 115.665 | 0.793 | 0.965 | −5 | 0.0013 | 475/476 |
| multi-line-links | blocked | 420x800 | 0.8540 | 52.777 (15,71 %) | 50.118 | 0.528 | 0.972 | −1 | 0.0113 | 361/361 |
| unicode-emoji | blocked | 525x958 | 0.9398 | 21.609 (4,30 %) | 18.211 | 0.869 | 0.961 | −1 | 0.0261 | 410/410 |

`n/d`: la medida no existe para ese par (la caja de la tirada más ancha no tiene tinta
en la referencia), no es un cero.

Comprobación con ImageMagick sobre las cuatro variantes del boletín a `525x958`:

| Variante | `compare -metric SSIM` (0 = idénticas) | `compare -metric AE` (fracción) |
| --- | ---: | ---: |
| blocked | 0.137274 | 0.0500208 |
| local | 0.0363366 | 0.0179693 |
| placeholders | 0.039541 | 0.0167796 |
| no-images | 0.0291889 | 0.0154124 |

El orden coincide con la medida propia: `no-images` < `local` < `placeholders` <
`blocked` en distorsión (es decir, `blocked` es la peor pareja visual y `no-images` la
mejor).

## 7. Respuestas a las preguntas de la sección 3.3

### 7.1 ¿Blitz representa correctamente las nueve imágenes cuando están disponibles localmente?

Sí. En la variante `local` a `525x1600` los nueve `<img>` tienen `available: true`, con
origen `resource-map`, y las regiones que declara su geometría contienen la imagen en los
dos motores:

| Imagen | Declarado | Caja medida (Blitz) | Color medio Blitz | Color medio Chromium | Diferencia absoluta media |
| --- | --- | --- | --- | --- | ---: |
| `logo-black.png` | 100x30 | 87x26 @ 218,8,20,0 | 122,99,128 | 129,105,136 | 7,42 |
| `hero-wide.png` | ancho 560, `width:100%` | 525x263 @ 0,0,181,2 | 162,126,79 | 161,126,78 | 0,92 |
| `list-item.png` | 50x50 | 50x50 @ 33,8,680,7 | 107,180,102 | 104,177,99 | 9,23 |
| `list-item.png` | 50x50 | 50x50 @ 33,8,787,3 | 107,180,102 | 104,177,99 | 9,26 |
| `social-icons/facebook.png` | 44x44 | 44x44 @ 144,5,987,1 | 184,74,87 | 181,71,83 | 5,26 |
| `social-icons/twitter.png` | 44x44 | 44x44 @ 208,5,987,1 | 137,87,62 | 134,83,58 | 5,15 |
| `social-icons/googleplus.png` | 44x44 | 44x44 @ 272,5,987,1 | 130,104,164 | 127,101,162 | 5,36 |
| `social-icons/instagram.png` | 44x44 | 44x44 @ 336,5,987,1 | 163,90,85 | 160,87,82 | 5,24 |
| `tracker.png` | 1x1 | **459x459** @ 32,8,1090,1 | 49,67,27 | 240,240,240 | **144,28** |

Ocho de las nueve coinciden: las cajas están en el mismo sitio, la diferencia absoluta
media dentro de la caja es como mucho 9,3 sobre 255 (escalado y antialiasing) y el patrón
del sustituto se ve en los dos rasterizados. La novena es un defecto real, y es el único grave de las imágenes
(apartado 8.3).

### 7.2 ¿Reaparece la fila social?

Sí, y en las mismas coordenadas. Con los bytes disponibles, los cuatro iconos aparecen a
`y = 987,1` con cajas `44x44` en `x = 144,5 / 208,5 / 272,5 / 336,5` en Blitz, y las
mismas cajas contienen los iconos en la referencia (diferencia media 5,15–5,36 sobre 255).
La fila social no era un problema de CSS ni de tablas: era la política de imágenes. Sin
bytes (`blocked`) los iconos siguen reservando `44x44` y `y = 724,6`, y la referencia
pinta ahí su propio indicador de imagen rota (color medio 227–228 frente a 240 del fondo
en Blitz).

### 7.3 ¿Las imágenes bloqueadas conservan sus dimensiones declaradas?

**No en general.** Medido en `newsletter.blocked.html` a `525x1600`:

| Imagen | Declarado | Caja de Blitz | Color medio de la referencia en esa caja |
| --- | --- | --- | --- |
| `logo-black.png` | 100x30 | 87x**0** | no medible: la caja no tiene altura |
| `hero-wide.png` | ancho 560 | 525x**0** | no medible: la caja no tiene altura |
| `list-item.png` | 50x50 | 50x50 | 241,243,242 y 242,243,243 |
| iconos sociales | 44x44 | 44x44 | 227–228 sobre 229–231 |
| `tracker.png` | 1x1 | 459x**0** | no medible: la caja no tiene altura |

La regla medida: una imagen **en línea** conserva las dos dimensiones; una imagen de
bloque pierde la altura (`0`) y su anchura sale del contexto de formato, no del atributo
(87 en vez de 100 en el logo). En las cajas con altura, la referencia sí pinta algo dentro
(241–243 en los elementos de lista, 227–231 en los iconos, frente al fondo blanco o
gris claro), y en las cajas sin altura no hay región que medir. El aspecto de lo que
Chromium dibuja ahí (su propio indicador de imagen rota con el texto alternativo) se ve en
`reference.png`; el número no se inventa. Por eso el desplazamiento vertical de la
configuración `blocked` es +16 px en el boletín y +12 px en `responsive-css`, y la
correlación de filas cae a 0,34–0,39: el contenido cambia de sitio, no solo el hueco.

### 7.4 ¿Se puede representar el texto alternativo?

Sí, con la política propia de Mailrail (`--blocked-images=markers`), y no sin ella. Sin
política, Blitz no dibuja nada donde falta la imagen: el color medio de la región es el
del fondo (240,240,240 en los iconos, 255,255,255 en el logo). Con la política, los nueve
marcadores aparecen como texto real y la geometría lo confirma: por ejemplo la etiqueta
`F` del icono de Facebook ocupa `7,9x13,2` px en `x = 180,6, y = 713,6`, y el marcador del
héroe muestra «Please enable images to view this content» a lo ancho de su caja.

### 7.5 ¿Hay errores reales en las tablas anidadas?

La estructura anidada es correcta: en `complex-tables.html` Blitz reproduce las tres
profundidades, la columna de precio propia y las filas en el mismo orden, y los límites
exteriores de la tabla coinciden con la referencia (tinta de `x = 12` a `x = 471` en los
dos rasterizados). Hay **una** diferencia real de tabla anidada: el ancho de la tabla
interna.

| Borde vertical de la tabla interna | Blitz | Chromium |
| --- | --- | --- |
| izquierdo | x = 29 | x = 29 |
| derecho | x = 208 | x = 192 |
| ancho | 179 px | 163 px |

Es decir, la tabla anidada queda 16 px más ancha en Blitz, y la celda de descripción que
la acompaña envuelve el texto con otro ancho. En ese fixture la correlación por columnas
baja a 0,880 (frente a 0,96–0,99 del resto) y la densidad de tinta difiere en 0,1008: la
firma de un reparto de columnas distinto, no de un fallo de pintura. El resto de la
diferencia del fixture (20,99 % de píxeles) viene de las dos imágenes bloqueadas, que
desplazan todo el contenido: la configuración `blocked` colapsa sus cajas.

### 7.6 ¿Son reales las diferencias de márgenes, interlineado y tipografías?

Depende del caso, y se mide por separado:

- **Tipografías: no hay diferencia cuando la familia existe.** `fixtures/font-metrics.html`
  pinta la misma cadena a 28 px en siete familias. El ancho de tinta coincide **exacto**
  en las siete (Arial 356, Helvetica 415, `sans-serif` 426, Georgia 381, `serif` 348,
  `monospace` 450, Arial negrita 433 px), con SSIM 0,9971 y correlación de filas 0,999.
  Los dos motores resuelven `Arial` a `Liberation Sans` en esta máquina (`fc-match`).
  Donde el ancho de tinta difiere es donde el texto se parte en líneas distintas
  (`password-reset`: 417 frente a 395), no donde cambia la fuente.
- **Interlineado por bloque: real pero pequeño.** En el boletín sin imágenes la
  correlación de filas es 0,989 con desplazamiento 0: no hay deriva medible en 958 px. En
  `long-message.html` (cuarenta secciones) la deriva crece con la altura: −1 px en la
  banda 0–150, −3 en 150–300, −4, −5, −6 y −8 px en 750–900. Son fracciones de píxel por
  bloque que se acumulan, no un salto.
- **Márgenes y relleno: sin diferencia medible en los casos simples.** El mismo
  `long-message` tiene una diferencia de densidad de tinta dentro de las cajas de texto de
  solo 0,0013: el glifo cae donde Blitz dice que cae; lo que se mueve es el bloque.
- **Reglas horizontales: defecto real.** El boletín usa
  `<hr color="#E0E0E0" size="1" noshade>` dos veces. En `local` están en las filas 650 y
  889; en `no-images`, en las 357 y 596. En los dos casos Chromium pinta `#E0E0E0` a lo
  ancho (461 px) y Blitz deja blanco. Son 922
  píxeles, el 0,18 % del raster, y es el único elemento del boletín que Blitz omite por
  completo.
- **Bordes: se pintan.** En `password-reset.html` el borde de la caja del código y el
  `border-top` del pie aparecen en los dos rasterizados, así que el `<hr>` no es «bordes
  no implementados» sino el elemento concreto.

### 7.7 ¿De dónde viene cada diferencia?

| Diferencia | Causa | Evidencia |
| --- | --- | --- |
| Imagen de bloque sin altura (`87x0`, `525x0`) | Motor (layout de elementos reemplazados) | 7.3, cajas de `newsletter.blocked` |
| Píxel de seguimiento `1x1` dibujado como `459x459` con bytes | Motor (layout: el atributo `width`/`height` no gobierna la caja de bloque en ese contexto) | 7.1, región del `tracker` con diferencia media 144,28 |
| Fila social ausente sin bytes | Gestor de recursos (política de imágenes), no el motor | 7.2: reaparece con los mismos bytes |
| `<hr>` no pintado | Motor (pintura de un elemento) | 7.6, filas 650 y 889 |
| Tabla anidada 16 px más ancha | Motor (layout de tablas anidadas) | 7.5, bordes x=208 frente a x=192 |
| Lienzo transparente cuando no hay `background` | Backend de pintura y decisión de representación | `composite.transparent_pixels_blitz = 411.794` en `invalid-html.html`, 123.375 en `plain-text.eml`; cero en el resto |
| Desplazamiento vertical en `blocked` y `password-reset` | Motor + gestor de recursos (combinación: la caja se colapsa porque no hay bytes) | 7.3, desplazamientos +16 y +9 |
| Deriva acumulada en `long-message` | Motor (redondeo de interlineado y relleno por bloque) | 7.6, deriva 1→8 px |
| Imagen `cid:` ausente en la referencia | Limitación de la referencia (Chromium no resuelve `cid:`) | `cid-image.eml`, SSIM 0,7540 y Δ densidad 0,1301 |
| `display:block` sobre `<td>` en una media query | Motor (layout de tablas con celdas de bloque) | 7.8 |
| Antialiasing de glifos en cada glifo | Pintura (esperado) | 6,06 % de píxeles distintos con correlación de filas 0,989 en `no-images` |

### 7.8 Un caso adicional: `display:block` sobre una celda de tabla

`responsive-css.html` declara, por debajo de 480 px, `.column { display: block; width:
100% }` sobre dos `<td>`. A 400 px Blitz pierde **todo** el contenido de esas celdas
(quedan 9 tiradas de texto frente a las 17 de 525 px, y desaparecen los dos titulares y sus
párrafos);
Chromium las apila como bloques. Se aisló la causa recortando el fixture: quitando
`display:block` el contenido vuelve; quitando solo `width:100%` no vuelve. Es un defecto
del motor, no del gestor de recursos ni de la pintura, y `cargo test --test corpus` fija
el comportamiento medido para que un cambio futuro sea deliberado.

## 8. Defectos de fidelidad frente a decisiones deliberadas

La separación importa: lo primero hay que arreglarlo o aceptarlo con un número; lo segundo
es una elección de Mailrail y no un fallo.

### 8.1 Defectos de fidelidad del motor (medidos)

1. `<hr>` no se pinta (7.6).
2. Una imagen de bloque sin bytes pierde la altura y no conserva el ancho declarado (7.3).
3. Un `1x1` con bytes se dibuja a `459x459` (7.1): el peor efecto visual del conjunto y
   el que explica que `local` a `525x1600` puntúe peor (29,65 %) que a `525x958` (6,25 %),
   porque el píxel de seguimiento queda bajo el pliegue en el segundo caso.
4. La tabla anidada mide 16 px más de ancho (7.5).
5. `display:block` sobre `<td>` en una media query elimina el contenido de la celda (7.8).
6. Deriva de interlineado de hasta 8 px en 900 px de documento largo (7.6).

### 8.2 Decisiones deliberadas de Mailrail (no son defectos de fidelidad)

1. **Ningún recurso remoto se descarga.** Por eso el boletín sin bytes está incompleto:
   es la política, no un fallo.
2. **Los marcadores son nuestros.** Un marcador no pretende parecer la imagen: dice que
   el recurso está bloqueado y muestra el texto alternativo (apartado 9).
3. **El texto `text/plain` se representa como texto preformateado escapado**, nunca como
   HTML: un mensaje que dice `<b>` muestra `<b>`.
4. **El texto alternativo tiene prioridad sobre `title`** en un marcador. Los iconos
   sociales del boletín declaran `alt="F" title="Facebook"`: el marcador muestra `F`,
   porque es lo que el autor declaró como alternativa textual. El `title` se conserva en
   el `title` del marcador.
5. **La interfaz no traduce**: los marcadores usan el texto del correo y, solo cuando no
   hay ni `alt` ni `title`, el literal `[imagen bloqueada]`.
6. **El texto de derecha a izquierda se emite en orden visual.** Las tiradas de hebreo y
   árabe de `unicode-emoji.html` llegan invertidas respecto del orden lógico; el carácter
   no se pierde, pero una TUI que reconstruya el texto debe saberlo.
7. **El lienzo propio.** Para Mailrail el fondo no es del motor: la app decide sobre qué
   color compone. Blitz deja transparente lo que el documento no pinta, y eso es
   aprovechable en una terminal; la comparación compone sobre blanco para medir lo que ve
   un lector.

### 8.3 Una limitación de la referencia

Chromium no resuelve `cid:`. En `cid-image.eml` Blitz dibuja el PNG incrustado
(`180x54` en `x = 16, y = 89,6`) y Chromium dibuja su indicador de imagen rota en la misma
posición. La comparación lo informa en el manifiesto y el fixture se sigue usando para lo
demás (texto, tabla, alineación).

## 9. Política de marcadores de imágenes bloqueadas

Implementada en `src/markers.rs`, expuesta como `render --blocked-images=markers` y
`outline --blocked-images=markers`, con `none` como valor por defecto (el comportamiento
anterior no cambia). Es preparación del documento antes del layout: no toca el motor.

| Regla | Cómo se cumple | Medida |
| --- | --- | --- |
| Conservar las dimensiones declaradas | `width`/`height` del atributo, o un `px` del `style` en línea | Los 9 marcadores del boletín conservan lo declarado; 8 con las dos dimensiones (`100x30`, `50x50`, `44x44`, `1x1`) y el héroe solo con el ancho, porque el marcado no declara altura |
| Mostrar el texto alternativo | `alt`, luego `title`, luego `[imagen bloqueada]` | Las etiquetas `Logo`, `H`, `D`, `F`, `T`, `G`, `I`, `[imagen bloqueada]` y «Please enable images to view this content» se miden como tiradas de texto reales |
| No desplazar el contenido | la caja del marcador sustituye a la caja de la imagen | Correlación de filas 0,950 frente a 0,341 de la configuración `blocked`; desplazamiento 0 |
| Indicar visualmente el bloqueo | borde discontinuo `#9aa0a6`, fondo `#f1f3f4`, texto `#5f6368` | `diff.png` de la variante `placeholders` |
| Permitir cargar con autorización explícita | `data-mailrail-blocked-src` conserva la URL original | el documento generado la incluye; añadir esa URL al mapeo y volver a renderizar es el camino |
| No pedir nada para conocer las dimensiones | el proveedor de red no resuelve la URL | `network.requests` vacío y `bytes_delivered` 0 en la variante `placeholders` |

Comportamiento cuando faltan dimensiones (documentado y probado):

- **Una sola dimensión conocida**: se conserva la conocida y la otra es una línea de
  texto (`declared-width` / `declared-height`). Es el caso del héroe (`width: 100%` no es
  una medida en píxeles; el atributo declara 560 de ancho y ninguna altura).
- **Ninguna conocida**: marcador en línea con el texto alternativo, sin caja
  (`no-declared-size`). No se inventa una proporción: es exactamente lo que se desconoce.
- **Imagen oculta por su propio estilo** (`display:none`, `visibility:hidden`,
  `opacity:0`): no se dibuja marcador, para no exponer un preheader o un píxel de
  seguimiento que el autor escondió.

Lo que la política **no** consigue, medido: con el héroe declarado solo por ancho, el
marcador ocupa una línea (13,2 px de alto con la tipografía del marcador) frente a los
263 px que ocupa la imagen con bytes. La correlación de filas de la variante
`placeholders` (0,950) es peor que la de `local` (0,995) por ese único caso, y mejor que
la de `blocked` (0,341) porque los otros ocho marcadores sí conservan su caja.

## 10. Corpus ampliado

Ocho fixtures sintéticos nuevos, etiquetados como tales en el propio archivo, además del
corpus existente. Sin correos reales de proveedores: no se inventa un remitente.

| Fixture | Qué añade | Resultado medido |
| --- | --- | --- |
| `password-reset.html` | recuperación de contraseña: código con `letter-spacing`, botón, pie con `border-top`, logo remoto | SSIM 0,7399; el desplazamiento +9 px viene del logo bloqueado; los bordes se pintan |
| `plain-text.eml` | mensaje sin parte `text/html` | SSIM 0,9441; `text/plain` → `<pre>` escapado; la referencia recibe el mismo HTML |
| `base64-images.html` | dos `data:` URI, uno válido y uno que no es base64 | 1 imagen disponible (`data-uri`, `image/png`), 1 `image-undecodable`, 0 solicitudes de red; SSIM 0,8656 |
| `invalid-html.html` | HTML 5 inválido con `<script>` que nunca corre | SSIM 0,8049; el texto se recupera y no aparece el marcador del script; lienzo transparente (411.794 px) |
| `responsive-css.html` | dos media queries, anchos porcentuales, imagen fluida | 525 px: dos columnas; 400 px: Blitz pierde las celdas con `display:block` (7.8) |
| `long-message.html` | cuarenta secciones generadas | documento de más de 3.000 px, deriva 1→8 px (7.6) |
| `multi-line-links.html` | enlaces que envuelven, enlaces con `<b>`/`<i>`, enlace con imagen de bloque | el enlace largo deriva una caja de 74,75 px de alto; el enlace con imagen bloqueada deriva altura 0 (limitación conocida) |
| `unicode-emoji.html` | acentos, griego, cirílico, hebreo, árabe, CJK, combinantes, emoji y ZWJ | SSIM 0,9398; ningún carácter se pierde; el RTL llega en orden visual |

`receipt.eml` del corpus principal ya estaba incorporado como `cid-image.eml`
(byte a byte, comprobado por `cargo test`).

## 11. Limitaciones de esta evidencia

- La variante `local` usa sustitutos generados, no las imágenes originales (apartado 2).
  Un juicio sobre la fidelidad de la obra gráfica queda pendiente de tener esos bytes.
- Chromium no exporta layout: la comparación de posiciones se hace contra su raster
  (perfiles de tinta, tinta dentro de las cajas de Blitz), nunca contra cajas suyas.
- El antialiasing de glifos domina la diferencia global: en el boletín sin imágenes, el
  6,06 % de píxeles distintos convive con una correlación de filas de 0,989 y una
  diferencia de densidad de tinta de 0,0005. Un SSIM bajo no distingue por sí solo
  «layout distinto» de «glifos con otro suavizado».
- Se comparó una sola máquina, un solo conjunto de fuentes y una sola ejecución por fila.
  No hay intervalos de confianza.
- La comparación cubre el viewport: en documentos más altos que la ventana, lo que queda
  por debajo no se compara y el manifiesto lo dice.
- Nada de esto se ejecutó en Windows: la compilación cruzada pasa (`cargo check
  --target x86_64-pc-windows-gnu`) y el enlazado y la ejecución siguen pendientes, fuera
  del alcance de esta etapa.

## 12. Reproducción

```sh
cd mailrail-renderer-poc
mise exec rust@latest -- cargo build --release
mise exec rust@latest -- cargo test

# Regenerar las variantes y los bytes locales (idempotente; los tests lo verifican)
./target/release/render-poc variants

# Política de JavaScript de la referencia
./target/release/render-poc probe

# Las cuatro variantes del boletín
./target/release/render-poc compare fixtures/variants/newsletter.blocked.html      blocked
./target/release/render-poc compare fixtures/variants/newsletter.local.html        local --map fixtures/resources/newsletter.tsv
./target/release/render-poc compare fixtures/variants/newsletter.placeholders.html placeholders
./target/release/render-poc compare fixtures/variants/newsletter.no-images.html    no-images

# El resto del corpus (una configuración por fixture; ver la tabla del apartado 6)
./target/release/render-poc compare fixtures/cid-image.eml        local    525 500
./target/release/render-poc compare fixtures/complex-tables.html  blocked
./target/release/render-poc compare fixtures/password-reset.html  blocked  525 700
./target/release/render-poc compare fixtures/plain-text.eml       blocked  525 700
./target/release/render-poc compare fixtures/base64-images.html   local    525 500
./target/release/render-poc compare fixtures/invalid-html.html    blocked  525 800
./target/release/render-poc compare fixtures/responsive-css.html  blocked
./target/release/render-poc compare fixtures/responsive-css.html  blocked  400 700
./target/release/render-poc compare fixtures/font-metrics.html    blocked  525 400
./target/release/render-poc compare fixtures/long-message.html    blocked
./target/release/render-poc compare fixtures/multi-line-links.html blocked 420 800
./target/release/render-poc compare fixtures/unicode-emoji.html   blocked
```

Cada comando deja su evidencia en `results/` y devuelve un resumen en JSON. Si Chromium
no está, el comando falla con un mensaje; no hay captura inventada ni comparación a
medias.

## 13. Conclusión de la etapa

La fidelidad del boletín deja de ser un problema de política de recursos y pasa a ser una
lista corta de defectos concretos del motor: `<hr>` sin pintar, imágenes de bloque sin
altura cuando no hay bytes, un `1x1` que se dibuja a `459x459` con bytes, una tabla
anidada 16 px más ancha, `display:block` sobre celdas en una media query y una deriva de
interlineado que se acumula en documentos largos. Ninguno se arregló: el plan prohíbe
modificar el motor antes de identificar la causa, y aquí está identificada con medidas.

Con imágenes locales, el boletín a `525x958` alcanza SSIM 0,9379 con las filas alineadas
(correlación 0,995) y las nueve cajas en su sitio; la fila social reaparece. La política
de marcadores convierte un hueco mudo en 0,950 de correlación de filas con el texto
alternativo visible, que es lo que un lector de correo necesita cuando decide no cargar
recursos.

Queda pendiente, y no se presenta como hecho: la ejecución en Windows, la integración con
la TUI y la decisión sobre si los defectos de 8.1 son aceptables para la Etapa E.
