# Validación de seguridad

Estado de las reglas de la sección 9 de `docs/renderer/phase2-plan.md`, con la prueba que demuestra cada una y lo que sigue sin implementar. Las filas de D.6 a D.10 se midieron sobre el `mailrail-renderer-poc` real (Blitz 0.2, toolchain `stable-x86_64-pc-windows-gnu`, rustc 1.100.1) con `tests/security.rs`; las filas que ya tenían prueba citan la prueba existente, que en 9.3 vive en el lado Go. Ninguna fila se marca por existir un ajuste: cada fila cita un comportamiento observable —píxeles, el registro de solicitudes del proveedor local, bytes entregados o conexiones aceptadas por un listener local—.

Leyenda: **[x]** verificado con una prueba que falla si el comportamiento cambia · **[~]** parcial, con la parte que falta dicha · **[ ]** pendiente.

## 1. Cómo se reproduce

```sh
cd mailrail-renderer-poc
cargo test --locked --test security     # la suite de la sección 9
cargo test --locked                     # todas las suites del crate
cargo build --release --locked
```

En esta máquina las tres necesitan el toolchain GNU y Python en `PATH`
(`RUSTUP_TOOLCHAIN=stable-x86_64-pc-windows-gnu`). La suite de seguridad no hace
ninguna petición de red saliente: renderiza solo fixtures locales y, para la
prueba de salida, abre un `TcpListener` en `127.0.0.1` que forma parte del propio
test.

Fixtures sintéticos nuevos, todos etiquetados `SYNTHETIC FIXTURE` y listados en
`fixtures/README.md`: `active-content.html`, `active-content-executed.html`,
`css-resources.html`, `resource-targets.html`, `network-egress.html`.

## 2. Pruebas de la suite y qué demuestra cada una

| Prueba | Demuestra |
| --- | --- |
| `html_event_handlers_never_execute` | Los tres manejadores no se ejecutan y no alteran ni un píxel. La prueba comprueba antes que el fixture declara los tres atributos, así que un fixture que los perdiera falla en vez de pasar en vacío. |
| `iframes_forms_meta_refresh_and_downloads_produce_no_request` | Iframe, formulario, meta refresh, descarga, `object` y `embed` no llegan al proveedor de red: ninguna de sus URL aparece en el registro, y la prueba comprueba antes que el fixture las declara y que el registro está vivo (recoge la imagen rota). El ráster es idéntico al del documento sin el `<iframe>` y sin la meta refresh, los dos constructos cuya eliminación no mueve el flujo: los demás sí lo moverían, así que su evidencia de «no pinta» es el registro, no el ráster. |
| `css_resources_are_refused_and_a_data_uri_is_delivered` | `<link>`, `@import`, `background-image` de regla y de atributo inline: registrados y rechazados. El `data:` local sí se entrega y se pinta; los 88 bytes y el color `[32,138,92,255]` están fijados por aserciones. |
| `local_files_and_private_network_targets_are_refused_and_recorded` | `file://`, ruta absoluta de Windows, `localhost`, `127.0.0.1`, 10/8, 192.168/16, 172.16/12, IPv6 loopback e IPv4-mapped: registrados y sin bytes. |
| `a_live_local_listener_receives_no_connection` | Ninguna conexión sale del proceso: un listener local real recibe cero conexiones. El registro tiene exactamente las 4 URL de recursos resueltas y **ninguna** de las otras cinco, incluido el enlace simple `/egress-page`; por tanto una redirección no puede ocurrir. |
| `the_dependency_graph_has_no_http_client` | `Cargo.lock` no contiene ningún cliente HTTP/TLS ni runtime asíncrono. |
| `the_renderer_reads_any_file_the_process_can_read` | D.10: el proceso renderizador —lanzado por `RendererClient`, con un pid distinto del de la prueba— lee y compone un fixture fuera del crate cuando su `--root` es el directorio temporal; el mismo archivo se rechaza con `forbidden_path` con `--root` en el crate. |
| `the_child_cannot_see_the_parent_environment` | D.10: el hijo no hereda el entorno. La centinela viaja con `Command::env` al doble `isolation-probe --env-client`, que es el padre inmediato del renderizador y comprueba que la ve; el hijo —el que arranca `RendererClient`, con el pid que ese cliente posee— informa **0 variables** de las 117 del cliente. El test no escribe ninguna variable en su propio entorno: `set_var` en un proceso multihilo que otros tests comparten sería insostenible y no mediría más que esta cadena. |
| `closing_the_job_kills_a_renderer_that_never_got_shutdown` | D.10: cerrar el handle del Job Object termina un renderizador real que nunca recibió `shutdown` y cuya tubería de entrada sigue abierta: **20 ms**, en vez de los 300 s de inactividad. Los límites (512 MiB, kill-on-close) se consultan al sistema antes de fiarse de ellos. |
| `the_memory_cap_is_enforced_or_declared_unenforceable` | D.10: el techo de memoria comprometida se aplica. Con los límites por defecto el renderizador responde bajo 512 MiB; con 1 MiB muere antes de responder (`Unavailable`) y el trabajo declara el techo pedido. Donde no hay Job Objects, el cliente lo escribe en `unavailable` en vez de callarlo. |
| `a_child_does_not_survive_the_client_process` | D.10: un cliente simulado arranca un hijo que deja de leer su entrada; al matar el cliente sin cierre ordenado el hijo **desaparece en 1,2 ms**. La vida del hijo no se sondea por pid: el test abre el proceso una vez, comprueba contra la hora de creación que el hijo informa desde dentro que ese pid es ese hijo, y espera con `WaitForSingleObject` sobre el handle abierto, que además impide que Windows reutilice el pid mientras el handle vive. Sin Job Object el hijo seguiría vivo y la prueba falla. |
| `the_security_fixtures_are_synthetic_and_listed` | Los fixtures se etiquetan y están listados. |

