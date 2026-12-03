# Protocolo IPC del renderizador

Este documento describe el protocolo entre Mailrail y el renderizador Blitz
persistente del PoC. La implementación está en `mailrail-renderer-poc/src/`
(`protocol.rs`, `ipc_server.rs`, `ipc_client.rs`, `stdio_channel.rs`), y las
pruebas de extremo a extremo en `tests/ipc.rs` y `tests/stability.rs`.

## 1. Comando exacto

```sh
cd mailrail-renderer-poc
mise exec rust@latest -- cargo build --release
./target/release/render-poc ipc --stdio --root /ruta/al/repositorio
```

`ipc` no es el `serve` HTTP que usa la comparación con Chromium. `ipc` habla el
protocolo binario por stdin/stdout y no abre ningún puerto.

Opciones:

| Opción | Por defecto | Efecto |
|---|---|---|
| `--stdio` | obligatorio | Usa stdin/stdout como transporte. Sin esta opción el comando falla con código 2. |
| `--root <dir>` | directorio actual | Raíz permitida para `load_document.path`. Un path fuera de ella se rechaza con `forbidden_path`. |
| `--resources <dir>` / `--map <file>` | ninguno | Bytes locales adicionales, con el mismo formato que `render` y `compare`. |
| `--idle-timeout-ms <n>` | `300000` | Cierra el proceso tras `n` ms sin solicitudes. `0` lo desactiva. |
| `--max-frame-bytes <n>` | `16777216` (16 MiB) | Límite de payload en ambas direcciones. Un frame mayor se rechaza antes de reservar memoria. |

El cliente Rust está en `mailrail_renderer_poc::ipc_client::RendererClient`.
Arranca el proceso bajo demanda, envía `initialize`, aplica timeout por solicitud
y vuelve a arrancarlo en la siguiente llamada si el proceso murió.

## 2. Aislamiento de stdout

`blitz-html` escribe diagnósticos de parseo con `println!`
(`html_sink.rs`: `println!("ERROR: {error}")`), y `blitz-dom` puede imprimir
cuando no hay ningún elemento que maquetar. Usar "la última línea de stdout"
como respuesta es, por tanto, incorrecto: cualquier documento puede inyectar
líneas en el canal.

Antes de inicializar Blitz, el proceso renderizador:

1. duplica el stdout real (la tubería del protocolo) a un descriptor privado;
2. mueve stderr sobre fd 1;
3. escribe los frames solo en el descriptor guardado.

En Unix se implementa con `dup(1)` y `dup2(2, 1)` (`stdio_channel.rs`). Todo
`println!`, `printf`, mensaje de pánico o salida de una dependencia acaba en
stderr. En Windows se implementa el equivalente con `DuplicateHandle` y
`SetStdHandle(STD_OUTPUT_HANDLE, stderr)`. **La ruta Windows está compilada por
`cfg`, pero no se ha ejecutado en Windows en este entorno**: queda como
verificación pendiente, igual que el resto de la compatibilidad Windows de la
fase 2.

La prueba `parser_diagnostics_never_enter_the_protocol_channel` carga
`fixtures/parser-diagnostics.html`, que provoca cuatro líneas `ERROR:` de
`html5ever`, y comprueba que:

- las cuatro líneas llegan a stderr;
- todos los frames del protocolo se parsean;
- ningún frame JSON contiene `ERROR:`;
- el frame binario del render es un PNG real, no texto Base64.

## 3. Formato de frame

Todos los enteros son big-endian. Un frame es una cabecera fija de 32 bytes más
un payload:

| Offset | Tamaño | Campo |
|---:|---:|---|
| 0 | 4 | `frame_length` (`u32`): bytes después de este campo, cabecera + payload |
| 4 | 4 | magia `MRP1` |
| 8 | 1 | versión del protocolo (`1`) |
| 9 | 1 | tipo de frame |
| 10 | 2 | flags (`u16`, hoy siempre `0`) |
| 12 | 8 | secuencia (`u64`, monótona por dirección) |
| 20 | 8 | id de solicitud (`u64`, `0` cuando no hay solicitud) |
| 28 | 4 | longitud del payload (`u32`) |
| 32 | … | payload |

`frame_length = 28 + payload_length`. Un lector:

1. lee los 4 bytes de longitud;
2. rechaza la longitud si supera el límite **antes** de reservar el payload;
3. comprueba magia, versión, tipo y que la longitud declarada coincide con la
   del frame;
