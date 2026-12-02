# Fixtures

Every fixture here is either copied unchanged from the repository corpus or
written for this proof of concept. Nothing is invented vendor mail: no file
claims to be a real message from a real sender.

| File | Origin | What it exercises |
| --- | --- | --- |
| `newsletter.html` | copied from `testdata/renderer/prueba.html` (sha256 `259219b5f90c831e6cfc658c09588a67dc7817bfcaf2443b13709be85a7c2c13`) | Newsletter layout: nested tables, inline CSS, rounded corners, nine remote images, three links. |
| `cid-image.eml` | copied from `testdata/renderer/receipt.eml` (sha256 `ef94c8dad9d9fbf48034759840187d778998833ee517474a90145da6c0052c37`) | `multipart/related` message with a table-based receipt and one embedded `cid:` PNG. |
| `complex-tables.html` | **synthetic**, written for this crate | Three table levels, remote and relative images, remote CSS, three links, hidden and `opacity: 0` content, a `<script>` that would change the DOM if anything executed it, and a document taller than the viewport. |
| `js-control.html` | **synthetic**, written for this crate | JavaScript control: a green div that a script turns red. Blitz keeps it green; Servo paints it red; Chromium keeps it green under the comparison policy (`render-poc probe`). |
| `password-reset.html` | **synthetic**, written for this crate | Password reset: table layout, a verification code with `letter-spacing`, a button, a remote logo that stays blocked, and a footer with a `border-top`. |
| `plain-text.eml` | **synthetic**, written for this crate | A message with no `text/html` part. The `text/plain` body becomes a preformatted monospaced document: escaped, no markup interpreted, no line break invented. |
| `base64-images.html` | **synthetic**, written for this crate | Inline `data:` images: one valid PNG payload that renders, and one payload that is not base64 and is reported as `image-undecodable`. |
| `invalid-html.html` | **synthetic**, written for this crate | Malformed HTML 5: unclosed elements, a stray end tag, unquoted attributes, a `<table>` without rows, a `<p>` inside a `<p>`, an unknown element, and a `<script>` that must never run. |
| `parser-diagnostics.html` | **synthetic**, written for this crate | Four HTML5 parse errors that `blitz-html` reports through `println!`. The IPC tests load it to prove those lines reach stderr and never a protocol frame. |
| `responsive-css.html` | **synthetic**, written for this crate | Responsive CSS: `max-width`, percentage widths, a fluid image, two media queries (480 px and 700 px) and a two-column block that stacks below 480 px. |
| `long-message.html` | **synthetic**, generated from one template | Forty repeated sections, generated rather than hand-written forty times, so the document is far taller than a 958 px viewport. |
| `multi-line-links.html` | **synthetic**, written for this crate | Links that wrap over several lines, a link split by `<b>`/`<i>`, a link wrapping a block image, and two links in one paragraph. |
| `font-metrics.html` | **synthetic**, written for this crate | The same string at the same size in seven families (Arial, Helvetica, `sans-serif`, Georgia, `serif`, `monospace`, Arial bold), so the glyph extent each engine draws can be measured line by line. |
| `unicode-emoji.html` | **synthetic**, written for this crate | Latin accents, Greek, Cyrillic, Hebrew and Arabic (right-to-left), CJK, combining marks, emoji including a zero-width-joiner sequence, and a monospaced row. |
| `active-content.html` | **synthetic**, written for this crate | Active content that must never act: `onload`, `onerror` and `onclick` handlers on three green markers (each would repaint its marker red), an iframe, a form with an action, a meta refresh, a download link, an `object` and an `embed`. Every URL points at `127.0.0.1:9`. |
| `active-content-executed.html` | **synthetic**, written for this crate | Companion of `active-content.html`: the same document with the handlers' effect written as static CSS, so the red target pixels show what a handler would have changed. |
| `css-resources.html` | **synthetic**, written for this crate | Every CSS resource channel: a `<link>` stylesheet, an `@import`, an `@font-face src`, a `background-image` from a `<style>` rule and one from an inline `style`, plus a `data:` background whose bytes are already local. |
| `resource-targets.html` | **synthetic**, written for this crate | Eleven `<img>` elements pointing at `file://` paths, an absolute Windows path, `localhost`, `127.0.0.1`, 10/8, 192.168/16, both ends of 172.16/12, IPv6 loopback and IPv4-mapped loopback. |
| `network-egress.html` | **synthetic**, written for this crate | Egress control: every channel (image, stylesheet, iframe, form action, meta refresh, download, CSS background, link and a would-be redirect) carries `{{RESOURCE_ORIGIN}}`, which a test replaces with the origin of a local listener it owns. |

The two copies are byte-identical to the originals; `cargo test` re-checks that
when the repository corpus is present (`../testdata/renderer/`), and
`src/sha256.rs` re-checks the newsletter digest.

Rules these fixtures follow, matching `testdata/renderer/README.md`:

- No HTTP at render time. Remote images, remote CSS and relative images are
  refused unless a local resource map supplies them, and every refusal is in the
  JSON.
- No script execution. `scripting_enabled: false` in the HTML5 parser, and no
  engine in the dependency set. `invalid-html.html` and `complex-tables.html`
  carry a script that would leave a visible marker if anything ran it.
- `cid:` references resolve from the message itself, by `Content-ID`.
- `data:` references are decoded from the document itself, in process.
- The active-content and resource-target fixtures are asserted by
  `tests/security.rs`, which is also where the sanitisation and network rules
  behind `docs/renderer/security-validation.md` are proven.

## Generated comparison variants

`variants/` holds the four derivatives of `newsletter.html` that the comparison
renders. They are **generated**, not hand-edited copies: running

```sh
./target/release/render-poc variants
```

reads `fixtures/newsletter.html` and writes, with no other input:

| Generated file | How it was produced |
| --- | --- |
| `variants/newsletter.blocked.html` | The corpus document, unchanged: it keeps its nine `https://` image URLs so both engines can be told to block them. |
| `variants/newsletter.local.html` | The same document with each remote image `src` rewritten to `{{RESOURCE_ORIGIN}}/img/…`, a URL the resource map and the local server both answer. `{{RESOURCE_ORIGIN}}` is substituted at run time (`http://127.0.0.1:<port>` for Chromium, a fixed default for a plain `render`), so the file stays reproducible. |
| `variants/newsletter.placeholders.html` | The same document with every `<img>` replaced by a Mailrail marker: declared pixel dimensions kept, alt text shown, `data-mailrail-blocked-src` carrying the original URL. Produced by the same policy `render --blocked-images=markers` applies. |
| `variants/newsletter.no-images.html` | The same document with every `<img>` element removed. |

The same command writes `resources/newsletter/` (the bytes for the `local`
variant) and `resources/newsletter.tsv` (the mapping file):

- The nine image references point at nine files on the public internet. This lab
  fetches nothing, so the bytes are **generated stand-ins**, labelled as such:
  one PNG per distinct URL, drawn deterministically from the URL, at the
  dimensions the markup declares (`100x30` logo, `560x…` hero, `50x50` list item
  twice, `44x44` per social icon, `1x1` tracker). Where the markup declares only
  a width, the stand-in uses a documented 2:1 fallback, because the real
  intrinsic ratio is exactly what is not available offline. Every stand-in is
  listed with its size, fallback and sha256 in the JSON `variants` prints.
- Both engines receive these exact bytes: Blitz through the resource map,
  Chromium through the local HTTP server. The comparison therefore measures box
  geometry, spacing and painting — not the artwork of images nobody has.

`cargo test --test variants` re-generates the documents and asserts they are
byte-identical to the committed files, so a hand edit is a failing test.