## 3. Tabla por regla de la sección 9

### 9.1. Contenido activo

| Regla | Estado | Prueba | Evidencia observada | Qué falta |
| --- | --- | --- | --- | --- |
| JavaScript | [x] | `tests/servo.rs::blitz_keeps_the_javascript_control_green`, `tests/geometry.rs::script_never_runs_and_hidden_content_stays_out`, `tests/corpus.rs::invalid_html_is_recovered_and_its_script_never_runs` | `js-control.html`: el píxel (100,50) queda `[0,255,0,255]` en Blitz; Servo lo pinta `[255,0,0,255]`. Ninguna tirada de texto contiene `javascript-executed-marker`. No hay motor de script en el grafo. | Nada. |
| Event handlers HTML | [x] | `tests/security.rs::html_event_handlers_never_execute` | `onload`, `onerror` y `onclick` dejan sus marcadores en `[0,255,0,255]` en (100,50), (100,150) y (100,250). Borrar los tres atributos produce un ráster **byte a byte idéntico**; antes de borrarlos la prueba comprueba que el documento entregado declara los tres, y el control tiene que perderlos, así que la comparación no puede pasar por un fixture incompleto. `active-content-executed.html`, que aplica el efecto de los manejadores como CSS estático, pinta `[255,0,0,255]` en esos tres puntos: si un manejador hubiera corrido, el test no podría pasar. | Nada. |
| Iframes no autorizados | [x] | `tests/security.rs::iframes_forms_meta_refresh_and_downloads_produce_no_request` | Ninguna solicitud a `/iframe.html`, y el fixture declara esa URL (la prueba lo verifica antes de mirar el registro). El ráster es idéntico al del mismo documento sin el `<iframe>`. Blitz 0.2 no crea contexto de navegación: no pide el `src` y la caja queda a cero. No hay «iframe no autorizado» que decidir porque no hay iframe que cargar. | Si un motor futuro carga iframes, hará falta una política de autorización explícita; hoy no existe la capacidad. |
| Plugins | [x] | la misma prueba | `object` y `embed` con `application/x-shockwave-flash` no generan solicitud a `/plugin.swf` ni `/plugin-embed.swf`; las dos URL están en el fixture, que la prueba comprueba antes de afirmar su ausencia del registro. | Nada. Sin comparación de ráster: quitar esos elementos mueve el flujo del documento, así que el registro es la evidencia. |
| Formularios activos | [x] | la misma prueba | Ninguna solicitud a la `action` del formulario (`/submit`), declarada en el fixture y comprobada antes de la ausencia. El renderizador no tiene bucle de eventos ni inyecta entrada: no hay ruta que pueda enviar el formulario. | Nada. Sin comparación de ráster: quitar el formulario mueve el flujo del documento, así que el registro es la evidencia. |
| Redirecciones automáticas | [x] | la misma prueba | `<meta http-equiv="refresh" content="0; url=…">` no genera solicitud y el ráster es idéntico al del documento sin la etiqueta. | Nada. |
| Navegación automática | [x] | la misma prueba y `a_live_local_listener_receives_no_connection` | Ninguna solicitud a `/onclick-target` ni `/egress-page`: un enlace solo produce geometría derivada, no una petición. | Nada. |
| Descargas automáticas | [x] | `iframes_forms_meta_refresh_and_downloads_produce_no_request` | Ninguna solicitud a `/download.bin`, aunque el enlace declare `download="payload.bin"`; la URL está en el fixture y la prueba lo comprueba antes de afirmar su ausencia. | Nada. |

