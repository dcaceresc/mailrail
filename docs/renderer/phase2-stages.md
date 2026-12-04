# Fase 2 — Subetapas y orden de ejecución

Cada etapa del plan se descompone en subetapas numeradas, en orden de ejecución. Una subetapa solo se marca hecha cuando existe evidencia observable: un commit, una prueba que pasa o una medición registrada. Lo pendiente se nombra, no se disimula.

Leyenda: **[x]** hecho y verificado · **[~]** parcial, con la parte que falta dicha · **[ ]** pendiente.

---

## Etapa A — Compatibilidad y diagnóstico · completa

| # | Subetapa | Estado | Evidencia |
| --- | --- | --- | --- |
| A.1 | Condiciones de comparación equivalentes (mismo HTML, mismo destino de recursos, JS apagado en la referencia) | [x] | `results/blitz` y `results/chromium`, 18 pares, docs/renderer/visual-fidelity.md |
| A.2 | Cuatro variantes del boletín (bloqueadas, locales, marcadores, sin imágenes) | [x] | `fixtures/variants/`, prueba de identidad byte a byte |
| A.3 | Investigación de la fila social y de las tablas anidadas | [x] | la fila estaba bajo el viewport; documentado en visual-fidelity.md |
| A.4 | Política propia de marcadores para imágenes bloqueadas | [x] | `src/markers.rs`, `--blocked-images` |
| A.5 | Corpus ampliado con casos sintéticos etiquetados | [x] | 8 fixtures nuevos + `fixtures/README.md` |
| A.6 | Compilación de Blitz para Windows | [x] | commit `0081824`, `docs/renderer/platform-compatibility.md` |
| A.7 | Enlace y ejecución en Windows | [x] | toolchain GNU, 145 pruebas, mil renders con memoria real |

## Etapa B — Estabilización del renderizador · completa

| # | Subetapa | Estado | Evidencia |
| --- | --- | --- | --- |
| B.1 | Canal privado para el protocolo y diagnósticos en `stderr` | [x] | `stdio_channel.rs`, 13 frames sin contaminación |
| B.2 | Protocolo versionado con identificadores y payloads binarios | [x] | `docs/renderer/ipc-protocol.md` |
| B.3 | Ciclo de vida: persistencia, reutilización, inactividad, reinicio | [x] | cierre por inactividad a 254 ms |
| B.4 | Serialización de pintura y cancelación de solicitudes obsoletas | [x] | cancelación en 5,9 µs |
| B.5 | Validación de geometría derivada | [x] | pruebas de `internal/renderclient` |
| B.6 | Estabilidad: 1.000 renders en un proceso | [x] | crecimiento 3,5 MB, sin pánicos |

## Etapa C — Visor experimental · en curso

