# Persistent Mailrail mail profile
Create an installation-level `profile/` directory for synchronized Gmail Inbox mail.
Keep mail encrypted per account and leave OAuth session storage in the OS keyring.

## Specs

- S1: “quiero que haga lo mismo que thunderbird creara en la carpeta de instalcion de mailrail un profile con el perfil y guardaras en disco los correos sincronizados”
- S2: “cada vez que salgo hago control c se pierden todos los correos”
- S3: “para no tener que cargalos todas las veces sino solo una vez”
- S4: “lo que no esta funcionando es lo de guardar los correos si estan cargando 200 loaded y hago control c y vuelvo a entrar se vuelven a cargar de nuevos los mismos”

## Tasks

- T6 [S4] Manual sync must not open the connection dialog; space Gmail reads and retry transient 429/5xx failures. Route: parent. Commit: pending.
- T7 [S4] Incremental history sync and per-message verification on open. Route: parent. Commit: pending.
- T8 [S4] Independent verification of history sync and per-message refresh. Pending.
- T9 [S4] Completion notice and multi-account support (per-account keyring sessions, account list, selection). Route: parent. Commit: pending.

- T1 [S1–S2] Add account-isolated encrypted local storage and installation path. Route: parent fallback. Commit: pending (earlier staged work preserved).
- T2 [S1–S3] Restore synchronized Inbox headers and bodies, fetch only missing content, and surface disk sync status. Route: parent. Commit: pending (earlier staged work preserved).
- T3 [S1–S2] Independent security review. Native assessment blocked by the missing package-local review binary.
- T4 [S4] Check interrupted synchronization and write message bodies by page; show what was restored. Route: parent. Commit: pending.
- T5 [S4] Independent verification of retry account safety. Findings: pane preservation and overlap protection met; preview could read a body when identity stayed empty. Fixed and covered by `TestRetryPreviewRequiresNonemptyIdentity`.

## Log

- T8: an interrupted full walk saved no history mark, so every restart re-listed the Inbox. The mark is now stored before the walk; a regression cuts the walk on its second page and confirms the next run uses `history.list` with no extra Inbox listing. Incremental sync also fills bodies missing from already-known messages without relisting them.
- T7: mocked Gmail showed a second run using `history.list` with the stored history ID, no Inbox relisting, and exactly one metadata plus one body read for the new message. Deleting a message removed it from the visible list. Opening a message refreshes only that message.

- T1: profile path, AES-GCM disk persistence, account isolation, damaged body rejection, missing-key rejection, and Git ignore checks passed.
- T4: reproduced cancellation at the second Gmail page (1 header GET, 0 body GETs). Bodies now persist before the next page. On restart the mock restored the first message and made no duplicate metadata or body GET. TUI distinguishes restored headers and bodies on disk. All Go, vet, CLI, and targeted race checks passed. No local profile contents were opened.
- T2: fake Gmail restart restored headers and bodies, reconciled IDs without re-downloading unchanged mail, and kept prior headers on synthetic provider failure. TUI progress, full Go suite, vet, public CLI checks, and `go test -race ./internal/mailprofile ./internal/googleauth ./internal/tui -count=1` passed. No live mailbox or installed profile used. Independent review blocked by missing local binary and verifier credentials.

- L1: “quiero que haga lo mismo que thunderbird creara en la carpeta de instalcion de mailrail un profile con el perfil y guardaras en disco los correos sincronizados”
- L3: “porque siempre muestra 1750? ahora cuando hay error aprieto r y aparece Load stopped · 1750 loaded · 1067/1075 bodies on disk · Account not verified · Disk sync incomplete y me borra la sesion y tengo que volver a logear”
- L2: “ahora si se ve el nombre y la cuenta lo que no esta funcionando es lo de guardar los correos si estan cargando 200 loaded y hago control c y vuelvo a entrar se vuelven a cargar de nuevos los mismos”
