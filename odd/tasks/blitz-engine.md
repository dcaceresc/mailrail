# Blitz engine probe

Decide whether Blitz can produce a real rendering of an email inside Mailrail, and how.

## Specs

- S1: «para esto claramente no era lo que buscaba, Probar Blitz mediante un componente Rust»

## Tasks

- T1 · S1 · render `testdata/renderer/prueba.html` headlessly with Blitz to a PNG, no window and no GPU · pending

## Constraints

- Work only inside `renderer/`.
- Rust comes from `mise exec rust@latest -- cargo …`; there is no global `cargo`.
- No network at render time. The corpus fetches nothing; blocked images stay blocked.
- Do not change `internal/render` or the Go side.
- A probe that cannot paint must report the exact blocker and the API evidence, not a workaround that needs a display server.

## Log

- L1: para esto claramente no era lo que buscaba, Probar Blitz mediante un componente Rust
- Parent findings: `blitz 0.2.1` builds here in about 80 s. Its public surface is window oriented (winit plus vello GPU), but `blitz_paint::paint_scene` takes an `anyrender` renderer, and `anyrender_vello_cpu` exists, so a CPU path is plausible.