| # | Subetapa | Estado | Evidencia |
| --- | --- | --- | --- |
| C.1 | Cliente Go del protocolo con validación de todo lo recibido | [x] | `internal/renderclient`, 83 pruebas |
| C.2 | Texto nativo con color, negrita y cursiva | [x] | commits `723b3c0`, `8e939b2` |
| C.3 | Scroll y redimensionado con espera | [x] | `cmd/render-viewer/model.go` |
| C.4 | Enlaces: foco por teclado y confirmación antes de abrir | [x] | pruebas del modelo |
| C.5 | Imágenes SIXEL en modo híbrido, con limpieza | [x] | commits `a1d3f79` y verificación en Windows Terminal 1.25.3131.0 (ver C.10); captura en `foot` |
| C.6 | Bytes por imagen y escalado a la caja | [x] bytes · [~] escalado: en Windows no hay tamaño de celda | commit `b81f2e6` |
| C.7 | Modo visual con capa de interacción y `hit_test` | [x] | commit `243175b`, revisión aprobada |
| C.8 | Comparación medida de los dos modos | [x] | tabla en docs/renderer/interactive-viewer.md |
| C.9 | Tamaño de celda del terminal en Windows | [~] | Dos consultas en orden explícito, y la línea de estado dice cuál respondió. Primero el área de cliente de la ventana entre la rejilla de celdas (`GetClientRect` + `GetConsoleScreenBufferInfo`, commit `bb13dbe`); después, si esa no da nada, el tamaño de fuente que la consola declara para su salida (`GetCurrentConsoleFontEx`, `dwFontSize`, este cambio). Una cifra solo se informa como conocida si es plausible —ancho 4–40 px y alto 8–80, límites inclusivos— y viene con su procedencia: `cell WxH px (GetClientRect and GetConsoleScreenBufferInfo)` o `cell WxH px (GetCurrentConsoleFontEx dwFontSize)`; si ninguna responde, `no cell metrics: 1:1 css px`. **Medido en esta máquina, en una ventana real de Windows Terminal 1.25.3131.0 y en una consola propia (`CREATE_NEW_CONSOLE`): la medida sigue sin obtenerse.** Las dos son pseudoconsolas —clase `PseudoConsoleWindow`, `GetClientRect` 0×0, rejilla 120×40 y 120×30— y ahí `GetCurrentConsoleFontEx` responde `ok=1`, `err=0`, `struct_size=84`, cara `Consolas` y `dwFontSize=0×22`: alto 22 px y **ancho cero**. Un ancho de cero no es una celda, así que el visor escribe `no cell metrics: 1:1 css px` y no rellena la mitad que falta con una suposición |
| **C.10** | **Verificar SIXEL y OSC 8 en Windows Terminal** | [~] | **SIXEL cerrado en Windows Terminal 1.25.3131.0, con la detección arreglada**: `sixelEnvironment` reconoce `WT_SESSION`, con casos de tabla en `graphics_test.go` (presente → sixel; ausente y sin otra declaración, incluso con `WT_PROFILE_ID` y `TERM_PROGRAM`, → marcadores). Una ventana creada con `wt.exe` recibe del terminal `WT_SESSION=03266355-bb75-4942-9322-b74b78f2f9fc` y `WT_PROFILE_ID={fa0cbd47-…}`, y con `-graphics=auto` la barra de estado dice `1 sixel · per-image bytes · no cell metrics: 1:1 css px`; con el mismo entorno y el mismo fixture, `-snapshot` escribía `graphics: placeholders (no graphics support detected)` antes del cambio. Captura `PrintWindow` de la ventana de 1309×910: 2173 px `0,255,0` (registro `#30`), 2214 px `0,255,255` (`#35`) y 2214 px `255,0,255` (`#185`), en una caja de 163×41 px en (43,115); con `-graphics=none`, misma ventana y mismo fixture, 0 px de esos tres colores. **OSC 8 emitido**: cada enlace va dentro de `ESC ] 8 ; ; <url> ST` … `ESC ] 8 ; ; ST` con su color y subrayado, y el `ESC[7m` del foco dentro de la misma secuencia; el destino se valida con la regla de apertura más el rechazo de C0, DEL, C1, espacios y barra invertida. Sobre `multi-line-links.html` el frame pasa de 1.624 a 2.342 bytes, con 13 aperturas y 13 cierres y el mismo texto visible: en Windows Terminal 1.25.3131.0 el cuerpo de la ventana sale **idéntico píxel a píxel** antes y después del cambio, y la URL no aparece en pantalla. Falta el clic humano, que ningún recuento de bytes ni captura demuestra |
| C.11 | Selección de texto y portapapeles | [x] | commit `4244730`: selección anclada al documento, copia por OSC 52 con tope y saneamiento |
| C.12 | Ratón en modo híbrido | [x] | commit `4244730`: clic con confirmación y rueda, compartido con el modo visual |
| C.13 | Kitty Graphics Protocol | [−] fuera de alcance por decisión del usuario | código en `4dc193b`; no se requiere ni se mantiene como objetivo. SIXEL es el protocolo soportado |

## Etapa D — Seguridad y portabilidad · parcial

