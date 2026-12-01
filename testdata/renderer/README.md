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
| litehtml | Evaluation in progress on `spike/litehtml`. |
| Servo | Pending, on `spike/servo`, using this same corpus. |
