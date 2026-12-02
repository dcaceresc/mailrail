# Vendored litehtml

`litehtml` 0.10, the HTML/CSS layout engine used by `internal/litehtml`.

- Upstream: https://github.com/litehtml/litehtml
- Version: `v0.10`
- Tarball: https://github.com/litehtml/litehtml/archive/refs/tags/v0.10.tar.gz
- Licenses: `LICENSE` (BSD 3-Clause, litehtml) and `src/gumbo/LICENSE`
  (Apache License 2.0, bundled gumbo parser)

## What was copied

Verbatim from the `litehtml-0.10` tarball:

| Path | Why |
| --- | --- |
| `include/` | Public headers. `include/litehtml.h` and `include/litehtml/*.h`, including the generated `master_css.h`. |
| `src/` | The engine sources and the bundled gumbo parser in `src/gumbo/`. |
| `src/gumbo/LICENSE` | License of the bundled parser. |
| `containers/cairo/` | litehtml's own cairo/pango document container, its borders, gradients and the `render2png` helper. |
| `LICENSE`, `README.md` | Upstream license and readme. |

Not copied, because nothing here builds or runs them: the CMake and Visual
Studio project files, `containers/haiku`, `containers/windows`,
`containers/test`, `doc/` and `support/`.

`containers/cairo/render2png.cpp` is present but not compiled: it renders from
an HTML file and writes a PNG path, while `internal/litehtml/render.cpp` keeps
the document and the image in memory.

## Local modifications

Only one, a byte in `src/num_cvt.cpp`: the file starts with a UTF-8 BOM
(U+FEFF), which GCC tolerates at the start of a source file but rejects when
that file is `#include`d from a wrapper, as `internal/litehtml` does. The BOM was
removed; no other byte changed.

`internal/litehtml/vendor_*.cpp` and `vendor_*.c` are the one-line wrappers that
let cgo compile these sources, which cgo only does for files in its own package
directory. See `internal/litehtml/README.md`.

## Updating

Replace the directories above with the contents of the new tarball, restore the
BOM fix if upstream still ships one, and refresh the wrappers in
`internal/litehtml` to match the file lists in `src/`,
`containers/cairo/` and `src/gumbo/`. Then run:

```bash
go test ./internal/litehtml/ -v
```
