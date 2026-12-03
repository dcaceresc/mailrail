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

El aislamiento del proceso en el cliente Go que usa Mailrail se mide aparte, sin
Rust y sin cuentas reales:

```sh
go test ./internal/renderclient -run 'Environment|Job|Memory|Sandbox|Survive|OutsideTheConfiguredRoot|Pipe|Cancels' -count=1 -v
# y con el renderizador de verdad, si está compilado
MAILRAIL_RENDERER=mailrail-renderer-poc/target/debug/render-poc \
  go test ./internal/renderclient -run 'Live|LiveSandboxed' -count=1 -v
```

En esta máquina las tres necesitan el toolchain GNU y Python en `PATH`
(`RUSTUP_TOOLCHAIN=stable-x86_64-pc-windows-gnu`). La suite de seguridad no hace
ninguna petición de red saliente: renderiza solo fixtures locales y, para la
prueba de salida, abre un `TcpListener` en `127.0.0.1` que forma parte del propio
test.

Fixtures sintéticos nuevos, todos etiquetados `SYNTHETIC FIXTURE` y listados en
`fixtures/README.md`: `active-content.html`, `active-content-executed.html`,
`css-resources.html`, `resource-targets.html`, `network-egress.html`.

El confinamiento de D.10 en Linux (§5.3) se mide con una suite propia, que
arranca el binario real y observa lo que el kernel hace:

```sh
cargo test --locked --test sandbox
MAILRAIL_RENDERER=mailrail-renderer-poc/target/debug/render-poc \
  go test ./internal/renderclient -run LiveSandboxed -count=1 -v
```

Estas medidas se tomaron sobre Linux, kernel `7.2.15-4-omarchy` con Landlock en
la lista del LSM y **ABI 10** (sondeada con
`landlock_create_ruleset(NULL, 0, LANDLOCK_CREATE_RULESET_VERSION)`); las de la
sección 5.1 se tomaron sobre Windows con el mismo documento.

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

Las pruebas del confinamiento (§5.3) viven en `tests/sandbox.rs` y en el lado Go
en `internal/renderclient/sandbox_test.go` (con el doble) y
`sandbox_live_test.go` (con el renderizador de Rust real). Cada una arranca el
binario de verdad —un hijo con pid propio, no una llamada a una librería—:

| Prueba | Demuestra |
| --- | --- |
| `the_sandboxed_renderer_renders_a_document_inside_the_root` | Con `--sandbox-root`, un documento dentro de la raíz se renderiza con texto de verdad: las reglas del sandbox cubren lo que el motor necesita para maquetar (fuentes, fontconfig y las bibliotecas que `dlopen` carga en caliente). El pid del hijo es distinto del de la prueba. |
| `the_kernel_refuses_a_document_outside_the_sandbox_root` | El documento está dentro del `--root` pero fuera del sandbox: la política de la aplicación dice sí y el kernel dice no. El error observado es `document_not_found` con el mensaje del kernel, no el `forbidden_path` de la aplicación. |
| `the_kernel_refuses_the_file_outside_the_root_that_the_document_asks_for` | El documento pide una imagen que el mapa de recursos resuelve fuera de la raíz (`../outside/secret.png`): el rechazo se registra con el error del kernel, `bytes_delivered` es 0 y la imagen no entrega ni un byte. El camino de aplicación no se interponía: el mapa no conoce raíces. |
| `without_the_flag_the_renderer_still_reads_what_the_root_allows` | Sin la bandera el mismo hijo lee lo que el `--root` le deja: el cambio es opt-in y reversible. |
| `the_sandboxed_renderer_lays_out_the_same_text_as_the_unsandboxed_one` | El mismo fixture maqueta igual confinado que sin confinar: si a las reglas le faltara una fuente o una biblioteca, las tiradas cambiarían. |
| `initialize_declares_the_sandbox_status` | `initialize` declara `features.sandbox` —`requested`, `active`, `supported`, `mechanism`, `abi`, `root` canónica, más la mitad de red: `network_active`, `network_mechanism` y `network_requested` implícito en `requested`—, para que el cliente distinga «confinado de verdad» de «no pedido» y de «no disponible». |
| `the_sandbox_fails_closed_when_the_root_cannot_be_opened` | Una raíz inexistente termina el proceso con el **código de salida 3** y `render-poc: sandbox: cannot resolve the sandbox root …: No such file or directory (os error 2)`, antes de leer nada. |
| `the_cli_applies_the_sandbox_before_reading_the_document` | `outline --sandbox-root` aplica el mismo confinamiento: dentro, código 0 y el texto del documento; fuera, código 1 y `fixture: cannot read …: Permission denied (os error 13)`. |
| `the_sandboxed_probe_cannot_create_a_socket` | La mitad de red (seccomp): `render-poc socket-probe --sandbox-root <dir> 127.0.0.1 <puerto>` —el binario real, contra un listener del propio test— no puede crear el socket: el kernel responde `Address family not supported by protocol (os error 97)` y el listener recibe cero conexiones. |
| `without_the_flag_the_probe_connects_to_the_listener` | El mismo `socket-probe` sin `--sandbox-root` conecta de verdad al listener y lo reporta: la mitad de red es opt-in, y el intento que el filtro impide es el que aquí sale. |
| `the_sandboxed_renderer_makes_no_connection_for_a_http_image` | Una sesión `ipc` confinada cuyo documento pide una imagen `http://` a un listener real: la imagen queda `available: false` con `remote-blocked`, `bytes_delivered` es 0 y el listener recibe cero conexiones. |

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
| Bloquear conexiones externas por defecto | [x] | `tests/security.rs::a_live_local_listener_receives_no_connection`, `tests/geometry.rs::remote_css_and_relative_images_are_refused`, `tests/geometry.rs::newsletter_images_are_blocked_and_reported_not_dropped` | Un documento que apunta imagen, hoja de estilo, iframe, formulario, refresh, descarga, fondo CSS, enlace simple y una URL de redirección a un listener propio: **exactamente 4 URL registradas** (hoja, las dos imágenes y el fondo; la prueba fija el total en 4 y comprueba antes que el fixture declara las nueve), **ninguna** de las otras cinco en el registro —incluido el enlace simple `/egress-page`—, 0 entregas, 0 bytes de red y **0 conexiones aceptadas**. Las 9 imágenes del boletín se rechazan y se informan. | Nada en el camino de render: la política de la aplicación lo bloquea y, con `--sandbox-root` en Linux, el filtro seccomp del sandbox deniega además el socket en el kernel (§5.3.1). Sin la bandera la propiedad sigue siendo de código (no hay cliente HTTP); ver D.10. |
| Restringir acceso a archivos locales | [~] | `tests/security.rs::local_files_and_private_network_targets_are_refused_and_recorded` (documento) y `the_renderer_reads_any_file_the_process_can_read` (proceso) | El documento no puede leer archivos: `file:///etc/passwd` y `file:///C:/Windows/win.ini` se registran y se rechazan con `scheme-unsupported`, sin bytes. El proceso renderizador, en cambio, sigue leyendo cualquier archivo que caiga bajo el `--root` con el que se le lance; los límites de D.10 (entorno, Job Object) no lo impiden (§5.2). | Confinamiento del proceso: hoy no existe. Depende de D.10 (§5.3). |
| Bloquear rutas arbitrarias `file://` | [x] | `local_files_and_private_network_targets_are_refused_and_recorded` | Las tres formas (`file:///etc/passwd`, `file:///C:/Windows/win.ini` y `C:\Windows\win.ini`, que Blitz entrega como `c:\Windows\win.ini`) están en el registro y las tres imágenes quedan sin bytes con `scheme-unsupported`. | Nada. |
| Validar protocolos y URLs | [x] | la misma prueba, `tests/geometry.rs::remote_css_and_relative_images_are_refused`, `tests/corpus.rs::base64_images_are_decoded_in_process_and_the_broken_one_is_reported` | Solo tres orígenes entregan bytes: `cid:` de la propia pieza, `data:` del propio documento y una entrada del mapa local. Cualquier otro esquema u origen se registra y se rechaza con un motivo estable (`remote-blocked`, `scheme-unsupported`, `cid-unresolved`, `image-undecodable`). | Nada. |
| Evitar solicitudes a servicios locales y redes privadas | [x] | `local_files_and_private_network_targets_are_refused_and_recorded` | Once direcciones, una por `src`: `localhost`, `127.0.0.1`, `10.1.2.3`, `192.168.1.10`, `172.16.0.5`, `172.31.255.1`, `[::1]` y `[::ffff:127.0.0.1]` (normalizada a `[::ffff:7f00:1]`), además de los tres casos de archivo. Las once están en el registro; 0 entregas, 0 bytes, 11 imágenes con `blocked_reason`. | Nada. El registro demuestra que el rechazo no es silencioso. |
| Validar redirecciones HTTP | [~] | `a_live_local_listener_receives_no_connection`, `the_dependency_graph_has_no_http_client` | No hay cliente HTTP en el grafo de dependencias, así que **una redirección no puede ocurrir**: ninguna petición sale, no hay respuesta `3xx` que seguir y el listener local no recibe conexiones. No se «valida» una redirección: no existe el camino que la produciría. | Nada que implementar mientras no haya cliente. Si se añade uno, esta fila se reabre y exige política de redirecciones, límite de saltos y revalidación del destino. Ver §4. |
| Aplicar límites de tamaño y tiempo | [~] | `tests/ipc.rs::get_images_refuses_bytes_above_the_requested_cap`, `tests/ipc.rs::a_frame_above_the_configured_limit_is_rejected`, `tests/ipc.rs::the_client_times_out_and_restarts_a_dead_process`, `tests/stability.rs::one_persistent_process_survives_a_thousand_renders`, `tests/security.rs::the_memory_cap_is_enforced_or_declared_unenforceable`, `internal/renderclient/isolation_windows_test.go::TestTheMemoryCapKillsARendererThatExceedsIt` | Tamaño: 1 MiB por imagen (`MAX_IMAGE_PAYLOAD_BYTES`), 64 KiB por respuesta, frames por encima del límite rechazados. Memoria: techo de 512 MiB de memoria comprometida por proceso, aplicado por el sistema operativo con el Job Object en los dos clientes (D.10, §5.1) y consultado de vuelta; con 1 MiB el renderizador no arranca, y en el cliente Go con 64 MiB muere uno que compromete 256. Tiempo: timeout de solicitud y de cierre por inactividad en el protocolo IPC. | No hay presupuesto de tiempo por documento: un render individual no tiene watchdog ni cancelación por plazo. |
| No transmitir credenciales al renderizador | [x] | revisión del protocolo (`docs/renderer/ipc-protocol.md`), `src/ipc_client.rs`, `tests/security.rs::the_child_cannot_see_the_parent_environment`, `internal/renderclient/isolation_test.go::TestSpawnedRendererGetsOnlyTheAllowlistedEnvironment` | El protocolo no tiene ningún campo de credencial: transporta HTML, rutas y bytes de recursos. En el PoC el hijo arranca con el entorno vacío —`child_command` llama a `env_clear` y no pasa ninguna variable— y lo declara desde dentro: **0 variables** frente a las 117 del cliente. En el cliente Go recibe solo la lista blanca `rendererEnvironmentKeys` —**4 variables de 92** en esta máquina— y la centinela del proceso de pruebas no aparece; `Client.Isolation().Environment` informa de esa lista, y no hay API para añadir ninguna otra. | Nada en este camino. Un secreto en un **archivo** del usuario sigue al alcance del proceso; eso es la fila de acceso a archivos locales y D.10 §5.2, no esta. |
| No utilizar cookies externas | [x] | `the_dependency_graph_has_no_http_client` | No hay cliente HTTP ni almacén de cookies (`grep -rni "cookie" src/ --include=*.rs` no devuelve nada); sin peticiones no hay `Set-Cookie` que conservar. | Nada. |
| Recursos pedidos por CSS (`url()`, `@import`, fuentes) | [x] | `css_resources_are_refused_and_a_data_uri_is_delivered` | Se registran y se rechazan el `<link rel=stylesheet>`, el `@import url(…)`, el `background-image` de una regla `<style>` y el de un atributo `style` inline: 4 URL, 0 entregas, 0 bytes, y los dos fondos que se habrían pintado quedan en blanco. El fondo `data:` del mismo documento sí se entrega (`image/png`, origen `data-uri`) y se pinta: ambos números de esta fila están fijados por aserciones — 88 bytes entregados y `[32,138,92,255]` en (100,150) —, así que la fila no puede citar una medida que nadie comprueba. | `@font-face src: url(…)`: Blitz 0.2 **no pide nunca la fuente**, así que no hay solicitud que rechazar. La prueba fija esa ausencia (la URL `remote.woff2` no aparece) en vez de fingir un rechazo del proveedor. Si el motor incorpora carga de fuentes, la regla pasa a depender del proveedor. |
| Evaluar aislamiento del proceso renderizador | [~] | `the_renderer_reads_any_file_the_process_can_read`, `the_child_cannot_see_the_parent_environment`, `closing_the_job_kills_a_renderer_that_never_got_shutdown`, `the_memory_cap_is_enforced_or_declared_unenforceable`, `a_child_does_not_survive_the_client_process`; en el cliente Go `TestSpawnedRendererGetsOnlyTheAllowlistedEnvironment`, `TestTheChildIsAssignedToAJobObject`, `TestTheMemoryCapKillsARendererThatExceedsIt`, `TestTheChildDoesNotSurviveTheClientProcess` | Aplicado y medido en los dos clientes (§5.1): entorno limpio, Job Object con techo de 512 MiB de memoria comprometida y kill-on-close, y ningún hijo que sobreviva al cliente —en el cliente Go el hijo muere en 0–1 ms, y sin trabajo sobrevive los 5 s de la espera—. Sigue sin haber confinamiento de archivos ni de red (§5.2): con `--root` en el directorio temporal el hijo lee y compone un archivo de ahí —también el que arranca el cliente Go, que además lee un archivo de un directorio distinto del configurado—, y el único límite de rutas es una comparación cuando no se pide el sandbox. En Linux, `--sandbox-root` añade el confinamiento del kernel (§5.3): `tests/sandbox.rs::the_kernel_refuses_a_document_outside_the_sandbox_root` y `the_kernel_refuses_the_file_outside_the_root_that_the_document_asks_for`, más el cliente Go (`TestTheClientPassesTheSandboxFlagWhenTheRendererAdvertisesIt`, `TestLiveSandboxedRendererRefusesADocumentOutsideTheSandboxRoot`). | Queda de §5.3: AppContainer en Windows. La mitad de red en Linux ya falla dentro del proceso: el filtro seccomp del sandbox responde `EAFNOSUPPORT` a un `socket` real (`the_sandboxed_probe_cannot_create_a_socket`, §5.3.1). `D.10` sigue en `[~]` hasta que un archivo fuera del directorio autorizado falle dentro del renderizador de Windows. |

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
  existe es un cliente en el camino de render. (Con `--sandbox-root` en Linux sí
  hay bloqueo del sistema operativo: el filtro seccomp deniega el socket, §5.3.1.)
  Si se añade un cliente HTTP, esta fila pasa a `[ ]` y exige: límite de saltos,
  validación del destino final con
  las mismas reglas de D.8 (nada de `file:`, loopback ni rangos privados),
  registro de cada salto y prohibición de reenviar credenciales o cookies.