4. solo entonces entrega el payload.

Una longitud mayor que el límite produce `frame_too_large`; el servidor lee
únicamente la cabecera fija para poder asociar el error al id y cierra la
sesión, porque el resto del stream ya no es fiable.

Tipos:

| Valor | Tipo | Dirección | Contenido |
|---:|---|---|---|
| 1 | `request-json` | cliente → servidor | `{"op": "...", "params": {...}}` |
| 2 | `response-json` | servidor → cliente | `{"id": n, "ok": true, "result": {...}}` o `{"id": n, "ok": false, "error": {...}}` |
| 3 | `request-binary` | cliente → servidor | Bytes crudos de un recurso, inmediatamente después de su `request-json` |
| 4 | `response-binary` | servidor → cliente | Bytes crudos (PNG, imagen), inmediatamente antes de su `response-json` |

Los payloads binarios nunca se codifican en Base64. En `render`, el servidor
envía primero `response-binary` con el PNG y después `response-json` con
`result.image.encoding = "binary-frame"`, tamaño, dimensiones, SHA-256 y
metadatos de layout. En `load_resources`, el cliente envía primero el JSON con
la lista de recursos y después un `request-binary` por recurso, en el mismo
orden.

Una respuesta puede llevar **varios** frames binarios: `get_images` envía uno por
imagen seleccionada, todos con el id de la solicitud y en el orden que declara
`data.frame` de cada imagen (índice base cero dentro de esa respuesta). El frame
JSON va siempre al final, así que un lector que reciba un `response-json` sin los
frames que sus imágenes declaran tiene una respuesta incompleta y debe
rechazarla.

## 4. Sesión

1. El cliente envía `initialize` con `protocol_version: 1`.
2. El servidor responde con versión, lista de operaciones, límites y
   capacidades.
3. Cualquier otra operación antes de `initialize` devuelve
   `not_initialized` (`shutdown` es la excepción).
4. Cada solicitud lleva su id en la cabecera y en el JSON de respuesta.
5. Un frame de versión distinta produce `unsupported_version`.
6. `shutdown` responde y termina el proceso; EOF en stdin también termina.
7. El timeout de inactividad termina el proceso sin necesidad de `shutdown`.

## 5. Operaciones

Todas las respuestas correctas tienen la forma:

```json
{"id": 7, "ok": true, "result": { ... }}
```

Los errores tienen la forma:

```json
{"id": 7, "ok": false, "error": {"code": "unknown_operation", "message": "...", "retryable": false}}
```

`document_id` es opcional en las operaciones que actúan sobre un documento; si
se omite se usa el documento activo, que es el último cargado o el último
seleccionado. Un `document_id` liberado devuelve `document_not_found`.

### `initialize`

```json
{"protocol_version": 1, "client": "mailrail-tui"}
```

`result`:

```json
{
  "protocol_version": 1,
  "server": "mailrail-renderer-poc",
  "pid": 1234,
  "operations": ["initialize", "load_document", "..."],
  "limits": {
    "max_frame_bytes": 16777216,
    "max_request_bytes": 16777216,
    "max_response_bytes": 16777216,
    "default_idle_timeout_ms": 300000,
    "configured_idle_timeout_ms": 300000
  },
  "binary": {"encoding": "raw frames", "not_base64": true},
  "painting": "serialised on one worker thread",
  "features": {
    "image_bytes": ["none", "viewport", "all"],
    "max_image_bytes": 1048576,
    "max_image_total_bytes": 8388608
  }
}
```

### `load_document`

```json
{
  "path": "fixtures/newsletter.html",
  "viewport": {"width": 525, "height": 958},
  "offset_y": 0,
  "blocked_images": "none"
}
```

`path` es relativo a `--root` o absoluto dentro de ella. Como alternativa se
puede enviar `html` con el marcado y omitir `path`. Un `.eml` debe cargarse por
`path` para que sus recursos `cid:` estén disponibles. `blocked_images` acepta
`none` (por defecto) o `markers`; la política se aplica al cargar, no por
render.

`result` incluye `document_id`, tipo de fixture, `plain_text`, un `summary` con
viewport, scroll aplicado, tamaño de documento y recuento de imágenes. El
documento Blitz queda vivo hasta `release_document`.

### `render`

```json
{
  "document_id": 1,
  "viewport": {"width": 525, "height": 958},
  "offset_y": 0,
  "cancel_key": "render"
}
```

