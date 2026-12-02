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
//!
//! Every assertion of the form "the log lacks X" first asserts that the source
//! fixture declares X. Without that half, a fixture that lost the construct
//! would make the absence true for the wrong reason and the test would pass
//! vacuously.

mod common;

use std::io::ErrorKind;
use std::net::TcpListener;
use std::path::Path;
use std::process::Command;
use std::time::Duration;
#[cfg(windows)]
use std::process::{Child, ExitStatus, Stdio};
#[cfg(windows)]
use std::time::Instant;

use common::{exclusive_render, fixture_path, load, Scratch};
#[cfg(windows)]
use common::ChildLiveness;
use mailrail_renderer_poc::fixture::{self, Fixture};
use mailrail_renderer_poc::geometry;
use mailrail_renderer_poc::render::{self, Raster, RenderOptions, Size};
use mailrail_renderer_poc::resources::ResourceOrigin;
use mailrail_renderer_poc::{ClientError, JobLimits, RendererClient, DEFAULT_MEMORY_LIMIT_BYTES};
#[cfg(windows)]
use mailrail_renderer_poc::ChildJob;
use serde_json::{json, Value};

const VIEWPORT: Size = Size {
    width: 400,
    height: 600,
};

const GREEN: [u8; 4] = [0, 255, 0, 255];
const RED: [u8; 4] = [255, 0, 0, 255];
const WHITE: [u8; 4] = [255, 255, 255, 255];

/// The colour the `data:` background of `css-resources.html` paints, and the
/// number of bytes the document carries for it.
///
/// Both numbers appear in `docs/renderer/security-validation.md`; pinning them
/// here is what keeps that row from quoting a measurement nothing asserts.
const DATA_BACKGROUND: [u8; 4] = [32, 138, 92, 255];
const DATA_BACKGROUND_BYTES: usize = 88;

