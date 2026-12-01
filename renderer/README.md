# mailrail-renderer

Rust side of the renderer split. It speaks the line-JSON protocol defined in
[`internal/render`](../internal/render/render.go): one request line on stdin, one
result line on stdout, then exit. It never fetches anything; resources arrive
inside the request.

The current engine converts HTML to terminal text with `html2text` and reports
`text` only. Layout geometry for images, links and styling comes next; the
protocol already carries those blocks.

## Build and use

```sh
mise exec rust@latest -- cargo build --release
cargo test
```

The Go side is exercised against this binary:

```sh
MAILRAIL_RUST_ENGINE="$PWD/renderer/target/release/mailrail-renderer" go test ./internal/render/
```

Without that variable, the cross-language tests skip and the package stays
buildable on a machine without Rust.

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
which is private in `html2text` 0.16, or a layout engine such as litehtml.
