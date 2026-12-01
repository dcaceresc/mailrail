# Google Workspace login
Scope: Stage 1 read-only Gmail sign-in and operating system credential storage.

## Specs
- S1: “continua con el la implementacion de inicio de sesion”
- S2: “las credenciales guardalas como en sqlterm”

## Tasks
- T1 [S1–S2] — Implement explicit Google desktop sign-in with Gmail read-only validation and a SQLTerm-style system keyring. Route: worker and independent verification. Status: independently verified offline; native review and first commit pending. Commit: pending.
- T2 [S1] — Validate in an authorized Workspace account and the user's system keyring. Route: live smoke with user-only browser consent and Workspace OAuth client. Status: blocked on an approved Workspace client and user consent. Commit: not applicable.

## Log
- L1: continua con el la implementacion de inicio de sesion las credenciales guardalas como en sqlterm
- L2: Work in personal/mailrail only. The source umbrella has no baseline commit. Do not stage it or connect live accounts in automated checks.
- L3: Offline checks and independent recheck passed after rejecting malformed OAuth scope responses and removing keyring writes during inbox refresh. No live accounts or system credentials were used.
- L4: cree el repositorio https://github.com/dcaceresc/mailrail.git la cuenta ocupada para los commit es la misma de sqlterm y pulso
- L5: Initialized the standalone project repository and verified the SQLTerm/Pulso identity matches. The remote advertised no branch refs. No push was performed.
