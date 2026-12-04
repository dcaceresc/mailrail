# Visor interactivo experimental

Estado de la etapa C del plan de la fase 2, tal como está en esta rebanada: el
cliente Go del protocolo IPC persistente y un visor mínimo en Bubble Tea con dos
modos de representación. El **modo híbrido** (por defecto) dibuja la geometría de
Blitz con texto nativo, color ANSI, enlaces con OSC 8, imágenes dibujadas con el
protocolo de gráficos detectado (SIXEL o Kitty), selección de texto con
copia por OSC 52 y la capa de ratón (clic, arrastre y rueda). El **modo visual**
dibuja el viewport entero como un único raster con ese mismo protocolo y deja
encima una capa de interacción.
El protocolo que se consume es el de `ipc-protocol.md`; el modo híbrido completo
de la sección 5.1 del plan solo está implementado en parte, y este documento dice
en qué parte. La comparación de `5.3` está empezada con lo que se pudo medir en la
máquina de esta rebanada, y cada fila pendiente lo dice.

## Qué funciona

### Cliente (`internal/renderclient`)

| Operación | Estado | Qué valida el cliente antes de devolverla |
|---|---|---|
| `initialize` | Sí | Versión 1, que el servidor ofrezca las once operaciones que usa el cliente, y su límite de frame si es menor |
| `load_document` | Sí | `document_id` distinto de cero, tipo de fixture `html`/`eml`, `summary` coherente con el viewport pedido |
| `render` | Sí | Un único frame binario, firma PNG, `IHDR` igual a las dimensiones declaradas y al viewport, tamaño declarado, SHA-256 recalculado |
| `get_layout` | Sí | Viewport igual al pedido, documento no vacío, scroll aplicado dentro del documento, geometría dibujable, texto sin caracteres de control, peso entre 1 y 1000 y cursiva coherentes con su bandera de disponibilidad |
| `get_links` | Sí | Viewport conocido del documento, cajas válidas, `in_viewport` que no miente |
| `get_images` | Sí | Lo mismo, más recuentos y `src` sin caracteres de control; con bytes, firma, cabecera, tipo, tamaño declarado, dimensiones y digest de cada payload |
| `hit_test` | Sí | Punto y `in_viewport` coherentes; fuera del viewport se descartan las cajas; la tirada devuelta pasa la misma validación de peso y cursiva |
| `resize` | Sí | `summary` del nuevo viewport |
| `scroll` | Sí | Desplazamiento absoluto no negativo y `summary` con el valor realmente aplicado |
| `release_document` | Sí | Id devuelto y contador de documentos no negativo |
| `shutdown` | Sí | `{"shutdown": true}` y el proceso termina |

De ciclo de vida: arranque bajo demanda, proceso persistente reutilizado entre
solicitudes, timeout por solicitud (`RequestTimeout`, 30 s por defecto),
descarte por id de la respuesta que llega tarde, reinicio único tras una caída
con `initialize` nuevo, `Close`/`Shutdown` que matan y recolectan el proceso, y
`ErrUnavailable` cuando el binario no existe.

Límites: `MaxFrameBytes` (16 MiB por defecto) se aplica al leer **antes** de
reservar el payload declarado y al escribir; una respuesta con más de 64 frames
binarios se rechaza; los bytes de imagen se acotan además a 1 MiB por imagen y
8 MiB por respuesta; stderr del renderizador se guarda en un buffer circular de
8 KiB que aparece en el mensaje cuando la sesión muere.

### Visor (`cmd/render-viewer`)

