# Visor interactivo experimental

Estado de la etapa C del plan de la fase 2, tal como está en esta rebanada: el
cliente Go del protocolo IPC persistente y un visor mínimo en Bubble Tea que
dibuja la geometría de Blitz con texto nativo y color ANSI. El protocolo que se
consume es el de `ipc-protocol.md`; el modo híbrido completo de la sección 5.1
del plan solo está implementado en parte, y este documento dice en qué parte.

## Qué funciona

### Cliente (`internal/renderclient`)

| Operación | Estado | Qué valida el cliente antes de devolverla |
|---|---|---|
| `initialize` | Sí | Versión 1, que el servidor ofrezca las once operaciones que usa el cliente, y su límite de frame si es menor |
| `load_document` | Sí | `document_id` distinto de cero, tipo de fixture `html`/`eml`, `summary` coherente con el viewport pedido |
| `render` | Sí | Un único frame binario, firma PNG, `IHDR` igual a las dimensiones declaradas y al viewport, tamaño declarado, SHA-256 recalculado |
| `get_layout` | Sí | Viewport igual al pedido, documento no vacío, scroll aplicado dentro del documento, geometría dibujable, texto sin caracteres de control, peso entre 1 y 1000 y cursiva coherentes con su bandera de disponibilidad |
| `get_links` | Sí | Viewport conocido del documento, cajas válidas, `in_viewport` que no miente |
| `get_images` | Sí | Lo mismo, más recuentos y `src` sin caracteres de control |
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
reservar el payload declarado y al escribir; una respuesta con más de 8 frames
binarios se rechaza; stderr del renderizador se guarda en un buffer circular de
8 KiB que aparece en el mensaje cuando la sesión muere.

### Visor (`cmd/render-viewer`)

- Carga un fixture local con `load_document` y pide su geometría con
  `get_layout`.
- Dibuja las tiradas de texto en su celda, con color ANSI TrueColor validado,
  subrayado en los enlaces, negrita cuando el peso informado llega a `600` y
  cursiva cuando el motor la informa. Las secuencias son las del terminal:
  `ESC[1m` para negrita, `ESC[3m` para cursiva y `ESC[4m` para subrayado. El
  color y los atributos se acumulan hasta el `ESC[0m` de fin de tirada, así que
  una cabecera conserva su color y gana negrita.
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
- Las cajas de imagen se informan con su tamaño y, si caben, con el origen o el
  motivo de bloqueo. No se descargan ni se dibujan.
- Sin binario del renderizador el visor lo dice, muestra el texto plano del
  fixture y sigue siendo navegable.

## Qué queda fuera de esta rebanada

- Kitty Graphics Protocol y Sixel (secciones 5.1, 5.2 y 7.2 del plan).
- Dibujar imágenes, recortarlas o resolverlas; aquí solo se informan sus cajas.
- Ratón, selección y copia de texto, e hipervínculos OSC 8.
- `load_resources`, `get_metrics` y el gestor de recursos.
- Comparación de modos híbrido y visual (`5.3`) y decisión arquitectónica.
- Fondos y bordes: la geometría no trae color de fondo, así que no se pintan.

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

Un frame a stdout, sin interfaz (sirve para capturar la salida y medir):

```sh
go build -o /tmp/render-viewer ./cmd/render-viewer
COLUMNS=100 LINES=30 /tmp/render-viewer -snapshot \
  -renderer mailrail-renderer-poc/target/release/render-poc \
  mailrail-renderer-poc/fixtures/password-reset.html
```

En `newsletter.html` la misma orden muestra el peso aplicado: la cabecera sale
con `ESC[1m` y el párrafo del cuerpo sin atributo, que es lo que distingue una
cabecera de un párrafo en el terminal.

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

Lo medido es arranque en frío (el proceso no existía). No se ha medido el
arranque en caliente por separado, ni memoria; quedan para la etapa D.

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
- **Teclado no verificable en este entorno.** La interfaz arranca en un pty,
  dibuja el frame real e informa su latencia, pero el `script` de este entorno no
  entrega las pulsaciones a Bubble Tea: un programa mínimo de once líneas se
  comporta igual. El manejo de teclas está cubierto por pruebas del modelo
  (foco, confirmación, rechazo de esquemas, scroll, espera del redimensionado),
  no por una sesión interactiva grabada.

## Pruebas y evidencia

```sh
go build ./... && go vet ./... && go test ./...
GOOS=windows GOARCH=amd64 go build ./...
MAILRAIL_RENDERER=mailrail-renderer-poc/target/release/render-poc \
  go test ./internal/renderclient -run Live -v
```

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

La prueba viva del cliente comprueba contra el binario real que la cabecera
de `password-reset.html` llega con peso `700` y que el párrafo del cuerpo no es
negrita.

Comandos de referencia del renderizador (sin cambios en esta rebanada):

```sh
cd mailrail-renderer-poc
mise exec rust@latest -- cargo test
```

## Siguiente paso de la etapa C

Con el cliente y el texto nativo en pie, la etapa C sigue con lo que el plan
nombra y esta rebanada deja fuera: imágenes por Kitty (5.1 y 7.2), apertura de
enlaces con ratón, selección y copia de texto mediante la geometría (validando
`6`), y la comparación de modos de `5.3` con las mismas mediciones de latencia y
memoria.
