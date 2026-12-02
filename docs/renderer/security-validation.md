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
| Restringir acceso a archivos locales | [~] | `tests/security.rs::local_files_and_private_network_targets_are_refused_and_recorded` (documento) y `the_renderer_reads_any_file_the_process_can_read` (proceso) | El documento no puede leer archivos: `file:///etc/passwd` y `file:///C:/Windows/win.ini` se registran y se rechazan con `scheme-unsupported`, sin bytes. El proceso renderizador, en cambio, sí lee cualquier archivo que caiga bajo el `--root` con el que se le lance (D.10). | Confinamiento del proceso: hoy no existe. Depende de D.10. |
| Bloquear rutas arbitrarias `file://` | [x] | `local_files_and_private_network_targets_are_refused_and_recorded` | Las tres formas (`file:///etc/passwd`, `file:///C:/Windows/win.ini` y `C:\Windows\win.ini`, que Blitz entrega como `c:\Windows\win.ini`) están en el registro y las tres imágenes quedan sin bytes con `scheme-unsupported`. | Nada. |
| Validar protocolos y URLs | [x] | la misma prueba, `tests/geometry.rs::remote_css_and_relative_images_are_refused`, `tests/corpus.rs::base64_images_are_decoded_in_process_and_the_broken_one_is_reported` | Solo tres orígenes entregan bytes: `cid:` de la propia pieza, `data:` del propio documento y una entrada del mapa local. Cualquier otro esquema u origen se registra y se rechaza con un motivo estable (`remote-blocked`, `scheme-unsupported`, `cid-unresolved`, `image-undecodable`). | Nada. |
| Evitar solicitudes a servicios locales y redes privadas | [x] | `local_files_and_private_network_targets_are_refused_and_recorded` | Once direcciones, una por `src`: `localhost`, `127.0.0.1`, `10.1.2.3`, `192.168.1.10`, `172.16.0.5`, `172.31.255.1`, `[::1]` y `[::ffff:127.0.0.1]` (normalizada a `[::ffff:7f00:1]`), además de los tres casos de archivo. Las once están en el registro; 0 entregas, 0 bytes, 11 imágenes con `blocked_reason`. | Nada. El registro demuestra que el rechazo no es silencioso. |
| Validar redirecciones HTTP | [~] | `a_live_local_listener_receives_no_connection`, `the_dependency_graph_has_no_http_client` | No hay cliente HTTP en el grafo de dependencias, así que **una redirección no puede ocurrir**: ninguna petición sale, no hay respuesta `3xx` que seguir y el listener local no recibe conexiones. No se «valida» una redirección: no existe el camino que la produciría. | Nada que implementar mientras no haya cliente. Si se añade uno, esta fila se reabre y exige política de redirecciones, límite de saltos y revalidación del destino. Ver §4. |
| Aplicar límites de tamaño y tiempo | [~] | `tests/ipc.rs::get_images_refuses_bytes_above_the_requested_cap`, `tests/ipc.rs::a_frame_above_the_configured_limit_is_rejected`, `tests/ipc.rs::the_client_times_out_and_restarts_a_dead_process`, `tests/stability.rs::one_persistent_process_survives_a_thousand_renders` | Tamaño: 1 MiB por imagen (`MAX_IMAGE_PAYLOAD_BYTES`), 64 KiB por respuesta, frames por encima del límite rechazados. Tiempo: timeout de solicitud y de cierre por inactividad en el protocolo IPC. | No hay presupuesto de tiempo por documento: un render individual no tiene watchdog ni cancelación por plazo. |
| No transmitir credenciales al renderizador | [~] | revisión del protocolo (`docs/renderer/ipc-protocol.md`) y de `src/ipc_client.rs` | El protocolo no tiene ningún campo de credencial: transporta HTML, rutas y bytes de recursos. | El hijo hereda el entorno del padre: `src/ipc_client.rs` crea el proceso con `Command::new` y no llama a `env_clear`, así que un token en una variable de entorno llegaría al renderizador. Pendiente filtrar el entorno al arrancar el proceso. |
| No utilizar cookies externas | [x] | `the_dependency_graph_has_no_http_client` | No hay cliente HTTP ni almacén de cookies (`grep -rni "cookie" src/ --include=*.rs` no devuelve nada); sin peticiones no hay `Set-Cookie` que conservar. | Nada. |
| Recursos pedidos por CSS (`url()`, `@import`, fuentes) | [x] | `css_resources_are_refused_and_a_data_uri_is_delivered` | Se registran y se rechazan el `<link rel=stylesheet>`, el `@import url(…)`, el `background-image` de una regla `<style>` y el de un atributo `style` inline: 4 URL, 0 entregas, 0 bytes, y los dos fondos que se habrían pintado quedan en blanco. El fondo `data:` del mismo documento sí se entrega (`image/png`, origen `data-uri`) y se pinta: ambos números de esta fila están fijados por aserciones — 88 bytes entregados y `[32,138,92,255]` en (100,150) —, así que la fila no puede citar una medida que nadie comprueba. | `@font-face src: url(…)`: Blitz 0.2 **no pide nunca la fuente**, así que no hay solicitud que rechazar. La prueba fija esa ausencia (la URL `remote.woff2` no aparece) en vez de fingir un rechazo del proveedor. Si el motor incorpora carga de fuentes, la regla pasa a depender del proveedor. |
| Evaluar aislamiento del proceso renderizador | [~] | `the_renderer_reads_any_file_the_process_can_read` y las mediciones de §5 | Medido sobre el proceso hijo que arranca `RendererClient` (pid distinto del de la prueba): con `--root` en el directorio temporal lee y compone un archivo de ahí, y con `--root` en el crate ese mismo archivo se rechaza con `forbidden_path`. Mismo usuario, sin seccomp, sin AppContainer y sin Job Object: el proceso no está aislado y el único límite es una comparación de rutas. | Implementar el mecanismo de §5. Hoy no existe. |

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

