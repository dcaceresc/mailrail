# Graphical inbox
Implement the approved Thunderbird-style Mailrail canvas as an optional local browser interface.
Reference: `design/thunderbird-reader/01-desktop-inbox.html`.
Superseded by `odd/tasks/terminal-only-reader.md`: the application web mode was removed; the canvas is a visual reference only.

## Specs

- S1: “perfecto me gusta mucho implementa la intefaz”
- S2: “deje un imagen en la carpeta de de design de la intefaz de thunderbird genera un html siguiendo su interfaz y presenta una propuesta para mejorar la intefaz , ademas le body debe mostrar le html como no como codigo sino como se ve en un correo o navegador con los estilos”
- S3: “me gustan las 3 implementalas pero da la opcion de cambiar de distribucion de paneles la distribucion por defecto sera la 2, pero hay que hacer cambios no debe aparecer el message id debe aparecer como lo hace thunderbird que aparezca el nomnbre del que envia espacio correo entre <> a la esquina la hora  y abajo el Subject y si es muy largo 3 puntos”

## Tasks

- T1 [S1–S2] Graphical body transport and isolated safe HTML rendering. Route: worker or parent fallback. Commit: pending.
- T2 [S1–S3] Approved graphical inbox, local transport, entry point and functional verification. Route: parent fallback. Commit: pending isolation from earlier staged dependencies.
- T3 [S1–S2] Independent security verification. Route: independent verifier and native assessment. Commit: none; blocked on tooling.

## Log

- L1: “perfecto me gusta mucho implementa la intefaz”
- T1 verified with synthetic Gmail alternatives and loopback HTML isolation tests. T2: Go suite, vet, public CLI, CLI differential and real loopback Chrome smoke with synthetic data passed; screenshot inspected. No live account tested. Independent verifier unavailable without provider credentials; native assessment reports a missing package-local binary. No commit made because this work shares dependencies with earlier staged changes.
