# Rust renderer proof of concept

Answer one question with measurements: can a Rust renderer produce the geometry a terminal UI needs, within Mailrail's resource targets, on Linux and Windows?

The application stays in Go. This is a standalone crate; nothing here is imported by `main.go`, `internal/` or `cmd/`.

## Specs

- S1: build an independent proof of concept, `mailrail-renderer-poc/`, with its own fixtures, that validates HTML/CSS rendering, nested tables, embedded CID images, interactive links, vertical scroll, terminal resize, Linux and Windows compilation, JavaScript blocking, remote-resource control, memory and render time.
- S2: «Probaría Blitz primero y Servo después. Es importante verificar que puedes extraer las estructuras de layout necesarias para representarlas en Ratatui».
- S3: targets — cold start under 500 ms; base memory under 50 MB; memory with the HTML viewer under 100 MB; message render under 100 ms.
- S4: «tambien agrega a servo como prueba» — the same proof of concept must render the fixtures with Servo and report its cost, so the comparison is measured rather than estimated.

## Tasks

- T1 · S1–S2 · crate with fixtures, Blitz CPU rendering, geometry export as JSON and a checklist report · in progress
- T2 · S1, S4 · Servo backend in the same crate: raster through `servoshell`, measured time and peak RSS of its process tree, and an explicit statement of which geometry it cannot provide · pending

## Constraints

- Rust only through `mise exec rust@latest -- cargo …`.
- No window, no display server, no GPU: `anyrender_vello_cpu` is the rasteriser.
- Fixtures are ours. Do not invent vendor emails: `prueba.html` becomes `newsletter.html`, `receipt.eml` becomes `cid-image.eml`, and any other fixture is synthetic and labelled as such.
- No network at render time; remote images stay blocked and are reported as blocked.
- Ratatui is not a dependency of this task: the deliverable is geometry plus a raster, not a TUI.

## Log

- L1: the user proposed a full Rust workspace and an independent renderer proof of concept, testing Blitz first and Servo later, with memory and latency targets.
- Parent findings: rewriting the application was rejected because OAuth, keyring, adapters and the TUI already work in Go, and the renderer is the only piece that benefits from Rust (cgo litehtml cannot cross-compile to Windows). Servo is expected to fail the 100 MB target: it measured about 334 MB resident per process. Blitz already yields text runs, link rectangles read from parley brushes, and image boxes.
- L2: tambien agrega a servo como prueba
- Servo ships no embeddable geometry API for our purposes: `servoshell` renders to an image with `-z -x -o out.png --window-size=WxH`, so the Servo backend reports a raster, declares text and link geometry unavailable, and is judged on fidelity, time and memory only.