### 9.2. Acceso a recursos

| Regla | Estado | Prueba | Evidencia observada | Qué falta |
| --- | --- | --- | --- | --- |
| Bloquear conexiones externas por defecto | [x] | `tests/security.rs::a_live_local_listener_receives_no_connection`, `tests/geometry.rs::remote_css_and_relative_images_are_refused`, `tests/geometry.rs::newsletter_images_are_blocked_and_reported_not_dropped` | Un documento que apunta imagen, hoja de estilo, iframe, formulario, refresh, descarga, fondo CSS, enlace simple y una URL de redirección a un listener propio: **exactamente 4 URL registradas** (hoja, las dos imágenes y el fondo; la prueba fija el total en 4 y comprueba antes que el fixture declara las nueve), **ninguna** de las otras cinco en el registro —incluido el enlace simple `/egress-page`—, 0 entregas, 0 bytes de red y **0 conexiones aceptadas**. Las 9 imágenes del boletín se rechazan y se informan. | Nada en el camino de render. La propiedad es de código (no hay cliente HTTP), no del sistema operativo; ver D.10. |
| Restringir acceso a archivos locales | [~] | `tests/security.rs::local_files_and_private_network_targets_are_refused_and_recorded` (documento) y `the_renderer_reads_any_file_the_process_can_read` (proceso) | El documento no puede leer archivos: `file:///etc/passwd` y `file:///C:/Windows/win.ini` se registran y se rechazan con `scheme-unsupported`, sin bytes. El proceso renderizador, en cambio, sigue leyendo cualquier archivo que caiga bajo el `--root` con el que se le lance; los límites de D.10 (entorno, Job Object) no lo impiden (§5.2). | Confinamiento del proceso: hoy no existe. Depende de D.10 (§5.3). |
| Bloquear rutas arbitrarias `file://` | [x] | `local_files_and_private_network_targets_are_refused_and_recorded` | Las tres formas (`file:///etc/passwd`, `file:///C:/Windows/win.ini` y `C:\Windows\win.ini`, que Blitz entrega como `c:\Windows\win.ini`) están en el registro y las tres imágenes quedan sin bytes con `scheme-unsupported`. | Nada. |
| Validar protocolos y URLs | [x] | la misma prueba, `tests/geometry.rs::remote_css_and_relative_images_are_refused`, `tests/corpus.rs::base64_images_are_decoded_in_process_and_the_broken_one_is_reported` | Solo tres orígenes entregan bytes: `cid:` de la propia pieza, `data:` del propio documento y una entrada del mapa local. Cualquier otro esquema u origen se registra y se rechaza con un motivo estable (`remote-blocked`, `scheme-unsupported`, `cid-unresolved`, `image-undecodable`). | Nada. |
| Evitar solicitudes a servicios locales y redes privadas | [x] | `local_files_and_private_network_targets_are_refused_and_recorded` | Once direcciones, una por `src`: `localhost`, `127.0.0.1`, `10.1.2.3`, `192.168.1.10`, `172.16.0.5`, `172.31.255.1`, `[::1]` y `[::ffff:127.0.0.1]` (normalizada a `[::ffff:7f00:1]`), además de los tres casos de archivo. Las once están en el registro; 0 entregas, 0 bytes, 11 imágenes con `blocked_reason`. | Nada. El registro demuestra que el rechazo no es silencioso. |
| Validar redirecciones HTTP | [~] | `a_live_local_listener_receives_no_connection`, `the_dependency_graph_has_no_http_client` | No hay cliente HTTP en el grafo de dependencias, así que **una redirección no puede ocurrir**: ninguna petición sale, no hay respuesta `3xx` que seguir y el listener local no recibe conexiones. No se «valida» una redirección: no existe el camino que la produciría. | Nada que implementar mientras no haya cliente. Si se añade uno, esta fila se reabre y exige política de redirecciones, límite de saltos y revalidación del destino. Ver §4. |
| Aplicar límites de tamaño y tiempo | [~] | `tests/ipc.rs::get_images_refuses_bytes_above_the_requested_cap`, `tests/ipc.rs::a_frame_above_the_configured_limit_is_rejected`, `tests/ipc.rs::the_client_times_out_and_restarts_a_dead_process`, `tests/stability.rs::one_persistent_process_survives_a_thousand_renders`, `tests/security.rs::the_memory_cap_is_enforced_or_declared_unenforceable` | Tamaño: 1 MiB por imagen (`MAX_IMAGE_PAYLOAD_BYTES`), 64 KiB por respuesta, frames por encima del límite rechazados. Memoria: techo de 512 MiB de memoria comprometida por proceso, aplicado por el sistema operativo con el Job Object (D.10, §5.1) y consultado de vuelta; con 1 MiB el renderizador no arranca. Tiempo: timeout de solicitud y de cierre por inactividad en el protocolo IPC. | No hay presupuesto de tiempo por documento: un render individual no tiene watchdog ni cancelación por plazo. |
| No transmitir credenciales al renderizador | [x] | revisión del protocolo (`docs/renderer/ipc-protocol.md`), `src/ipc_client.rs` y `tests/security.rs::the_child_cannot_see_the_parent_environment` | El protocolo no tiene ningún campo de credencial: transporta HTML, rutas y bytes de recursos. El hijo arranca con el entorno vacío —`child_command` llama a `env_clear` y no pasa ninguna variable— y lo declara desde dentro: **0 variables** frente a las 117 del cliente que lo arranca, con la centinela ausente aunque el cliente que la tiene la vea. | Nada en este camino. Un secreto en un **archivo** del usuario sigue al alcance del proceso; eso es la fila de acceso a archivos locales y D.10 §5.2, no esta. |
| No utilizar cookies externas | [x] | `the_dependency_graph_has_no_http_client` | No hay cliente HTTP ni almacén de cookies (`grep -rni "cookie" src/ --include=*.rs` no devuelve nada); sin peticiones no hay `Set-Cookie` que conservar. | Nada. |
| Recursos pedidos por CSS (`url()`, `@import`, fuentes) | [x] | `css_resources_are_refused_and_a_data_uri_is_delivered` | Se registran y se rechazan el `<link rel=stylesheet>`, el `@import url(…)`, el `background-image` de una regla `<style>` y el de un atributo `style` inline: 4 URL, 0 entregas, 0 bytes, y los dos fondos que se habrían pintado quedan en blanco. El fondo `data:` del mismo documento sí se entrega (`image/png`, origen `data-uri`) y se pinta: ambos números de esta fila están fijados por aserciones — 88 bytes entregados y `[32,138,92,255]` en (100,150) —, así que la fila no puede citar una medida que nadie comprueba. | `@font-face src: url(…)`: Blitz 0.2 **no pide nunca la fuente**, así que no hay solicitud que rechazar. La prueba fija esa ausencia (la URL `remote.woff2` no aparece) en vez de fingir un rechazo del proveedor. Si el motor incorpora carga de fuentes, la regla pasa a depender del proveedor. |
| Evaluar aislamiento del proceso renderizador | [~] | `the_renderer_reads_any_file_the_process_can_read`, `the_child_cannot_see_the_parent_environment`, `closing_the_job_kills_a_renderer_that_never_got_shutdown`, `the_memory_cap_is_enforced_or_declared_unenforceable`, `a_child_does_not_survive_the_client_process` | Aplicado y medido (§5.1): entorno vacío, Job Object con techo de 512 MiB de memoria comprometida y kill-on-close, y ningún hijo que sobreviva al cliente. Sigue sin haber confinamiento de archivos ni de red (§5.2): con `--root` en el directorio temporal el hijo lee y compone un archivo de ahí, y el único límite de rutas es una comparación. | El mecanismo de §5.3: AppContainer en Windows y Landlock/seccomp en Linux. `D.10` sigue en `[~]` hasta que un archivo fuera del directorio autorizado y una conexión saliente fallen dentro del proceso. |