Reutiliza el documento ya parseado y solo repite estilo, layout y pintura.
Responde con un `response-binary` (PNG) y un `response-json`:

```json
{
  "document_id": 1,
  "image": {
    "encoding": "binary-frame",
    "media_type": "image/png",
    "bytes": 155267,
    "sha256": "…",
    "width": 525,
    "height": 958
  },
  "summary": { "...": "..." }
}
```

### `get_layout`

Acepta `document_id`, `viewport` y `offset_y` opcionales. Devuelve el objeto
`outline` completo: `engine`, `viewport`, `scroll`, `document`, `text_runs`,
`links`, `images`, `network`, `script`, `blocked_images` y `field_sources`, con
el mismo esquema que `render-poc outline`.

Cada entrada de `text_runs` describe una tirada de texto ya compuesta:

| Campo | Tipo | Significado |
|---|---|---|
| `text` | string | Texto de la tirada, ya con los espacios colapsados |
| `x`, `y`, `width`, `height` | number | Caja en píxeles CSS de viewport |
| `font_size` | number | `font-size` calculado, en píxeles CSS |
| `font_weight` | objeto | Peso numérico de CSS y su disponibilidad (ver abajo) |
| `italic` | objeto | Cursiva y su disponibilidad (ver abajo) |
| `color` | string o null | `#rrggbb` o `#rrggbbaa` del color calculado |
| `href` | string o null | `href` del ancla a la que pertenece la tirada |
| `in_viewport` | bool | Si la caja toca el viewport tras el scroll |

`font_weight` e `italic` viajan como `{"available": bool, "value": …}`:

```json
{
  "text": "Get this responsive email template",
  "font_size": 24.0,
  "font_weight": {"available": true, "value": 700.0},
  "italic": {"available": true, "value": false},
  "color": "#000000"
}
```

Reglas de estos dos campos:

- **Origen.** Salen del estilo calculado del elemento que nombra el `brush` de la
  tirada, la misma fuente que `font_size` y `color`. `font-weight` ya es el valor
  absoluto calculado — `bolder` y `lighter` se resuelven en la cascada —, así que
  es el peso con el que se compuso la tirada y no una deducción del nombre de la
  etiqueta. El `Run` de parley no lleva atributos de fuente: su `Style` solo
  guarda el `brush` y las decoraciones de texto. Una cabecera es negrita porque su
  `font-weight` calculado es 700, no porque la etiqueta se llame `h1`.
- **Rango de `font_weight`.** El de CSS Fonts 4: `1`–`1000`. El corpus usa
  `300`, `400` y `bold` (que calcula `700`). No se redondea a los pesos con
  nombre: `600` sigue siendo `600`.
- **`italic`.** Es `true` para `font-style: italic` y también para `oblique`,
  porque un terminal tiene un único atributo inclinado. Un cliente dibuja
  `italic: true` con la cursiva del terminal.
- **`available: false`.** Cuando Blitz no resuelve estilo para la tirada,
  `value` es `null` y `available` es `false`. Un cliente no debe suponer `400` ni
  `italic: false`: la ausencia de dato no es un valor. En la salida real de este
  motor, todas las tiradas de los fixtures del repositorio traen
  `available: true` en ambos campos.
- **Validación del cliente.** `internal/renderclient` rechaza la maquetación
  entera si `available` y `value` se contradicen, si el peso no es finito o cae
  fuera de `1`–`1000`, o si el peso falta estando disponible. El visor dibuja
  negrita a partir de `600` y cursiva cuando el motor la informa.

`field_sources` describe estos dos campos con el resto, y `hit_test` devuelve un
`text_run` con la misma forma, así que el peso y la cursiva también llegan por
ahí.

### `get_links`

Devuelve `document_id`, `viewport`, `scroll` y el array `links`. Cada rectángulo
sigue siendo derivado de tiradas de texto y cajas de imagen
(`source: "derived-from-text-runs-and-images"`), porque Blitz no expone una caja
inline para `<a>`.

### `get_images`

```json
{"document_id": 1}
{"document_id": 1, "include_bytes": "viewport"}
{"document_id": 1, "include_bytes": "all", "max_image_bytes": 262144}
```

