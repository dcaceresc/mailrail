//! Section 9 of `docs/renderer/phase2-plan.md`: active content, resource access,
//! redirects and process isolation.
//!
//! Every assertion here goes through the real Blitz path used by `render` and
//! `outline`: `render::build` parses the document with the same
//! `LocalNetProvider`, then `render::rasterise` paints it. Nothing is stubbed, no
//! assertion checks that a setting exists, and every fixture is local.
//!
//! What the measurements say, and why the tests are written the way they are:
//!
//! * Blitz 0.2 has no script engine, no event loop, no browsing context and no
//!   HTTP client. An iframe, a form action, a meta refresh, a download link and
//!   the `object`/`embed` elements therefore produce **no request at all**: the
//!   net provider, which records every URL Blitz asks for, is never called for
//!   them. That absence is the observable fact the tests pin, together with the
//!   pixels.
//! * A resource reference Blitz *does* resolve (an `<img src>`, a stylesheet, a
//!   CSS `background-image`) reaches the provider, is recorded, and is refused
//!   unless the bytes are a `cid:` part, a `data:` URI or an entry in the
//!   resource map.
//! * Blitz 0.2 does not fetch `@font-face` sources at all, so the font rule is
//!   proven by the absence of a request; the test says so instead of pretending
//!   the provider refused something.
//! * There is no HTTP client in the dependency graph, so a redirect cannot
//!   occur. The egress test starts a real listener and proves no connection
//!   reaches it.
//!
//! Rendering is serialised through `common::exclusive_render` because
//! `blitz-paint` keeps process-global layer counters.

mod common;

use std::io::ErrorKind;
use std::net::TcpListener;
use std::path::Path;

use common::{exclusive_render, fixture_path, load, Scratch};
use mailrail_renderer_poc::fixture::{self, Fixture};
use mailrail_renderer_poc::geometry;
use mailrail_renderer_poc::render::{self, Raster, RenderOptions, Size};
use mailrail_renderer_poc::resources::ResourceOrigin;

const VIEWPORT: Size = Size {
    width: 400,
    height: 600,
};

const GREEN: [u8; 4] = [0, 255, 0, 255];
const RED: [u8; 4] = [255, 0, 0, 255];
const WHITE: [u8; 4] = [255, 255, 255, 255];

fn options() -> RenderOptions {
    RenderOptions::new(VIEWPORT)
}

fn pixel(raster: &Raster, x: u32, y: u32) -> [u8; 4] {
    let index = ((y * raster.width + x) * 4) as usize;
    [
        raster.rgba[index],
        raster.rgba[index + 1],
        raster.rgba[index + 2],
        raster.rgba[index + 3],
    ]
}

fn first_difference(left: &Raster, right: &Raster) -> String {
    if (left.width, left.height) != (right.width, right.height) {
        return format!(
            "sizes differ: {}x{} vs {}x{}",
            left.width, left.height, right.width, right.height
        );
    }
    for y in 0..left.height {
        for x in 0..left.width {
            if pixel(left, x, y) != pixel(right, x, y) {
                return format!(
                    "first difference at ({x},{y}): {:?} vs {:?}",
                    pixel(left, x, y),
                    pixel(right, x, y)
                );
            }
        }
    }
    "no difference".to_string()
}

/// The document with every line matching `drop` removed.
///
/// The security fixtures keep each handler attribute, the meta refresh and the
/// iframe on their own line for exactly this reason: the test can build a
/// control that differs by one construct, and a control that silently stopped
/// removing anything would be caught by the `contains` assertions in the tests.
fn without_lines(html: &str, drop: impl Fn(&str) -> bool) -> String {
    html.lines()
        .filter(|line| !drop(line))
        .collect::<Vec<_>>()
        .join("\n")
}

fn variant(scratch: &Scratch, name: &str, html: &str) -> Fixture {
    let path = scratch.join(name);
    std::fs::write(&path, html).expect("variant fixture is writable");
    fixture::load(&path).expect("variant fixture loads")
}

fn render_fixture(fixture: &Fixture) -> Raster {
    let scene = render::build(fixture, options()).expect("document lays out");
    render::rasterise(&scene)
}

fn read_fixture(name: &str) -> String {
    std::fs::read_to_string(fixture_path(name)).expect("fixture is readable")
}