## 5. D.10 — Aislamiento del proceso renderizador

Primer paso, implementado y medido en los dos clientes: el del PoC de Rust
(`mailrail-renderer-poc/src/ipc_client.rs` y `src/job.rs`) y el Go que usa Mailrail
(`internal/renderclient`). El hijo **no hereda el entorno del padre** y, en
Windows, vive dentro de un **Job Object** con techo de memoria y kill-on-close.
En Linux, con la bandera opt-in `--sandbox-root` (§5.3.1), el hijo aplica su
propio confinamiento de Landlock para los archivos y de seccomp para la red.
Esto **no es un sandbox completo**: sin la bandera el proceso sigue leyendo
cualquier archivo que el usuario pueda leer y puede abrir sockets, y Windows
sigue sin AppContainer (§5.3.2).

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

El mismo mecanismo, en el cliente Go (`internal/renderclient`), con la prueba que
lo demuestra en cada fila. Las medidas de esta tabla se tomaron con el doble de
pruebas del paquete (`fakeRenderer`, que se reejecuta como hijo) y con el
renderizador de Rust real cuando está compilado. El doble recibe su configuración
por la **línea de órdenes** y no por el entorno, porque el entorno del hijo está
vacío: sin ese cambio, el doble no podría ni arrancar bajo el aislamiento.

