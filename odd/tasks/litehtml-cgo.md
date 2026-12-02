# litehtml through cgo

Render an email with litehtml from Go, without a Rust component and without a window.

## Specs

- S1: «no me convence no funciona correctamente, prueba litehtml mediante cgo»

## Tasks

- T1 · S1 · a Go package that renders HTML to a PNG through litehtml, cairo and a tiny C ABI · pending

## Constraints

- litehtml 0.10 sources and their LICENSE live under `third_party/litehtml/`; do not install system packages.
- The cgo package must be Linux-only and must not break `GOOS=windows GOARCH=amd64 go build ./...`, which passed before this change. Cross-compiling cgo is not available, so the package needs build tags and a stub for other platforms.
- The container implementation comes from litehtml's own cairo container; do not write a container from scratch in this task.
- No network at render time. Images stay blocked; the renderer resolves only resources handed to it.

## Log

- L1: no me convence no funciona correctamente, prueba litehtml mediante cgo
- Parent findings: litehtml 0.10 built here before with bundled gumbo plus cairo, pango, gdk-pixbuf and GTK3 for GDK; `cmake` is missing, so `gcc`/`g++` compile the sources directly. Its cairo container renders a file to a PNG through `converter::to_png`. Chromium reference for `testdata/renderer/prueba.html` at 525x958 exists on branch `spike/litehtml`.