Devuelve `document_id`, `viewport`, `images`, `image_bytes`, `blocked_images` y
`network`. Cada imagen lleva `src`, caja (`x`, `y`, `width`, `height`),
`available`, `bytes` (tamaño del recurso local), `media_type`,
`blocked_reason`, `in_viewport` y dos campos nuevos: `data` y `data_reason`.
Sin `include_bytes`, esos dos campos son `null` y `"not-requested"`, así que la
forma JSON anterior sigue siendo válida y ningún cliente que no pida bytes paga
por ellos.

**La selección se nombra en la solicitud, nunca se adivina:**

| `include_bytes` | Qué imágenes llevan bytes |
|---|---|
| ausente o `"none"` | Ninguna. Comportamiento histórico. |
| `"viewport"` | `available: true` y `in_viewport: true`. Es lo que puede dibujar el frame que el cliente está componiendo. |
| `"all"` | Todas las que tengan píxeles, estén o no dentro del viewport. |

`max_image_bytes` (opcional, entero positivo) **baja** el techo por imagen;
nunca lo sube por encima del máximo del servidor. Un valor cero, negativo o de
otro tipo devuelve `invalid_params`, igual que un `include_bytes` desconocido.

Cada imagen seleccionada viaja en un `response-binary` propio y se declara así:

```json
{
  "document_id": 1,
  "viewport": {"width": 525, "height": 958},
  "images": [
    {
      "src": "cid:route",
      "x": 21.0, "y": 104.0, "width": 180.0, "height": 54.0,
      "available": true, "bytes": 331, "media_type": "image/png",
      "blocked_reason": null, "in_viewport": true,
      "data": {
        "encoding": "binary-frame",
        "frame": 0,
        "media_type": "image/png",
        "bytes": 331,
        "sha256": "…",
        "width": 180,
        "height": 54
      },
      "data_reason": null
    }
  ],
  "image_bytes": {
    "scope": "viewport",
    "max_image_bytes": 1048576,
    "max_total_bytes": 8388608,
    "sent": 1,
    "bytes": 331,
    "skipped": {}
  }
}
```

Reglas:

- **`data.frame`** es el índice del frame binario dentro de esta respuesta. El
  cliente empareja por ese número, no por el orden de llegada.
- **`data.width` y `data.height`** son las dimensiones de la cabecera cuando el
  renderizador pudo leerlas (hoy, PNG); `null` cuando no. Un cliente debe
  contrastarlas con la cabecera que lea y rechazar la imagen si no coinciden.
- **`data.bytes`** es la longitud del payload. Debe coincidir con el frame; un
  cliente no debe recortar ni completar los bytes que faltan.
- **`data_reason`** dice por qué no hay bytes cuando la selección los pedía:
  `no-pixels` (la imagen está bloqueada o no se decodificó), `outside-viewport`
  (fuera del viewport con `include_bytes: "viewport"`), `no-payload` (el motor
  no conservó los bytes), `no-media-type`, `unsupported-media-type` u
  `over-budget`.
- **Tipos admitidos:** `image/png`, `image/jpeg` e `image/gif`. Esta compilación
  solo decodifica PNG (el códec de `image` está activado para PNG), así que en la
  práctica solo viajan PNG; un tipo fuera de la lista se informa sin bytes en vez
  de enviar algo que el cliente no sabría dibujar.
- **Topes:** 1 MiB por imagen (`1048576` B) y 8 MiB por respuesta (`8388608` B).
  Una imagen que no cabe se queda sin `data` con `data_reason: "over-budget"`; no
  se trunca ni se envía a medias. Los topes acotan también lo que el proceso
  retiene en memoria: el proveedor local solo guarda los payloads de imagen que
  caben en el tope por imagen.
- **Bytes ausentes son válidos.** Un motor que no pueda dar los píxeles responde
  con `data: null` y su motivo; el cliente decide qué hacer, y el visor conserva
  el marcador de la caja o recurre a su respaldo.

### `hit_test`

```json
{"document_id": 1, "x": 100.0, "y": 200.0}
```

Las coordenadas son píxeles CSS de viewport, ya con el scroll aplicado. El
resultado es:

```json
{
  "document_id": 1,
  "hit": {
    "x": 100.0,
    "y": 200.0,
    "in_viewport": true,
    "link": {"href": "...", "...": "..."},
    "image": null,
    "text_run": {"text": "...", "...": "..."}
  }
}
```

Si los rectángulos se solapan, el enlace gana sobre la imagen y el texto, porque
es el único objetivo interactivo. Un punto fuera del viewport devuelve
`in_viewport: false` y no inventa una caja.