| # | Subetapa | Estado | Evidencia |
| --- | --- | --- | --- |
| D.1 | JavaScript bloqueado, con fixture diferencial | [x] | `js-control.html`: Blitz verde, Servo rojo |
| D.2 | Recursos remotos bloqueados y registrados | [x] | `BlockingNetProvider`, 9 imágenes rechazadas |
| D.3 | `cid:` resuelto sin red | [x] | `cid-image.eml` |
| D.4 | Saneamiento de secuencias de terminal | [x] | controles rechazados en el cliente y en el visor |
| D.5 | Límites de tamaño y presupuesto de imagen | [x] | 1 MiB por imagen, 64 KiB de respuesta |
| **D.6** | **Manejadores de eventos, iframes, formularios y descargas** | [x] | `tests/security.rs`: los tres marcadores siguen verdes y borrar los manejadores deja un ráster byte a byte idéntico (la prueba comprueba antes que el fixture declara los tres atributos); iframe, formulario, meta refresh, descarga, `object` y `embed` no generan ninguna solicitud, y cada URL se verifica presente en el fixture antes de afirmar su ausencia |
| **D.7** | **Recursos pedidos por CSS (`url()`, `@import`, fuentes)** | [x] | `css_resources_are_refused_and_a_data_uri_is_delivered`: `<link>`, `@import` y los dos `background-image` remotos registrados y rechazados; el `data:` local entregado y pintado. `@font-face` no se pide nunca en Blitz 0.2: la prueba fija esa ausencia |
| **D.8** | **Restricciones de `file://` y redes privadas** | [x] | `local_files_and_private_network_targets_are_refused_and_recorded`: 11 direcciones (archivos, loopback, 10/8, 192.168/16, 172.16/12, IPv6) registradas, 0 bytes y motivo por imagen |
| **D.9** | **Validación de redirecciones HTTP** | [~] | no hay cliente HTTP: `a_live_local_listener_receives_no_connection` (0 conexiones) y `the_dependency_graph_has_no_http_client`. Una redirección no se valida porque no puede ocurrir; se reabre si se añade cliente |
| **D.10** | **Aislamiento del proceso renderizador** | [~] | primer paso aplicado y medido en los dos clientes, `docs/renderer/security-validation.md` §5: el hijo no hereda el entorno —en el PoC de Rust, 0 variables de las 117 del padre (`the_child_cannot_see_the_parent_environment`); en el cliente Go, 4 de las 92, la lista blanca `rendererEnvironmentKeys` (`TestSpawnedRendererGetsOnlyTheAllowlistedEnvironment`)— y en Windows vive en un Job Object con techo de 512 MiB de memoria comprometida y kill-on-close, con los límites y el censo consultados al trabajo (`the_memory_cap_is_enforced_or_declared_unenforceable`, `closing_the_job_kills_a_renderer_that_never_got_shutdown`: muere en 20 ms sin `shutdown`; en el cliente Go `TestTheChildIsAssignedToAJobObject` y `TestTheMemoryCapKillsARendererThatExceedsIt`). Así no sobrevive al cliente: 1,2 ms en el PoC y 0–1 ms con el cliente Go (`a_child_does_not_survive_the_client_process`, `TestTheChildDoesNotSurviveTheClientProcess`). **En Linux, el confinamiento de archivos está aplicado por el renderizador**: `--sandbox-root` aplica un ruleset de Landlock —ABI 10 en esta máquina, kernel `7.2.15-4-omarchy`— antes de leer el documento, y el kernel deniega un documento y un recurso fuera de la raíz con su error observado, `Permission denied (os error 13)` (`tests/sandbox.rs::the_kernel_refuses_a_document_outside_the_sandbox_root`, `the_kernel_refuses_the_file_outside_the_root_that_the_document_asks_for`, `the_sandbox_fails_closed_when_the_root_cannot_be_opened` con el código de salida 3; sin la bandera, `the_renderer_reads_any_file_the_process_can_read` y `without_the_flag_the_renderer_still_reads_what_the_root_allows` siguen midiendo la conducta sin confinar). **La mitad de red también está aplicada en Linux**: la misma bandera instala, después de `restrict_self`, un filtro seccomp BPF clásico que deniega la creación de sockets con `EAFNOSUPPORT` (os error 97) y las llamadas de conexión con `EACCES`, y el proceso termina con el código 3 si el filtro no se puede instalar; un `socket` real dentro del hijo confinado responde `Address family not supported by protocol (os error 97)` y el listener del test recibe cero conexiones (`tests/sandbox.rs::the_sandboxed_probe_cannot_create_a_socket`, `without_the_flag_the_probe_connects_to_the_listener` como fallo deliberado y control sin bandera, `the_sandboxed_renderer_makes_no_connection_for_a_http_image`; el cliente Go exige `network_active` además de `active` y lo declara en `Client.Sandbox()` con `NetworkActive`/`NetworkMechanism` (`TestTheClientRefusesToRenderWhenTheNetworkHalfIsNotConfirmed`, `TestLiveSandboxedRendererRendersADocumentInsideTheRoot`)). El cliente Go la pasa cuando el renderizador declara soporte en `features.sandbox`, exige la confirmación de `active` y la informa en `Client.Sandbox()` (`TestTheClientPassesTheSandboxFlagWhenTheRendererAdvertisesIt`, `TestTheClientRefusesToRenderUnsandboxedWhenTheRendererCannotSandbox`, `TestLiveSandboxedRendererRefusesADocumentOutsideTheSandboxRoot`). Pendiente AppContainer (Windows); sin la bandera, y en plataformas sin Job Objects, el cliente Go lo declara en `Isolation.Unavailable` |
| D.11 | Pruebas con servidor HTTP local controlado | [~] | existe para comparación; falta para seguridad |
| D.12 | Validación en Linux | [x] | suites y ejecución real |
| D.13 | Validación en Windows | [~] | renderizador y visor funcionan; sin terminal gráfico |

## Etapa E — Decisión arquitectónica · no empezada

