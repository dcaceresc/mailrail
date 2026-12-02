# mailrail-renderer-poc

Standalone proof of concept answering one question: can a Rust renderer produce,
on the CPU, the geometry a terminal UI needs, within Mailrail's time and memory
targets, on Linux and Windows?

It renders the Mailrail fixture corpus with **two backends**:

- **Blitz** (`blitz-dom` + `anyrender_vello_cpu`, the default): raster plus text
  runs, link rectangles and image boxes as JSON, nothing fetched, no scripts.
- **Servo** (`servoshell` v0.8.0, prebuilt, external): raster only. It has no
  layout output to read back, so it reports geometry as unavailable instead of
  inventing it, and it runs scripts and fetches remote resources as a browser
  does.

Both are measured against the S3 targets; the comparison table below is
measured, not estimated. The application stays in Go: this crate is its own
package, is not a workspace member of the repository, and nothing in `main.go`,
`internal/`, `cmd/`, `renderer/` or `third_party/` imports it.

## Commands

```sh
cd mailrail-renderer-poc
mise exec rust@latest -- cargo build --release
mise exec rust@latest -- cargo test
```

```text
render-poc render  [--engine blitz|servo] <fixture> <out.png> [width] [height] [offset-y]
render-poc outline [--engine blitz|servo] <fixture> [width] [height] [offset-y]
render-poc bench   [--engine blitz|servo] <fixture> [width] [height]
```

- `--engine` defaults to `blitz`, so every command behaves as it did before
  Servo existed. `--engine=servo` is accepted too.
- `<fixture>` is a `.html` file or an `.eml` message. Blitz resolves an `.eml`'s
  `cid:` images from the message; Servo does not resolve `cid:` at all.
- `width`/`height` are the viewport in CSS pixels, default `525 958`.
- `offset-y` is the document-space y of the first visible row. It is Blitz-only:
  `servoshell` has no scroll offset argument, and passing one is a usage error.
- Exit codes: `0` success, `1` runtime failure (unreadable fixture, impossible
  viewport, Servo unavailable or timed out), `2` bad usage.

```sh
./target/release/render-poc render fixtures/newsletter.html out/newsletter.png 525 958
./target/release/render-poc render --engine servo fixtures/newsletter.html out/servo.png 525 958
./target/release/render-poc outline --engine servo fixtures/newsletter.html
./target/release/render-poc bench --engine servo fixtures/complex-tables.html
```