| Hecho | Prueba y comando | Resultado observado |
| --- | --- | --- |
| El hijo no hereda el entorno (Go) | `internal/renderclient/isolation_test.go::TestSpawnedRendererGetsOnlyTheAllowlistedEnvironment` | La centinela `MAILRAIL_D10_SENTINEL` está exportada en el proceso de pruebas y el hijo informa de su propio entorno desde dentro: **no aparece**. El hijo recibe **4 variables de las 92** del cliente (`SystemRoot`, `windir`, `TEMP`, `TMP` en esta máquina; `PATH` y `TMPDIR` en Unix), exactamente la lista blanca de `rendererEnvironmentKeys`, y ninguna otra. `command` (`internal/renderclient/client.go`) asigna `cmd.Env` solo con esa lista. Quitar esa asignación hace fallar la prueba con `the child inherited "AI_AGENT=pi", which is not on the allowlist`. |
| El hijo vive en un Job Object con techo y kill-on-close (Go) | `isolation_windows_test.go::TestTheChildIsAssignedToAJobObject` | `Client.Isolation()` consulta el trabajo con `QueryInformationJobObject`: `{MemoryLimitBytes: 536870912, KillOnClose: true, Processes: 1, JobObject: true, Unavailable: ""}`, y `IsProcessInJob` sobre el pid del hijo —preguntado por el test, no por el cliente— confirma que está dentro de un trabajo. `Processes: 1` es el censo del trabajo, así que la asignación ocurrió de verdad. |
| El techo de memoria se aplica (Go) | `isolation_windows_test.go::TestTheMemoryCapKillsARendererThatExceedsIt` | Con `MemoryLimitBytes = 64 MiB`, el mismo doble que contesta con el techo por defecto reserva y compromete 256 MiB y **muere antes de responder** (`Unavailable`); el control con 512 MiB responde. Sin trabajo, el techo de 64 MiB no existe y la prueba falla en la primera aserción. |
| El hijo no sobrevive al cliente (Go) | `isolation_windows_test.go::TestTheChildDoesNotSurviveTheClientProcess` | Un cliente simulado (`mailrail-fake-client-probe`, este binario de pruebas reejecutado) arranca un hijo que tras `initialize` deja de leer su entrada y muere sin cerrar la sesión: el hijo **desaparece en 0–1 ms**. El test abre el handle del hijo mientras el cliente aún vive (y comprueba con `GetExitCodeProcess` que sigue activo antes), espera con `WaitForSingleObject` sobre ese handle y lo cierra al final. Sin Job Object el mismo hijo sigue vivo a los 5 s (`WAIT_TIMEOUT 0x102`) y la prueba falla con `survived the client process`. |
| El handle del trabajo se cierra con la sesión (Go) | `internal/renderclient/client_test.go::TestEnsureReleasesTheIsolationWhenAPipeFails`, `internal/renderclient/isolation_windows_test.go::TestReleaseClosesTheJobHandle` y `client.go::connection.stopWithin` | `release()` se llama en todos los caminos de cierre. Antes de `Start`, los tres fallos de tubería lo llaman: la prueba sustituye `spawn` por una orden con `Stdin`, `Stdout` o `Stderr` ya puestos —así `StdinPipe`, `StdoutPipe` o `StderrPipe` fallan con «exec: … already set»— y cuenta exactamente **una** liberación; sin el arreglo contaba **cero** y el handle del trabajo quedaba abierto para siempre. Después de `Start`, lo llama el fallo de arranque, el fallo de asignación al trabajo, el cierre tras `Wait()` y el cierre tras matar a un proceso colgado. El Job Object es por conexión, así que un reinicio no acumula handles. |
| El cierre ordenado respeta la cancelación del llamador (Go) | `internal/renderclient/client_test.go::TestShutdownStopsWaitingWhenTheCallerCancels` | El doble responde `shutdown` y no sale nunca. Con una cancelación anterior, `Shutdown` vuelve de inmediato (menos de 1 ms), mata al hijo, lo recolecta y devuelve `context.Canceled`; sin el arreglo esperaba los 2 s del plazo —la prueba fallaba con «took 2.001185132s»—. Los 2 s de `shutdownGrace` son el **máximo** de la espera, no un mínimo. |
| El cierre ordenado no mata a un renderizador que ya está saliendo (Go) | `internal/renderclient/client_test.go::TestShutdownWaitsForARendererThatExitsOnItsOwn` | `Shutdown` espera hasta 2 s a que el hijo salga solo antes de matarlo. Sin esa espera, matar en el hueco entre la respuesta `shutdown` y la salida del proceso producía `exit status 1` en `TestClientWalksTheDocumentedSession` de forma intermitente —**fallaba también en el código base, 7 de 20 ejecuciones**, y ya no falla en ninguna de 20—. |
| El renderizador de verdad funciona con el entorno limpio y dentro del trabajo (Go) | `MAILRAIL_RENDERER=mailrail-renderer-poc/target/release/render-poc.exe go test ./internal/renderclient -run Live -v` | La sesión completa pasa: primer frame visible en 351 ms, `render` de 79 181 bytes con sha256 verificado, `hit_test` sobre `https://example.invalid/reset?token=SYNTHETIC`, `shutdown` en 5 ms. El renderizador de Rust no lee ninguna variable de entorno y arranca con las cuatro de la lista blanca y dentro del Job Object. |

El mecanismo del cliente Go, para que no haya que leer el código:
`command` limpia el entorno antes de `Start`; `newProcessIsolation` crea el Job
Object con `JOB_OBJECT_LIMIT_PROCESS_MEMORY` y `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`
antes de `cmd.Start()`, `attach` llama a `AssignProcessToJobObject` inmediatamente
después, y el handle vive en la `connection`, así que se cierra al cerrar la
sesión. También se cierra en los caminos que retornan antes de `Start`: un fallo
al crear la tubería de entrada, de salida o de error libera el trabajo y cierra
las tuberías que ya se hubieran creado.

