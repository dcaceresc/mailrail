# Terminal-only mail reader
Continue the inbox design in the terminal without a web server or browser.
Use `design/thunderbird-reader/01-desktop-inbox.html` only as a visual reference.

## Specs

- S1: “no quiero tener una aplicacion web para eso ocupo thunderbird lo que quiero es que sea full por terminal necesito que verifiques si a nivel de terminal es factible implementar lo mismo que hiciste en web pero en la terminal”
- S2: “haz la recomanecacion lo de web eliminalo”
- S3: “me gustan las 3 implementalas pero da la opcion de cambiar de distribucion de paneles la distribucion por defecto sera la 2, pero hay que hacer cambios no debe aparecer el message id debe aparecer como lo hace thunderbird que aparezca el nomnbre del que envia espacio correo entre <> a la esquina la hora  y abajo el Subject y si es muy largo 3 puntos”

## Tasks

- T1 [S1–S2] Remove the browser entry point, loopback server and packaged browser assets. Keep the design artifact as a reference. Route: parent. Commit: pending.
- T2 [S1–S3] Add terminal-only styled message layout and current-page filter; keep three layouts and the default stacked view. Route: parent fallback. Commit: pending (preserve previous staged work).
- T3 [S1–S2] Independent security verification. Route: native assessment and independent verifier. Blocked: missing local review binary and provider credentials.

## Log

- L1: “haz la recomanecacion lo de web eliminalo”
- T1: observed `--web` advertised before deletion; terminal-only CLI rejects `--web` after deletion, and `bash check.sh` passes. The canvas remains a design artifact only.
- T2: targeted tests and complete Go suite passed; `go vet ./...`, `bash check.sh`, and `git diff --check` passed. Inspected final stacked and three-pane ANSI render captures using synthetic messages. No live Gmail access or Git commit. Independent security verification is blocked.