No hay sandbox. Hechos medidos en esta máquina, con el comando y la salida que
los respalda.

| Hecho | Comando | Resultado observado |
| --- | --- | --- |
| Mismo usuario que la aplicación | `whoami /user` | la cuenta interactiva que ejecuta Mailrail (nombre y SID omitidos a propósito) |
| Sin AppContainer ni SIDs restringidos | `whoami /groups` | solo la etiqueta obligatoria de nivel medio; ningún SID de AppContainer ni etiqueta restringida |
| Sin seccomp / AppContainer / Job Object / Landlock en el código | `grep -rniE "seccomp|landlock|appcontainer|jobobject|job object|PROC_THREAD_ATTRIBUTE|createprocess|setuid|setgid|unshare|prctl|rlimit|sandbox|namespace" src/ --include=*.rs` | Sin coincidencias. |
| El renderizador se lanza como un hijo normal | `src/ipc_client.rs:419` | `Command::new(&self.binary)` con `args`, `stdin`/`stdout`/`stderr` en tubería. No se usa token restringido, AppContainer, Job Object ni `env_clear`. |
| Lectura de todo el sistema de archivos | `scratch=$(mktemp -d); printf '%s\n' '<!doctype html><html><body><p>mailrail-d10-outside-the-repository</p></body></html>' > "$scratch/outside.html"; ./target/release/render-poc outline "$scratch/outside.html" 320 120` | El binario lee y renderiza un archivo creado fuera del repositorio; el `outline` contiene `"text":"mailrail-d10-outside-the-repository"`. La misma propiedad la fija `the_renderer_reads_any_file_the_process_can_read`, que lanza el renderizador por `RendererClient` (proceso hijo con pid distinto del de la prueba), lo enraíza en el directorio temporal del sistema y comprueba que el hijo compone el fixture de ahí. |
| El único límite de rutas es una comparación, no un confinamiento | `src/ipc_server.rs:1114` y `the_renderer_reads_any_file_the_process_can_read` | Con `--root` en el directorio temporal el hijo lee cualquier archivo de ese árbol; con `--root` en el crate, el mismo archivo se rechaza con `forbidden_path`. Es un `canonical.starts_with(root)` en `fixture_from_params`: nada del sistema operativo participa, y la raíz la elige quien arranca el proceso. |
| Sin aislamiento de red a nivel de sistema | `src/server.rs` y `std::net` en el grafo | El proceso puede abrir sockets. Lo que no existe es un cliente HTTP (D.9). No hay firewall, namespace ni filtro que lo impida. |
| Entorno heredado | `grep -n "env_clear" src/ipc_client.rs` | Sin coincidencias: el hijo recibe todo el entorno del padre, incluidas variables que podrían contener secretos. |

Lo que esto significa, sin adornos: si el documento, el motor o una dependencia
intentaran leer `C:\Users\…\.ssh\id_rsa` o abrir una conexión, nada del sistema
operativo se lo impediría. La defensa actual es que **el camino de render no
tiene código que lo haga**: no hay motor de script, no hay cliente HTTP y el
proveedor de recursos solo entrega bytes de tres orígenes locales. Una
vulnerabilidad en Blitz, en un decodificador de imágenes o en una dependencia
nueva rompería esa defensa sin que ninguna prueba de este documento la detecte.

### Mecanismo propuesto (pendiente, no implementado)

1. **Windows**: ejecutar el hijo dentro de un AppContainer creado con
   `CreateAppContainerProfile`, con una capacidad de acceso de solo lectura al
   directorio temporal del documento y ninguna capacidad de red. Se pasa el
   token con `PROC_THREAD_ATTRIBUTE_SECURITY_CAPABILITIES` en un
   `STARTUPINFOEX`. Un Job Object con `JOB_OBJECT_LIMIT_PROCESS_MEMORY` y
   `JOB_OBJECT_LIMIT_JOB_TIME` añade los límites de memoria y tiempo.
2. **Linux**: `Landlock` para limitar el sistema de archivos al directorio del
   documento y `seccomp` para denegar `socket`/`connect` en el proceso
   renderizador. Alternativa equivalente: `bwrap` con `--unshare-net` y un
   `--ro-bind` del directorio del documento.
3. **Ambos**: filtrar el entorno con `env_clear` y pasar solo las variables que
   el renderizador necesita, y arrancar el hijo con el directorio del documento
   como único punto de lectura.

Ninguno de los tres está implementado; `D.10` sigue en `[~]` hasta que una prueba
demuestre que un archivo fuera del directorio autorizado y una conexión saliente
fallan dentro del proceso renderizador.

## 6. Lo que no está cubierto

- Servo ejecuta JavaScript y descarga recursos: ninguna afirmación de este
  documento aplica al backend `servo`, que es experimental y no de producción.
- No hay presupuesto de tiempo por documento (§3, fila de límites).
- El entorno del proceso no se filtra (§3 y §5).
- No hay sandbox de sistema operativo (§5): la defensa es la ausencia de código
  peligroso, no el confinamiento.
- La validación de redirecciones no existe como mecanismo; la propiedad es que
  no hay cliente que las produzca (§4).