**Entre `cmd.Start()` y `AssignProcessToJobObject` el hijo corre sin techo y sin
kill-on-close.** La ventana no se puede cerrar desde `os/exec`: cerrarla exige
arrancar el proceso suspendido (`CREATE_SUSPENDED`), asignarle el trabajo y
reanudar el hilo principal, y `os/exec` no expone el flag de creación —el
`SysProcAttr` de Windows solo tiene `Token`, `HideWindow` y similares—. Un cambio
futuro tendría que salir de `os/exec`: crear el proceso con `CreateProcessW` y
`PROC_THREAD_ATTRIBUTE_JOB_LIST`, que asigna el trabajo en el propio arranque, o
replicar el arranque con FFI y reanudarlo después de la asignación; los dos
abandonan la gestión de tuberías, entorno y recolección que hoy hace el paquete
estándar. Es la misma ventana de microsegundos que en el PoC de Rust.

Si `AssignProcessToJobObject` falla, la sesión se descarta (`ErrUnavailable`) en
vez de seguir con una garantía que no se cumple. Si el sistema no deja crear el
trabajo o no acepta los límites (`CreateJobObject`, `SetInformationJobObject`),
el trabajo se cierra y el cliente **lo declara** en `Isolation.Unavailable`, pero
**la sesión sigue en pie con el hijo sin techo de memoria y sin kill-on-close**:
un informe con `Unavailable` no vacío no tiene ninguna garantía del sistema
operativo. Un `MemoryLimitBytes` negativo **desactiva el techo de memoria** y
conserva el trabajo con kill-on-close: es la semántica prevista, no un error, y
`TestANegativeMemoryLimitLeavesTheCapOffButKeepsTheJob` la fija; el informe lo
dice tal cual —`MemoryLimitBytes` cero con `Unavailable` vacío—.

Diferencias con el PoC de Rust, dichas en vez de asumidas: el hijo del cliente Go
recibe 4 variables y el de Rust 0 —lista blanca mínima en vez de `env_clear`
puro—, aunque el renderizador de Rust arranca sin necesitar ninguna; la lista
cubre al cargador de Windows y a un posible envoltorio de la línea de órdenes.
`AssignProcessToJobObject` exige `PROCESS_SET_QUOTA` y `PROCESS_TERMINATE` sobre
el handle del hijo, que se abre por pid porque `os/exec` no lo expone;
`golang.org/x/sys/windows` no declara `JOBOBJECT_BASIC_ACCOUNTING_INFORMATION` ni
`IsProcessInJob`, así que la primera se declara en el paquete y la segunda se
llama desde la prueba con `kernel32` —`LazySystemDLL`—; y en una plataforma sin
Job Objects (`process_unix.go`) el cliente devuelve `Isolation.Unavailable`
explicando que no hay techo ni kill-on-close, en vez de simularlo
(`isolation_unix_test.go::TestTheMissingJobObjectIsDeclaredOnThisPlatform`).

### 5.2. Lo que el proceso todavía alcanza (sin `--sandbox-root`)

Esta tabla describe el proceso **sin la bandera de confinamiento**; con
`--sandbox-root` en Linux el kernel deniega lo que falta (§5.3).

| Hecho | Comando y prueba | Resultado observado |
| --- | --- | --- |
| Lee cualquier archivo que el usuario pueda leer | `the_renderer_reads_any_file_the_process_can_read` (sin cambios, sigue en verde) y `tests/sandbox.rs::without_the_flag_the_renderer_still_reads_what_the_root_allows` | El hijo que arranca `RendererClient` lee y compone un fixture del directorio temporal del sistema cuando su `--root` es ese directorio. Sin `--sandbox-root` nada del sistema operativo lo impide: no hay AppContainer ni Landlock, y la bandera es opt-in. |
| El único límite de rutas es una comparación, no un confinamiento | `src/ipc_server.rs::fixture_from_params` y `the_renderer_reads_any_file_the_process_can_read` | Con `--root` en el directorio temporal el hijo lee cualquier archivo de ese árbol; con `--root` en el crate, el mismo archivo se rechaza con `forbidden_path`. Es un `canonical.starts_with(root)` en `fixture_from_params`: nada del sistema operativo participa, y la raíz la elige quien arranca el proceso. |
| Sin aislamiento de red a nivel de sistema | `src/server.rs` y `std::net` en el grafo | El proceso puede abrir sockets: `socket-probe` sin la bandera conecta de verdad a un listener local (`without_the_flag_the_probe_connects_to_the_listener`). Lo que no existe es un cliente HTTP (D.9). Landlock no cubre la red (§5.3.3): no hay firewall, namespace ni filtro que lo impida. Con `--sandbox-root` el filtro seccomp sí lo impide (§5.3.1). |
| Sin presupuesto de tiempo por documento | §3, fila de límites | El techo nuevo es de memoria. `JOB_OBJECT_LIMIT_JOB_TIME` no se usa: sigue sin haber watchdog ni cancelación por plazo para un render individual. |
| El hijo del cliente Go lee un archivo fuera del `--root` configurado | `internal/renderclient/isolation_test.go::TestTheChildReadsAFileOutsideTheConfiguredRoot` | El hijo, arrancado con `--root` en un directorio temporal, lee e informa del contenido de un archivo de **otro** directorio temporal. Nada del sistema operativo se lo impide: el cliente Go no confina el sistema de archivos, igual que el de Rust. Con el renderizador real y `--root` en el directorio temporal del sistema, el mismo hijo compone un fixture de ahí (`page 525×51`, 1 tirada de texto): los límites de entorno y de trabajo no cambian qué archivos puede leer. |

Lo que esto significa, sin adornos: sin `--sandbox-root`, si el documento, el
motor o una dependencia intentaran leer `C:\Users\…\.ssh\id_rsa` o abrir una
conexión, nada del sistema operativo se lo impediría —el entorno vacío no
cambia eso, porque los secretos que importan están en archivos—. La defensa
sigue siendo que **el camino de render no tiene código que lo haga**: no hay
motor de script, no hay cliente HTTP y el proveedor de recursos solo entrega
bytes de tres orígenes locales. Con `--sandbox-root` en Linux, el kernel
separa las dos mitades del problema: un archivo fuera de la raíz ya no se lee
(§5.3.1); una conexión puede abrirse, porque Landlock no cubre la red y la
defensa de la red ya no es solo la ausencia de cliente: el filtro seccomp del
sandbox deniega el socket en el kernel (§5.3.1). Una
vulnerabilidad en Blitz, en un decodificador de imágenes o en una dependencia
nueva se queda con el archivo denegado por el kernel y sin sockets que le
sirvan de destino; en Windows, donde no hay confinamiento, la defensa sigue
siendo la ausencia de código.