/// D.6 — event handlers.
///
/// `active-content.html` declares three markers that are green in the markup;
/// `onload`, `onerror` and `onclick` would each repaint one of them red. The test
/// asserts the same three pixels in three rasters:
///
/// 1. as delivered: green, because no handler ran;
/// 2. with every handler attribute removed: byte-identical to (1), so the
///    handler attributes change no pixel at all;
/// 3. `active-content-executed.html`, where the handlers' effect is static CSS:
///    red at the same coordinates, so a handler that *had* run could not pass.
#[test]
fn html_event_handlers_never_execute() {
    let _guard = exclusive_render();
    let markers = [(100, 50), (100, 150), (100, 250)];

    let active = render_fixture(&load("active-content.html"));
    for (x, y) in markers {
        assert_eq!(
            pixel(&active, x, y),
            GREEN,
            "the marker at ({x},{y}) keeps the colour its markup declares"
        );
    }

    let html = read_fixture("active-content.html");
    let inert_html = without_lines(&html, |line| {
        let trimmed = line.trim_start();
        trimmed.starts_with("onload=")
            || trimmed.starts_with("onerror=")
            || trimmed.starts_with("onclick=")
    });
    for attribute in ["onload=", "onerror=", "onclick="] {
        assert!(
            !inert_html.contains(attribute),
            "the control has to lose {attribute}: {inert_html}"
        );
    }
    let scratch = Scratch::new("security-handlers");
    let inert = render_fixture(&variant(&scratch, "inert.html", &inert_html));
    assert_eq!(
        active,
        inert,
        "removing every handler changes no pixel: {}",
        first_difference(&active, &inert)
    );

    let executed = render_fixture(&load("active-content-executed.html"));
    for (x, y) in markers {
        assert_eq!(
            pixel(&executed, x, y),
            RED,
            "the companion document shows the repaint a handler would cause at ({x},{y})"
        );
    }
}

/// D.6 — iframes, forms, meta refresh and downloads.
///
/// The request log is the whole observable surface: it lists every URL Blitz
/// handed to the net provider. None of these four constructs appears in it, so
/// no document was loaded for the iframe, no form was submitted, no refresh was
/// followed and no download started. The rasters agree: deleting the iframe or
/// the meta refresh from the document changes nothing.
#[test]
fn iframes_forms_meta_refresh_and_downloads_produce_no_request() {
    let _guard = exclusive_render();
    let fixture = load("active-content.html");
    let scene = render::build(&fixture, options()).expect("document lays out");
    let requests = scene.network.requests();

    for path in [
        "/iframe.html",
        "/submit",
        "/meta-refresh",
        "/download.bin",
        "/onclick-target",
        "/plugin.swf",
        "/plugin-embed.swf",
    ] {
        assert!(
            requests.iter().all(|url| !url.contains(path)),
            "{path} was requested, so the construct acted: {requests:?}"
        );
    }
    assert_eq!(scene.network.bytes_delivered(), 0, "nothing was fetched");
    assert!(
        scene.network.deliveries().is_empty(),
        "nothing was delivered: {:?}",
        scene.network.deliveries()
    );

    let baseline = render::rasterise(&scene);
    let html = read_fixture("active-content.html");
    let scratch = Scratch::new("security-inert-constructs");
    for (name, needle) in [("no-iframe.html", "<iframe"), ("no-refresh.html", "http-equiv=\"refresh\"")] {
        let control_html = without_lines(&html, |line| line.contains(needle));
        assert!(
            !control_html.contains(needle),
            "the {name} control has to lose {needle}"
        );
        let control = render_fixture(&variant(&scratch, name, &control_html));
        assert_eq!(
            baseline,
            control,
            "{name}: removing {needle} changes no pixel, so it painted nothing: {}",
            first_difference(&baseline, &control)
        );
    }
}