### 9.3. Seguridad de terminal

Estas reglas viven en el lado Go; no las ejecuta `cargo test`.

| Regla | Estado | Prueba | Evidencia observada | Qué falta |
| --- | --- | --- | --- | --- |
| Sanitizar todo contenido del correo antes de la terminal | [x] | `internal/renderclient/layout_test.go::TestHasControlCoversTheRangesThatDriveATerminal`, `cmd/render-viewer/model_test.go::TestViewNeverEmitsControlCharactersFromGeometry` | El cliente clasifica los rangos de control y el visor no emite ninguno procedente de la geometría. | Nada. |
| Bloquear ANSI, OSC, DCS, APC, portapapeles y título | [x] | las mismas pruebas, más `internal/renderclient/client_test.go::TestClientRefusesABrokenFrameAndNamesTheCause` | Los caracteres de control se detectan antes de dibujar; las secuencias que usa el visor las genera Mailrail (SIXEL, OSC 8) y no salen del documento. | Nada. |
| Secuencias de imágenes, estilos e hipervínculos solo de Mailrail | [x] | `cmd/render-viewer/graphics_test.go::TestEncodeSixelKeepsThePayloadInsideTheSixelAlphabet`, `cmd/render-viewer/graphics_test.go::TestEncodeSixelRefusesAnEmptyRectangle` | El codificador SIXEL solo emite el alfabeto permitido y el prefijo lo pone Mailrail. | Nada. |
| Validar destinos antes de OSC 8 | [x] | `internal/renderclient/layout_test.go::TestOpenableURLRefusesAnythingButWebAndMailLinks` | Solo `http`, `https` y `mailto` se aceptan como destino; el resto se rechaza antes de construir un enlace. | Nada. |