### 5.3. El mecanismo: Landlock y seccomp en Linux, aplicado por el renderizador; AppContainer en Windows, pendiente

#### 5.3.1. Linux: Landlock (archivos) y seccomp (red), implementados y medidos

El renderizador aplica su propio confinamiento con la bandera **opt-in**
`--sandbox-root <dir>`: antes de leer el documento —o el mapa de recursos, o
nada— crea un *ruleset* de Landlock y se restringe a sí mismo con
`restrict_self`, y después instala el filtro de red de seccomp
(`src/sandbox.rs`). Implementación sin crates nuevos: cinco
llamadas al sistema declaradas contra la `libc` ya enlazada
(`landlock_create_ruleset`, `landlock_add_rule`, `landlock_restrict_self`,
`prctl(PR_SET_NO_NEW_PRIVS)` y `prctl(PR_SET_SECCOMP)`).

Lo que el kernel aplica, exactamente:

- El *ruleset* cubre **todos** los accesos al sistema de archivos que soporta
  la ABI del kernel (EXECUTE, WRITE_FILE, READ_FILE, READ_DIR, REMOVE_DIR,
  REMOVE_FILE, MAKE_*, MAKE_SYM, y REFER/TRUNCATE/IOCTL_DEV desde las ABIs 2,
  3 y 4); todo lo que no tenga una regla queda **denegado**, escrituras
  incluidas. Ese es el motivo por el que `render` no acepta la bandera: tiene
  que escribir el PNG de salida.
- La raíz pedida recibe EXECUTE, READ_FILE y READ_DIR.
- Lo que el proceso necesita para arrancar: los directorios de fuentes
  (`/usr/share/fonts`, `/usr/local/share/fonts`, los de X11, `$HOME/.fonts`,
  `$HOME/.local/share/fonts` y los equivalentes de `XDG_DATA_HOME`), la
  configuración y las cachés de fontconfig (`/etc/fonts`,
  `/usr/share/fontconfig`, `/var/cache/fontconfig`, `XDG_CACHE_HOME/fontconfig`,
  `XDG_CONFIG_HOME/fontconfig`), y los directorios de bibliotecas que `dlopen`
  abre en caliente (`/usr/lib`, `/usr/lib64`, `/lib`, `/lib64` y los de
  multiarquitectura; fontique carga `libfontconfig` en la primera consulta de
  fuentes, ya después del confinamiento) más `/etc/ld.so.cache`. Las
  bibliotecas reciben leer y ejecutar **sin listado**; las fuentes, leer y
  listar sin ejecutar.
- Un `--resources`/`--map` fuera de la raíz del sandbox falla cerrado antes de
  leer nada, en vez de arrancar sin confinamiento.

La mitad de red: después de `restrict_self` (que ya puso `PR_SET_NO_NEW_PRIVS`,
repetido por si el orden cambia), `prctl(PR_SET_SECCOMP, SECCOMP_MODE_FILTER)`
instala un filtro BPF clásico construido sin librerías que lee el número de
llamada de `seccomp_data` (offset 0, la misma posición en x86_64 y aarch64) y
responde:

- **Creación de sockets** — `socket` (41/198) y `socketpair` (53/197) — con
  `EAFNOSUPPORT` (os error 97): «Address family not supported by protocol». Es
  el error que ve cualquier llamada equivocada: falla limpia, no mata el
  proceso, y se reporta.
- **Conexión y transporte** — `connect`, `accept`, `accept4`, `bind`,
  `listen`, `sendto`, `sendmsg`, `sendmmsg`, `recvfrom`, `recvmsg` y
  `recvmmsg` — con `EACCES` (os error 13). `getsockname`, `getpeername`,
  `setsockopt`, `getsockopt` y `shutdown` quedan fuera a propósito: sin socket
  no hacen nada, y el filtro mínimo deja menos sitio para romper a una
  biblioteca que nunca abre uno.
- Todo lo demás se permite: el renderizador sigue leyendo sus fuentes y
  bibliotecas y sirviendo el protocolo por stdin/stdout, que son tuberías.
- Los números de syscall no son genéricos como los de Landlock (444–446):
  cada arquitectura lleva los suyos, y el filtro solo se declara en x86_64 y
  aarch64; en el resto la mitad de red se declara no soportada y el pedido de
  sandbox falla cerrado.
- Falla cerrado igual que Landlock: si el kernel rechaza el filtro
  (`prctl(PR_SET_SECCOMP)` devuelve error), el proceso termina con el **código
  3** y `render-poc: sandbox: prctl(PR_SET_SECCOMP) refused the network
  filter: …`, y nunca sigue sin confinamiento fingiendo que hay sandbox.
- `socket-probe [--sandbox-root <dir>] <host> <port>` es el subcomando que
  demuestra la mitad de red contra el binario real: intenta una conexión TCP y
  imprime una línea JSON con el resultado, código 0 en los dos casos, porque
  el intento es el experimento.

Lo observado en esta máquina (kernel `7.2.15-4-omarchy`, Landlock activo en el
LSM, **ABI 10**):

