# Fixtures

Every fixture here is either copied unchanged from the repository corpus or
written for this proof of concept. Nothing is invented vendor mail.

| File | Origin | What it exercises |
| --- | --- | --- |
| `newsletter.html` | copied from `testdata/renderer/prueba.html` (sha256 `259219b5f90c831e6cfc658c09588a67dc7817bfcaf2443b13709be85a7c2c13`) | Newsletter layout: nested tables, inline CSS, rounded corners, nine remote images, three links. |
| `cid-image.eml` | copied from `testdata/renderer/receipt.eml` (sha256 `ef94c8dad9d9fbf48034759840187d778998833ee517474a90145da6c0052c37`) | `multipart/related` message with a table-based receipt and one embedded `cid:` PNG. |
| `complex-tables.html` | **synthetic**, written for this crate | Three table levels, remote and relative images, remote CSS, three links, hidden and `opacity: 0` content, a `<script>` that would change the DOM if anything executed it, and a document taller than the viewport. |
| `js-control.html` | **synthetic**, written for this crate | JavaScript control: a green div that a script turns red. Blitz keeps it green; Servo paints it red. |

The two copies are byte-identical to the originals; `cargo test` re-checks that
when the repository corpus is present (`../testdata/renderer/`).

Rules these fixtures follow, matching `testdata/renderer/README.md`:

- No HTTP at render time. Remote images, remote CSS and relative images are
  refused by the renderer's own net provider and reported in the JSON.
- No script execution. `scripting_enabled: false` in the HTML5 parser, and no
  engine in the dependency set.
- `cid:` references resolve from the message itself, by `Content-ID`.
