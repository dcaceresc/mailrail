# Implement Mailrail Stage 2
Scope: read-only terminal UI, with offline fixtures until Stage 1 live access is ready.

## Specs
- S1: “contiknua con la fase 2”
- S2 (`personal/mailrail/PLAN.md`): “Build account and folder navigation, message reading and search, attachment downloads, and a read-only Chat view.”
- S3 (`personal/mailrail/PLAN.md`): “Verify keyboard navigation and confirm that switching accounts during a request never displays the previous account's results.”

## Tasks
- T1 [S1–S3] — Build and verify read-only demo TUI (account/folder navigation, reading, search and Chat, safe handling of late results). Route: delegated implementation. Status: verified offline at the model and CLI levels; interactive smoke pending. Commit: pending repository boundary.
- T2 [S2] — Add and verify explicit attachment downloads for the offline TUI. Route: delegated implementation. Status: verified offline; native assessment unavailable. Commit: pending repository boundary.
- T3 [S2–S3] — Connect real read-only providers and validate the real flow. Route: pending Stage 1 integrations and user authorization. Status: pending. Commit: pending.

## Log
- L1: contiknua con la fase 2
- L2: Stage 1 live authorization and providers are not complete; implement offline UI first and do not contact accounts. The Git root is the unrelated source umbrella; no staging there.
- L3: T1 worker saw RED then GREEN. The demo CLI checks and independent keyboard/stale-result race probes passed. Native assessment could not inspect the untracked project; the local interactive smoke attempt failed because stdin was not a TTY.
- L4: T2 worker saw RED then GREEN. Independent verification confirmed exact fixture bytes, overwrite refusal, blank path rejection, cancellation without writes, and unchanged Mail/Chat key behavior; race checks passed. Differential Git baseline unavailable because the umbrella has no HEAD. Live providers remain unwired.
