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
| litehtml 0.10 | Evaluated on `spike/litehtml`; needs a container and raster backend of our own. |
| Servo 0.8.0 | Evaluated here with the prebuilt `servoshell`. |

### Servo 0.8.0

Run with the prebuilt `servoshell` from the official release, with no local Rust build:

```sh
./servoshell -z -x -o out.png --window-size=525x958 file:///absolute/path/to/prueba.html
```

| Measure | Servo 0.8.0 |
| --- | --- |
| Time until the image, warm | 238 ms |
| Peak resident memory | about 334 MB per process, two processes present |
| Output | `reference/prueba-servo-0.8.0.png` |
| Images | Blue broken-image icons in place of every blocked image |

Servo reproduces the Chromium layout closely: the headline stays on one line, the paragraph wraps the same way, and the nested tables, button and links match. It also reserves space for blocked images, though with a placeholder icon instead of alt text.

The cost is distribution and memory: a 135 MB `servoshell` binary plus its resources directory, and hundreds of megabytes resident while one message renders. Without `--exit` the process stays alive after writing the image.
