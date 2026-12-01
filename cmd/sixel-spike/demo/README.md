# Mailrail SIXEL reader demo

Run from the repository root in a SIXEL-capable Linux terminal such as `foot`:

```bash
PYTHONDONTWRITEBYTECODE=1 python3 cmd/sixel-spike/demo/reader.py prueba.html
```

The demo mirrors Mailrail's stacked layout: account rail when there is room, inbox above the reader, message headers, and a key legend. Only the body is rendered as SIXEL. The HTML layout follows the measured panel width and the raster is clipped to its height. If the terminal does not report cell dimensions, use `--cell-pixels WIDTHxHEIGHT` with the terminal's actual cell measurements.

| Key | Action |
| --- | --- |
| `i`, then `y` | Confirm and load external images for the selected message only. `n` or Escape cancels. |
| `Tab` | Switch between the supplied message and a synthetic mail with an embedded `cid:` image. |
| `↑` / `↓` | Scroll the body. |
| `t` | Hide or show the raster. |
| `q` | Quit. |

The input can be a UTF-8 HTML file or a `multipart/related` `.eml`. Supported embedded images do not need permission. External images are blocked by default. For this demo, only plain HTTPS image URLs at `raw.githubusercontent.com` without a query or fragment can be requested. The loader sends no cookies or referrer, does not follow redirects, and keeps validated PNG, JPEG, and GIF results in memory for that message until exit. Loading can expose your IP address to the image host. The offline Chromium process receives HTML and image bytes only; scripts are disabled and it has no network access. The original email, fetched images, and raster are not copied to disk by the demo.

Requires Linux with user namespaces, Python 3, Node.js, `bwrap`, ImageMagick (`magick`) with SIXEL support, and Chromium installed at `/usr/lib/chromium/chromium` (Arch layout). This is separate from the production reader and the cross-platform synthetic probe. It does not need a Mailrail account or enable remote images in Mailrail.

Run the offline checks:

```bash
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s cmd/sixel-spike/demo -v
node --check cmd/sixel-spike/demo/render.mjs
```