### 9.4. Pruebas automatizadas

| Regla | Estado | Prueba | Evidencia observada | Qué falta |
| --- | --- | --- | --- | --- |
| Conservar las pruebas existentes y añadir los casos de la lista | [x] | `cargo test --locked`: todas las suites | JavaScript, manejadores, ausencia de solicitudes, CID sin red, CSS, archivos locales, redes privadas, redirecciones (como inexistencia del cliente), límites, saneamiento de terminal (lado Go) y recuperación de HTML inválido tienen prueba nombrada en este documento. | Nada de la lista; los huecos están dichos arriba (`[~]`). |
| Utilizar servidores HTTP locales controlados | [~] | `a_live_local_listener_receives_no_connection`; `src/server.rs`, `tests/compare.rs::a_comparison_writes_the_whole_evidence_set_for_both_engines` | Para seguridad se usa un `TcpListener` local: es la medición directa de «sale o no sale una conexión». El servidor HTTP del crate (`src/server.rs`, solo `127.0.0.1`) sirve a la comparación visual con Chromium, no al camino de render. | Un servidor HTTP local que responda `3xx` no aporta nada mientras no exista cliente; la prueba de conexión lo cubre. |
| No usar servicios externos como validación principal | [x] | toda la suite | Todo fixture y todo byte de recurso es local. Servo y Chromium se omiten si no están presentes y no forman parte de la suite de seguridad. | Nada. |

Cada caso que enumera 9.4, con la prueba que lo cubre:

| Caso de 9.4 | Prueba |
| --- | --- |
| JavaScript bloqueado | `tests/servo.rs::blitz_keeps_the_javascript_control_green`, `tests/corpus.rs::invalid_html_is_recovered_and_its_script_never_runs` |
| Event handlers bloqueados | `tests/security.rs::html_event_handlers_never_execute` |
| Ausencia de solicitudes remotas no autorizadas | `tests/security.rs::a_live_local_listener_receives_no_connection`, `tests/security.rs::iframes_forms_meta_refresh_and_downloads_produce_no_request`, `tests/geometry.rs::remote_css_and_relative_images_are_refused` |
| Resolución CID sin acceso a red | `tests/geometry.rs::eml_attaches_its_cid_image_from_the_message`, `tests/geometry.rs::eml_image_box_matches_the_pixels_it_draws` |
| Bloqueo de recursos externos mediante CSS | `tests/security.rs::css_resources_are_refused_and_a_data_uri_is_delivered` |
| Restricciones de archivos locales | `tests/security.rs::local_files_and_private_network_targets_are_refused_and_recorded` |
| Restricciones de redes privadas | `tests/security.rs::local_files_and_private_network_targets_are_refused_and_recorded` |
| Validación de redirecciones | `tests/security.rs::the_dependency_graph_has_no_http_client`, `tests/security.rs::a_live_local_listener_receives_no_connection` — no hay cliente, así que no hay redirección que validar (§4) |
| Límites de memoria y dimensiones | `tests/ipc.rs::get_images_refuses_bytes_above_the_requested_cap`, `tests/ipc.rs::a_frame_above_the_configured_limit_is_rejected` |
| Sanitización de secuencias de terminal | `internal/renderclient/layout_test.go::TestHasControlCoversTheRangesThatDriveATerminal`, `cmd/render-viewer/model_test.go::TestViewNeverEmitsControlCharactersFromGeometry` |
| Recuperación ante documentos inválidos | `tests/corpus.rs::invalid_html_is_recovered_and_its_script_never_runs`, `tests/ipc.rs::parser_diagnostics_never_enter_the_protocol_channel` |

## 4. D.9 — Qué pasa con las redirecciones

No hay cliente HTTP en el renderizador. `Cargo.lock` no contiene `reqwest`,
`ureq`, `hyper`, `curl`, `isahc`, `attohttpc`, `surf`, `awc`, `minreq`,
`tiny_http`, `tokio`, `async-std`, `smol`, `openssl`, `rustls`, `native-tls`,
`webpki-roots` ni `h2`; el único crate que se llama `http` aporta tipos, no un
cliente. `tests/security.rs::the_dependency_graph_has_no_http_client` lo
comprueba y falla si alguien añade uno sin actualizar esta decisión.

Por tanto:

- Una redirección **no se valida porque no puede ocurrir**. No hay código que
  emita la petición, reciba un `3xx` y decida seguirla.
- La prueba en tiempo de ejecución es
  `a_live_local_listener_receives_no_connection`: el documento apunta todos sus
  canales a un listener que el test acaba de abrir en `127.0.0.1:0`; tras el
  render, el listener acepta **cero** conexiones y el registro de red tiene 0
  bytes entregados.
- Esto no es un bloqueo a nivel de sistema operativo. El proceso podría abrir un
  socket (`src/server.rs` usa `std::net` para servir la comparación); lo que no
  existe es un cliente en el camino de render. Si se añade un cliente HTTP, esta
  fila pasa a `[ ]` y exige: límite de saltos, validación del destino final con
  las mismas reglas de D.8 (nada de `file:`, loopback ni rangos privados),
  registro de cada salto y prohibición de reenviar credenciales o cookies.

## 5. D.10 — Aislamiento del proceso renderizador

Primer paso, implementado y medido en el cliente Rust del PoC
(`mailrail-renderer-poc/src/ipc_client.rs` y `src/job.rs`): el hijo **no hereda el
entorno del padre** y, en Windows, vive dentro de un **Job Object** con techo de
memoria y kill-on-close. Esto no es un sandbox: **no hay confinamiento del
sistema de archivos ni de la red**, y el proceso sigue leyendo cualquier archivo
que el usuario pueda leer.

### 5.1. Lo que el sistema operativo aplica hoy

