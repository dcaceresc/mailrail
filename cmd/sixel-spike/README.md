# SIXEL probe (Linux and Windows)

Run `go run ./cmd/sixel-spike` in a SIXEL-capable terminal, such as `foot` on Linux or a SIXEL-capable version of Windows Terminal. Use a window at least 48 columns by 12 rows and run the same checklist on both platforms. This isolated probe uses synthetic pixels; it does not load mail, open a browser, or change the Mailrail executable.

| Action | Expected result |
| --- | --- |
| Start | Colored bands appear in BODY only; INBOX, the header, and the key legend stay readable. |
| Press Up/Down | The visible bands scroll in BODY without leaving pixels elsewhere. |
| Press `n` | The sample message changes, the offset resets, and no old pixels remain. |
| Resize, including below 48×12 | The raster is recomputed, or disappears entirely if the pane is too small. |
| Press `t` | The raster disappears in text mode and returns when toggled back. |
| Press `q` (or Esc) | The original terminal screen returns without leftover graphics. |

## Validation status

| Platform | Result |
| --- | --- |
| Linux, `foot` 1.28.0 (default configuration) | Passed the visual checklist using the isolated probe: initial placement, both scroll directions, message change and offset reset, normal and below-minimum resize, text/graphics toggle, and clean exit with `q`. |
| Windows x64, Windows Terminal | The probe cross-compiles for Windows x64. The interactive checklist is still pending in Windows Terminal. |

A separate offline check used a local HTML email sample. Headless Chromium rasterized two 600 × 320 views in an isolated, network-disabled process, and ImageMagick encoded them as SIXEL in memory. The test replaced the synthetic bands in the probe output; it did not add HTML input to the probe. In `foot`, scrolling changed only the body, and text mode and exit cleared the raster. The sample's nine remote images were blocked, so this check covers layout and text, not image fidelity.

A follow-up used a synthetic `multipart/related` email. A temporary test harness resolved the HTML `cid:` reference to the matching PNG by `Content-ID` before rasterizing, with networking disabled. In `foot`, all three color blocks rendered in BODY, disappeared when scrolled out of view, and returned pixel-for-pixel when scrolling back. This verifies display of an embedded image with the experimental pipeline; the Mailrail reader does not yet resolve `cid:` resources.

If any step fails, record the terminal version, font size, and action. Terminal support is not auto-detected: a non-SIXEL terminal may display no image, but the inbox and key legend should still appear in a terminal that understands ANSI cursor controls. Press `t` to check the text preview without SIXEL. The probe deliberately owns painting through a single writer with Bubble Tea's default renderer disabled; passing here does not prove integration with Mailrail's production renderer.