`outline` and `bench` print JSON. `bench` prints it alone; with the Blitz engine
`outline` prints it as the **last line** of stdout, because `blitz-html` writes
HTML5 parse diagnostics to stdout with `println!` (see [Blitz finding](#blitz-findings)).

```sh
./target/release/render-poc outline fixtures/newsletter.html | tail -1 | jq .
```

## Fixtures

| File | Origin | Exercises |
| --- | --- | --- |
| `fixtures/newsletter.html` | copied from `testdata/renderer/prueba.html` | nested tables, inline CSS, nine remote images, three links |
| `fixtures/cid-image.eml` | copied from `testdata/renderer/receipt.eml` | `multipart/related` with one embedded `cid:` PNG |
| `fixtures/complex-tables.html` | **synthetic** | three table levels, remote and relative images, remote CSS, links, hidden and `opacity: 0` content, a `<script>`, a document taller than the viewport |
| `fixtures/js-control.html` | **synthetic** | JavaScript control: a green div a script turns red |

`cargo test` re-checks that the two copies are byte-identical to the repository
corpus when `../testdata/renderer/` is present. See `fixtures/README.md`.

## The Servo backend

Servo ships no embeddable layout API for this use case, so the backend drives the
official prebuilt `servoshell` binary and nothing else. No Servo code is compiled
here and the crate gains no dependency: it calls an external executable and reads
its PNG.

### Where the binary comes from

1. `MAILRAIL_SERVOSHELL=/path/to/servoshell`, when set. A variable that points at
   something unusable is an error, never a silent fallback.
2. `<crate>/vendor/servo-0.8.0/servo/servoshell`, the cache.
3. Otherwise it downloads
   `https://github.com/servo/servo/releases/download/v0.8.0/servo-x86_64-linux-gnu.tar.gz`
   with `curl`, extracts it with `tar` into `vendor/servo-0.8.0/`, and marks
   `servoshell` executable. The 48 MB archive and the 133 MB extracted tree stay
   inside the crate and `vendor/` is git-ignored; the whole step took about 2 s
   on the machine below.

`outline --engine servo` never needs the binary: there is nothing to read back
from a screenshot, so the honest answer does not depend on the download. The JSON
reports whether a binary was found, from where, and why not.

### How it runs

```text
servoshell -z -x -o <out.png> --window-size=<W>x<H> file://<absolute fixture>
```

- `-z` headless, `-x` exit when done, `-o` the raster.
- An `.eml` fixture is written to a temporary file in the system temp directory
  first, because `servoshell` takes a URL, not a string. The file is removed
  before the call returns.
- stdout and stderr are captured to files: server noise never reaches the proof
  of concept's stdout. The CLI prints only byte counts, and an error message
  carries the stderr tail.
- Every run is bounded by a 60 s timeout that kills the whole process tree —
  descendants first, then the parent — so a wedged browser cannot outlive the
  command.
- `render_ms` in the CLI line is spawn-to-exit wall time.

### What Servo cannot give us

`geometry.available` is `false`, with a reason, and `text_runs`, `links` and
`images` are empty arrays. The prebuilt binary renders to an image and exits;
text runs, link rectangles and image boxes would require embedding Servo's
layout, which is not what a released CLI does. Inventing boxes from a raster
would be guessing, so the JSON says so instead.

`outline --engine servo` also states the limits it measured:

- **JavaScript runs.** `fixtures/js-control.html` has a green div that a script
  turns red. Blitz renders `srgba(0,255,0,1)` at pixel (100,50) of a 240x160
  raster; `servoshell` renders `srgba(255,0,0,1)`. The released binary exposes no
  flag or preference to disable scripting, so on the JavaScript row of S1 Servo
  fails and Blitz passes.
- **Remote resources are fetched.** The newsletter's nine remote images are
  drawn by Servo when the network is reachable: the social-icon row is 1,215
  colours of real icons, where Blitz leaves a single-colour blank band. No
  offline switch exists in the released binary either.
- **`cid:` references are not resolved.** `cid-image.eml` carries one embedded
  PNG. Blitz draws it (region mean 0.673 over the 180x54 box); Servo draws a
  broken-image placeholder (mean 0.990). `render --engine servo` reports
  `cid_references_unresolved=1`, and the bench JSON reports
  `cid_resolved: false`.
- **No scroll offset.** There is no argument for it, so Servo always renders
  from the top of the document.
- **Linux x86_64 only.** The release archive above is the Linux build.

## Engine comparison

Measured in one session on the machine described below, release build, viewport
`525 958`, one run of each command.

| | Blitz 0.2.4 | Servo 0.8.0 (`servoshell`) |
| --- | --- | --- |
| Raster | yes, in-process, `anyrender_vello_cpu` | yes, external process |
| Text / link / image geometry | yes, JSON (`outline`) | **no**: `geometry.available: false` |
| JavaScript | never runs (no engine linked) | runs (measured with `js-control.html`) |
| Remote resources | never fetched, reported `remote-blocked` | fetched when the network is reachable |
| `cid:` images | resolved from the `.eml` | not resolved, placeholder only |
| Scroll offset | yes (`offset-y`) | no argument |
| Fidelity, newsletter | 155,267 B PNG, images blank/collapsed | 108,608 B PNG, images drawn from the network |
| Fidelity, `cid-image.eml` | 110,980 B PNG, embedded image drawn | 81,127 B PNG, embedded image missing |
| Fidelity, complex tables | 205,669 B PNG | 138,680 B PNG |
| Pixels differing between the two (exact, any channel) | newsletter 63.0 %, receipt 8.0 %, tables 12.9 % of 502,950 | |
| Cold start (target < 500 ms) | 30 ms, **pass** | 142–179 ms, **pass** |
| Render time (target < 100 ms) | 22.5–23.5 ms, **pass** | 132–187 ms, **fail** |
| Base memory (target < 50 MB) | 4.56–4.89 MB, **pass** | 4.80–5.54 MB, **pass** |
| Memory with the viewer (target < 100 MB) | 25.1–27.8 MB, **pass** | 296.9–340.6 MB, **fail** (3.0×) |

The pixel-difference row is a blunt instrument: glyph antialiasing differs
between the two engines on every glyph, so most of the 63 % for the newsletter is
text, not layout. The region checks above isolate the differences that matter:
remote images and unresolved `cid:` references.

## S1 checklist

Every row names the evidence that decides it. Where the two engines disagree, the
row says so; that disagreement is the answer to S4.

| S1 item | Blitz | Servo | Evidence |
| --- | --- | --- | --- |
| HTML/CSS rendering | works | works | Both write a 525x958 PNG of the newsletter; colours, backgrounds, rounded wrapper and the orange button are reproduced. Blitz reports computed `font-size`/`color` per text run (`24`/`#000000` headline, `#333333` subheads, `#127db3` mail link, `#ffffff` button label). |
| Nested tables | works | works | Both render the three-level synthetic fixture and the newsletter's two-column `list-item` layout; Blitz's outline shows 86 runs at 525x400 with the price column on its own row. |
| Embedded CID images | works | **fails** | Blitz: `available: true`, `bytes: 331`, box `180x54`, and the drawn pixels match that box to sub-pixel. Servo: placeholder only, `cid_references_unresolved=1`. |
| Interactive links | works, derived | **no geometry** | Blitz: 8 rectangles for the newsletter (GitHub, `mailto:`, four social icons), derived from run brushes because an inline `<a>` has no taffy box. Servo: `lines`/`links` cannot be read at all. |
| Vertical scroll | works | **no support** | Blitz: `offset-y` 200 → `scroll.applied 200`, heading moves from `y 12.084` to `y -187.916`; 100000 clamps to 889 = document 1289 − viewport 400. Servo has no offset argument (usage error). |
| Terminal resize | works | works | Blitz: same fixture at 525x400 vs 320x400 → document `525x1289`/86 runs vs `320x1434`/90 runs; fixed 460 px tables overflow and the JSON says so. Servo re-renders at any `--window-size`; measured sizes are always exactly WxH. |
| Linux compilation | works | works (prebuilt) | `cargo build --release` and `cargo test` on Linux 7.2.15 x86_64, rustc 1.100.1; `servoshell` v0.8.0 runs from the cached release archive. |
| Windows compilation | **pending** | **not applicable** | `cargo check --target x86_64-pc-windows-gnu` stops with `error[E0463]` (no `std` for that target installed here; adding it needs network). No Windows Servo archive is involved: the backend documents Linux x86_64 only. |
| JavaScript blocking | works | **fails** | `js-control.html` at 240x160: Blitz pixel (100,50) is `srgba(0,255,0,1)`, Servo is `srgba(255,0,0,1)`. Both are asserted in `cargo test`. |
| Remote-resource control | works | **fails** | Blitz: `BlockingNetProvider`, `bytes_delivered: 0`, nine `remote-blocked` entries. Servo: social-icon row 1,215 colours of fetched icons vs Blitz's 1-colour blank band. |
| Memory | works, measured | measured, over target | Blitz peak 25.1–27.8 MB. Servo peak 296.9–340.6 MB (sum of `VmHWM` over its process tree, sampled while it runs). |
| Render time | works, measured | measured, over target | Blitz 22.5–23.5 ms warm. Servo 132–187 ms spawn-to-exit. |
| Geometry for a TUI | works | **unavailable by design** | `outline --engine servo` emits `geometry.available: false`, a reason and empty arrays. |

Out of scope: a TUI (Ratatui is not a dependency) and wiring either engine into
the Go application.

## Measurements

One session, 2026-12-01, release build, viewport `525 958`:

- CPU: 12th Gen Intel Core i5-1235U, 12 threads, 31.8 GB RAM
- OS: Linux 7.2.15-4-omarchy x86_64
- Toolchain: rustc/cargo 1.100.1
- `servoshell` v0.8.0, prebuilt Linux x86_64 archive, cached in `vendor/`
- Build: `cargo build --release` (no LTO, `strip = true`), 14 MB binary

### Blitz

| Fixture | Cold start (ms) | Warm render (ms) | Warm repeat (ms) | Base RSS (MB) | Peak RSS (MB) |
| --- | --- | --- | --- | --- | --- |
| `newsletter.html` | 30 | 23.53 | 22.54 | 4.56 | 27.25 |
| `cid-image.eml` | 30 | 22.47 | 21.64 | 4.89 | 25.11 |
| `complex-tables.html` | 30 | 22.93 | 22.87 | 4.60 | 27.77 |

### Servo

| Fixture | Cold start (ms) | Warm render (ms) | Warm repeat (ms) | Base RSS (MB) | Peak RSS (MB) | `cid_resolved` |
| --- | --- | --- | --- | --- | --- | --- |
| `newsletter.html` | 179.48 | 187.38 | 180.55 | 5.22 | 340.56 | true |
| `cid-image.eml` | 142.24 | 131.67 | 131.74 | 4.80 | 296.88 | false |
| `complex-tables.html` | 147.12 | 140.55 | 139.77 | 5.54 | 307.15 | true |

Against the S3 targets:

| Target | Limit | Blitz | Servo |
| --- | --- | --- | --- |
| Cold start | under 500 ms | 30 ms (pass) | 142–179 ms (pass) |
| Base memory | under 50 MB | 4.56–4.89 MB (pass) | 4.80–5.54 MB (pass, first sample of the tree) |
| Memory with the HTML viewer | under 100 MB | 25.1–27.8 MB (pass) | 296.9–340.6 MB (**fail**) |
| Message render | under 100 ms | 22.5–23.5 ms (pass) | 132–187 ms (**fail**) |

`bench` prints the same numbers as JSON, each target next to its measurement and a
`pass` field. It never reports a `pass` for a value it could not measure: an
unavailable measurement is `null` with `pass: null` and a `note`.

What the numbers are, exactly, because the targets are about the product:

- **Blitz cold start** is the process age at the end of the first raster, read
  from `/proc/self/stat` against `/proc/uptime`: process start, font discovery,
  parse, style, layout and paint. It is quantised to the 10 ms `/proc` tick, so
  `30` means "between 20 and 30".
- **Blitz warm render** is a second render of a freshly parsed document in the
  same process, with a warm font cache and allocator.
- **Servo cold start and render time are both spawn-to-exit wall time**, one
  whole `servoshell` process each, page load included. There is no in-process
  second render to separate warm-up from rendering, so the table reports three
  processes and they differ only by run-to-run variance. Expect tens of
  milliseconds of spread on a shared machine; these are single runs, not a best
  of N.
- **Blitz base memory** is `VmRSS` before the first render, and **peak** is
  `VmHWM` for the process (two document trees at that point). **Servo base
  memory** is the first sample of the process tree — the browser before it loads
  the page — and **peak** is the largest sampled sum of `VmHWM` over the tree,
  sampled every ~2 ms while it runs.
- Neither number includes the Go TUI, which is where "HTML viewer under 100 MB"
  will really be measured. The Servo figures make the margin needed obvious.

## Scroll and resize

Both are exercised on real layout, not simulated in the output:

- `offset-y` is passed to `BaseDocument::scroll_viewport_by`, which clamps it to
  `document height - viewport height`. `outline` reports the requested and the
  applied offset, and every box is already in viewport coordinates.
- `paint_scene` applies the same offset, so the raster and the JSON agree; a test
  asserts the raster changes when the offset changes.
- Rendering the same fixture at two viewport sizes changes wrapping, document
  height, run count and which runs are inside the viewport. `cargo test` asserts
  all four.
- Servo has no scroll offset; its resize behaviour is exercised by rendering at
  two `--window-size` values and checking the raster is exactly that size.

## Blitz findings

Verified against `blitz-dom` 0.2.4, `blitz-html` 0.2.0, `blitz-paint` 0.2.1,
`anyrender_vello_cpu` 0.8.1 and `parley` 0.6.0.

### Available

- **Text runs.** `Node::element_data().inline_layout_data` holds one
  `parley::layout::Layout<TextBrush>` per inline root. Each line's
  `PositionedLayoutItem::GlyphRun` gives `offset()`, `baseline()`, `advance()`,
  and `Run::text_range()` indexes the layout text. Font fallback can split one
  parley run into several glyph runs, so a segment's text is taken from the
  clusters inside its advance interval; otherwise the run text would duplicate.
- **Font size and colour.** `TextBrush::id` names the element the run belongs to,
  so `primary_styles()` gives `get_font().font_size.used_size.0.px()` and the
  computed `color` (through `blitz_dom::util::ToColorColor`).
- **Image boxes.** A block image has a taffy box; an inline replaced element
  (`img`, `input`, `button`) appears as a parley `InlineBox` whose `id` is the
  node id, and that is the only place its position exists. Blocked images keep
  their reserved box: `87x0` for the logo, `525x0` for `hero-wide.png`, `50x50`
  for `list-item.png`. A message full of unsized images collapses.
- **Visibility rules.** The painter skips `display: none`, `visibility` other
  than visible, `opacity: 0` and `input[type=hidden]`; the geometry mirrors all
  four, so the hidden preheader is not geometry either.
- **Positions.** Taffy stores each node's location relative to its *layout*
  parent. Summing over `Node::parent` is wrong (inline content lives under a
  generated anonymous block); this crate walks `layout_parent` and uses
  `unrounded_layout`, which is what the painter uses, so boxes and pixels agree
  to sub-pixel.

### Not available

- **Inline link boxes.** Taffy maintains `final_layout` for block-level boxes
  only: an inline `<a>` reports `0x0`, and an `<a>` wrapping only an `<img>`
  reports `0x0`. Link geometry is derived from run brushes and image boxes, and
  the JSON says `source: "derived-from-text-runs-and-images"`.
- **A link box for a blocked image.** The logo and hero links derive a zero-height
  rectangle, because the image they wrap has no intrinsic size. There is nothing
  to click in the raster either.
- **Per-line layout boxes for text.** `Node::final_layout` is one box per inline
  root, not per line or per run; those come from parley.
- **A MIME parser.** `blitz-dom` handles HTML documents only; `.eml` parsing is a
  small module here (`src/mime.rs`) covering multipart, quoted-printable and
  base64.

### Blitz limits

- **Blitz writes to stdout.** `blitz-html`'s parse sink ends with
  `println!("ERROR: {error}")`, so a document with HTML5 parse errors writes
  `ERROR: Unexpected token` to stdout before anything else.
  `fixtures/newsletter.html` triggers exactly one; the others trigger none. The
  contract is therefore "the JSON object is the last line".
- **No concurrent painting.** `blitz-paint` keeps its layer accounting in
  process-global `AtomicUsize` statics. Two paints in parallel threads corrupt
  the counters: the test suite reproduced `attempt to add with overflow` in
  `blitz-paint/src/layers.rs:62` before rendering was serialised.
- **PNG-only `cid:` decoding.** The embedded image is decoded with the `png`
  crate; a JPEG or GIF part is reported as `image-undecodable` instead of guessed.
- **UTF-8 only.** A `text/html` part in another charset is an error.
- **Memory and cold start need `/proc`.** Where it does not exist they are
  `null`, with `pass: null` and a note; no number is invented.

## Tests

`mise exec rust@latest -- cargo test` runs 59 tests:

- 13 unit tests: MIME decoding (quoted-printable, base64, boundaries, header
  folding, errors), the target comparison helper, and Servo helpers (CID
  counting, binary validation, process tree).
- 14 CLI tests: JSON on the last stdout line, offset argument, PNG output, bench
  JSON, usage errors, missing fixture, help text, `--engine` parsing, unknown
  engine, Servo-only restrictions, and `MAILRAIL_SERVOSHELL` end-to-end with a
  fake binary whose noise must not reach stdout.
- 14 geometry tests: text runs and colours, link rectangles, nine blocked remote
  images, CID attachment, raster-vs-box agreement, script blocking, hidden
  content, remote CSS refusal, scroll offset shift and clamp, resize, JSON shape,
  invalid viewport and offset.
- 11 Servo tests: unavailable-geometry JSON, `cid:` limitation, no binary needed
  for `outline`, fake-binary capture, timeout kills the process tree, cache
  location, real renders, `cid_resolved`, process-tree memory, and the JavaScript
  control (green under Blitz, red under Servo).
- 4 cost/provenance tests: every S3 target is measured or explicitly unavailable,
  memory comes from the process, copied fixtures are byte-identical, the
  synthetic fixtures say they are synthetic.
- 3 raster tests: requested PNG size, determinism, scroll changes pixels.

Tests that need the real `servoshell` skip with an explanation when neither
`MAILRAIL_SERVOSHELL` nor the cache is present; everything else runs everywhere.
Rendering is serialised in the test suite for the `blitz-paint` reason above.

## Dependencies

`blitz-dom`, `blitz-html`, `blitz-paint`, `blitz-traits`, `anyrender`,
`anyrender_vello_cpu`, `parley`, `style` (Blitz's Stylo, already in the graph,
used to read computed font size, colour and visibility), `png`, `serde`,
`serde_json` and `base64`. No networking, no windowing, no scripting engine.
Servo adds no dependency: it is an external prebuilt binary driven through
`std::process`, `curl` and `tar`.