### `resize`

```json
{"document_id": 1, "viewport": {"width": 320, "height": 400}, "offset_y": 0}
```

Vuelve a maquetar el mismo documento con el nuevo viewport y devuelve un
`summary`. El cliente debe aplicar debounce: el servidor no acumula trabajos
intermedios por sí mismo.

### `scroll`

```json
{"document_id": 1, "offset_y": 200.0, "viewport": {"width": 525, "height": 400}}
```

Aplica un scroll absoluto desde el origen del documento. Blitz lo recorta al
máximo posible; `summary.scroll.applied` informa del valor real.

### `load_resources`

```json
{
  "resources": [
    {"url": "/img/logo.png", "media_type": "image/png", "bytes": 331},
    {"url": "https://cdn.example/hero.png", "media_type": "image/png", "bytes": 4096}
  ]
}
```

Inmediatamente después del JSON se envía un `request-binary` por entrada, en el
mismo orden; `bytes` debe coincidir con la longitud del frame. Los bytes se
guardan en memoria, no en disco, y se aplican a los documentos cargados
**después** de esta operación. `result` confirma `loaded` e `inline_resources`.

### `release_document`

```json
{"document_id": 1}
```

Elimina el documento y sus recursos asociados del estado del servidor. El
siguiente `get_metrics` muestra `documents_loaded: 0` si era el último. Un
render posterior con ese id devuelve `document_not_found`.

### `get_metrics`

Devuelve:

```json
{
  "rss_bytes": 44093440,
  "pid": 152432,
  "protocol_version": 1,
  "documents_loaded": 2,
  "active_document": 1,
  "uptime_ms": 12345,
  "max_frame_bytes": 16777216,
  "idle_timeout_ms": 300000,
  "painting": "serialised"
}
```

`rss_bytes` sale de `VmRSS` en `/proc/self/status`; en plataformas sin `/proc`
es `null`, nunca una estimación. No incluye al cliente Go.

### `shutdown`

No tiene parámetros. Responde `{"shutdown": true}` y termina el proceso de forma
ordenada.

## 6. Errores

| Código | Significado | ¿Cierra la sesión? |
|---|---|---|
| `malformed_frame` | magia, versión de cabecera, tipo o longitud inconsistentes | sí |
| `frame_too_large` | payload declarado por encima de `--max-frame-bytes` | sí |
| `unsupported_version` | versión de protocolo distinta de 1 | sí |
| `malformed_request` | JSON inválido, falta `op`, frame binario fuera de lugar | sí si el stream queda desincronizado |
| `unknown_operation` | operación fuera de la lista | no |
| `invalid_params` | campo ausente, tipo incorrecto, viewport cero, `include_bytes` desconocido, `max_image_bytes` no positivo | no |
| `not_initialized` | operación antes de `initialize` | no |
| `no_document` | no hay documento activo | no |
| `document_not_found` | id liberado o inexistente | no |
| `forbidden_path` | `path` fuera de `--root` | no |
| `render_failed` | Blitz o el codificador PNG fallaron | no |
| `cancelled` | una solicitud más nueva con el mismo `cancel_key` la reemplazó | no |

Un error no fatal mantiene la sesión y el siguiente id puede usarse con
normalidad. Un error fatal se responde antes de cerrar, para que el cliente
tenga un diagnóstico estructurado.

## 7. Límites, concurrencia y cancelación

- **Un solo worker.** El servidor tiene un hilo lector y un hilo worker. Todo
  layout y toda pintura ocurren en el worker, en orden. `blitz-paint` mantiene
  los contadores de capas en `AtomicUsize` globales del proceso; pintar en
  paralelo corrompe esos contadores. La serialización es una regla de
  corrección.
- **Bytes de imagen.** `get_images` puede enviar varios frames binarios en una
  sola respuesta (uno por imagen seleccionada). El límite por frame sigue siendo
  `--max-frame-bytes`; los topes de imagen (1 MiB por imagen, 8 MiB por respuesta)
  son independientes y más estrictos.
- **Cola.** Los frames se encolan; el worker los consume de uno en uno.
- **`cancel_key`.** El hilo lector registra el id más reciente de cada clave. Si
  llega una solicitud nueva con la misma clave antes de que el worker empiece la
  anterior, la anterior recibe `cancelled` y no se pinta. El cliente usa
  `cancel_key: "render"` para descartar renders obsoletos durante navegación
  rápida.