| Hecho | Prueba y comando | Resultado observado |
| --- | --- | --- |
| Documento dentro de la raíz | `cargo test --locked --test sandbox` (`the_sandboxed_renderer_renders_a_document_inside_the_root`) | El hijo real —pid distinto del de la prueba— renderiza el documento y las tiradas de texto conservan métricas de fuentes de verdad. |
| Documento fuera de la raíz, dentro del `--root` | `the_kernel_refuses_a_document_outside_the_sandbox_root` | `document_not_found` con el mensaje del kernel: `fixture: cannot read <ruta>: Permission denied (os error 13)`. No es el `forbidden_path` de la aplicación: la política de la aplicación decía sí. En la CLI, `outline` termina con código **1** y ese mismo mensaje en stderr. |
| Archivo fuera de la raíz que el documento pide | `the_kernel_refuses_the_file_outside_the_root_that_the_document_asks_for` | El mapa resuelve `/secret.png` a `../outside/secret.png`; el rechazo se registra en `network.failures` con el mismo `Permission denied (os error 13)`, `bytes_delivered` es 0 y la imagen no entrega bytes. |
| Sin la bandera | `without_the_flag_the_renderer_still_reads_what_the_root_allows` | El mismo hijo lee lo que el `--root` le deja: opt-in y reversible. |
| El maquetado no cambia | `the_sandboxed_renderer_lays_out_the_same_text_as_the_unsandboxed_one` | Las tiradas de `password-reset.html` son idénticas confinadas y sin confinar. |
| Falla cerrado | `the_sandbox_fails_closed_when_the_root_cannot_be_opened` | Raíz inexistente: `render-poc: sandbox: cannot resolve the sandbox root …: No such file or directory (os error 2)`, **código de salida 3**, antes de leer nada. El 3 es distinto del 1 de ejecución y del 2 de uso. |
| Un socket confinado no se crea | `the_sandboxed_probe_cannot_create_a_socket` (`render-poc socket-probe --sandbox-root <dir> 127.0.0.1 <puerto>` contra un listener del test) | El filtro seccomp se instaló de verdad en esta máquina (kernel `7.2.15-4-omarchy`) y el kernel responde al `socket` del hijo: `Address family not supported by protocol (os error 97)` (`EAFNOSUPPORT`), `connected: false` en la línea JSON y **cero conexiones** en el listener. |
| Sin la bandera la conexión sale | `without_the_flag_the_probe_connects_to_the_listener` | El mismo `socket-probe` sin `--sandbox-root` conecta: `connected: true`, `peer: 127.0.0.1:<puerto>` y el listener acepta la conexión. Opt-in y reversible. |
| Un documento `http://` no abre conexión | `the_sandboxed_renderer_makes_no_connection_for_a_http_image` | Sesión `ipc` confinada con una imagen `http://127.0.0.1:<puerto>/image.png`: `available: false` con `remote-blocked`, `bytes_delivered` 0 y **cero conexiones** en el listener. La política de la aplicación lo bloquea antes del syscall; el filtro seccomp es la segunda capa, demostrada por el sondeo de la fila anterior. |
| El renderizador confinado sigue sirviendo | las cuatro pruebas de renderizado confinado (`the_sandboxed_renderer_renders_a_document_inside_the_root`, `the_sandboxed_renderer_lays_out_the_same_text_as_the_unsandboxed_one`, `initialize_declares_the_sandbox_status`, `the_cli_applies_the_sandbox_before_reading_the_document`) | Con el filtro de red instalado, el hijo renderiza, maqueta igual que sin confinar y contesta `initialize` con `network_active: true` y `network_mechanism: "seccomp"`: el filtro no le quitó nada que usara. |

La denegación del kernel puede verse a mano, sin pruebas:

```sh
scratch=$(mktemp -d); mkdir -p "$scratch/doc"
printf '<!doctype html><html><body><p>fuera</p></body></html>' > "$scratch/outside.html"
render-poc outline --sandbox-root "$scratch/doc" "$scratch/outside.html"   # código 1, Permission denied
render-poc outline --sandbox-root "$scratch/no-existe" fixtures/newsletter.html  # código 3
```

La denegación de red, a mano: un listener propio y el sondeo contra él:

```sh
python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.listen(1)'
render-poc socket-probe --sandbox-root "$scratch/doc" 127.0.0.1 <puerto>
# {"connected":false,"error":"Address family not supported by protocol (os error 97)",…}
render-poc socket-probe 127.0.0.1 <puerto>
# {"connected":true,"peer":"127.0.0.1:<puerto>",…}: sin la bandera, sale
```

**Evidencia de fallo deliberado** —cada límite, demostrado rompiéndolo—:

- Sin `apply_network` (el filtro de red no se instala):
  `the_sandboxed_probe_cannot_create_a_socket` falla porque el hijo confinado
  **conecta** —`connected: true`— y el listener recibe la conexión; falla
  también `initialize_declares_the_sandbox_status`, porque la declaración deja
  de decir `network_active: true`. Sin la bandera no cambia nada:
  `without_the_flag_the_probe_connects_to_the_listener` sigue en verde, porque
  mide el comportamiento de siempre.
- Sin `restrict_self` (el ruleset se crea pero el proceso no se restringe):
  `the_kernel_refuses_a_document_outside_the_sandbox_root` falla porque
  `load_document` **tiene éxito** y devuelve el documento; fallan también
  `the_kernel_refuses_the_file_outside_the_root_that_the_document_asks_for` y la
  parte de rechazo de `the_cli_applies_the_sandbox_before_reading_the_document`.
- Sin la regla de la raíz (el ruleset se restringe pero la raíz no recibe
  acceso): `the_sandboxed_renderer_renders_a_document_inside_the_root` falla con
  `document_not_found: fixture: cannot read …/inside.html: Permission denied
  (os error 13)`, y fallan igualmente
  `the_sandboxed_renderer_lays_out_the_same_text_as_the_unsandboxed_one` y la
  parte de éxito de la prueba de la CLI. Las pruebas distinguen el límite real
  de un confinamiento que solo existe en la declaración.