- `-mode hybrid|visual` elige la representación. `hybrid` es el valor por defecto
y su salida no cambia: texto nativo, una secuencia de gráficos por imagen y las
mismas claves. `visual` se describe en [Modo visual](#modo-visual).
- Carga un fixture local con `load_document` y pide su geometría con
  `get_layout`.
- Dibuja las tiradas de texto en su celda, con color ANSI TrueColor validado,
  subrayado en los enlaces, negrita cuando el peso informado llega a `600` y
  cursiva cuando el motor la informa. Las secuencias son las del terminal:
  `ESC[1m` para negrita, `ESC[3m` para cursiva y `ESC[4m` para subrayado. El
  color y los atributos se acumulan hasta el `ESC[0m` de fin de tirada, así que
  una cabecera conserva su color y gana negrita.
- Cada enlace se emite dentro de una OSC 8: `ESC ] 8 ; ; <url> ST` antes de su
  texto y `ESC ] 8 ; ; ST` al terminarlo, con el color y el subrayado de siempre
  y el vídeo inverso del foco dentro de la misma secuencia. El destino se valida
  antes de escribirlo: solo `http`, `https` y `mailto`, sin caracteres de control,
  sin espacios y sin barra invertida. El detalle está en
  [Enlaces: qué se emite](#enlaces-qué-se-emite-hoy).
- Cuando el motor no informa del peso o de la cursiva (`available: false`), la
  tirada se dibuja sin el atributo: el visor no supone `400` ni las convierte en
  negrita por heurística.
- Scroll vertical con `↑`/`↓`, `j`/`k`, `PgUp`/`PgDn`, `espacio`, `g`/`G`
  (inicio/fin). Cada paso pide a `scroll` el desplazamiento aplicado y después
  pide la geometría en ese desplazamiento.
- Redimensionado del terminal con espera de 150 ms: la ráfaga se convierte en un
  solo `resize` más `get_layout`.
- Foco de enlaces con `Tab`/`Shift+Tab`; si el enlace enfocado queda fuera del
  viewport, se desplaza hasta él.
- `Enter` abre la confirmación explícita; solo `y` entrega el enlace al abridor
  del sistema, y solo si el esquema es `http`, `https` o `mailto`.
- Las imágenes disponibles se dibujan con SIXEL o con Kitty, según lo que el
  entorno declare, dentro de la caja que informa `get_images`, a partir de los
  bytes codificados de cada imagen y no de un render del viewport. Cuando el
  motor no puede enviar esos bytes, el visor recurre al render del viewport y lo
  dice. Una imagen bloqueada, ilegible o sin píxeles conserva su marcador:
  tamaño declarado y motivo, sin red. El detalle está en
  [Imágenes: SIXEL y Kitty](#imágenes-sixel-y-kitty).
- Sin binario del renderizador el visor lo dice, muestra el texto plano del
  fixture y sigue siendo navegable.
- Selecciona texto con el teclado y lo copia al portapapeles del terminal con
  OSC 52; el detalle está en
  [Selección y portapapeles](#selección-y-portapapeles-osc-52).
- El ratón funciona en los dos modos con la misma capa: la rueda desplaza, un
  clic resuelve el objetivo con `hit_test` y un arrastre selecciona texto, con
  un umbral de movimiento que separa un gesto del otro. Siempre con la
  confirmación explícita antes de abrir. El detalle está en
  [Ratón: clic, arrastre y rueda](#ratón-clic-arrastre-y-rueda).

### Visor de la TUI (`internal/tui/viewer.go`)

La tecla `o` de la bandeja abre este mismo visor a pantalla completa dentro de
Mailrail, sin banderas. El binario del renderizador se busca en un orden
documentado y la búsqueda se detiene en la primera ruta que exista y sea
ejecutable; la regla que respondió queda escrita en la línea de pistas del visor
(`renderer: …`), así que nunca se adivina de dónde salió el proceso:

| Orden | Ruta | Regla que se informa |
| --- | --- | --- |
| 1 | `$MAILRAIL_RENDERER`, si apunta a un ejecutable; un nombre sin separadores se busca en `PATH` | `$MAILRAIL_RENDERER` |
| 2 | `mailrail-renderer.exe` (`mailrail-renderer` fuera de Windows) en el directorio del ejecutable de Mailrail en marcha | `sibling of the mailrail executable` |
| 3 | El release compilado en el árbol de trabajo, `mailrail-renderer-poc/target/release/render-poc.exe` (`render-poc` fuera de Windows), relativo al directorio de trabajo | `release build in this checkout` |

Una ruta de la variable que no existe o que no es ejecutable no se usa: la
búsqueda continúa con la regla siguiente. En Windows cuenta como ejecutable un
archivo regular con sufijo `.exe`, `.cmd`, `.bat` o `.com`; en el resto, un
archivo regular con algún bit de ejecución. `exec.LookPath` por sí solo no basta:
en Windows acepta cualquier archivo existente cuando la ruta lleva separadores,
así que un `.txt` pasaría por renderizador.

Si las tres reglas fallan, la tecla no abre el visor y la fila de estado dice qué
hacer —la orden que compila el binario y la variable que apunta a uno ya
compilado— en lugar de lamentar la ausencia:

```text
No renderer: cargo build --release --manifest-path mailrail-renderer-poc/Cargo.toml, or set MAILRAIL_RENDERER.
```

La fila se recorta al ancho del terminal y cabe entera a partir de 120 columnas.
El resto del comportamiento no cambia: sin cuerpo HTML la línea de estado lo dice
y un binario que existe pero no arranca deja el texto plano navegable del
mensaje.

## Selección y portapapeles (OSC 52)

El modo híbrido selecciona el texto que ya dibuja la geometría, con el
teclado. La selección es un rectángulo de celdas del panel anclado en
coordenadas del documento: un scroll no la mueve ni la borra, recargar el
mensaje con `R` la borra, y el cursor nunca sale del panel dibujado.

### Teclas

| Tecla | Qué hace |
|---|---|
| `v` | entra en el modo de selección con el ancla en la celda del cursor (la esquina superior izquierda del panel al principio); otra vez `v` reancla en el cursor |
| `↑`/`↓`/`←`/`→`, `h`/`j`/`k`/`l` | mueven el cursor de celda y extienden la selección, recortada a las columnas y filas del panel |
| `y` | copia la selección al portapapeles del terminal con OSC 52 |
| `esc` | borra la selección y sale del modo |
| las demás teclas | conservan su comportamiento: el scroll con `PgDn`/`espacio`/`g`/`G` sigue posible con la selección abierta |

Sin renderizador no hay geometría que seleccionar: el respaldo de texto plano
lo dice y no entra en el modo. En el modo visual el cuerpo es un raster, así
que `v` también lo dice: la selección es del modo híbrido. La confirmación de
un enlace (`y` con un enlace propuesto) tiene prioridad sobre el copiado.

### Qué copia

El texto copiado es el de las celdas dentro del rectángulo, con la misma
rejilla que dibuja el frame: seleccionar es seleccionar lo visible. Las celdas
de etiquetas de imagen (`▣ …`) no son texto del mensaje y no se copian. Las
filas sin texto dentro del rectángulo no dejan líneas vacías.

El texto pasa por la misma sanitización que el visor aplica al dibujar (C0,
DEL y C1 se vuelven espacio): la secuencia jamás lleva un byte de control. No
se escribe ningún fichero temporal: la copia viaja solo en la secuencia del
terminal.

### Secuencia y tope

| Secuencia | Qué hace | Cuándo |
|---|---|---|
| `ESC ] 52 ; c ; <base64> ESC \` | pone el texto en el portapapeles del terminal (OSC 52, selección de portapapeles `c`) | solo al pulsar `y` con una selección que tenga texto |

- El parámetro es base64 estándar de los bytes UTF‑8 del texto saneado, y
  cierra con `ESC \` (ST), la misma terminación que los bloques SIXEL.
- Tope: el texto copiado no puede superar **64 KiB** de bytes UTF‑8 antes de
  codificar. Hoy ninguna selección de panel puede alcanzarlo (el panel cabe
  unas decenas de miles de celdas); el guardia existe para el texto que
  llegue por geometría y para la selección por ratón futura.
- Una selección sin texto, o por encima del tope, se rechaza con el motivo en
  la línea de aviso (`Not copied: …`) y no se emite ninguna secuencia: nunca
  se copia nada sin una acción explícita y sin decirlo.
- El aviso de copia nombra los bytes: `Copied 31 bytes to the clipboard
  (OSC 52).`

### Reproducirla sin terminal

`-snapshot` acepta `-select col,row:col,row` (celdas del panel, base cero)
para renderizar la selección invertida en el frame, y `-copy` para emitir la
secuencia e informarla por stderr:

```sh
go build -o /tmp/render-viewer ./cmd/render-viewer
COLUMNS=100 LINES=30 /tmp/render-viewer -snapshot -select "11,5:40,6" -copy \
  -renderer mailrail-renderer-poc/target/release/render-poc \
  mailrail-renderer-poc/fixtures/password-reset.html >/tmp/frame-sel.bin
# stderr:
# selection: cells 11,5 → 40,6 · 62 bytes of text
# clipboard: OSC 52 · 62 bytes of text · 93 bytes of base64 payload
```

El frame lleva la selección invertida dentro de las filas 6 y 7 (base 1):

```text
ESC[38;2;52;68;81m ESC[7m Recibimos una solicitud para r ESC[0m …
```

y el frame termina con la secuencia exacta `ESC ]52;c;<84 bytes de base64>ESC \`
(93 bytes en total: prefijo de 7, payload y ST de 2). La misma orden con
`-copy` y sin `-select` es la negación visible del guardia: `snapshot: copy:
the selection is empty`, código de salida 1 y ningún byte de OSC 52 en el
frame.

### Qué queda pendiente aquí

- Comprobación en una terminal real de que el emulador acepta la secuencia y
  pega el texto: aquí solo se capturó el frame y la secuencia, no la respuesta
  del emulador.
- Comprobación manual del arrastre y del temblor: que un arrastre de dos celdas
  seleccione y que un clic que tiembla una celda siga proponiendo el enlace. Las
  pruebas del modelo cubren las dos cosas; la sesión con ratón real, no.
- Selección en el modo visual.
- Windows Terminal: verificar teclado, ratón y OSC 52 en esa plataforma.

## Ratón: clic, arrastre y rueda

La capa es una sola para los dos modos, híbrido y visual; solo cambia qué se
dibuja en el cuerpo. El número de la celda sale del evento del terminal, así que
el umbral del arrastre se mide en celdas y no en píxeles: el tamaño real de una
celda no se conoce en todas las plataformas (ver C.9 en
`phase2-stages.md`), y un umbral en píxeles tendría que inventarlo.

| Gesto | Qué hace |
|---|---|
| rueda | un paso de scroll pedido a `scroll`; el dibujo se rehace con el desplazamiento que el renderizador confirma |
| pulsación izquierda | pregunta el objetivo con `hit_test` y, sobre un enlace, propone la confirmación `Open <href> in the system browser? y/n`; en las filas de estado y fuera del panel no se pregunta al motor |
| movimiento con el botón izquierdo pulsado a **menos de 2 celdas** del punto de la pulsación | sigue siendo un clic: no abre selección y la confirmación pendiente se conserva |
| movimiento con el botón izquierdo pulsado a **2 celdas o más** en cualquier eje | empieza la selección de texto, anclada en la celda pulsada y recortada al panel; retira la confirmación pendiente y limpia el aviso |

### El umbral: 2 celdas por eje

La distancia es la de Chebyshev entre la celda pulsada y la del movimiento:
cuenta el eje que más se movió, `|Δcolumna|` o `|Δfila|`, y vale
**`dragThresholdCells = 2`**. Por eje y no euclídea porque una celda de terminal
no es cuadrada —la correspondencia del visor es 5,5 × 22 px CSS— y una media
entre los dos ejes inventaría una distancia que el terminal no informa.

- **Umbral − 1 (1 celda).** El gesto es un clic. La confirmación propuesta por
  la pulsación sigue en pie aunque el puntero se haya movido una celda en cada
  eje, y no nace ninguna selección: es el comportamiento de la capa anterior al
  arrastre, que ignoraba el movimiento.
- **Umbral (2 celdas).** El gesto es un arrastre. La confirmación pendiente se
  retira, la selección se abre en el acto con el ancla en la celda pulsada y la
  cabeza en la celda alcanzada, y el movimiento siguiente la extiende.

Toda la distancia se mide desde la celda de la pulsación, no desde el
movimiento anterior, así que volver al punto de partida no convierte el arrastre
en clic otra vez.

### El arrastre manda sobre el clic

La respuesta de `hit_test` viaja en una orden asíncrona, así que puede llegar
cuando el arrastre ya empezó. Mientras el arrastre está en curso el visor
descarta el resultado entero: no crea la confirmación, no escribe aviso y no
mueve el foco, porque describe el clic que el arrastre ya sustituyó. Si se
adoptara, la confirmación retirada por el arrastre volvería a aparecer sola.

La marca del arrastre dura hasta la siguiente pulsación izquierda. Una respuesta
que llegue después del soltado tampoco resucita la confirmación, porque también
pertenece a la pulsación que el arrastre sustituyó; un clic nuevo vuelve a
proponer el enlace con normalidad.

## Imágenes: SIXEL y Kitty

### De dónde salen los píxeles

El visor tiene dos caminos, y la línea de estado dice cuál se usó.

**Normal: bytes por imagen.** Tras cada maquetación visible, el visor pide
`get_images` con `include_bytes: "viewport"`: una sola operación que devuelve las
cajas y, por cada imagen disponible y dentro del viewport, sus bytes codificados
en un frame binario propio. El cliente ya comprobó firma, cabecera, tipo, tamaño
declarado, dimensiones y SHA-256 (ver [Qué valida el cliente](#qué-valida-el-cliente-antes-de-dibujar)),
así que el visor solo decodifica, escala y codifica cada imagen. No se pinta el
viewport para recortar cuatro o cinco milisegundos de raster por maquetación.

**Respaldo: render del viewport.** Si el motor no puede dar los bytes (responde
un error o ninguna imagen con `data`), el visor pide `render` para el mismo
viewport y desplazamiento y recorta de ese PNG la zona de cada caja con
`cropForImage`. Es el camino anterior a esta rebanada y sigue disponible como
respaldo explícito, tanto automático como con `-image-source=viewport`.

`-image-source` acepta `auto` (por defecto: bytes y, si no llegan, respaldo),
`bytes` (solo bytes: sin ellos la imagen conserva su marcador y no se pide
ningún render) y `viewport` (fuerza el respaldo).

No se rasteriza el documento desde cero en el camino normal y no se pide nada a
la red: los bytes locales (`cid:`, `data:`, ficheros bajo `-root`) llegan en la
respuesta porque el renderizador ya los tenía, y una imagen remota bloqueada no
tiene píxeles que enviar.

### Escalado a la caja

La caja de una imagen llega en píxeles CSS y el terminal razona en celdas. La
conversión de esta rebanada reserva `round(width/5,5)` columnas y
`round(height/22)` filas. Para que la imagen ocupe exactamente ese hueco hace
falta el tamaño real de una celda, que el visor **consulta** al terminal:

- En Unix, `TIOCGWINSZ` sobre la salida (y, si esa no es una terminal, sobre la
  entrada) devuelve `ws_col`/`ws_row` junto a `ws_xpixel`/`ws_ypixel`. El ancho de
  celda es `ws_xpixel/ws_col` y el alto `ws_ypixel/ws_row`.
- En Windows no se consulta: `GetConsoleScreenBufferInfo` da la rejilla de celdas
  pero no sus píxeles. Medirlo exigiría `GetConsoleWindow`, `GetClientRect` y
  `GetDpiForWindow` para dividir el área de cliente entre la rejilla; hasta que
  se implemente, la ruta Windows usa el respaldo 1:1.

Regla de tamaño, en orden:

1. `columns = round(caja.width / 5,5)` y `rows = round(caja.height / 22)`, mínimo
   una de cada.
2. Con medidas: destino `columns × ancho_celda` por `rows × alto_celda` píxeles
   de dispositivo. La imagen se muestrea al tamaño destino.
3. Sin medidas: destino `columns × 5,5` por `rows × 22` píxeles CSS, el mismo
   tamaño que ocupaba el recorte del viewport. Es el comportamiento 1:1 anterior.
4. El destino se recorta al espacio que queda en el terminal (columnas y filas
   libres, con el margen inferior de seis píxeles), conservando la proporción.

El muestreo es de vecino más cercano y determinista: la misma imagen y el mismo
tamaño producen la misma secuencia SIXEL. La línea de estado nombra la regla
aplicada: `cell 9.0x18.0 px (TIOCGWINSZ)` o `no cell metrics: 1:1 css px`. Nunca
se supone un tamaño de celda en silencio.

Con Kitty el tamaño y la colocación se reparten en dos partes del mismo
protocolo: el PNG transmitido lleva la imagen ya escalada al destino de la
regla de tamaño (los mismos píxeles que SIXEL codifica en su paleta) y la
colocación `c,r` pide la rejilla de celdas que la caja reserva, derivada del
destino con el mismo tamaño de celda medido. En el respaldo del recorte del
viewport, que no escala a píxeles de dispositivo, la rejilla sale de las
constantes CSS de esta rebanada (5,5 × 22 px), la misma correspondencia que
hace el dibujo 1:1.

### Detección de soporte

`-graphics` acepta `auto` (por defecto), `sixel`, `kitty` y `none`.

- `none` nunca emite una secuencia de gráficos: cada imagen deja su caja
  etiquetada.
- `sixel` es la orden explícita y se obedece aunque el entorno no anuncie nada,
  como antes.
- `kitty` es la orden explícita de Kitty, pero a diferencia de `sixel` exige que
  el entorno declare el soporte: en una terminal que no anuncia Kitty la bandera
  se niega con el motivo en la línea de estado (`-graphics=kitty refused: …`) y
  el dibujo retrocede a SIXEL si el entorno lo anuncia (`TERM=foot`, por
  ejemplo) y a marcadores si no. Nunca se envía una secuencia de Kitty a una
  terminal que no la pidió.
- `auto` elige por entorno, Kitty antes que SIXEL: `TERM` con `kitty` (por
  ejemplo `xterm-kitty`), `TERM_PROGRAM=kitty` o la presencia de
  `KITTY_WINDOW_ID` activan Kitty; `TERM` con `sixel` (`xterm-sixel`), `TERM`
  igual a `foot`, `mlterm`, `yaft` o `mintty` (con o sin sufijo),
  `TERM_PROGRAM=WezTerm` o la presencia de `WT_SESSION` —que solo pone una
  ventana de Windows Terminal— activan SIXEL. Cualquier otra terminal se queda
  con marcadores, y ninguna otra variable los enciende: `WT_PROFILE_ID` por sí
  solo no basta. La detección es por capacidad declarada, no una prueba activa
  de la terminal.

El tamaño de celda es independiente de esa detección: se consulta igual con
`-graphics=kitty` y con `-graphics=sixel`, y una terminal que anuncia gráficos
pero no píxeles dibuja a 1:1. `-image-source` elige la fuente de píxeles y
también es ortogonal.

Sin soporte declarado el visor no envía ni un byte de gráfico, de SIXEL ni de
Kitty: lo comprueban las pruebas y el modo `-snapshot` en este entorno
(`TERM=xterm-256color`), cuyo frame no contiene ni `ESC P` ni `ESC _ G`.

### Secuencias exactas

Todo lo que se escribe alrededor de la geometría del mensaje lo genera el visor;
del correo solo sale texto saneado. Las secuencias comunes a los dos protocolos
son:

| Secuencia | Qué hace | Cuándo |
|---|---|---|
| `ESC[2J` | borra la pantalla | al principio de **cada** frame y al salir |
| `ESC[H` | cursor al origen | tras el borrado |
| `ESC[<fila>;<col>H` | cursor a una celda (base 1) | antes de cada fila de texto y de cada imagen |
| `ESC ] 8 ; ; <url> ST` | abre un hipervínculo OSC 8 sobre el texto que sigue | antes del color y de los atributos de la primera celda de un enlace, solo si el destino pasa la validación |
| `ESC ] 8 ; ; ST` | cierra el hipervínculo | al terminar la tirada del enlace, antes del `ESC[0m` y sin cruzar nunca el fin de la fila |
| `ESC _ G a=d,d=A,q=1 ESC \` | borra del terminal los gráficos colocados (borrado propio de Kitty) | en cada frame con Kitty, antes de los gráficos, y al salir |

Con SIXEL, por imagen:

| Secuencia | Qué hace | Cuándo |
|---|---|---|
| `ESC P 0;1;0q` | abre el bloque SIXEL: DCS, macro de píxel 1:1, fondo transparente, rejilla 0 | por imagen |
| `"1;1;<ancho>;<alto>` | atributos de trama en píxeles | por imagen |
| `#<n>;2;<r>;<g>;<b>` | registro de color RGB (0–100 por canal) | paleta 6×6×6 de la imagen |
| `#<n>` + datos | selecciona el registro y pinta una banda de 6 filas; `?`–`~` son los píxeles, `!n` repite, `$` vuelve al inicio de la banda, `-` baja 6 filas | datos |
| `ESC \` | cierra el bloque (ST) | por imagen |

Con Kitty, por imagen y por el raster del modo visual: cada trozo es un APC
`ESC _ G <controles>;<payload> ESC \`.

| Controles | Qué hacen | Cuándo |
|---|---|---|
| `a=T,f=32,q=1,c=<cols>,r=<rows>` | transmite la imagen (a=T) como bytes PNG (f=32), silencia la respuesta del terminal (q=1) y pide la colocación en la rejilla `c,r` de celdas | en el primer trozo |
| `m=1` | anuncia que sigue otro trozo de la misma transmisión | en cada trozo menos el último |

El payload es base64 del PNG, troceado a lo sumo en 4096 bytes base64 por APC
(los intermedios declaran `m=1` y cierran igualmente con `ESC \`); el terminal
toma las dimensiones del PNG, así que el visor no repite `s`/`v`. La rejilla
`c,r` es lo que coloca y escala el gráfico en la celda de su caja: sale del
destino de la regla de tamaño con el tamaño de celda medido, la misma geometría
que SIXEL. El color lo lleva el PNG, sin paleta compartida: es el mismo
escalado, sin la cuantización de 6×6×6. El presupuesto de secuencia es el
mismo de 1 MiB; una imagen que no cabe conserva su marcador y la línea de
estado lo dice.

La paleta SIXEL es fija de 6×6×6 (216 registros) y cada banda de seis filas
declara solo los dieciséis colores más frecuentes de esa banda; el resto se
aproxima al más cercano de los dieciséis para que una foto no abra un paso por
color. Una zona de más de 240 000 píxeles se reduce por muestreo entero; una
secuencia de más de 1 MiB no se codifica: esa imagen conserva su marcador y la
línea de estado lo dice.

### Enlaces: qué se emite hoy

Cada enlace va dentro de una OSC 8. La apertura es `ESC ] 8 ; ; <url> ST`
(`0x1b 0x5d 0x38 0x3b 0x3b` + URL + `0x1b 0x5c`) y el cierre `ESC ] 8 ; ; ST`; el
color del motor y `ESC[4m` de subrayado siguen ahí, y el `ESC[7m` del foco cae
dentro de la misma secuencia, porque el `ESC[0m` de un cambio de atributos no
cierra una OSC 8. El cierre va antes del `ESC[0m` de fin de tirada y cada fila
cierra la suya, así que un enlace nunca cruza un salto de línea ni envuelve a la
siguiente secuencia del frame.

Medido con `-snapshot` sobre `mailrail-renderer-poc/fixtures/multi-line-links.html`
(cuatro enlaces, uno de ellos partido en cuatro tiradas y otro con `mailto:`):
13 aperturas con URL y 13 cierres, 26 apariciones de `ESC ]`, y el frame pasa de
1.624 a 2.342 bytes. Un enlace se ve así:

```text
ESC ] 8 ; ; https://example.invalid/uno ST ESC[38;2;20;80;143m ESC[4m primero ESC ] 8 ; ; ST ESC[0m
```

El destino no se copia a la secuencia sin validarlo, con la misma regla que
decide si se puede abrir —`http`, `https` y `mailto`, con host en los dos
primeros— más el rechazo de los bytes que cerrarían la OSC 8 antes de tiempo:
C0 (con `ESC` y `BEL`), DEL, C1, espacios, espacios anchos y la barra invertida.
El href se revisa antes y después de normalizarlo, porque `url.Parse` convierte
un espacio o una barra invertida en `%20` y `%5C`. Un destino rechazado deja el
texto con su color y su subrayado y no emite ni un byte de OSC 8; el foco y el
rechazo al abrirlo no cambian. Las pruebas están en
`internal/tui/renderviewer/hyperlink_test.go`.

Las dos secuencias son de ancho cero para el terminal y el visor sigue contando
celdas, no bytes: el recorte con `…`, la selección, el vídeo inverso y la
colocación del cursor no cambian. La prueba compara la misma tirada dibujada
como enlace y como texto normal, y mide lo mismo con `ansi.StringWidth`.

La copia por OSC 52 no se anida con esto: el payload se escribe después del
frame, y el frame no deja ninguna OSC 8 abierta. Lo que falta es la comprobación
con un clic humano: que Windows Terminal pinte el enlace subrayado y sin texto
de más se ve en una captura, pero que además sea clicable solo lo demuestra una
persona con el ratón. En esta máquina Windows 11 Pro con Windows Terminal
1.25.3131.0 el cuerpo del frame es idéntico píxel a píxel antes y después del
cambio, y el destino de un enlace no aparece como texto en la ventana.

### Limpieza: un escritor y un borrado por frame

El visor escribe cada frame completo por un único escritor (`os.Stdout`), con el
dibujo de Bubble Tea desactivado (`View()` del programa devuelve la cadena
vacía). Un frame es siempre: `ESC[2J` + `ESC[H`, con Kitty además `ESC _ G
a=d,d=A,q=1 ESC \`, cada fila de texto en su celda y después cada bloque de
gráficos en la celda de su caja. Como el borrado va antes de todo, no puede
quedar un píxel de un frame anterior al desplazar, redimensionar, recargar el
mensaje o cambiar de documento. Con Kitty el borrado de pantalla no retira los
gráficos ya colocados: el borrado propio del protocolo (`a=d,d=A`) se envía en
cada frame antes de los gráficos y al salir.

Además:

- Al cambiar el tamaño o la maquetación, el modelo **vacía** los gráficos antes
  de pedir los nuevos: un frame intermedio nunca repinta píxeles de la
  geometría vieja. Lo mismo con un `relayout` fallido.
- Una tecla de scroll no adelanta el desplazamiento: se aplica cuando `scroll`
  lo confirma, así que no se dibuja el gráfico con la celda anterior.
- Un frame idéntico al último no se reenvía: el gráfico no se repite dos veces
  por pulsación.
- Al salir (`q` o `Ctrl+C`) se escribe `ESC[2J` + `ESC[H` y después Bubble Tea
  desactiva el pegado entre corchetes, muestra el cursor y abandona la pantalla
  alternativa con `ESC[?1049l`; la pantalla original vuelve sin gráficos.
- El visor de esta rebanada muestra un único fixture, así que «cambiar de
  mensaje» en la práctica es `R` (recargar): un `loadedMsg` nuevo entra por el
  mismo frame con borrado previo y, mientras no llega, no queda ningún gráfico
  del documento anterior.
- Con `-snapshot` el frame se imprime tal cual y el informe de gráficos va a
  stderr, así que se puede verificar sin terminal interactiva.

El coste de tanta limpieza es que cada frame se repinta entero. Es una decisión
explícita para esta rebanada: limpiar solo la zona de imágenes exigiría conocer
el mapa de celdas que ocupa cada bloque, que la geometría no informa.

## Modo visual

`-mode visual` sustituye el cuerpo del mensaje por un único raster del viewport y
mantiene la interacción en las filas de estado. Los dos modos leen la misma
geometría y usan las mismas operaciones del protocolo; cambia qué se escribe en el
terminal.

### Un raster por viewport

Tras cada maquetación visible el visor pide `render` para **el viewport visible**
y el desplazamiento aplicado, decodifica el PNG y lo codifica como un solo bloque
de gráficos (SIXEL o Kitty, el protocolo detectado) colocado en el origen del
área de contenido. No se pide `get_images`: los píxeles de cada imagen ya están
dentro del render.

El tamaño del render es siempre el del panel, nunca el del documento:

- `render` recibe exactamente el `Viewport` de `m.viewport()`, que sale de las
  columnas y de las filas de contenido del terminal. El cliente ya rechaza un PNG
  cuyas dimensiones no coincidan con ese viewport.
- El raster se escala al área de celdas cuando la terminal informa del tamaño de
  celda (`cell 9.0x18.0 px (TIOCGWINSZ)`) y se queda en píxeles CSS 1:1 cuando no
  (`no cell metrics: 1:1 css px`). El escalado ajusta ancho y alto al hueco de
  forma independiente porque la celda real manda: la proporción de una celda de
  terminal no es la de la unidad CSS de 5,5×22 que usa la conversión.
- El alto se acota con el mismo margen inferior de 6 px CSS que las imágenes,
  para que el terminal no desplace la pantalla al pintar el bloque. En 100×30
  celdas y sin medidas de celda, el viewport es 550×616 px y el raster sale de
  275×305 px (muestreo entero, ver más abajo).

**Un mensaje más alto que el panel nunca se pide entero.** Cada desplazamiento es
un `render` nuevo del mismo tamaño de viewport en el offset aplicado; el raster
anterior se reemplaza. Un correo de 5.000 px de alto se ve por ventanas de 616 px
y no produce nunca una imagen de 5.000 px.

### Capa de interacción

El raster ocupa el cuerpo; las dos filas de estado siguen siendo texto del visor y
no píxeles del correo, así que un clic ahí no es un clic al documento.

- **Foco por teclado.** `Tab`/`Shift+Tab` recorren la geometría que `get_layout`
ya informa (`FocusableLinks`), igual que en el modo híbrido; si el enlace enfocado
queda fuera del viewport, el visor pide un scroll hasta él. El raster no puede
resaltar la caja enfocada, así que la línea de ayuda dice `link n/m <href>`.
- **Clic por coordenadas.** Un clic izquierdo en el área de contenido se traduce
de celda a píxeles CSS (el centro de la celda, con la misma correspondencia de
5,5×22 px) y se resuelve con la operación `hit_test`, no reinterpretando las
cajas en el visor. Fuera del área de contenido no se pregunta al motor.
- **Confirmación.** Un clic sobre un enlace solo lo propone: la línea de ayuda
pasa a `Open <href> in the system browser? y/n` y el enlace no sale del terminal
hasta `y`. `Enter` sobre el enlace enfocado sigue el mismo camino. Los esquemas
se validan antes de la confirmación y otra vez antes de entregar la URL. Un
temblor de una celda sigue siendo el mismo clic y un arrastre de dos celdas ya
es selección: el umbral y el descarte del `hit_test` tardío están en
[Ratón: clic, arrastre y rueda](#ratón-clic-arrastre-y-rueda).
- **Scroll.** `↑`/`↓`, `j`/`k`, `PgUp`/`PgDn`, `espacio`, `g`/`G` y la rueda del
ratón piden el desplazamiento a `scroll`, y el raster nuevo se pide con el offset
que el renderizador confirma; no se dibuja nada con el offset viejo.
- **Sin selección en el modo visual.** La selección y la copia por OSC 52 son
del modo híbrido (ver
[Selección y portapapeles](#selección-y-portapapeles-osc-52)); el cuerpo del
modo visual es un raster y `v` lo dice en la línea de aviso.

Los dos modos piden eventos de ratón (`tea.WithMouseCellMotion`): la rueda
desplaza y el clic se resuelve con `hit_test` en los dos, siempre con la
confirmación explícita antes de abrir. La capa es la misma; solo cambia qué se
dibuja en el cuerpo.

### Limpieza

Se reutiliza el escritor único y el borrado del principio de cada frame
(`ESC[2J` + `ESC[H`, con Kitty además el borrado `a=d,d=A` antes del raster).
Además, el raster no se reutiliza con una geometría que ya no es la suya:

- un paso de scroll no adelanta el offset ni repinta: el raster viejo permanece
  visible hasta que `scroll` confirma el desplazamiento y llega el render de ese
  offset, y entonces se sustituye entero;
- al cambiar el tamaño del terminal el raster se vacía en el acto y tarda en
  volver lo que tarda la espera de 150 ms más el `resize` y su render; mientras
  tanto se dibuja el texto, nunca los píxeles de la rejilla anterior;
- al recargar el mensaje con `R`, que es el «cambiar de documento» de esta
  rebanada, el raster se vacía antes de pedir el documento nuevo;
- al salir con `q` o `Ctrl+C`, que escribe el borrado antes de devolver la
  pantalla original.

Un frame idéntico al último no se reenvía, así que el raster no se repite por una
pulsación que no cambia nada.

### Degradación

El modo visual no dibuja un cuerpo vacío cuando no puede dibujar el raster:

- **Sin gráficos** (`-graphics=none` o un entorno que no anuncia ni SIXEL ni
  Kitty) no se pide ningún `render`. La línea de estado dice `visual mode
  unavailable: no graphics support detected · showing hybrid` y el cuerpo se
  dibuja con el camino del modo híbrido. Es la misma salida que se obtiene aquí
  con `TERM=xterm-256color`.
- **Render fallido o fuera de presupuesto.** Si `render` falla, el PNG no
  decodifica o la secuencia supera los 1 MiB, el raster no se emite, la línea de
  estado nombra el motivo y el cuerpo vuelve al texto nativo. El informe de
  `-snapshot` imprime `visual: no raster: <motivo>`.
- **Sin renderizador.** El respaldo de texto plano sigue siendo el mismo y añade
  `visual mode unavailable: the renderer did not answer · showing hybrid`.

### Qué no hace todavía

- Selección en el modo visual: la del modo híbrido ya está en
  [Selección y portapapeles](#selección-y-portapapeles-osc-52).
- Clic humano sobre un enlace con OSC 8: el frame emite la secuencia y Windows
  Terminal la consume sin cambiar el texto, pero que el enlace sea clicable solo
  lo puede comprobar una persona con el ratón.
- Tamaño de celda en Windows: el raster se dibuja 1:1 y lo dice.

## Comparación de modos (5.3)

Misma máquina, mismos fixtures, mismo viewport (100×30 celdas → 550×616 px CSS) y
`-graphics=sixel` en los dos modos. La metodología y los comandos están en
[Mediciones de la comparación](#mediciones-de-la-comparación). Lo que no se midió
queda como pendiente y no se estima.

| Criterio | Modo híbrido | Modo visual |
|---|---|---|
| Fidelidad visual | Pendiente: exigiría rasterizar el texto del terminal, que esta rebanada no mide. | Medida contra el PNG del renderizador en el raster que el visor codifica: error medio de color 1,17–5,48/255 y 62,09–96,25 % de píxeles dentro de 16/255, con muestreo entero 2:1 a 100×30. La forma (texto, tablas, alineación) no se midió. |
| Selección de texto | Implementada con el teclado en esta rebanada: ancla en coordenadas del documento, vídeo inverso del rectángulo, copia OSC 52 con tope de 64 KiB y rechazo de una selección vacía. Cubierto por pruebas del modelo y por `-snapshot -select`; el vídeo inverso en terminal real y la recepción del portapapeles: pendientes. | Pendiente (el cuerpo es un raster; la selección es del modo híbrido). |
| Interacción con enlaces | Foco con `Tab`/`Shift+Tab`, `Enter`, confirmación `y/n`, rechazo de esquemas, y ahora clic con `hit_test` y rueda, la misma capa que el modo visual: cubierto por pruebas del modelo. Sesión manual en terminal real: pendiente. | Lo mismo más clic por coordenadas con `hit_test` y rueda: cubierto por pruebas del modelo. Sesión manual con ratón en terminal real: pendiente. |
| Memoria | Árbol de procesos (visor + renderizador): 24,0–25,4 MiB tras cargar y 25,4–31,8 MiB tras 30 pasos de scroll, según fixture. | 30,9–32,5 MiB tras cargar y 35,8–41,8 MiB tras 30 pasos. El raster añade el PNG decodificado, el escalado y la secuencia (10–12 KB en estos fixtures). |
| Latencia | Primer frame visible 41–53 ms. Scroll: mediana 1,0–3,1 ms por paso (p95 1,1–3,7 ms). | Primer frame visible 54–68 ms. Scroll: mediana 13,2–18,0 ms por paso (p95 14,5–19,2 ms), porque cada paso vuelve a pintar el viewport y a codificar el raster. |
| Fluidez del scroll | Medida como latencia por paso, arriba. La sensación en terminal depende del emulador y no se midió. | Igual: 13–18 ms por paso en esta máquina. La fluidez en un terminal con SIXEL real no se midió. |
| Compatibilidad | Cualquier terminal con ANSI TrueColor; sin SIXEL dibuja marcadores. Verificado por pruebas y en `TERM=xterm-256color`. | Requiere SIXEL. En este entorno (`TERM=xterm-256color`) no está disponible y degrada a híbrido diciéndolo; falta verificarlo en terminales SIXEL reales. |
| Complejidad | Una operación `get_images` por maquetación visible (0 renders con bytes por imagen) y una secuencia por imagen con conversión CSS↔celda y recorte por caja. | Una operación `render` por frame visible y un bloque SIXEL de viewport completo; dos caminos de degradación (sin SIXEL, presupuesto) y una capa de interacción de texto. Medido en operaciones por frame, no en líneas de código. |

La decisión de `5.3` —un modo o los dos— no se toma aquí: faltan la fidelidad de
forma del modo visual, la fluidez y compatibilidad en terminales SIXEL reales, la
selección del modo visual y la sesión manual en terminal real de la selección y
el ratón del modo híbrido.

## Mediciones de la comparación

Equipo: Intel Core i9-14900, 32 GB de RAM, Microsoft Windows 11 Pro build 26300,
`go1.27.4 windows/amd64`. Renderizador
`mailrail-renderer-poc/target/release/render-poc.exe` en modo release. Visor
compilado con `go build -o /tmp/render-viewer.exe ./cmd/render-viewer`. Son
mediciones de esta máquina, no presupuestos, y no incluyen el coste del emulador
de terminal.

Esta máquina no informa del tamaño de celda (Windows no consulta píxeles de la
celda), así que todas las cifras son del camino `no cell metrics: 1:1 css px`.
Tampoco hay un terminal SIXEL disponible: se mide la codificación y el raster,
no su presentación.

Comando de cada fila (el mismo para los dos modos, cambiando `-mode` y el
fixture):

```sh
COLUMNS=100 LINES=30 /tmp/render-viewer.exe -measure 30 -mode hybrid -graphics=sixel \
  -renderer mailrail-renderer-poc/target/release/render-poc.exe \
  mailrail-renderer-poc/fixtures/password-reset.html

COLUMNS=100 LINES=30 /tmp/render-viewer.exe -measure 30 -mode visual -graphics=sixel \
  -renderer mailrail-renderer-poc/target/release/render-poc.exe \
  mailrail-renderer-poc/fixtures/password-reset.html
```

`-measure N` recorre la misma carga y N pasos de scroll que la interfaz, sin
terminal, y escribe a stderr el primer frame visible, mediana/p95/máximo del
scroll, la memoria del árbol de procesos y la fidelidad del raster. El `render`
extra de la fidelidad se hace después de las latencias, así que no las altera. La
memoria se lee con `GetProcessMemoryInfo` (conjunto de trabajo) del visor y del
renderizador; en Unix se leería `/proc/<pid>/statm`.

Resultados por fixture (tres ejecuciones en `password-reset.html` y
`newsletter.html`; una en `cid-image.eml`), 30 pasos de scroll:

| Fixture | Modo | Primer frame | Scroll mediana / p95 | Memoria árbol antes → después | Raster | Fidelidad de color |
|---|---|---:|---:|---:|---|---|
| `password-reset.html` | híbrido | 42 ms | 1,0 / 1,1 ms | 24,0–24,3 → 25,4–25,7 MiB | — | no medida |
| `password-reset.html` | visual | 54–57 ms | 13,2–14,0 / 14,5–15,2 ms | 30,9–31,0 → 35,8–37,1 MiB | 275×305 px de 550×616, 11.505 B | 5,48/255, 62,09 % ≤16 |
| `newsletter.html` | híbrido | 47–53 ms | 3,1 / 3,2–3,7 ms | 25,1–25,4 → 30,0–31,8 MiB | — | no medida |
| `newsletter.html` | visual | 59–68 ms | 16,4–18,0 / 17,8–19,2 ms | 32,0–32,5 → 40,9–41,8 MiB | 275×305 px, 12.222 B | 2,63/255, 96,25 % ≤16 |
| `cid-image.eml` | híbrido | 41 ms | 2,1 / 2,6 ms | 25,2 → 30,9 MiB | — | no medida |
| `cid-image.eml` | visual | 57 ms | 15,0 / 15,9 ms | 31,5 → 36,2 MiB | 275×305 px, 10.230 B | 1,17/255, 95,54 % ≤16 |

La fidelidad se mide sobre los píxeles que el codificador SIXEL escribe: el PNG
del renderizador se escala al tamaño del raster, se muestrea con paso entero
donde hace falta y se cuantiza a la paleta 6×6×6 con el tope de dieciséis colores
por banda de seis filas. El error es la diferencia por canal entre el color que se
va a pintar y el píxel de origen; `≤16` cuenta los píxeles cuyo peor canal se
desvía como mucho 16/255. No mide la forma del texto ni el escalado, solo el color
y el muestreo, que es lo único que el visor cambia del PNG. A 100×30 el viewport
tiene 338.800 px, por encima del presupuesto de 240.000, así que el muestreo es
2:1 y el raster codificado mide 275×305.

Comprobación estructural del raster sin terminal (un frame, un bloque y su línea
de estado):

```sh
COLUMNS=80 LINES=20 /tmp/render-viewer.exe -snapshot -mode visual -graphics=sixel \
  -renderer mailrail-renderer-poc/target/release/render-poc.exe \
  mailrail-renderer-poc/fixtures/password-reset.html >/tmp/frame.bin
# stderr:
# mode: visual
# graphics: sixel (forced by -graphics=sixel)
# visual: viewport render 440x396 px scaled to 440x390 px, sixel 29168 bytes, prefix "\x1bP0;1;0q\"1;1;440;390#215;2;100;100;100#2"…
# first visible frame: 54ms
```

El frame contiene un solo `ESC P`; el resto es texto de las dos filas de estado.
La misma orden con `-graphics=auto` y `TERM=xterm-kitty` imprime `graphics: kitty
(TERM=xterm-kitty)`, un solo `ESC _ G a=T,f=32,q=1,c=…,r=…;` y el borrado `ESC _ G
a=d,d=A,q=1 ESC \` al principio del frame; y sin soporte detectado (o con
`-graphics=none`) imprime `visual mode unavailable: no graphics support detected
· showing hybrid` sin `ESC P` ni `ESC _ G`.

**Verificación manual pendiente, en un terminal con SIXEL real** (aquí no hay
ninguno; no se afirma que se vea):

```sh
go build -o /tmp/render-viewer ./cmd/render-viewer
/tmp/render-viewer -mode visual -graphics=sixel \
  -renderer mailrail-renderer-poc/target/release/render-poc \
  mailrail-renderer-poc/fixtures/password-reset.html
```

Debe cumplirse: el panel enseña el correo como imagen (no como texto), la línea
de estado dice `visual raster` con su tamaño, `Tab` recorre enlaces y la ayuda
nombra `link n/m`, `Enter` pregunta `y/n` antes de abrir, un clic sobre un enlace
pregunta lo mismo, `↓`/`j`/rueda sustituyen la imagen sin residuos, redimensionar
enseña brevemente el texto y luego un raster nuevo, `q` devuelve la pantalla
original sin píxeles. Repetir con `-mode visual` y `TERM` sin SIXEL debe mostrar
el aviso y el texto híbrido, nunca un panel vacío.

## Qué queda fuera de esta rebanada

- Tamaño de celda en Windows: queda documentado lo que haría falta y la ruta usa
  el respaldo 1:1, también para el raster del modo visual.
- La selección en el modo visual y la comprobación manual del arrastre en una
  terminal con ratón. La selección de teclado, la copia OSC 52, los enlaces con
  OSC 8, el arrastre que selecciona y el ratón (clic y rueda) ya están en los dos
  modos; el umbral que separa clic y arrastre está en
  [Ratón: clic, arrastre y rueda](#ratón-clic-arrastre-y-rueda).
- `load_resources`, `get_metrics` y el gestor de recursos.
- La decisión arquitectónica de `5.3`: la tabla está empezada con las filas
  medidas, pero faltan fidelidad de forma, fluidez y compatibilidad en terminales
  SIXEL reales, la sesión manual de la selección y el ratón, y la selección del
  modo visual.
- Fondos y bordes: la geometría no trae color de fondo, así que no se pintan. En
  el modo visual los pone el propio raster del motor.

## Cómo ejecutarlo

Compilar el renderizador (una vez):

```sh
cd mailrail-renderer-poc
mise exec rust@latest -- cargo build --release
```

Visor interactivo, con el binario indicado por bandera o por entorno:

```sh
go run ./cmd/render-viewer \
  -renderer mailrail-renderer-poc/target/release/render-poc \
  mailrail-renderer-poc/fixtures/password-reset.html

MAILRAIL_RENDERER=mailrail-renderer-poc/target/release/render-poc \
  go run ./cmd/render-viewer mailrail-renderer-poc/fixtures/newsletter.html
```

La raíz legible del renderizador es, por defecto, el directorio del propio
fixture; `-root` la cambia. Nunca hay una ruta absoluta escrita en el código.
`-mode` elige la representación (`hybrid` por defecto o `visual`), `-graphics`
el protocolo de dibujo (`auto`, `sixel`, `kitty` o `none`) y `-image-source` la
fuente de píxeles (`auto`, `bytes` o `viewport`); todas tienen valores por
defecto seguros. `-select` y `-copy`
reproducen la selección y la copia en `-snapshot` (ver
[Selección y portapapeles](#selección-y-portapapeles-osc-52)).

Un frame a stdout, sin interfaz (sirve para capturar la salida y medir):

```sh
go build -o /tmp/render-viewer ./cmd/render-viewer
COLUMNS=100 LINES=30 /tmp/render-viewer -snapshot \
  -renderer mailrail-renderer-poc/target/release/render-poc \
  mailrail-renderer-poc/fixtures/password-reset.html
```

El frame empieza por `ESC[2J` + `ESC[H` y coloca cada fila con `ESC[<fila>;1H`.
Con `-graphics=sixel` (o `auto` en una terminal que lo anuncie) lleva además los
bloques SIXEL; el informe de qué celdas reciben gráficos y con qué prefijo de
secuencia va a stderr:

```sh
COLUMNS=80 LINES=20 /tmp/render-viewer -snapshot -graphics=sixel \
  -renderer mailrail-renderer-poc/target/release/render-poc \
  mailrail-renderer-poc/fixtures/cid-image.eml >/tmp/frame.bin
# stderr:
# graphics: sixel (forced by -graphics=sixel)
# images: drawn from per-image bytes · no cell metrics: 1:1 css px
# image 1 at row 5 column 5 (zero-based 4,4): box 180x54 css px, payload WxH px scaled to 182x44 px, sixel N bytes, prefix "\x1bP0;1;0q\"1;1;182;44#30;2;0;100;0#35;2;0;"…
# viewport: 440x396 css px for 80x18 cells (layout 5.5 px/cell x 22.0 px/cell, no cell metrics: 1:1 css px)
# images: 1 image(s) from per-image bytes, no cell metrics: 1:1 css px
```

El tamaño dibujado no depende de los píxeles que traiga el payload: sale de la
caja (`33 columnas × 5,5` y `2 filas × 22`), que es lo que hace que el respaldo
1:1 reproduzca el recorte del viewport. En una terminal que informa de sus
píxeles (por ejemplo `foot`), la misma orden imprime `cell 9.0x18.0 px
(TIOCGWINSZ)` y el destino pasa a `33×9 = 297 px` por `2×18 = 36 px`: la imagen
llena las columnas que su caja reserva en vez de quedarse estrecha. Con
`-image-source=viewport` el informe dice `images: drawn from viewport render` y
la línea `crop 180x54 px`, que es el respaldo.

Esas dos líneas se midieron con un renderizador de protocolo bajo un pty con
`ws_xpixel`/`ws_ypixel` fijados, porque el binario de Rust no se pudo construir
en el entorno de esta rebanada; los números del camino real son los mismos
(dependen de la caja y de la celda, no del motor) pero quedan pendientes de una
ejecución con `render-poc`.

La misma orden con `-graphics=auto` en este entorno imprime
`graphics: placeholders (no graphics support detected)` y ningún `ESC P` ni
`ESC _ G` en el frame.

Con Kitty, la misma orden con `TERM=xterm-kitty` (o `-graphics=kitty` en una
terminal que lo anuncia) imprime la misma línea de celda con el prefijo Kitty y
el protocolo nombrado:

```sh
TERM=xterm-kitty COLUMNS=80 LINES=20 /tmp/render-viewer -snapshot -graphics=auto \
  -renderer mailrail-renderer-poc/target/release/render-poc \
  mailrail-renderer-poc/fixtures/cid-image.eml >/tmp/frame.bin
# stderr:
# graphics: kitty (TERM=xterm-kitty)
# image 1 at row 5 column 4 (zero-based 4,3): box 180x54 css px, crop 180x54 px, kitty 359 bytes, prefix "\x1b_Ga=T,f=32,q=1,c=33,r=2;iVBORw0KGgoAAAA"…
```

y el frame contiene un `ESC _ G a=d,d=A,q=1 ESC \` antes del gráfico y ningún
`ESC P`.

`-graphics=kitty` en una terminal que no anuncia Kitty se niega y retrocede:
con `TERM=foot` imprime `graphics: sixel (-graphics=kitty refused: the terminal
does not declare kitty; TERM=foot)` y dibuja el bloque SIXEL; con
`TERM=xterm-256color` imprime `graphics: placeholders (-graphics=kitty refused:
no graphics support detected)` y no envía ni un byte de gráfico.

En `newsletter.html` la misma orden muestra el peso aplicado dentro de las
filas del frame: la cabecera sale con `ESC[1m` y el párrafo del cuerpo sin
atributo, que es lo que distingue una cabecera de un párrafo en el terminal.

```text
              ^[[1mGet this responsive email template^[[0m

           More than 50% of total email opens occurred on a mobile
```

Respaldo sin renderizador: el mismo comando con una ruta inexistente muestra el
texto plano y explica el motivo.

Secuencia completa del cliente contra el binario real, con los tiempos de cada
operación:

```sh
MAILRAIL_RENDERER=mailrail-renderer-poc/target/release/render-poc \
  go test ./internal/renderclient -run Live -v
```

`MAILRAIL_RENDERER_ROOT` y `MAILRAIL_RENDERER_FIXTURE` cambian el fixture de esa
sesión; las rutas relativas se resuelven desde la raíz del módulo.

## Latencia medida

Estas cifras son de la rebanada anterior y del modo híbrido; las de los dos modos
están en [Mediciones de la comparación](#mediciones-de-la-comparación).

Equipo: Linux 7.2.15-4-omarchy, x86_64, 12 CPU (máximo 4,4 GHz). Renderizador
`mailrail-renderer-poc/target/release/render-poc` en modo release. Visor y
cliente compilados con el Go del entorno (`go1.27.4`). Son mediciones de esta
máquina, no presupuestos.

Primera representación visible, desde el arranque en frío del proceso
renderizador hasta tener geometría para dibujar:

| Medición | Viewport | Observado | Presupuesto del plan |
|---|---|---:|---:|
| Cliente, `password-reset.html` | 525×400 px | 23–35 ms (8 ejecuciones) | 100 ms ideal / 250 ms aceptación |
| Cliente, `newsletter.html` | 525×400 px | 24–28 ms | igual |
| Visor `-snapshot`, 100×30 y 84×26 celdas | 550×616 / 462×528 px | 23–29 ms (5 ejecuciones) | igual |
| Visor en un pty real, 30×100 celdas | 550×528 px | 34 ms y 25 ms | igual |

El coste lo domina `load_document` (parsear y maquetar por primera vez); el resto
de la sesión es barato:

| Operación | `password-reset.html` | `newsletter.html` |
|---|---:|---:|
| `load_document` + `initialize` + `get_layout` | 23–35 ms | 24–28 ms |
| `render` (PNG por frame binario) | 4–5 ms (80.573 B) | 4 ms (62.739 B) |
| `get_links`, `get_images`, `hit_test` | <1 ms | <1 ms |
| `scroll` | 1–2 ms | 2 ms |
| `resize` | 1–2 ms | 2 ms |
| `get_layout` en 320×300 | 1–3 ms | 3 ms |
| `release_document` | 1 ms | 1 ms |
| `shutdown` | 1 ms | 1 ms |

Con SIXEL activo, cada maquetación visible pedía además un `render` (4–5 ms) del
que solo se codificaban las zonas de imagen. En esta rebanada ese `render` ya no
se pide en el camino normal: se pide `get_images` con bytes, que en la rebanada
anterior medía menos de 1 ms sin payloads. El coste nuevo es la decodificación y
el escalado de cada imagen más el payload por el canal, y **no está medido**
porque el binario de Rust no se pudo construir en el entorno de esta
verificación. El número de «frame 32–52 ms» de `cid-image.eml` en `foot` 1.28.0
(que incluye la primera pasada) sigue siendo la referencia del camino completo
con gráficos, no de esta optimización. Lo medido es arranque en frío (el proceso
no existía). No se ha medido el arranque en caliente por separado, ni memoria;
quedan para la etapa D.

## Correspondencia entre píxeles CSS y celdas

La geometría llega en píxeles CSS de viewport y el terminal razona en celdas. La
conversión de esta rebanada es deliberadamente simple y está documentada como
limitación, no como solución:

- Una columna equivale a **5,5 px CSS**. Se eligió por debajo del avance del
  cuerpo (unos 6,5 px por carácter a 15 px) para que el texto de cada tirada
  quepa en su caja; con 6,5 px, el pie de 12 px se cortaba.
- Una fila equivale a **22 px CSS**, cerca de los 23 px de interlineado del
  cuerpo, para que una línea de texto caiga en una fila.
- Cada tirada se coloca por el origen de su caja y no escribe más allá de su
  propio ancho. Si su texto no cabe (fuente proporcional, otro tamaño), se corta
  y se marca con `…`.
- La fila de una tirada sale del centro de su caja, así que un bloque de línea
  que abarca dos filas se dibuja una sola vez.
- Una caja de área cero no se dibuja nunca; una tirada de área cero se rechaza
  en el cliente. Varias cajas que caen en la misma celda no se superponen: la
  primera que escribe se queda con la celda.
- Una imagen se coloca por la celda de su origen. Con el tamaño real de celda se
escala a las columnas y filas que su caja reserva (ver
[Escalado a la caja](#escalado-a-la-caja)); sin él se dibuja a sus píxeles CSS,
que es el comportamiento 1:1 anterior y cubre menos columnas que su hueco. La
línea de estado dice cuál de las dos reglas se aplicó.

Con esos valores, un terminal de 100 columnas maqueta a 550 px CSS y el diseño
de 525 px del corpus entra completo; la salida es estable y comparable entre
ejecuciones.

## Qué valida el cliente antes de dibujar

Las mismas reglas que ya aplica `internal/render`, adaptadas a píxeles CSS:

- Se rechaza la maquetación entera si el viewport no es el pedido, si el
  documento está vacío, si el scroll aplicado se sale del documento o si un
  número es `NaN`/infinito o supera el límite de 10⁶ px.
- Se rechaza el texto con caracteres de control: C0, DEL y C1, el mismo criterio
  que `internal/render`. Un `href` o un `src` con esos caracteres también se
  rechaza.
- Un color que no sea `#rgb`, `#rrggbb` o `#rrggbbaa` se rechaza: solo entra en
  una secuencia ANSI lo que se puede leer como triplete hexadecimal. El visor lo
  vuelve a validar al dibujar, y además descarta los colores casi blancos, que en
  la salida real son etiquetas de botones cuyo fondo el motor no informa: sin
  fondo, dibujarlos blancos en un terminal claro borraría el texto.
- `font_weight` debe ser un número finito dentro de `1`–`1000`, y su bandera
  `available` tiene que concordar con la presencia de `value`; lo mismo vale para
  `italic`. Un peso fuera de rango, una bandera que dice "disponible" sin valor o
  un valor sin bandera rechazan la maquetación entera con un mensaje que nombra la
  tirada: el peso nunca se recorta en silencio ni se sustituye por `400`.
- Un enlace o una imagen que dice estar dentro del viewport pero cae fuera se
  rechaza. La comprobación usa la misma regla que el motor (tocar el borde cuenta
  como estar dentro), para no rechazar salidas reales.
- El `hit_test` se descarta fuera del viewport: no se inventa un objetivo.
- Los bytes de una imagen pasan la misma desconfianza que el PNG del viewport,
  uno por uno: firma real (PNG, JPEG o GIF, leída de los bytes), tipo declarado
  igual al de la firma, `bytes` igual a la longitud del frame, cabecera
  decodificable con dimensiones mayores que cero, dimensiones declaradas iguales
  a las de la cabecera, digest SHA-256 recalculado, topes de 1 MiB por imagen y
  8 MiB por respuesta, y `data.frame` que apunta a un frame único y existente. Un
  payload que declara un tamaño distinto del de su cabecera se rechaza; no se
  recorta ni se completa.
- Abrir un enlace exige `http`, `https` o `mailto`, sin caracteres de control y
  con host. `file:`, `javascript:`, `data:` y las rutas relativas se rechazan
  antes de llegar al abridor.

## Limitaciones observadas

- **Texto proporcional.** Las tiradas traen el texto completo y su caja, no el
  avance de cada glifo. Un carácter por celda es una aproximación; en el pie de
  página de 12 px, la tirada se corta y se marca con `…`. Es la misma limitación
  que el plan anticipa en `5.1` para fuentes proporcionales, tablas y
  alineaciones.
- **Un solo grado de negrita.** El terminal tiene un atributo de negrita, no una
  escala: un peso `700` y un `900` se ven igual, y un `300` o un `400` se ven
  igual que el cuerpo. El color y la cursiva siguen distinguiendo lo que el
  terminal no puede graduar.
- **`oblique` se dibuja como cursiva.** `font-style: oblique` se informa con
  `italic: true`, porque el terminal tiene un único atributo inclinado.
- **Sin estilo cuando el motor no lo resuelve.** Si una tirada llega con
  `available: false`, el visor la dibuja sin negrita ni cursiva en vez de suponer
  un peso. En la salida real de Blitz, todas las tiradas de estos fixtures
  traen ambos campos resueltos.
- **Sin fondos.** El texto claro sobre un botón de color pierde el fondo: se cae
  al color por defecto para que se lea, lo que se aparta de la fidelidad del
  documento. Se resuelve cuando haya color de fondo en la geometría.
- **Cajas vacías reales.** Blitz informa cajas de altura cero para imágenes
  remotas bloqueadas sin altura declarada (`newsletter.html`: 9 cajas, 0 con
  bytes). No se dibujan ni se enfocan; se cuentan en la línea de estado.
- **Enlaces de altura cero.** Los rectángulos derivados de una imagen bloqueada
  sin altura declarada también salen con altura cero. No son objetivo de foco:
  `newsletter.html` informa 8 enlaces y 6 son enfocables.
- **Dos pasadas por scroll.** `scroll` informa el desplazamiento aplicado y
  `get_layout` devuelve la geometría, así que un paso de scroll maqueta dos
  veces. En el corpus son 1–2 ms por paso; si molesta, la alternativa es
  confiar en el recorte local del cliente.
- **Respaldo de texto plano.** Sin renderizador, el visor lee el fixture,
  descarta cabeceras, decodifica `quoted-printable`/`base64`, prefiere la parte
  `text/plain` y convierte latin-1. `internal/render` elimina los saltos de línea
  de los nodos de texto, así que las líneas se convierten en párrafos antes de
  pasarlas al motor; un multipart anidado más allá de tres niveles no se
  desenvuelve.
- **Escalado aproximado.** La imagen se muestrea con vecino más cercano al
  tamaño de su caja en píxeles de dispositivo: una reducción grande pierde
detalle y no hay interpolación. Las celdas tampoco son cuadradas, así que una
imagen con proporción distinta de la de su caja se estira igual que el motor la
estiró al maquetar; el visor no corrige la proporción, la reproduce.
- **Tamaño de celda no verificable en todas las terminales.** `TIOCGWINSZ` puede
devolver `ws_xpixel`/`ws_ypixel` a cero (muchos emuladores lo hacen), y en
Windows no se consulta. En esos casos la imagen se dibuja 1:1 y la línea de
estado lo dice; no se supone un tamaño.
- **Sin texto alternativo en la geometría.** `get_images` informa `src`, caja,
  tamaño, tipo y motivo de bloqueo, pero ningún campo `alt`. La etiqueta del
  marcador solo puede mostrar el tamaño y el motivo; si el correo trae alt, el
  motor ya lo compone como una tirada de texto y el visor la dibuja como tal. No
  se inventa un texto alternativo.
- **Presupuesto de secuencia.** Un recorte de más de 240 000 píxeles se reduce
  por muestreo entero y una secuencia de más de 1 MiB no se emite: esa imagen
  conserva su marcador y la línea de estado lo dice.
- **Una `get_images` por maquetación visible.** Con SIXEL activo, cada scroll o
redimensionado pide los bytes de las imágenes además de la geometría. En la
rebanada anterior era un `render` de 4–5 ms; ahora es `get_images` más la
decodificación y el escalado en el visor, que esta rebanada no mide. Sin SIXEL
no se pide.
- **Teclado no verificable en `foot` desde este entorno.** La interfaz arranca en
  un pty real, dibuja el frame con su bloque SIXEL y responde a `j`, `R` y `q`
  cuando las teclas se escriben en el maestro del pty (así se verificaron el
  desplazamiento y la salida), pero `wtype` no entregó pulsaciones a la ventana
  de `foot` de esta sesión. El manejo de teclas está cubierto por pruebas del
  modelo (foco, confirmación, rechazo de esquemas, scroll, espera del
  redimensionado) y por la captura del pty, no por una sesión interactiva
  grabada con teclado real.
- **El modo visual repinta y codifica el viewport entero en cada frame.** Es la
  contrapartida de no recortar el raster: 13,2–16,4 ms de mediana por paso de
  scroll a 100×30, frente a 1,0–3,1 ms del modo híbrido (ver
  [Mediciones de la comparación](#mediciones-de-la-comparación)). No se reutiliza
  el raster anterior ni se recorta localmente; hacerlo exigiría otra ruta de
  codificación.
- **El raster deja libre el margen inferior.** El alto se acota a las filas de
  contenido menos 6 px CSS, así que las últimas filas de píxeles del viewport no
  se dibujan. Es el mismo margen que usan las imágenes para que el terminal no
  desplace la pantalla al pintar el bloque.
- **Presentación SIXEL no verificada aquí.** Esta máquina no tiene un terminal
  que consuma SIXEL, así que se midió el raster y su línea de estado, no cómo lo
  pinta un emulador. La comprobación manual exacta está en
  [Mediciones de la comparación](#mediciones-de-la-comparación).
- **El raster y las filas de estado no comparten rejilla de píxeles.** La
  posición del texto sobre el área del raster la decide el terminal al terminar el
  bloque SIXEL; el visor coloca las filas de estado en la fila de contenido y no
  puede comprobar dónde quedó el cursor tras el gráfico sin una terminal real.

## Pruebas y evidencia

```sh
go build ./... && go vet ./... && go test ./...
GOOS=windows GOARCH=amd64 go build ./...
MAILRAIL_RENDERER=mailrail-renderer-poc/target/release/render-poc \
  go test ./internal/renderclient -run Live -v
```

En Windows, `internal/litehtml` no compila: su implementación cgo es
`linux && cgo` y los `.c` de `third_party` quedan sin `import "C"` en la misma
carpeta, así que `go build ./...` y `go test ./...` fallan en ese paquete antes de
llegar a los demás. Es una condición previa a esta rebanada; los paquetes de este
trabajo se verifican con `go build ./internal/renderclient ./cmd/render-viewer`,
`go vet` de los mismos y `GOOS=windows GOARCH=amd64 go build` de los mismos.

`internal/renderclient` se prueba contra un renderizador falso que habla los
mismos frames (proceso reejecutado desde el binario de pruebas). Cubre: ida y
vuelta de frame con su cabecera, longitud por encima del límite sin reservar el
payload, magia/versión/tipo/longitudes inconsistentes, secuencia completa de las
once operaciones, respuesta con otro id, digest del PNG que no cuadra, frame por
encima del límite, operación no ofrecida, timeout con descarte de la respuesta
tardía, reinicio tras la caída, error estructurado que mantiene la sesión,
binario ausente, geometría no confiable y peso o cursiva fuera de contrato (fuera
de `1`–`1000`, bandera sin valor, valor sin bandera). `cmd/render-viewer` cubre
dibujo y recorte, saneamiento de texto, cajas de área cero, respaldo sin
renderizador, foco y revelado de enlaces, confirmación antes de abrir, rechazo de
esquemas, espera del redimensionado, recorte del scroll, latencia del primer
frame, la negrita de una cabecera frente al cuerpo sin atributo, la cursiva que
solo aparece cuando se informa y la composición de color con negrita.

De la selección y el portapapeles: `v` ancla y las flechas extienden con vídeo
inverso (incluidas las celdas vacías del rectángulo), la selección sobrevive al
scroll y su vuelta, se borra al cambiar de mensaje, el cursor se recorta al
panel, la secuencia OSC 52 exacta con base64 del texto saneado, el rechazo de
una selección vacía (sin secuencia y con el aviso visible), el guardia del tope
de 64 KiB, la ausencia de bytes de control en el payload y que ningún camino
sin la tecla `y` escribe en el portapapeles. Del ratón compartido: clic con
`hit_test` y confirmación en los dos modos, rueda, clic en las filas de estado
y clic fuera de enlace; el arrastre selecciona y copia; el umbral separa los dos
gestos (una celda de temblor conserva la confirmación del clic y dos celdas
abren la selección, en columnas y en filas); y la respuesta de `hit_test` que
llega con el arrastre en curso —o después del soltado— no propone el enlace,
mientras un clic nuevo sí lo vuelve a proponer. De `-snapshot`: `-select`
renderiza la selección invertida y `-copy` emite la secuencia; sin selección,
`-copy` se niega con un error y ningún byte.

De imágenes: detección por entorno (una terminal que no anuncia SIXEL nunca
recibe una secuencia) y bandera explícita, recorte de la caja al frame y a las
filas disponibles en el respaldo, secuencias SIXEL exactas (DCS, atributos de
trama, registros RGB, ST, `!n`, `$`, `-`), alfabeto del payload, presupuesto de
secuencia, marcador conservado para la imagen bloqueada, ausencia de `render` sin
soporte, gráficos descartados si el frame falla, celda de cada bloque y prefijo
de la secuencia en el informe, borrado al principio de cada frame, descarte de
los gráficos viejos al cambiar la maquetación o el tamaño, frame idéntico no
reenviado, offset del scroll aplicado solo cuando el renderizador lo confirma y
borrado antes de salir.

De Kitty: la detección por entorno (`TERM=xterm-kitty`, `TERM_PROGRAM=kitty`,
`KITTY_WINDOW_ID`) y la preferencia por Kitty en `auto`; la cadena de degradación
de la bandera forzada (con soporte Kitty se obedece, con `TERM=foot` retrocede a
SIXEL, en una terminal muda retrocede a marcadores, y `-graphics=sixel` y
`-graphics=none` se siguen obedeciendo); la forma exacta de la secuencia (APC
`a=T,f=32,q=1,c,r;` con ST, payload base64 que decodifica como PNG con las
dimensiones de la imagen, troceado de 4096 bytes base64 por APC con `m=1` en los
intermedios y cada trozo cerrado con ST); el rechazo de una colocación sin
columnas o filas, de una imagen vacía y de una secuencia por encima del
presupuesto de 1 MiB sin emitir nada a medias; el dibujo por imagen con las
mismas celdas que SIXEL (fila 1, columna 23 para la primera caja del fixture) y
el marcador de la imagen bloqueada; la misma regla de tamaño que SIXEL (63x18 px
con una celda de 9x18) y la colocación `c=7,r=1`; el borrado `a=d,d=A` antes de
cualquier gráfico en el frame, también al desplazar, redimensionar y salir, sin
ningún `ESC P`; y el modo visual con Kitty: un único raster APC sin `get_images`
y sin secuencia SIXEL, colocado en el origen, con el mismo tamaño que el raster
SIXEL y la degradación a texto híbrido sin soporte.

Del camino nuevo: los bytes viajan y se validan (firma, cabecera, tipo, tamaño
declarado, dimensiones y digest), un payload corrupto se rechaza con un error de
protocolo que nombra la comprobación que falló (ocho casos: firma, tamaño
declarado, cabecera, tipo, digest, frame huérfano, índice inexistente y payload
vacío), la selección desconocida se rechaza y el techo de bytes del cliente se
aplica. En el visor: se dibuja desde los bytes por imagen sin pedir ningún
`render`, la maquetación de respaldo sigue funcionando y se anuncia, el camino
forzado a `bytes` no recurre al viewport, un payload que el decodificador rechaza
conserva el marcador, el escalado usa el tamaño de celda medido (63x18 px para
una celda de 9x18) y la ausencia de medidas cae al 1:1 (39x22 px) diciéndolo en
la línea de estado.

Del modo visual: `-mode` solo acepta `hybrid` o `visual`; el modo por defecto
sigue siendo híbrido y su frame no cambia (dos secuencias por imagen, texto
nativo, misma línea de estado); el visual dibuja un único bloque SIXEL y no pide
`get_images`; cada `render` pedido mide exactamente el viewport visible y usa el
offset aplicado, también tras un scroll y en un documento más alto que el panel;
sin SIXEL no se pide ningún render y la línea de estado nombra la indisponibilidad
y el modo híbrido; un render fallido deja el texto y explica el motivo; el raster
se descarta al redimensionar, al recargar y al salir; el foco por teclado se mueve
sobre la geometría y revela el enlace fuera de pantalla; un clic en el área de
contenido llama a `hit_test` una vez, enfoca el enlace de la caja pulsada y pide
confirmación sin abrir; un clic en las filas de estado o en zona sin enlace no
inventa objetivo; el ratón se ignora en modo híbrido; la conversión celda→píxel
CSS es la documentada; el raster se escala al tamaño de celda medido y, con un
raster que no cabe en el presupuesto, el plan lo explica en vez de emitirlo a
medias. La fidelidad de color se prueba con colores exactos de la paleta (error
cero) y con un tono intermedio (error acotado por medio paso de la paleta).

Comprobación manual en una terminal con SIXEL (verificada en `foot` 1.28.0 con el
camino anterior; el camino de bytes por imagen se verificó en un pty con
`TIOCGWINSZ` y con un renderizador de protocolo, no con el binario de Rust, que no
se pudo construir en este entorno):

```sh
go build -o /tmp/render-viewer ./cmd/render-viewer
/tmp/render-viewer -graphics=sixel \
  -renderer mailrail-renderer-poc/target/release/render-poc \
  mailrail-renderer-poc/fixtures/cid-image.eml
```

Debe verse el PNG incrustado (bloques magenta, cian y verde) bajo la frase «This
route diagram is embedded in the MIME message.» llenando las columnas de su caja,
la línea de estado con `1 sixel`, el camino usado (`per-image bytes`), la regla de
tamaño (`cell 9.0x18.0 px (TIOCGWINSZ)` o `no cell metrics: 1:1 css px`) y ningún
píxel al desplazar, redimensionar o salir con `q`. Repetir con
`-image-source=viewport` debe mostrar `viewport render` en la misma línea y la
misma imagen: es el respaldo.

En `base64-images.html` el `data:` válido se dibuja como un cuadrado verde y el
inválido conserva su marcador `▣` con su tamaño y su motivo, sin red.

**Comprobación manual pendiente, en una terminal con Kitty real** (aquí no hay
ninguna; lo que sí está verificado en este entorno es la detección y las bytes
del frame con `-snapshot`):

```sh
go build -o /tmp/render-viewer ./cmd/render-viewer
/tmp/render-viewer -graphics=kitty \
  -renderer mailrail-renderer-poc/target/release/render-poc \
  mailrail-renderer-poc/fixtures/cid-image.eml
```

Debe cumplirse: la línea de estado dice `1 kitty` y el motivo de detección (`kitty (forced by
-graphics=kitty)` o `kitty (TERM=xterm-kitty)`), el PNG incrustado se ve en la
celda de su caja con la misma colocación que SIXEL, el desplazamiento
(`↓`/`j`), el redimensionado y `q` no dejan gráfico residual (el borrado
`a=d,d=A` se envía en cada frame y al salir), y repetir con
`-graphics=kitty` dentro de una terminal que no sea Kitty muestra la negación de
la bandera y el dibujo por el protocolo que el entorno anuncia (SIXEL en `foot`,
marcadores en `xterm-256color`). Lo que aquí no se puede afirmar: que un Kitty
real renderice el PNG, porque no hay terminal Kitty en esta máquina.

La prueba viva del cliente comprueba contra el binario real que la cabecera
de `password-reset.html` llega con peso `700` y que el párrafo del cuerpo no es
negrita.

Comandos de referencia del renderizador (sin cambios en esta rebanada):

```sh
cd mailrail-renderer-poc
mise exec rust@latest -- cargo test
```

## Siguiente paso de la etapa C

Con el cliente, el texto nativo, las imágenes SIXEL y Kitty, el modo visual, la
selección de teclado con copia OSC 52 y el ratón en los dos modos en pie, la
etapa C sigue con lo que el plan nombra y esta rebanada deja fuera: la
selección por ratón y en el modo visual, la verificación en Windows Terminal
(teclado, ratón, selección y OSC 52), y cerrar la comparación de `5.3` con las
filas que aquí quedan pendientes: fidelidad de forma del raster, fluidez y
compatibilidad en terminales SIXEL y Kitty reales.