| Hecho | Prueba y comando | Resultado observado |
| --- | --- | --- |
| El hijo no hereda el entorno | `tests/security.rs::the_child_cannot_see_the_parent_environment` | El test pasa `MAILRAIL_D10_SENTINEL_<pid>` con `Command::env` al doble `isolation-probe --env-client`, que comprueba que la ve en su propio entorno y arranca el hijo con `RendererClient`: el hijo informa **0 variables** de las **117** que tiene ese cliente, y el pid que responde es el que el cliente posee. Ninguna variable se escribe en el proceso del test —no hay `set_var` en un proceso multihilo que otros tests comparten—, y la centinela sigue estando en el padre inmediato del renderizador, así que su ausencia en el hijo es la misma medida. `child_command` (`src/ipc_client.rs:446`) llama a `env_clear` y no pasa ninguna variable, porque en el camino de `ipc` el renderizador no lee ninguna. |
| El hijo no sobrevive al cierre del trabajo | `closing_the_job_kills_a_renderer_that_never_got_shutdown` | Un renderizador real, con la tubería de entrada abierta, que **nunca** recibió `shutdown`: al cerrar el handle del Job Object muere en **20 ms** en vez de esperar sus 300 s de inactividad. Los límites se leen de vuelta del sistema antes de fiarse de ellos. |
| El hijo no sobrevive a la muerte del cliente | `a_child_does_not_survive_the_client_process` | El cliente simulado (`isolation-probe --hold`) arranca un hijo que deja de leer su entrada, así que nada lo despierta cuando su padre desaparece; al matar el proceso cliente sin cierre ordenado, el hijo **desaparece en 1,2 ms** (entre 1,1 y 1,5 ms en ejecuciones seguidas). La vida se mide con un handle sobre el hijo —abierto una vez y validado con la hora de creación que el hijo informa— y `WaitForSingleObject` sobre él, no con un sondeo de pid: un pid reutilizado por otro proceso no puede simular que el hijo sigue vivo, y mientras el handle está abierto Windows no reutiliza ese pid. Con el cliente sin Job Object, el mismo hijo sigue vivo y la prueba falla con «the child … survived the client process». |
| Techo de memoria comprometida | `the_memory_cap_is_enforced_or_declared_unenforceable` | `JobReport { memory_limit_bytes: Some(536870912), kill_on_close: true, unavailable: None }`, consultado con `QueryInformationJobObject`, no un eco de la petición: son 512 MiB por proceso (`DEFAULT_MEMORY_LIMIT_BYTES`). Con un techo de 1 MiB el hijo muere antes de responder (`Unavailable("the renderer exited without a diagnostic")`) y el trabajo declara `Some(1048576)`. |
| Cuánto margen deja el techo | medición de `PrivateMemorySize64` mientras el binario renderiza | 5,7 MiB en `base64-images.html`, 7,5 en `complex-tables.html`, 7,6 en `newsletter.html` y 9,0 en `long-message.html` (build de depuración): el techo de 512 MiB deja más de cincuenta veces el consumo medido y sigue siendo un número que un documento hostil no puede superar. |
| Mismo usuario que la aplicación | `whoami /user` | la cuenta interactiva que ejecuta Mailrail (nombre y SID omitidos a propósito) |
| Sin AppContainer ni SIDs restringidos | `whoami /groups` | solo la etiqueta obligatoria de nivel medio; ningún SID de AppContainer ni etiqueta restringida |

El mecanismo completo, para que no haya que leer el código: `ChildJob::create`
antes de `Command::spawn`, `AssignProcessToJobObject` inmediatamente después
(`src/job.rs`), y el handle del trabajo vive dentro de la conexión, así que
cerrarlo —o morir— cierra el trabajo. Entre `spawn` y `assign` el hijo corre sin
techo: es una ventana de microsegundos que no se puede cerrar sin
`CREATE_SUSPENDED`, y `std::process::Command` no lo expone. El techo es sobre
memoria **comprometida** por proceso (`JOB_OBJECT_LIMIT_PROCESS_MEMORY`), no
sobre memoria de trabajo ni sobre el conjunto del trabajo.

### 5.2. Lo que el proceso todavía alcanza

| Hecho | Comando y prueba | Resultado observado |
| --- | --- | --- |
| Lee cualquier archivo que el usuario pueda leer | `the_renderer_reads_any_file_the_process_can_read` (sin cambios, sigue en verde) y `scratch=$(mktemp -d); printf '%s\n' '<!doctype html><html><body><p>mailrail-d10-outside-the-repository</p></body></html>' > "$scratch/outside.html"; ./target/debug/render-poc.exe outline "$scratch/outside.html" 320 120` | El hijo que arranca `RendererClient` lee y compone un fixture del directorio temporal del sistema cuando su `--root` es ese directorio, y el `outline` de la CLI contiene `"text":"mailrail-d10-outside-the-repository"`. Ninguno de los dos límites nuevos lo impide: no hay AppContainer ni Landlock. |
| El único límite de rutas es una comparación, no un confinamiento | `src/ipc_server.rs:1114` y `the_renderer_reads_any_file_the_process_can_read` | Con `--root` en el directorio temporal el hijo lee cualquier archivo de ese árbol; con `--root` en el crate, el mismo archivo se rechaza con `forbidden_path`. Es un `canonical.starts_with(root)` en `fixture_from_params`: nada del sistema operativo participa, y la raíz la elige quien arranca el proceso. |
| Sin aislamiento de red a nivel de sistema | `src/server.rs` y `std::net` en el grafo | El proceso puede abrir sockets. Lo que no existe es un cliente HTTP (D.9). No hay firewall, namespace ni filtro que lo impida. |
| Sin presupuesto de tiempo por documento | §3, fila de límites | El techo nuevo es de memoria. `JOB_OBJECT_LIMIT_JOB_TIME` no se usa: sigue sin haber watchdog ni cancelación por plazo para un render individual. |

