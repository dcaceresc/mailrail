# Quiet terminal workspace
Refine the workspace chrome and connection entry points without adding multi-account storage.
Feature follow-up to `odd/tasks/workspace-cache-focus.md`.

## Specs

- S1: “que diga layou 1 focus messages quitalo debe aparecer el nombre de la aplicacion , los controles abajo tambien quitalos lo que debe aparecer es un icono de help que sea abrirar con ? y mostrara los mensajes”
- S2: “si existe una cuenta ya existe un acuenta en session no debe mostrar el modal de conectar debe conectar inmediato”
- S3: “si el usuario quiero conectar otra cuenta debe hacer un control para conectar otra cuenta”

## Tasks

- T1 [S1] Simplify workspace chrome and move shortcuts to Help. Route: parent. Commit: pending.
- T2 [S2–S3] Restore saved Gmail at launch without a connect prompt and add explicit account selection. Route: parent. Commit: pending (earlier staged changes preserved).
- T3 [S2–S3] Independent OAuth review. Blocked: verifier credentials and local review binary unavailable.

## Log

- T1: observed missing help and visible layout/focus shortcuts before the change; TUI tests now verify the quiet header and help overlay.
- T2: observed missing automatic restore and the old OAuth prompt, then verified startup restore, missing-session modal, explicit account dialog and unchanged CLI OAuth prompt using synthetic tests. Go suite, vet and CLI checks passed. Go race detector passed in TUI and Google auth; visually inspected workspace, Help and account connection captures. CLI output/status matched HEAD for help and missing-client behavior. No real Gmail account used. Independent OAuth review remains blocked.

- L1: “que diga layou 1 focus messages quitalo debe aparecer el nombre de la aplicacion , los controles abajo tambien quitalos lo que debe aparecer es un icono de help que sea abrirar con ? y mostrara los mensajes tambien si existe una cuenta ya existe un acuenta en session no debe mostrar el modal de conectar debe conectar inmediato y si el usuario quiero conectar otra cuenta debe hacer un control para conectar otra cuenta”
