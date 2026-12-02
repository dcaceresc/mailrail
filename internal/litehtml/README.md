# internal/litehtml

An in-process HTML renderer for Go: litehtml 0.10 plus its own cairo/pango
container, behind a tiny C ABI. `Render` takes the document as bytes and returns
PNG bytes, so nothing is written to disk and nothing is fetched.

This package exists to answer spec S1 of `odd/tasks/litehtml-cgo.md`: prove that
litehtml can render the letter corpus from Go, through cgo, without a Rust
component and without a window.

## What it does

- `Render(html []byte, width, height int) ([]byte, error)` draws the document in
  a fixed `width`x`height` viewport and returns a PNG image.
- `RenderWithCSS(html []byte, width, height int, css string)` does the same and
  passes `css` as litehtml's user stylesheet, which applies after the document's
  own styles.
- `Available() bool` reports whether the native renderer is in this binary.
- `Version() string` reports the bundled litehtml version (`0.10`).

The document travels as a NUL terminated UTF-8 string in memory. There is no
temporary HTML file. Images are blocked: `load_image` does nothing and
`get_image` returns `nullptr`, so the renderer resolves no resource and needs no
network. The background is opaque white, matching the reference renders in
`testdata/renderer/`.

## Requirements

Linux, cgo, and the development packages reported by `pkg-config` for:

```text
cairo pangocairo pango gdk-pixbuf-2.0 fontconfig pangoft2 gtk+-3.0
```

Check them in one line:

```bash
pkg-config --exists cairo pangocairo pango gdk-pixbuf-2.0 fontconfig pangoft2 gtk+-3.0 && echo ready
```

GTK3 is needed only because litehtml's cairo container and its PNG helper link
against GDK; the renderer opens no GTK window.

## Build and test

No system install, no `cmake`, no prebuilt object or archive is required: cgo
compiles the vendored C and C++ sources with `gcc`/`g++` while it builds this
package.

```bash
# compile the package and its C++ glue
go build ./internal/litehtml/

# run the renderer tests; they render testdata/renderer/prueba.html at 525x958
go test ./internal/litehtml/ -v

# the whole module
go test ./...

# cross-compilation must keep working thanks to the stub
GOOS=windows GOARCH=amd64 go build ./...
```

Render the corpus document to a PNG and inspect it:

```bash
go run ./internal/litehtml/cmd/litehtmlpng \
  -width 525 -height 958 -o /tmp/prueba.png testdata/renderer/prueba.html
identify /tmp/prueba.png
```

`litehtmlpng` prints the absolute path of the image it wrote; `identify` should
report `PNG 525x958`.

The first build compiles 74 translation units and takes a few seconds per file,
12 at a time; the Go build cache makes later builds and test runs fast. The
tests skip, instead of failing, wherever `Available()` is false.

## Layout

| Path | Contents |
| --- | --- |
| `litehtml.go` | `//go:build linux && cgo` wrapper: cgo flags and `Render`, `Available`, `Version`. |
| `litehtml_stub.go` | `//go:build !linux \|\| !cgo` stub: `Available()` is false and `Render` returns an error. |
| `render.cpp` | The C ABI implementation: builds the document with litehtml's own `container_cairo_pango`, draws it into a cairo surface and streams the PNG out of memory. |
| `mailrail_litehtml.h` | The C ABI shared by `render.cpp` and the Go wrapper. |
| `vendor_*.cpp`, `vendor_*.c` | One-line wrappers, one per vendored source file (see below). |
| `cmd/litehtmlpng` | Command that renders one file to a PNG for inspection. |
| `../../third_party/litehtml` | Unmodified litehtml 0.10 sources, see `VENDOR.md` there. |

### Why one wrapper per vendored source file

cgo compiles only the C and C++ files that sit directly in the package
directory, never files in subdirectories, so the vendored sources are compiled
through one-line wrappers such as:

```c++
// Wrapper so cgo compiles third_party/litehtml/src/document.cpp as its own translation unit.
#include "../../third_party/litehtml/src/document.cpp"
```

Each wrapper keeps one vendored file in its own translation unit, exactly as
upstream's CMake build does. That matters: litehtml has files that define
preprocessor macros such as `in` (an alias for `/` in `src/internal.h`), `out`,
`NULL` and `offset`, and those macros break unrelated sources when two files end
up in the same translation unit. Wrappers also keep file-local statics and
anonymous namespaces from colliding.

When litehtml is updated, add or remove wrappers for the sources that come or
go; `VENDOR.md` records the exact upstream version. Wrappers are generated
mechanically from the vendored tree:

```bash
for f in third_party/litehtml/src/*.cpp; do
  base=$(basename "$f")
  printf '// Wrapper so cgo compiles %s as its own translation unit.\n#include "../../%s"\n' "$f" "$f" \
    > "internal/litehtml/vendor_src_${base%.cpp}.cpp"
done
```

Use the `vendor_src_`, `vendor_cairo_` and `vendor_gumbo_` prefixes for
`src/`, `containers/cairo/` and `src/gumbo/` respectively.

## Limits

- Fixed viewport: the document is laid out at `width` and clipped at `height`.
  There is no scrolling and no "render to the document's own height".
- No images, no external CSS, no scripts, no network. Blocked images reserve no
  space, so a body that leans on images collapses; that is litehtml behaviour,
  not a bug here.
- No `@font-face`, no `letter-spacing`, no `text-shadow`, no `transform`.
- FreeType and fontconfig decide the glyphs; the same document can differ from
  Chromium by a line break, as `testdata/renderer/README.md` records.