- **Debounce de resize.** Es responsabilidad del cliente: el protocolo acepta
  cada `resize`, pero la TUI no debe enviar uno por cada evento de terminal.
- **Timeout de solicitud.** `RendererClient::call` recibe un `Duration`; al
  agotarlo devuelve `ClientError::Timeout` y descarta la respuesta tardía por
  id. El servidor no interrumpe un render ya empezado.
- **Timeout de inactividad.** `--idle-timeout-ms` cierra el proceso cuando no
  llega ninguna solicitud. La prueba mide una salida limpia con `250` ms; en la
  ejecución registrada tardó 254,771 ms.
- **Reinicio.** Si el proceso muere, la siguiente llamada del cliente lo
  arranca y repite `initialize`. Los `document_id` no sobreviven al reinicio:
  el llamador debe recargar el documento.
- **Fallback a texto plano.** Si el renderizador no está disponible
  (`ClientError::Unavailable`, binario ausente, límite agotado o timeout
  repetido), Mailrail muestra la parte `text/plain` del mensaje; si no existe,
  muestra el HTML con las etiquetas eliminadas. El renderizador nunca es la
  única vía para leer un correo.

## 8. Estabilidad

`tests/stability.rs` ejecuta 1.000 renders en un único proceso, alternando dos
documentos y cuatro viewports, y mide RSS al empezar y al terminar. No considera
una sola ejecución favorable como prueba: el informe se escribe en
`results/ipc/stability.json` para comparar ejecuciones posteriores.

Ejecución registrada (Linux x86_64, build de pruebas, `cargo test`):

| Métrica | Valor |
|---|---:|
| Renders | 1.000 |
| Documentos | `base64-images.html`, `password-reset.html` |
| Viewports | 320×240, 400×300, 525×400, 360×320 |
| RSS al empezar | 44.019.712 B (41,98 MiB) |
| RSS al terminar | 45.637.632 B (43,52 MiB) |
| Crecimiento | 1.617.920 B (1,54 MiB) |
| RSS tras liberar ambos documentos | 42.856.448 B (40,87 MiB) |
| Mediana de los primeros 100 | 98,72 ms |
| Mediana de los últimos 100 | 97,57 ms |
| Panics, bloqueos, timeouts | 0 |
| Render tras liberar y recargar | correcto (PNG de 50.632 B) |

La mediana final es un 1,2 % menor que la inicial, dentro de la variación de una
máquina compartida; no se observó degradación acumulativa. El crecimiento de
1,54 MiB es el de esta ejecución; no se extrapola a una garantía.

## 9. Verificación reproducible

```sh
cd mailrail-renderer-poc
mise exec rust@latest -- cargo test
mise exec rust@latest -- cargo build --release
mise exec rust@latest -- cargo test --test ipc -- --test-threads=1
```

Los tests de `tests/ipc.rs` abren un proceso real y cubren: diagnóstico de parseo
por stderr, sesión completa de las trece operaciones, operación desconocida,
versión desconocida, frame por encima del límite, timeout de cliente, reinicio
tras matar el proceso, recursos binarios, timeout de inactividad, liberación de
documentos y los bytes por imagen: ninguna respuesta sin `include_bytes`, un
frame por imagen seleccionada con tamaño, digest y dimensiones de cabecera, el
tope de bytes por imagen y la selección de viewport como subconjunto de `all`.
La prueba de estabilidad está en `tests/stability.rs`.

### `features.sandbox`

`initialize` declares whether the renderer confined itself:

| Campo | Significado |
| --- | --- |
| `requested` | el llamador pidió `--sandbox-root` |
| `active` | el sandbox quedó aplicado de verdad, comprobado antes de leer nada |
| `supported` | el kernel ofrece el mecanismo (Landlock en Linux) |
| `mechanism` | `landlock`, o vacío donde no hay |
| `abi` | versión de la ABI de Landlock observada |
| `root` | raíz canónica pedida |
| `network_requested` | el llamador pidió bloquear la red |
| `network_active` | el filtro de sockets quedó instalado |
| `network_mechanism` | `seccomp`, o vacío donde no hay |

El cliente no sirve ningún documento si `requested` es cierto y `active` no lo es, ni si `network_requested` es cierto y `network_active` tampoco: exige ambas mitades. Un renderizador que omita el campo se trata como no soportado.
