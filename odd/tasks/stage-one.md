# Start Mailrail stage 1
Scope: Mailrail only. Deliverable: stage breakdown and first Google read-only adapter with simulated responses.

## Specs
- S1: “quiero que el plan los separes en etapas”
- S2: “y comienzes con la etapa 1”

## Tasks
- T1 [S1] — Split `PLAN.md` into independently verifiable stages. Route: inline. Status: verified. Commit: pending repository boundary.
- T2 [S2] — Implement and test the initial read-only Google integration methods, without account login. Route: inline + independent verification. Status: verified offline; native assessment unavailable. Commit: pending repository boundary.
- T3 [S2] — Continue stage 1 with authorization, Outlook and Proton Bridge adapters, and live validation. Route: subsequent work units. Status: pending. Commit: pending.

## Log
- L1: quiero que el plan los separes en etapas y comienzes con la etapa 1
- L2: Verified four stage headings and four exit checks. Initial focused test exited 1 before the adapter existed; five focused simulated-transport tests, the Go suite and vet, and the public demo smoke check subsequently passed. Independent verification passed for this offline slice. No account login or live requests were performed. Native assessment cannot evaluate the new project under the untracked umbrella directory; no commit was made.
