# mailrail-renderer

Rust side of the renderer split. It speaks the line-JSON protocol defined in
[`internal/render`](../internal/render/render.go): one request line on stdin, one
result line on stdout, then exit. It never fetches anything; resources arrive
inside the request.

The current engine converts HTML to terminal text with `html2text` and reports
`text` only. Layout geometry for images, links and styling comes next; the
protocol already carries those blocks.

`blitz-png` is a second binary in this package: a **probe** that rasterises a
file to a PNG with [Blitz](https://github.com/dioxuslabs/blitz). It is not part
of the protocol and is not wired into the TUI.

## Build and use

```sh
mise exec rust@latest -- cargo build --release
mise exec rust@latest -- cargo test
```

The Go side is exercised against this binary:

```sh
MAILRAIL_RUST_ENGINE="$PWD/renderer/target/release/mailrail-renderer" go test ./internal/render/
```

Without that variable, the cross-language tests skip and the package stays
buildable on a machine without Rust.

### Blitz probe

```sh
cd renderer
mise exec rust@latest -- cargo build --release
./target/release/blitz-png ../testdata/renderer/prueba.html out/prueba-blitz.png 525 958
identify out/prueba-blitz.png
```

Preview the same corpus file as a 525x958 email: the guessed layout, the text,
the links and the image boxes all come out of one headless call. Sizes are
optional and default to `525 958`. `out/` is git-ignored; delete it freely.

```text
out/prueba-blitz.png PNG 525x958 525x958+0+0 8-bit sRGB 155267B
701 unique colors
```

Geometry without painting:

```sh
./target/release/blitz-png --inspect ../testdata/renderer/prueba.html 525 958
```

```text
viewport 525x958
image   219.0,20.0      87.0x0.0   .../logo-black.png
      image data: Missing
text      0.0,70.0     525.0x56.0 Get this responsive email template
text      0.0,126.0    525.0x35.0 Available on GitHub and CodePen
image     0.0,181.0    525.0x0.0  .../hero-wide.png
      image data: Missing
link    176.2,312.6    125.7x20.4 https://github.com/konsav/email-templates/
text    176.0,313.0    174.0x44.0 Get the template
image    34.0,418.0     50.0x50.0 .../list-item.png
      image data: Missing
link    211.6,630.6    173.2x27.2 mailto:support@ourteam.com
image   145.0,725.0     44.0x44.0 .../social-icons/facebook.png
      image data: Missing
image    33.0,828.0    459.0x0.0  .../tracker.png
      image data: Missing
```

Coordinates are CSS pixels from the document origin, with no scroll offset.

## What Blitz can do headlessly (probe result)

**Yes, it paints, with no window, no display server, no GPU and no network.**
The probe needs only a CPU and the fonts the machine already has.

The top-level `blitz` crate cannot do this: it is a facade over
`blitz-shell`/`anyrender_vello`, i.e. a winit event loop and a GPU surface.
Pinning the library crates directly is what makes the headless path work:

| crate | version | role |
| --- | --- | --- |
| `blitz-dom` | 0.2.4 | DOM, style (Stylo), layout (taffy) and text shaping (parley) |
| `blitz-html` | 0.2.0 | HTML parsing into a `BaseDocument` |
| `blitz-paint` | 0.2.1 | walks the layout and emits `anyrender` draw commands |
| `blitz-traits` | 0.2.0 | `Viewport`, `ColorScheme`, net provider traits |
| `anyrender` | 0.6.2 | `PaintScene` and `ImageRenderer` abstractions |
| `anyrender_vello_cpu` | 0.8.1 | `VelloCpuImageRenderer`, the CPU rasteriser (`vello_cpu` 0.0.4) |
| `png` | 0.17.16 | PNG encoding |

The call sequence is short enough to be the whole API:

```rust
let mut doc = HtmlDocument::from_html(html, DocumentConfig {
    viewport: Some(Viewport::new(width, height, 1.0, ColorScheme::Light)),
    ..Default::default()          // DummyNetProvider: nothing is fetched
});
doc.resolve(0.0);                 // style + layout + shaping, no event loop

let mut rgba = anyrender::render_to_buffer::<VelloCpuImageRenderer, _>(
    |scene| blitz_paint::paint_scene(scene, &doc, 1.0, width, height),
    width, height,
);
```

Observed details worth knowing:

- `blitz_paint::paint_scene` takes `&BaseDocument`, so it needs no window handle
  and no renderer of its own; any `anyrender::PaintScene` works. A GPU is only
  needed by the `anyrender_vello` backend, which this probe does not use.
- `vello_cpu` renders **premultiplied** RGBA8, while PNG expects straight alpha.
  The probe unpremultiplies; for this email every pixel is opaque anyway
  (`alpha == 255` everywhere), which the tests assert.
- Layout needs no network, but `blitz-html` reports HTML5 parse errors with
  `println!("ERROR: {error}")` in `TreeSink::finish`. This corpus emits
  `ERROR: Unexpected token` **on stdout** once per run, before the probe's own
  output. Any future use inside the line-JSON protocol must redirect that, or
  the stream is corrupted.
- The release build takes about two minutes from cold (Stylo, taffy and parley
  dominate); the probe itself runs in well under a second.

### What it returns for text, links and images

- **Text**: `Node::element_data().inline_layout_data` is a
  `blitz_dom::node::TextLayout` holding a `parley::layout::Layout<TextBrush>`
  per inline root, plus the trimmed source string. `layout.lines()` gives shaped
  lines; each line's `items()` yields `PositionedLayoutItem::GlyphRun`, whose
  `offset()`, `baseline()`, `advance()` and glyph list are everything needed for
  per-cell text spans. `TextBrush::id` names the element whose styles apply to a
  run, which is how per-span color and link identity stay available. One entry
  is returned per inline root, so a paragraph or a whole cell arrives as a
  single multi-line string, not as visual rows.
- **Links**: Blitz does **not** give an inline `<a>` a usable box. taffy only
  maintains `final_layout` for block-level boxes, so an inline anchor reports
  `0x0` (or a `0` height) and an `<a>` that wraps only an `<img>` reports
  `0x0`. The clickable geometry has to be accumulated from the parley runs whose
  brush points at the `<a>` node; that is what `outline()` does, which is why
  `link 176.2,312.6 125.7x20.4` lines up with the orange button in the PNG.
  `href` is just an attribute (`ElementData::attr(local_name!("href"))`); Blitz
  tracks link targets for cursor and navigation, not as a separate API.
- **Images**: `<img>` nodes carry `ElementData::image_data()`: `ImageData::Raster`
  with `width`, `height` and RGBA bytes when something supplied the file, or
  `ImageData::None` when nothing did. With Blitz's default `DummyNetProvider` and
  no resources, every image in this corpus stays `None`, so it is *never*
  fetched: exactly the Mailrail rule, blocked images stay blocked. The reserved
  box comes from CSS and attributes alone, which is enough for images with
  explicit `width`/`height` (`list-item.png` keeps `50x50`) and collapses to a
  zero height for `hero-wide.png` (`525x0`) and the logo (`87x0`).
- **Positions**: taffy stores each node's `location` relative to its parent, so
  absolute coordinates are the sum along the ancestor chain. Reading
  `final_layout` without that sum yields text at `y = 0` inside table cells.

The probe rasterises what Blitz paints, so text, backgrounds, borders and link
styling are visually verifiable; only the missing image pixels are blank.

## What it guarantees

- The result never exceeds the requested viewport, in cells.
- Control characters (C0, DEL, C1) are stripped before text leaves the engine, so
  a message cannot drive the terminal.
- `script`, `style` and `head` content is never rendered.
- A viewport without visible size, or a document that is not base64 UTF-8, is an
  error and produces no result.

## Undecided

`html2text` decorates emphasis as `**bold**` and turns links into reference
markers; the engine strips the markers and inlines `text (url)` so the output is
plain cells. Real styling spans and clickable links need the annotated decorator,
which is private in `html2text` 0.16, or a layout engine such as Blitz. The
probe shows Blitz answers the geometry question; whether it becomes the engine
depends on the text-block protocol shape, which still reports terminal cells
rather than pixel boxes.