| # | Subetapa | Estado | Evidencia |
| --- | --- | --- | --- |
| E.1 | Revisar los requisitos obligatorios de la sección 12.1 uno por uno | [x] | `docs/renderer/requirements-compliance.md`: 10 cumplen, 2 en parte (seguridad en Windows, integración real) y 1 no cumple (imágenes remotas) |
| E.2 | Cerrar la comparación de modos (5.3) con las filas que faltan | [x] | tabla completa en `phase2-plan.md` §5.3; lo no medido dice `sin medir` y qué haría falta |
| E.3 | Contraste con los presupuestos de la sección 8.3 | [~] | motor medido en release y dentro de presupuesto (`benchmark-results.md`); §8.4 sin medir porque el visor no está en `main.go` |
| E.4 | Puntuación ponderada con evidencias | [x] | 8,5/10 en `architecture-decision.md`; las notas parciales están marcadas |
| E.5 | `docs/renderer/architecture-decision.md` y decisión final | [x] | Blitz adoptado con tres condiciones abiertas |

## Entregables documentales

| Documento | Estado |
| --- | --- |
| `docs/renderer/phase2-plan.md` | [x] |
| `docs/renderer/visual-fidelity.md` | [x] |
| `docs/renderer/ipc-protocol.md` | [x] |
| `docs/renderer/interactive-viewer.md` | [x] |
| `docs/renderer/platform-compatibility.md` | [x] |
| `docs/renderer/benchmark-results.md` | [x] | motor medido en release; §8.4 se completará al integrar el visor |
| `docs/renderer/security-validation.md` | [x] |
| `results/servo/` y `results/litehtml/` reproducibles | [−] | Servo descartado y litehtml suspendido; no se reproducen, y las referencias históricas quedan en `testdata/renderer/reference/` |

---

## Orden inmediato

1. **C.9** — tamaño de celda en Windows.
2. **C.10** — el clic humano sobre un enlace: SIXEL ya está cerrado, y OSC 8 ya se emite, lo consume Windows Terminal y deja el texto visible idéntico; falta que una persona pulse el enlace.
3. **D.10** — cerrar lo que queda del aislamiento del proceso renderizador: la mitad de Linux está hecha —el entorno limpio, el hijo atado a la vida del cliente, el confinamiento de archivos con Landlock y el de red con seccomp (`--sandbox-root`, medido en `tests/sandbox.rs` y en el cliente Go con `Client.Sandbox()`), según §5.1 y §5.3.1 de `docs/renderer/security-validation.md`—. Falta AppContainer en Windows (`os/exec` no puede crear un proceso con `SECURITY_CAPABILITIES`). D.6, D.7 y D.8 quedan cerrados con la evidencia de ese documento; D.9 sigue en `[~]` porque sin cliente HTTP no hay redirección que validar: la prueba solo demuestra que no sale ninguna conexión.
4. **C.11 y C.12** — selección de texto y ratón, con la geometría ya disponible.
5. **E.1 a E.5** — decisión arquitectónica, más los documentos que faltan.

## Pendiente en la máquina Windows

Todo lo que sigue requiere ejecutarse en Windows: no se puede verificar desde Linux, y escribirlo a ciegas sería peor que dejarlo anotado.

| # | Tarea | Por qué necesita Windows |
| --- | --- | --- |
| C.9b | Verificar la medida de celda en una consola real | Ya ejecutado en Windows por las dos rutas honestas: el área de cliente (`GetClientRect` 0×0) y el tamaño de fuente (`GetCurrentConsoleFontEx` responde `dwFontSize=0×22`, ancho cero), en una ventana de Windows Terminal 1.25.3131.0 y en una consola propia. Las dos son `PseudoConsoleWindow`, de modo que la medida no se obtiene y C.9 sigue en `[~]` |
| C.10 | SIXEL y OSC 8 en Windows Terminal | SIXEL cerrado con `-graphics=auto` y detección por `WT_SESSION` (barra de estado y recuento de píxeles medidos). OSC 8 emitido y comprobado: el frame lleva 13 aperturas y 13 cierres sobre cuatro enlaces y el cuerpo de la ventana es idéntico píxel a píxel antes y después; falta el clic humano |
| D.10c bis | AppContainer para confinar archivos | Necesita `CreateAppContainerProfile` y lanzar con `PROC_THREAD_ATTRIBUTE_SECURITY_CAPABILITIES`; `os/exec` no lo permite, y una comprobación de compilación no prueba que confine |
| D.10e | Confirmar el Job Object en Windows real | Las pruebas de aislamiento de Windows solo se han compilado aquí; ejecutarlas es lo que falta |

Al llegar a la máquina Windows: ejecutar primero estas cuatro, y registrar el resultado en `platform-compatibility.md` antes de dar por cerrada la etapa D.