Lo que esto significa, sin adornos: si el documento, el motor o una dependencia
intentaran leer `C:\Users\…\.ssh\id_rsa` o abrir una conexión, nada del sistema
operativo se lo impediría —el entorno vacío no cambia eso, porque los secretos
que importan están en archivos—. La defensa sigue siendo que **el camino de
render no tiene código que lo haga**: no hay motor de script, no hay cliente HTTP
y el proveedor de recursos solo entrega bytes de tres orígenes locales. Una
vulnerabilidad en Blitz, en un decodificador de imágenes o en una dependencia
nueva rompería esa defensa sin que ninguna prueba de este documento la detecte.
Lo que cambió es que un renderizador atascado ya no sobrevive al cliente y que
no puede crecer sin techo.

### 5.3. Mecanismo pendiente (no implementado)

1. **Windows**: ejecutar el hijo dentro de un AppContainer creado con
   `CreateAppContainerProfile`, con una capacidad de acceso de solo lectura al
   directorio temporal del documento y ninguna capacidad de red, pasando el
   token con `PROC_THREAD_ATTRIBUTE_SECURITY_CAPABILITIES` en un
   `STARTUPINFOEX`. Nada de eso está en `std`: exige FFI a `userenv`/`kernel32`
   —declaraciones `extern "system"` como las de `src/job.rs` y
   `src/stdio_channel.rs`, o la dependencia nueva `windows-sys`— y por eso queda
   pendiente en vez de aproximarse. La parte de Job Object de este punto ya está
   hecha y medida en §5.1.
2. **Linux**: `Landlock` para limitar el sistema de archivos al directorio del
   documento y `seccomp` para denegar `socket`/`connect` en el proceso
   renderizador. Tampoco está: en una plataforma sin Job Objects
   `ChildJob::create` devuelve `ErrorKind::Unsupported` y el cliente lo escribe
   en `JobReport::unavailable` —lo declara, no lo simula—, así que allí el hijo
   no tiene techo de memoria ni queda atado a la vida del cliente.
3. **Ambos**: arrancar el hijo con el directorio del documento como único punto
   de lectura. Hoy `--root` es una comparación de rutas (§5.2), no un límite del
   sistema operativo.

`D.10` sigue en `[~]` hasta que una prueba demuestre que un archivo fuera del
directorio autorizado y una conexión saliente fallan **dentro** del proceso
renderizador. Hoy ninguna de las dos cosas falla: el archivo se lee (§5.2) y no
hay cliente que produzca la conexión (D.9).

Estas afirmaciones son del cliente Rust del PoC. El cliente Go que usa Mailrail
(`internal/renderclient`) no las aplica todavía: `client.go:336` construye el
comando con `exec.Command` sin `cmd.Env`, e `isolate`
(`internal/renderclient/process_windows.go:8`) está vacío en Windows, así que el
entorno se hereda y no hay Job Object. Queda pendiente.

## 6. Lo que no está cubierto

- Servo ejecuta JavaScript y descarga recursos: ninguna afirmación de este
  documento aplica al backend `servo`, que es experimental y no de producción.
- No hay presupuesto de tiempo por documento (§3, fila de límites).
- No hay sandbox de sistema operativo (§5.2): la defensa es la ausencia de código
  peligroso, no el confinamiento. El Job Object limita memoria y vida del
  proceso, no qué archivos puede leer ni qué sockets puede abrir.
- El entorno del padre se descarta en el cliente Rust del PoC (§5.1) y todavía
  no en el cliente Go que usa Mailrail.
- La validación de redirecciones no existe como mecanismo; la propiedad es que
  no hay cliente que las produzca (§4).