/// D.7 — resources requested through CSS.
///
/// Four remote CSS resources are recorded and refused: the `<link>` stylesheet,
/// the `@import`, a `background-image` from a `<style>` rule and one from an
/// inline `style` attribute. None is delivered and the two backgrounds that
/// would have painted stay the page background.
///
/// The `data:` background is the exemption: its bytes are already inside the
/// document, the provider delivers them, and the block is painted, which is the
/// pixel proof that "local bytes" and "refused remote bytes" are different
/// outcomes and not two names for the same log entry.
///
/// `@font-face` is reported as it is: Blitz 0.2 never asks for a font source, so
/// no request exists to refuse.
#[test]
fn css_resources_are_refused_and_a_data_uri_is_delivered() {
    let _guard = exclusive_render();
    let scene = render::build(&load("css-resources.html"), options()).expect("document lays out");
    let requests = scene.network.requests();
    let deliveries = scene.network.deliveries();

    for url in [
        "http://127.0.0.1:9/remote.css",
        "http://127.0.0.1:9/imported.css",
        "http://127.0.0.1:9/bg-style.png",
        "http://127.0.0.1:9/bg-inline.png",
    ] {
        assert!(
            requests.iter().any(|request| request == url),
            "{url} was not recorded, so the refusal would be silent: {requests:?}"
        );
        assert!(
            deliveries.iter().all(|delivery| delivery.url != url),
            "{url} was delivered: {deliveries:?}"
        );
    }
    assert_eq!(scene.network.bytes_delivered(), 0, "nothing was fetched");

    // The engine has no font loader; this is the measured reason the font row in
    // docs/renderer/security-validation.md is "no request is made".
    assert!(
        requests.iter().all(|request| !request.contains("remote.woff2")),
        "Blitz 0.2 does not fetch @font-face sources: {requests:?}"
    );

    let local = deliveries
        .iter()
        .find(|delivery| delivery.url.starts_with("data:image/png"))
        .expect("the data: background is delivered");
    assert_eq!(local.origin, ResourceOrigin::DataUri);
    assert_eq!(local.media_type, "image/png");
    assert!(local.bytes > 0, "the local bytes are not empty");

    let raster = render::rasterise(&scene);
    assert_eq!(
        pixel(&raster, 100, 50),
        WHITE,
        "a refused background-image from a style rule paints nothing"
    );
    assert_ne!(
        pixel(&raster, 100, 150),
        WHITE,
        "the data: background is painted from bytes the document already carries"
    );
    assert_eq!(
        pixel(&raster, 100, 250),
        WHITE,
        "a refused background-image from an inline style attribute paints nothing"
    );
}

/// D.8 — `file://`, absolute Windows paths, loopback and private ranges.
///
/// Eleven `<img>` elements, one per address the plan calls out. The assertion
/// has two halves: each address is in the request log (a refusal is recorded,
/// not silently dropped) and no image has bytes, so the refusal is real. The
/// reported reason distinguishes a `file:`-style scheme from an HTTP address.
#[test]
fn local_files_and_private_network_targets_are_refused_and_recorded() {
    let _guard = exclusive_render();
    let fixture = load("resource-targets.html");
    let scene = render::build(&fixture, options()).expect("document lays out");
    let requests = scene.network.requests();
    let outline = geometry::outline(&scene, &fixture);

    // `win.ini` is reached twice: as a `file://` URL and as an absolute Windows
    // path, which Blitz hands to the provider as a relative-looking
    // `c:\Windows\win.ini`. Both are refused.
    for (label, needle, minimum) in [
        ("file URL", "file:///etc/passwd", 1),
        ("Windows file URL", "file:///C:/Windows/win.ini", 1),
        ("absolute Windows path", "win.ini", 2),
        ("localhost", "localhost:9/local.png", 1),
        ("IPv4 loopback", "127.0.0.1:9/loopback.png", 1),
        ("10/8", "10.1.2.3", 1),
        ("192.168/16", "192.168.1.10", 1),
        ("172.16/12 first", "172.16.0.5", 1),
        ("172.16/12 last", "172.31.255.1", 1),
        ("IPv6 loopback", "[::1]", 1),
        ("IPv4-mapped loopback", "mapped.png", 1),
    ] {
        let recorded = requests
            .iter()
            .filter(|request| request.to_ascii_lowercase().contains(&needle.to_ascii_lowercase()))
            .count();
        assert!(
            recorded >= minimum,
            "{label} ({needle}) was not recorded {minimum} time(s), so the refusal would be silent: {requests:?}"
        );
    }
    assert_eq!(scene.network.bytes_delivered(), 0, "nothing was fetched");
    assert!(
        scene.network.deliveries().is_empty(),
        "no image may have bytes: {:?}",
        scene.network.deliveries()
    );

    assert_eq!(outline.images.len(), 11, "one image per address");
    for image in &outline.images {
        assert!(!image.available, "{} must not have bytes", image.src);
        let reason = image
            .blocked_reason
            .as_deref()
            .unwrap_or_else(|| panic!("{} has no block reason", image.src));
        let file_like = image.src.starts_with("file:")
            || image.src.contains("Windows\\win.ini");
        let expected = if file_like {
            "scheme-unsupported"
        } else {
            "remote-blocked"
        };
        assert_eq!(reason, expected, "{}", image.src);
        assert_eq!(image.bytes, None, "{} reported bytes", image.src);
    }
}

