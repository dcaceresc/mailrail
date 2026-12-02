# results/

Evidence from the controlled comparison of Blitz against Chromium, produced by
`render-poc compare`. Nothing here is hand-written: each directory is rewritten
by one run of the command that produced it.

```text
results/
├── blitz/<fixture>/<config>/<width>x<height>/
└── chromium/<fixture>/<config>/<width>x<height>/
```

`<config>` is one of `blocked`, `local`, `placeholders`, `no-images`; the
viewport is part of the path because the same fixture at 958 px and at 1600 px
are two different measurements.

Both engine directories hold the same nine files, byte for byte where they
overlap, so either one explains the comparison on its own:

| File | What it is |
| --- | --- |
| `document.html` | The exact text both engines rendered. For an `.eml` this is the markup the fixture layer produced, not the raw message. |
| `render.png` | The Blitz raster: straight RGBA8 at `width x height`, alpha included. |
| `reference.png` | The Chromium screenshot under the equal policy. |
| `diff.png` | Per-pixel absolute difference, amplified ×4, opaque. |
| `layout.json` | Blitz geometry (text runs, derived link boxes, image boxes, network log, markers). In the Chromium directory it states `geometry.available: false` and why, instead of inventing boxes. |
| `metrics.json` | Pixel difference, SSIM, ink profiles and shifts, per-image region statistics, per-run ink extents, the composite, and the tool that produced them. |
| `capabilities.json` | What each engine can and cannot do in this configuration, with the method. |
| `manifest.json` | Engine, version, repo commit, fixture and document digests, config, OS, hardware, command, measured results, limitations and the list of evidence files. |
| `command.txt` | The Chromium command line exactly as executed, its exit code and its duration. |

An earlier run of this task wrote one evidence set directly under
`results/<engine>/newsletter.local/local/` (nine files, timestamp 23:09), before
the viewport became part of the path and before the composite and the per-run
extent measurements existed. Those files are superseded by
`.../<config>/525x958/` and are left in place only because deleting them is not
this task's job; they should be removed.

## How to read the numbers

- The comparison is made on both rasters **composited over opaque white**. Blitz
  leaves the canvas transparent where a document declares no background colour
  and Chromium paints it white; the transparent pixel counts are in
  `metrics.json` under `composite`, so the choice is visible rather than hidden.
- Exact pixel difference and SSIM are inputs, not an acceptance criterion. Glyph
  antialiasing differs on every glyph, so a text-heavy screen can differ in 6 %
  of its pixels while every line sits in the same place.
- `ink.rows`, `ink.columns` and the shifts are the layout measure: a row that
  moved changes the profile even when every glyph is drawn differently.
- `images[].mean_absolute_difference` and `text_run_ink` say *where* the
  difference is, not just how much there is.

## Regenerating

```sh
cd mailrail-renderer-poc
mise exec rust@latest -- cargo build --release
./target/release/render-poc variants
./target/release/render-poc compare fixtures/variants/newsletter.blocked.html blocked
```

The full matrix, with the measured values, is in
`docs/renderer/visual-fidelity.md`.
