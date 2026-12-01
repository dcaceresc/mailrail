# Terminal inbox: live preview and background loading
Improve the terminal-only Gmail Inbox. No web UI or additional provider integrations.
Reference: `design/thunderbird-inbox/example.png` (read locally; do not commit the reference image).

## Specs

- S1: “haya una separacion entre el correo ahora el selector solo esta en el nomnre cuando se deberia marcar todo”
- S2: “si el usuario no tenga que hacer enter para visualizar el cuerpo, con estar seleccionado el correo deberia visualizar de inmediato el cuerpo”
- S3: “porque solo se ven 25? se deberian cargar todos los correos que existen pero por debajo thunderbird muestra la cantidad que se estan cargando”
- S4: “no deberia decir gmail inbox sino mailrail y abajo deberia decir el tipo de inbox ej gmail, outlook, proton y como un dropdoiwn el nombre del correo ej GMAIL ↓ usuario@gmail.com”
- S5: “el lector de html no funciona correctamente no se ven bien los estilos no se si es posible obtener la misma visualizacion de web”

## Tasks

- T1 [S3–S4] Stream all Gmail Inbox pages, report progress, and read the connected account label. Route: provider unit + parent integration. Commit: pending.
- T2 [S1–S2,S4–S5] Improve terminal row layout, selected-body preview, provider menu, and supported HTML formatting. Route: parent fallback. Commit: pending (shared pre-existing staged work).
- T3 [S2–S3,S5] Independent risk verification. Blocked: missing verifier credentials and package-local review binary.

## Log

- T1: synthetic Gmail transport and Bubble Tea tests verified the account, two page tokens, updates before completion, and the bottom count; CLI Inbox unchanged.
- T2: full Go suite, go vet, public CLI checks, and a truecolor capture of the live preview and partial progress passed with synthetic mail. No live account was used. `go test -race ./internal/tui ./internal/googleauth -count=1` passed. Independent verification remains blocked.

- L1: “el lector de html no funciona correctamente no se ven bien los estilos no se si es posible obtener la misma visualizacion de web lo que si falta es que haya una separacion entre el correo ahora el selector solo esta en el nomnre cuando se deberia marcar todo en web si se veai bien tambien lo que habria que hacer es que si el usuario no tenga que hacer enter para visualizar el cuerpo, con estar seleccionado el correo deberia visualizar de inmediato el cuerpo tambien porque solo se ven 25? se deberian cargar todos los correos que existen pero por debajo thunderbird muestra la cantidad que se estan cargando en la imagen que te puse se ve que se estan cargando tambien no deberia decir gmail inbox sino mailrail y abajo deberia decir el tipo de inbox ej gmail, outlook, proton y como un dropdoiwn el nombre del correo ej GMAIL ↓ usuario@gmail.com”
