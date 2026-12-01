# Renderer corpus

The same files drive every engine evaluation, so fidelity and cost numbers stay comparable.

| File | What it exercises |
| --- | --- |
| `prueba.html` | Newsletter layout: nested tables, inline CSS, rounded corners, nine remote images. |
| `receipt.eml` | `multipart/related` message with a table-based receipt and one embedded `cid:` PNG. |

Rules:

- Load `prueba.html` from disk. Do not serve it over HTTP and do not fetch its remote images; blocked external images are part of the expected result.
- Resolve `cid:` references from `receipt.eml` locally, by `Content-ID`.
- Render with no network access and with scripts disabled.
- Record the engine and version, the viewport in pixels, the time to first view cold and warm, and the peak resident memory of the whole process tree.

## Current evaluation

| Engine | Status |
| --- | --- |
| Chromium headless | Reference for fidelity and cost only. Not a candidate dependency. |
| litehtml 0.10 | First raster produced; see the comparison below. |
| Servo | Pending, on `spike/servo`, using this same corpus. |

### First render, 525 px viewport

| Measure | litehtml 0.10 + cairo | Chromium |
| --- | --- | --- |
| Warm render time | 95 ms | 364 ms |
| Output | `reference/prueba-litehtml-0.10.png` | `reference/prueba-chromium.png` |
| Images | Nothing drawn, no placeholder | Alt-text placeholder boxes |
| Social icon row | Missing | Present as placeholders |

Both engines reproduce the nested tables, the orange button and the underlined links. Differences that matter for fidelity:

- Line height and spacing differ: litehtml ignores `line-height` values it cannot apply and wraps the headline on two lines where Chromium uses one.
- Blocked images: Chromium reserves space and shows alt text; litehtml draws nothing, so a message with many images collapses.
- The social icon row disappears entirely because it contains only images.
- litehtml has no JavaScript, no `@font-face`, and ignores `letter-spacing`, `text-shadow`, `transform` and `filter`.

Building it required no system packages: the source tarball at `v0.10` builds with the bundled gumbo, and the cairo container needs cairo, pango, gdk-pixbuf and GTK3 for GDK. `cmake` was unavailable, so the sources were compiled with `gcc`/`g++` directly.
