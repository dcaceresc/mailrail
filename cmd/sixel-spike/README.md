# SIXEL probe (Windows Terminal)

From a SIXEL-capable Windows Terminal, run `go run ./cmd/sixel-spike`. Have the terminal at least 48 columns by 12 rows. This isolated probe uses synthetic pixels; it does not load mail, open a browser, or change the Mailrail executable.

| Action | Expected result |
| --- | --- |
| Start | Colored bands appear in BODY only; INBOX, the header, and the key legend stay readable. |
| Press Up/Down | The visible bands scroll in BODY without leaving pixels elsewhere. |
| Press `n` | The sample message changes, the offset resets, and no old pixels remain. |
| Resize, including below 48×12 | The raster is recomputed, or disappears entirely if the pane is too small. |
| Press `t` | The raster disappears in text mode and returns when toggled back. |
| Press `q` (or Esc) | The original terminal screen returns without leftover graphics. |

If any step fails, record the terminal version, font size, and action. Terminal support is not auto-detected: a non-SIXEL terminal may display no image. The probe deliberately owns painting through a single writer with Bubble Tea's default renderer disabled; passing here does not prove integration with Mailrail's production renderer.