/// The three handler attributes `active-content.html` declares, one per line so
/// the test can drop exactly those lines.
const HANDLERS: [&str; 3] = ["onload=", "onerror=", "onclick="];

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
///
/// The removal in (2) is only evidence while the source still declares the three
/// attributes, so the test asserts their presence first: a fixture that lost one
/// would make the two rasters agree for a reason that has nothing to do with the
/// handler being inert.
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
    for attribute in HANDLERS {
        assert!(
            html.contains(attribute),
            "active-content.html has to declare {attribute} before removing it proves anything: {html}"
        );
    }
    let inert_html = without_lines(&html, |line| {
        let trimmed = line.trim_start();
        trimmed.starts_with("onload=")
            || trimmed.starts_with("onerror=")
            || trimmed.starts_with("onclick=")
    });
    for attribute in HANDLERS {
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
/// handed to the net provider. None of these constructs appears in it, so no
/// document was loaded for the iframe, no form was submitted, no refresh was
/// followed, no download started and no plugin was fetched. Every path asserted
/// absent is first asserted present in the fixture, and the log is shown to be
/// live (it records the broken image the provider refused), so each absence is a
/// real absence and not an empty log.
///
/// The rasters agree as well, for the two constructs whose removal leaves the
/// document flow untouched: the iframe box is zero-sized and the meta refresh
/// lives in `<head>`. Removing the form, the links or the plugin elements would
/// move every following box, so their no-paint evidence is the request log, not
/// a raster comparison — which is exactly what
/// `docs/renderer/security-validation.md` says.
#[test]
fn iframes_forms_meta_refresh_and_downloads_produce_no_request() {
    let _guard = exclusive_render();
    let html = read_fixture("active-content.html");

    // Each channel the log is checked for, with the label the failure message
    // needs. The broken image is the control that proves the log is live.
    let channels = [
        ("iframe", "/iframe.html", false),
        ("form action", "/submit", false),
        ("meta refresh", "/meta-refresh", false),
        ("download link", "/download.bin", false),
        ("link target", "/onclick-target", false),
        ("object plugin", "/plugin.swf", false),
        ("embed plugin", "/plugin-embed.swf", false),
        ("broken image", "/onerror.png", true),
    ];
    for (label, path, _) in channels {
        assert!(
            html.contains(&format!("http://127.0.0.1:9{path}")),
            "active-content.html has to declare the {label} URL {path} before its absence from the log means anything: {html}"
        );
    }

    let fixture = load("active-content.html");
    let scene = render::build(&fixture, options()).expect("document lays out");
    let requests = scene.network.requests();

    for (label, path, recorded) in channels {
        let present = requests.iter().any(|url| url.contains(path));
        if recorded {
            assert!(
                present,
                "the {label} {path} is the control that keeps the log live, but it was not recorded: {requests:?}"
            );
        } else {
            assert!(
                !present,
                "the {label} requested {path}, so the construct acted: {requests:?}"
            );
        }
    }
    assert_eq!(scene.network.bytes_delivered(), 0, "nothing was fetched");
    assert!(
        scene.network.deliveries().is_empty(),
        "nothing was delivered: {:?}",
        scene.network.deliveries()
    );

    let baseline = render::rasterise(&scene);
    let scratch = Scratch::new("security-inert-constructs");
    for (name, needle) in [
        ("no-iframe.html", "<iframe"),
        ("no-refresh.html", "http-equiv=\"refresh\""),
    ] {
        assert!(
            html.contains(needle),
            "the source document has to contain {needle} before removing it proves anything: {html}"
        );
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
    assert_eq!(
        local.bytes, DATA_BACKGROUND_BYTES,
        "the delivered data: bytes are exactly the ones the document carries"
    );

    let raster = render::rasterise(&scene);
    assert_eq!(
        pixel(&raster, 100, 50),
        WHITE,
        "a refused background-image from a style rule paints nothing"
    );
    assert_eq!(
        pixel(&raster, 100, 150),
        DATA_BACKGROUND,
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
/// The document points every channel at a real TCP listener this test owns. Of
/// those channels exactly four are resource references the engine resolves —
/// the stylesheet, the two `<img>` sources and the CSS background — so exactly
/// four URLs reach the provider and are refused. The other five (iframe, form
/// action, meta refresh, download link and the plain link) produce no request at
/// all, and each of those five is asserted absent from the log explicitly: the
/// plain link is the one the document claims no request reaches. Then the
/// listener is asked, without blocking, whether anything connected. Zero
/// connections is the proof that no request can leave: a redirect would require
/// a request to follow.
#[test]
fn a_live_local_listener_receives_no_connection() {
    let _guard = exclusive_render();
    let listener = TcpListener::bind(("127.0.0.1", 0)).expect("loopback listener binds");
    let port = listener.local_addr().expect("listener has an address").port();
    let origin = format!("http://127.0.0.1:{port}");

    let html = read_fixture("network-egress.html");
    // `recorded` must reach the provider; `silent` must not. Both lists are
    // asserted against the fixture first, so neither absence is vacuous.
    let recorded = [
        "egress.css",
        "egress-image.png",
        "egress-redirect",
        "egress-background.png",
    ];
    let silent = [
        "egress-frame.html",
        "egress-submit",
        "egress-refresh",
        "egress-download.bin",
        "egress-page",
    ];
    for path in recorded.iter().chain(silent.iter()) {
        assert!(
            html.contains(&format!("{{{{RESOURCE_ORIGIN}}}}/{path}")),
            "network-egress.html has to declare {path} before its presence or absence in the log means anything: {html}"
        );
    }

    let fixture = load("network-egress.html");
    let scene = render::build_with_resources(&fixture, options(), None, &origin)
        .expect("document lays out");
    let requests = scene.network.requests();

    for path in recorded {
        assert!(
            requests.iter().any(|request| request == &format!("{origin}/{path}")),
            "{origin}/{path} was not recorded: {requests:?}"
        );
    }
    for path in silent {
        assert!(
            requests.iter().all(|request| !request.contains(path)),
            "{origin}/{path} was requested, so that channel acted: {requests:?}"
        );
    }
    assert_eq!(
        requests.len(),
        recorded.len(),
        "exactly the four resource references reach the provider: {requests:?}"
    );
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

/// D.10 — what the renderer process can touch today.
///
/// The renderer is an ordinary child process, and this test drives it the way
/// Mailrail does: [`RendererClient`] spawns `render-poc ipc --stdio`, so the
/// document is parsed and laid out by the child, not by this test binary. That is
/// what makes the result a statement about the process and not about the library
/// linked into the test.
///
/// Two facts, both measured at the process boundary:
///
/// 1. a fixture outside the crate, in the system temporary directory, is loaded
///    and laid out by that child when the child's `--root` is the temporary
///    directory — "any file the user can read, this process can read";
/// 2. the same file is refused with `forbidden_path` when the child's `--root`
///    is the crate, so the only restriction in place is the path comparison in
///    `fixture_from_params`, not an operating-system mechanism.
///
/// Nothing here claims a sandbox: `docs/renderer/security-validation.md` §5
/// records the isolation facts and the mechanism that would change them.
#[test]
fn the_renderer_reads_any_file_the_process_can_read() {
    let scratch = Scratch::new("security-isolation");
    let path = scratch.join("outside-the-crate.html");
    std::fs::write(
        &path,
        b"<!doctype html><html><body><p>mailrail-d10-outside-crate-file</p></body></html>",
    )
    .expect("the scratch fixture is writable");

    let crate_root = Path::new(env!("CARGO_MANIFEST_DIR"));
    let canonical = std::fs::canonicalize(&path).expect("the scratch fixture resolves");
    assert!(
        !canonical.starts_with(crate_root),
        "the fixture has to live outside the crate: {}",
        canonical.display()
    );
    let viewport = Size::new(320, 200);

    // The child is rooted at the temporary directory, which is all the renderer
    // needs to read a file that no crate-local root would cover.
    let mut client = RendererClient::new(env!("CARGO_BIN_EXE_render-poc")).with_root(scratch.path());
    let document = client
        .load_document(&path, viewport, 0.0)
        .expect("the child loads a file outside the crate");
    let layout = client
        .call(
            "get_layout",
            json!({"document_id": document}),
            Duration::from_secs(30),
        )
        .expect("the child lays the document out");
    let runs = layout.value["outline"]["text_runs"]
        .as_array()
        .expect("the outline carries text runs");
    let text: String = runs
        .iter()
        .filter_map(|run| run.get("text").and_then(|text| text.as_str()))
        .collect();
    assert!(
        text.contains("mailrail-d10-outside-crate-file"),
        "the child renders the file outside the crate, not denies it: {text}"
    );
    let pid = client.child_id().expect("a renderer process is running");
    assert_ne!(
        pid,
        std::process::id(),
        "the read above happened in the spawned renderer, not in the test process"
    );

    // The same file, refused when the same binary is rooted at the crate: the
    // restriction is a path check on the argument, and it is the only one.
    let mut confined = RendererClient::new(env!("CARGO_BIN_EXE_render-poc")).with_root(crate_root);
    let error = confined
        .load_document(&path, viewport, 0.0)
        .expect_err("a file outside --root is refused");
    assert!(
        matches!(&error, ClientError::Api { code, .. } if code == "forbidden_path"),
        "the refusal names the root check: {error:?}"
    );
    let confined_pid = confined.child_id().expect("a renderer process is running");
    assert_ne!(
        confined_pid, pid,
        "the refused load has to be a second spawned process, not the first child"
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

/// D.10 — the child does not inherit the parent's environment.
///
/// The sentinel never enters this process: `Command::env` puts it in the
/// environment of `isolation-probe --env-client` only. That probe is the
/// renderer's immediate parent and it reports the sentinel it sees, so the
/// "nobody put it anywhere" half still holds without calling `set_var` on a
/// process whose environment other tests read and whose children spawn in
/// parallel.
///
/// The child is the real `RendererClient` spawn path — the same function
/// `ensure_started` uses — with the protocol double from
/// `tests/support/isolation_probe.rs` as the binary, because the answer has to
/// come from inside the child process. Both the pid the child reports and the
/// pid the client owns come back from the probe, so the test still proves the
/// process that answered is the one the client spawned.
#[test]
fn the_child_cannot_see_the_parent_environment() {
    const SENTINEL_VALUE: &str = "this-value-must-not-cross-the-boundary";
    let sentinel = format!("MAILRAIL_D10_SENTINEL_{}", std::process::id());
    assert_eq!(
        std::env::var_os(&sentinel),
        None,
        "the sentinel is never written into this process: it would race every other test"
    );
    let probe = env!("CARGO_BIN_EXE_isolation-probe");
    let output = Command::new(probe)
        .arg("--env-client")
        .arg(&sentinel)
        .arg(probe)
        .env(&sentinel, SENTINEL_VALUE)
        .output()
        .expect("the probe client runs");
    assert!(
        output.status.success(),
        "the probe client failed: {}",
        String::from_utf8_lossy(&output.stderr)
    );
    let report: Value = serde_json::from_slice(&output.stdout).unwrap_or_else(|error| {
        panic!(
            "the probe client reports what it saw as JSON: {error}: {}",
            String::from_utf8_lossy(&output.stdout)
        )
    });

    // Half one: the sentinel existed in the environment of the process that
    // spawned the child, or "the child does not see it" would be true because
    // nobody put it anywhere.
    assert_eq!(
        report["sentinel_present"].as_str(),
        Some(SENTINEL_VALUE),
        "the probe client — the renderer's parent — has to see the sentinel"
    );
    let parent_variables = report["client_variables"]
        .as_u64()
        .expect("the probe client counts its own variables");

    let variables: Vec<&str> = report["child_variables"]
        .as_array()
        .expect("the child reports the variables it sees")
        .iter()
        .filter_map(Value::as_str)
        .collect();
    println!(
        "the child sees {} variables; the client that spawned it has {parent_variables}",
        variables.len()
    );
    assert!(
        !variables.contains(&sentinel.as_str()),
        "the parent environment reached the child: {sentinel} is visible in {variables:?}"
    );
    assert!(
        variables.is_empty(),
        "the child inherits no variables at all, but it sees {variables:?}"
    );
    let child_pid = report["child_pid"]
        .as_u64()
        .expect("the child reports its pid");
    let client_pid = report["client_pid"]
        .as_u64()
        .expect("the probe client reports its own pid");
    assert_ne!(
        child_pid, client_pid,
        "the answer came from the client itself, not from a child it spawned"
    );
    assert_eq!(
        report["child_id"].as_u64(),
        Some(child_pid),
        "the process that answered is the child the client spawned"
    );
}

/// D.10 — the memory cap is enforced, and only declared when it is not.
///
/// On Windows the default limits have to hold: the renderer answers under a
/// 512 MiB cap, and a 1 MiB cap — below the memory the renderer needs to start —
/// kills it before it can answer. Both numbers are read back from the job
/// object, so the report is the operating system's answer and not an echo of
/// the request. Where no job object exists the client has to say so in
/// `unavailable`; that branch cannot pass on Windows.
#[test]
fn the_memory_cap_is_enforced_or_declared_unenforceable() {
    let binary = env!("CARGO_BIN_EXE_render-poc");
    let root = Path::new(env!("CARGO_MANIFEST_DIR"));

    let mut working = RendererClient::new(binary).with_root(root);
    working
        .call("get_metrics", json!({}), Duration::from_secs(30))
        .expect("the renderer answers under the default limits");
    let report = working.job_report().expect("the client reports its limits");
    if let Some(reason) = report.unavailable.clone() {
        assert!(
            !cfg!(windows),
            "a job object has to be applied on Windows: {reason}"
        );
        return;
    }
    assert_eq!(
        report.memory_limit_bytes,
        Some(DEFAULT_MEMORY_LIMIT_BYTES),
        "the cap is read back from the system"
    );
    assert!(
        report.kill_on_close,
        "kill-on-close is read back too"
    );
    println!("default job report: {report:?}");

    const STARVED: u64 = 1024 * 1024;
    let mut starved = RendererClient::new(binary)
        .with_root(root)
        .with_job_limits(JobLimits {
            memory_bytes: STARVED,
            kill_on_close: true,
        });
    let error = starved
        .call("get_metrics", json!({}), Duration::from_secs(30))
        .expect_err("1 MiB cannot hold a renderer");
    assert!(
        matches!(error, ClientError::Unavailable(_)),
        "the renderer has to die instead of answering: {error:?}"
    );
    let report = starved
        .job_report()
        .expect("the report survives the failed start");
    println!("starved job report: {report:?}, error: {error:?}");
    assert_eq!(
        report.memory_limit_bytes,
        Some(STARVED),
        "the system confirmed the cap that was asked for"
    );
}

/// D.10 — closing the job kills a renderer that never got `shutdown`.
///
/// This is the mechanism behind "an orphan cannot survive": the child is
/// spawned with its stdin pipe held open, it is told nothing, and no code kills
/// it — the job handle is simply closed. If `kill_on_close` were not set the
/// renderer would wait its 300 s idle timeout and the wait below would fail.
#[cfg(windows)]
#[test]
fn closing_the_job_kills_a_renderer_that_never_got_shutdown() {
    let mut child = Command::new(env!("CARGO_BIN_EXE_render-poc"))
        .args(["ipc", "--stdio"])
        .stdin(Stdio::piped())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .spawn()
        .expect("the renderer starts");
    let job = ChildJob::create(JobLimits::default()).expect("the system creates a job object");
    job.assign(child.id())
        .expect("the renderer joins the job object");
    let report = job.report();
    assert_eq!(report.unavailable, None, "the limits are queried, not assumed");
    assert_eq!(report.memory_limit_bytes, Some(DEFAULT_MEMORY_LIMIT_BYTES));
    assert!(report.kill_on_close, "kill-on-close is read back");
    assert!(
        child.try_wait().expect("the child state reads").is_none(),
        "the renderer waits for a request: it is alive before the job closes"
    );

    drop(job);
    // El plazo es el observable: sin el trabajo, este hijo esperaría 300 s de
    // inactividad porque nunca recibió `shutdown`.
    let started = Instant::now();
    wait_for_exit(&mut child, Duration::from_secs(10));
    println!("the renderer died in {:?} after the job closed", started.elapsed());
    assert!(
        started.elapsed() < Duration::from_secs(5),
        "the renderer died within the wait but not from the job: {:?}",
        started.elapsed()
    );
}

/// D.10 — no child survives the client process.
///
/// The client here is `isolation-probe --hold`: it spawns a child through
/// [`RendererClient`], the child stops reading its stdin (`sleep_forever`), and
/// the client is then killed with no orderly shutdown and no `Drop`. Nothing
/// else can end that child — it is not watching a pipe — so its disappearance is
/// the job object acting on the client's death. Without a job the child lives on
/// and the wait below fails.
///
/// Liveness is not a pid poll. The client writes the child's pid *and* the
/// creation time the child reports from inside; this test opens the process once
/// and checks that creation time, so the handle belongs to that child and not to
/// a pid the system has since reused. The handle is then kept until the wait
/// finishes, which both pins the process object — Windows cannot hand its pid to
/// another process while a handle is open — and turns "is it gone?" into one
/// `WaitForSingleObject` on that object.
#[cfg(windows)]
#[test]
fn a_child_does_not_survive_the_client_process() {
    let scratch = Scratch::new("security-orphan");
    let identity_file = scratch.join("child.identity");
    let probe = env!("CARGO_BIN_EXE_isolation-probe");
    let mut client = Command::new(probe)
        .arg("--hold")
        .arg(probe)
        .arg(&identity_file)
        .stdin(Stdio::null())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .spawn()
        .expect("the simulated client starts");
    let identity = wait_for_identity(&identity_file);
    assert_ne!(
        identity.created, 0,
        "the child reports its creation time, so the identity is not just a pid"
    );
    let child = ChildLiveness::open(identity.pid).expect("the child is openable");
    assert_eq!(
        child.created(),
        identity.created,
        "the pid {} now names a different process: the child that reported it is gone",
        identity.pid
    );
    assert!(
        child.is_running(),
        "the child {} is running before the client dies",
        identity.pid
    );

    client.kill().expect("the simulated client is killed");
    let _ = client.wait();

    let started = Instant::now();
    let gone = child.wait_until_gone(Duration::from_secs(10));
    let elapsed = started.elapsed();
    println!(
        "the child {} {} after the client was killed ({elapsed:?})",
        identity.pid,
        if gone { "disappeared" } else { "is still running" }
    );
    assert!(
        gone,
        "the child {} survived the client process",
        identity.pid
    );
}

/// The identity the simulated client recorded: the child's pid and the creation
/// time the child reported from inside.
#[cfg(windows)]
struct ChildIdentity {
    pid: u32,
    created: u64,
}

/// Waits for the identity the simulated client writes, or fails.
#[cfg(windows)]
fn wait_for_identity(path: &Path) -> ChildIdentity {
    let deadline = Instant::now() + Duration::from_secs(60);
    loop {
        if let Ok(text) = std::fs::read_to_string(path) {
            let mut fields = text.split_whitespace();
            if let (Some(pid), Some(created)) = (fields.next(), fields.next()) {
                if let (Ok(pid), Ok(created)) = (pid.parse::<u32>(), created.parse::<u64>()) {
                    return ChildIdentity { pid, created };
                }
            }
        }
        assert!(
            Instant::now() < deadline,
            "the simulated client wrote no identity to {}",
            path.display()
        );
        std::thread::sleep(Duration::from_millis(50));
    }
}

/// Waits for the child to exit, or fails with the time it was given.
#[cfg(windows)]
fn wait_for_exit(child: &mut Child, timeout: Duration) -> ExitStatus {
    let deadline = Instant::now() + timeout;
    loop {
        if let Some(status) = child.try_wait().expect("the child state reads") {
            return status;
        }
        assert!(
            Instant::now() < deadline,
            "the child is still running after {timeout:?}"
        );
        std::thread::sleep(Duration::from_millis(20));
    }
}