**Cómo lo detecta el cliente Go**: el renderizador declara su estado en
`initialize` en `features.sandbox` —`supported` (la ABI del kernel),
`mechanism` (`"landlock"`), `abi` y, si la bandera viajó, `active`, la `root`
canónica y la mitad de red: `network_active` y `network_mechanism`
(`"seccomp"`)—. Como el cliente no puede saber si el binario soporta la bandera
antes de arrancarlo, sondea en dos fases (`client.go::ensure`): arranca sin la
bandera, lee la declaración; si el renderizador declara soporte, lo vuelve a
arrancar con `--sandbox-root` y **exige** que la sesión confirmada diga
`active: true` con la raíz canónica coincidente **y** `network_active: true`;
sin la mitad de red confirmada descarta la sesión con «the renderer did not
confirm the network part of the sandbox (seccomp)». `Client.Sandbox()` informa lo
confirmado —`Requested`, `Supported`, `Mechanism`, `ABIVersion`, `Active`,
`Root`, `NetworkActive`, `NetworkMechanism`— y, cuando no hay confinamiento,
`Unavailable` dice por qué, igual que
`Isolation.Unavailable`. Si el renderizador no declara el mecanismo, el cliente
no sirve el documento sin confinamiento: devuelve un `ErrUnavailable` con
«cannot apply the requested sandbox» y el llamador cae a su fallback
documentado (el texto plano). Si el renderizador acepta la bandera pero no
confirma una de las dos mitades, el cliente descarta la sesión por el mismo
camino.
Pruebas: `sandbox_test.go` con el doble —la bandera viaja de verdad: el
registro del hijo la captura en su línea de órdenes; sin ella el cliente no
sirve documentos; sin `SandboxRoot` todo queda como hoy; y un doble que
confina archivos pero no declara la mitad de red (`nonetwork`) no es servible
(`TestTheClientRefusesToRenderWhenTheNetworkHalfIsNotConfirmed`)— y
`sandbox_live_test.go`
con el renderizador real: dentro se renderiza con `NetworkActive: true`; fuera
el kernel lo deniega con
`Permission denied`; la imagen fuera de la raíz no entrega bytes mientras la de
dentro sí.

#### 5.3.2. Windows: AppContainer, pendiente

Ejecutar el hijo dentro de un AppContainer creado con
`CreateAppContainerProfile`, con una capacidad de acceso de solo lectura al
directorio temporal del documento y ninguna capacidad de red, pasando el token
con `PROC_THREAD_ATTRIBUTE_SECURITY_CAPABILITIES` en un `STARTUPINFOEX`. Nada
de eso está en `std` ni en `os/exec`: `os/exec` no puede crear un proceso con
`SECURITY_CAPABILITIES` —el `SysProcAttr` de Windows solo tiene `Token`,
`HideWindow` y similares—, así que fingirlo sería peor que decirlo. Exige FFI a
`userenv`/`kernel32` —declaraciones `extern "system"` como las de `src/job.rs` y
`src/stdio_channel.rs`, o la dependencia nueva `windows-sys`—. La parte de Job
Object ya está hecha y medida en §5.1. Cuando llegue, el camino del cliente ya
está preparado: el renderizador de Windows declarará `supported: false` en
`features.sandbox` y el cliente seguirá fallando cerrado en vez de renderizar
sin confinamiento.

#### 5.3.3. Lo que queda de D.10

`D.10` sigue en `[~]`: un archivo fuera del directorio autorizado ya falla
**dentro** del proceso renderizador en Linux —lo emite el kernel— y una
conexión saliente confinada también: el filtro seccomp del sandbox responde
`EAFNOSUPPORT` al `socket` (`the_sandboxed_probe_cannot_create_a_socket`),
aunque la política de la aplicación ya hubiera bloqueado el intento (D.9).
Falta AppContainer en Windows (§5.3.2): allí sigue sin haber confinamiento de
archivos ni de red, y la defensa es la ausencia de código. En una
plataforma sin Job Objects el cliente Go lo declara en `Isolation.Unavailable`
—lo declara, no lo simula—, así que allí el hijo no tiene techo de memoria ni
queda atado a la vida del cliente; el PoC de Rust devuelve
`ErrorKind::Unsupported` por el mismo camino.

Estas afirmaciones valen para los dos clientes: el del PoC de Rust
(`mailrail-renderer-poc/src/ipc_client.rs` y `src/job.rs`) y el Go que usa
Mailrail (`internal/renderclient`). El cliente Go limpia el entorno en
`client.go::command`, crea el Job Object en `process_windows.go` y lo asigna en
`ensure`, sondea el sandbox en `ensure` y lo informa en `Client.Sandbox()`
(`sandbox.go`), con las pruebas de `isolation_test.go`,
`isolation_windows_test.go`, `sandbox_test.go` y `sandbox_live_test.go`.

## 6. Lo que no está cubierto

- Servo ejecuta JavaScript y descarga recursos: ninguna afirmación de este
  documento aplica al backend `servo`, que es experimental y no de producción.
- No hay presupuesto de tiempo por documento (§3, fila de límites).
- El confinamiento de sistema operativo es opt-in y parcial: el Job Object
  (Windows) limita memoria y vida del proceso, `--sandbox-root` (Linux) cierra
  el sistema de archivos con Landlock y la red con seccomp, y no cubre
  Windows (§5.3).
  Sin la bandera, la defensa es la ausencia de código peligroso, no el
  confinamiento: el proceso sigue leyendo lo que el usuario pueda leer y
  abriendo sockets (§5.2).
- El entorno del padre se descarta en los dos clientes (§5.1): el del PoC de Rust
  lo vacía del todo y el Go deja solo la lista blanca `rendererEnvironmentKeys`.
- La validación de redirecciones no existe como mecanismo; la propiedad es que
  no hay cliente que las produzca (§4).