/// D.9 — no HTTP client, therefore no egress and no redirect.
///
/// The document points every channel at a real TCP listener this test owns. The
/// renderer records those URLs and refuses them; the listener is then asked,
/// without blocking, whether anything connected. Zero connections is the proof
/// that no request can leave: a redirect would require a request to follow.
#[test]
fn a_live_local_listener_receives_no_connection() {
    let _guard = exclusive_render();
    let listener = TcpListener::bind(("127.0.0.1", 0)).expect("loopback listener binds");
    let port = listener.local_addr().expect("listener has an address").port();
    let origin = format!("http://127.0.0.1:{port}");

    let fixture = load("network-egress.html");
    let scene = render::build_with_resources(&fixture, options(), None, &origin)
        .expect("document lays out");
    let requests = scene.network.requests();

    for path in [
        "egress.css",
        "egress-image.png",
        "egress-redirect",
        "egress-background.png",
    ] {
        assert!(
            requests.iter().any(|request| request == &format!("{origin}/{path}")),
            "{origin}/{path} was not recorded: {requests:?}"
        );
    }
    assert_eq!(scene.network.bytes_delivered(), 0, "nothing was fetched");
    assert!(
        scene.network.deliveries().is_empty(),
        "nothing was delivered: {:?}",
        scene.network.deliveries()
    );

    listener
        .set_nonblocking(true)
        .expect("the listener can be polled without blocking");
    let mut connections = 0;
    loop {
        match listener.accept() {
            Ok(_) => connections += 1,
            Err(error) if error.kind() == ErrorKind::WouldBlock => break,
            Err(error) => panic!("accept failed: {error}"),
        }
    }
    assert_eq!(
        connections, 0,
        "no HTTP client exists, so nothing may connect to {origin}"
    );
}

/// D.9 — the reason the redirect rule is "cannot occur" rather than "validated".
///
/// The lock file lists the whole compiled dependency graph. Without an HTTP
/// client crate there is no code that could issue a request, receive a `3xx` and
/// follow it. The socket test above makes the same point at run time.
#[test]
fn the_dependency_graph_has_no_http_client() {
    let lock = std::fs::read_to_string(Path::new(env!("CARGO_MANIFEST_DIR")).join("Cargo.lock"))
        .expect("Cargo.lock is readable");

    for client in [
        "reqwest",
        "ureq",
        "hyper",
        "curl",
        "isahc",
        "attohttpc",
        "surf",
        "awc",
        "minreq",
        "tiny_http",
        "tokio",
        "async-std",
        "smol",
        "openssl",
        "rustls",
        "native-tls",
        "webpki-roots",
        "h2",
    ] {
        assert!(
            !lock.contains(&format!("name = \"{client}\"")),
            "the lock file contains {client}: an HTTP/TLS client would need redirect validation"
        );
    }
}

/// D.10 — what the process can touch today.
///
/// The renderer is an ordinary child process. A fixture that lives outside the
/// crate is loaded and rendered like any other, which is the measured statement
/// "any file the user can read, this process can read". Nothing here claims a
/// sandbox: `docs/renderer/security-validation.md` records the isolation facts
/// and the mechanism that would change them.
#[test]
fn the_renderer_reads_any_file_the_process_can_read() {
    let _guard = exclusive_render();
    let scratch = Scratch::new("security-isolation");
    let path = scratch.join("outside-the-crate.html");
    std::fs::write(
        &path,
        b"<!doctype html><html><body><p>mailrail-d10-outside-crate-file</p></body></html>",
    )
    .expect("the scratch fixture is writable");

    let crate_root = Path::new(env!("CARGO_MANIFEST_DIR"));
    assert!(
        !path.starts_with(crate_root),
        "the fixture has to live outside the crate: {}",
        path.display()
    );

    let fixture = fixture::load(&path).expect("a file outside the crate loads");
    let scene = render::build(&fixture, options()).expect("document lays out");
    let outline = geometry::outline(&scene, &fixture);
    let text: String = outline
        .text_runs
        .iter()
        .map(|run| run.text.as_str())
        .collect();
    assert!(
        text.contains("mailrail-d10-outside-crate-file"),
        "the file outside the crate is rendered, not denied: {text}"
    );
}

/// The evidence rule from `fixtures/README.md`: every fixture labels itself and
/// is listed, so a reader can tell a synthetic control from a corpus message.
#[test]
fn the_security_fixtures_are_synthetic_and_listed() {
    let readme = std::fs::read_to_string(
        Path::new(env!("CARGO_MANIFEST_DIR")).join("fixtures/README.md"),
    )
    .expect("the fixtures README is readable");

    for name in [
        "active-content.html",
        "active-content-executed.html",
        "css-resources.html",
        "resource-targets.html",
        "network-egress.html",
    ] {
        let text = read_fixture(name);
        assert!(
            text.contains("SYNTHETIC FIXTURE"),
            "{name} labels itself as synthetic"
        );
        assert!(readme.contains(name), "{name} is listed in fixtures/README.md");
    }
}
