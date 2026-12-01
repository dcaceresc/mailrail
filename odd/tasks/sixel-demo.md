# Mailrail SIXEL demo

Isolated from production and the synthetic probe; target the local Linux demo first. One 679-line work unit (including the fixture, tests and documentation); keep the renderer, consent policy and launcher together so the demo remains runnable. Delivery: ask-on-risk if publishing is requested.

## Specs

- S1: «las imagenes no se ven en prueba.html ademas el tamaño no se ajusta al correo quiero una prueba real simula el layout de mailrail y en la parte del body implementa lo de sixel»
- S2: «las imagenes se tienen que mostrarse y preguntar como en thunderbird si esta de acuerdo de ver el contenido para descargar las imagenes»
- S3: «hay un problema es que que se hace cuando hay link esos link no funcionan»

## Tasks

- T1 · S1–S2 · inline with independent verification (Risk: item 2, remote content authorization and isolation) · verified implementation; native review not started · `6a83e2e`
- T2 · S3 · SIXEL links cannot be clicked; list and confirm each destination · verified locally · `cda765b`

## Log

- L1: las imagenes se tienen que mostrarse y preguntar como en thunderbird si esta de acuerdo de ver el contenido para descargar las imagenes
- L2 (preceding request): las imagenes no se ven en prueba.html ademas el tamaño no se ajusta al correo quiero una prueba real simula el layout de mailrail y en la parte del body implementa lo de sixel
- Isolated plan: mirror the default stacked layout, size from the measured body geometry, render offline, and fetch only exact supported image sources after confirmation. The existing temporary demo showed both samples, but mis-sized the viewport and omitted external images.
- Parent checks: ten offline tests, Node syntax check and `go test ./...` passed. A controlled PTY confirmed blocked, declined, approved mock, resize and message-switch states; Chromium and SIXEL headers matched 720×360 and 300×240 for both samples. `foot` showed the bundled PNG pixel-for-pixel and the real HTML body without requesting its remote images.
- Independent review found hidden consent in tiny terminals and two HTTP truncation cases. Tiny-terminal and truncated chunk regressions were verified; fixed-length truncation reproduced RED and is GREEN locally. The independent recheck confirmed rejection of the 12/40-byte response, one valid sibling retained, and continued use of scrolling and message switching.
- Work-unit boundary: `f41ff4e..6a83e2e`, 679 authored lines, excluding unrelated worktree changes. Native assessment: high, due (`high_risk`), candidate not consumed.
- Native `review_run` returned a consent outcome already declined for that candidate (`lineage_created: false`, no mutation). The provider-owned decision blocks that candidate; no retry was attempted.
- L3: hay un problema es que que se hace cuando hay link esos link no funcionan
- Links unit: 14 offline tests, PTY consent flow and `go test ./...` pass; `foot` showed the numbered list with full destinations. Commit `cda765b`, 152 owned lines.
- L4: sixel tiene limitaciones ya que el correo cambiara la funcionlidad, los link se tendria que hacer una funcionaldiad aparte y adema el tema de las imagenes remotas sigue sin verse deja los comentarios y continuaremos con htmllite guarda la prueba en un commit y haz el push
- Decision after L4: stop extending SIXEL. Remote images still do not appear for the user, clickable links need separate functionality, and the next iteration continues with litehtml. Fixture and log saved in `572dafc`; platform documentation in `d206f76`; branch `spike/sixel` pushed at `d206f76`. The probe's local edits to `cmd/sixel-spike/main.go`, `main_test.go` and `go.mod` remain uncommitted.
