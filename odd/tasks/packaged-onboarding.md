# Package Google OAuth and simplify onboarding
Scope: default TUI Google onboarding, existing read-only Gmail behavior retained.

## Specs
- S1: “es la aplicacion la que debe tener el json”
- S2: “la aplicacion debe mejora la intefaz haz una interfaz amigable para el usuario”

## Tasks
- T1 [S1–S2] — Load build-provisioned OAuth configuration without asking for a file in the TUI; make Connect Gmail the primary action and provide clear configured, missing-config, waiting, and recovery states. Route: worker and independent verification. Status: verified offline; native review pending a bounded candidate. Commit: pending initial repository boundary.
- T2 [S1] — Validate a build provisioned with an organization-approved Google Desktop client. Status: blocked on an approved Desktop client and user consent. Commit: not applicable.

## Log
- L1: es la aplicacion la que debe tener el json la aplicacion debe mejora la intefaz haz una interfaz amigable para el usuario
- L2: Do not invent, read, or commit real OAuth credentials or edit the existing Git index; user-facing TUI remains real, not demo. Keep token persistence solely in the system keyring.
- L3: Independent embed tests passed for missing, malformed and synthetic configuration. Compact setup was reverified offline; shortened the fallback instruction after a narrow rendering probe. Full suite, vet and CLI checks passed. Native assessment could not evaluate the untracked, unborn worktree. No real OAuth client, screenshot, live sign-in, or commit.
