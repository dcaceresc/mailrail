# Configure real Gmail inside the terminal UI
Scope: remove runtime demo fixtures and provide a usable Google Workspace setup and read-only Gmail flow through the TUI.

## Specs
- S1: “la tui deberia hacer la configuracion”
- S2: “quita toda la demo”

## Tasks
- T1 [S1–S2] — Replace the runtime fixture source with TUI configuration, explicit Google authorization and a real read-only Gmail view. Route: worker then independent verification. Status: independently verified offline; native review pending. Commit: pending initial repository boundary.
- T2 [S1] — Try real Google authorization in an interactive terminal. Route: authorized user's Workspace client and consent. Status: blocked on authorized Workspace client and an interactive terminal. Commit: not applicable.

## Log
- L1: la tui deberia hacer la configuracion quita toda la demo
- L2: Preserve command-line Google tools, since they are real, not demos. Test fixtures may remain in test-only files. Do not show unavailable providers as fictional mailboxes. No live consent, real credentials, push, or staging in automated checks.
- L3: Read-only Gmail setup, no runtime fixtures, saved-session reuse, and 40×12 fallback paging verified offline. The verifier confirmed exact recovery of the URL and cancellation behavior after the initial failure was fixed. The pre-existing index was left untouched.
