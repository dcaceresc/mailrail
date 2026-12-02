//! The Servo backend: honest geometry report, process capture, timeout, cost.
//!
//! Tests that need the real `servoshell` binary skip when it is not cached and
//! `MAILRAIL_SERVOSHELL` is not set; the geometry report and the process
//! handling are tested with fake binaries so they run everywhere.

mod common;

use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};

use mailrail_renderer_poc::fixture;
use mailrail_renderer_poc::render::{Raster, Size};
use mailrail_renderer_poc::servo::{self, BinarySource, Servo};

const NOISE: &str = "SERVER NOISE";

/// A fake `servoshell` that copies a prepared PNG into the `-o` path and writes
/// noise to both streams.
#[cfg(unix)]
fn fake_servo(scratch: &common::Scratch, png: &Path) -> PathBuf {
    use std::os::unix::fs::PermissionsExt;

    let path = scratch.join("fake-servoshell.sh");
    let script = format!(
        "#!/bin/sh\n\
         echo '{NOISE} ON STDOUT'\n\
         echo '{NOISE} ON STDERR' >&2\n\
         out=''\n\
         while [ $# -gt 0 ]; do\n\
           case \"$1\" in\n\
             -o) out=\"$2\"; shift 2 ;;\n\
             *) shift ;;\n\
           esac\n\
         done\n\
         cp '{}' \"$out\"\n",
        png.display()
    );
    std::fs::write(&path, script).expect("fake servoshell is written");
    let mut permissions = std::fs::metadata(&path).expect("script exists").permissions();
    permissions.set_mode(0o755);
    std::fs::set_permissions(&path, permissions).expect("script is executable");
    path
}

#[cfg(unix)]
fn fake_hanging_servo(scratch: &common::Scratch) -> (PathBuf, PathBuf) {
    use std::os::unix::fs::PermissionsExt;

    let child_file = scratch.join("child.pid");
    let path = scratch.join("hanging-servoshell.sh");
    let script = format!(
        "#!/bin/sh\n\
         sleep 30 &\n\
         echo $! > '{}'\n\
         wait\n",
        child_file.display()
    );
    std::fs::write(&path, script).expect("fake servoshell is written");
    let mut permissions = std::fs::metadata(&path).expect("script exists").permissions();
    permissions.set_mode(0o755);
    std::fs::set_permissions(&path, permissions).expect("script is executable");
    (path, child_file)
}

fn tiny_png(scratch: &common::Scratch) -> PathBuf {
    let path = scratch.join("tiny.png");
    let raster = Raster {
        width: 2,
        height: 2,
        rgba: vec![0u8, 0, 0, 255].repeat(4),
    };
    mailrail_renderer_poc::render::write_png(&path, &raster).expect("PNG is written");
    path
}

#[test]
fn outline_states_that_servo_exposes_no_geometry() {
    let fixture = fixture::load(&common::fixture_path("newsletter.html")).expect("fixture loads");
    let outline = servo::outline(&fixture, Size::new(525, 400));

    assert_eq!(outline.engine, "servo");
    assert_eq!(outline.engine_release, servo::RELEASE);
    assert!(!outline.geometry.available, "no geometry is invented");
    assert!(
        outline.geometry.reason.contains("no layout output"),
        "{}",
        outline.geometry.reason
    );
    assert!(outline.text_runs.is_empty());
    assert!(outline.links.is_empty());
    assert!(outline.images.is_empty());
    assert!(
        outline.limitations.iter().any(|note| note.contains("JavaScript")),
        "the report says Servo runs scripts"
    );
    assert!(
        outline
            .limitations
            .iter()
            .any(|note| note.contains("remote resources")),
        "the report says Servo fetches remote resources"
    );

    // The JSON keeps the same shape a caller already parses for Blitz.
    let value = serde_json::to_value(&outline).expect("outline is serialisable");
    assert_eq!(value["geometry"]["available"], serde_json::Value::Bool(false));
    assert_eq!(value["text_runs"], serde_json::Value::Array(Vec::new()));
    assert_eq!(value["viewport"]["width"], 525);
}

#[test]
fn outline_reports_unresolved_cid_references() {
    let fixture = fixture::load(&common::fixture_path("cid-image.eml")).expect("fixture loads");
    let outline = servo::outline(&fixture, Size::new(525, 400));

    assert_eq!(outline.fixture_kind, "eml");
    assert!(
        outline
            .limitations
            .iter()
            .any(|note| note.contains("cid: references are not resolved")),
        "the cid limitation is stated: {:?}",
        outline.limitations
    );
}

#[test]
fn outline_never_needs_the_binary() {
    // `outline` reads nothing from Servo, so it must succeed whether or not the
    // binary is installed: no download, no process, no invented box.
    let fixture = fixture::load(&common::fixture_path("complex-tables.html")).expect("fixture loads");
    let outline = servo::outline(&fixture, Size::new(320, 240));
    assert!(!outline.geometry.available);
    match outline.binary.available {
        true => assert!(outline.binary.path.is_some()),
        false => assert!(outline.binary.reason.is_some()),
    }
}

#[cfg(unix)]
#[test]
fn a_fake_binary_is_captured_and_its_noise_is_not_printed() {
    let scratch = common::Scratch::new("servo-fake");
    let png = tiny_png(&scratch);
    let binary = fake_servo(&scratch, &png);
    let servo = Servo::from_path(&binary, BinarySource::Environment).expect("fake binary is usable");

    let fixture = fixture::load(&common::fixture_path("newsletter.html")).expect("fixture loads");
    let output = scratch.join("fake.png");
    let run = servo::render(
        &servo,
        &fixture,
        Size::new(320, 240),
        &output,
        Duration::from_secs(10),
    )
    .expect("the fake binary succeeds");

    assert!(run.stdout.contains(NOISE), "stdout was captured");
    assert!(run.stderr.contains(NOISE), "stderr was captured");
    assert_eq!(run.exit_code, Some(0));
    let bytes = std::fs::read(&output).expect("the fake binary wrote the PNG");
    assert_eq!(&bytes[..8], b"\x89PNG\r\n\x1a\n");
}

#[cfg(unix)]
#[test]
fn a_timeout_kills_the_whole_process_tree() {
    let scratch = common::Scratch::new("servo-timeout");
    let (binary, child_file) = fake_hanging_servo(&scratch);
    let servo = Servo::from_path(&binary, BinarySource::Environment).expect("fake binary is usable");

    let fixture = fixture::load(&common::fixture_path("newsletter.html")).expect("fixture loads");
    let started = Instant::now();
    let error = servo::render(
        &servo,
        &fixture,
        Size::new(320, 240),
        &scratch.join("never.png"),
        Duration::from_millis(400),
    )
    .err()
    .expect("a hanging render cannot succeed");
    let elapsed = started.elapsed();

    assert!(error.contains("timeout"), "{error}");
    assert!(
        elapsed < Duration::from_secs(10),
        "the timeout fired, it did not wait for sleep 30: {elapsed:?}"
    );

    let child_pid: u32 = std::fs::read_to_string(&child_file)
        .expect("the fake binary recorded its child")
        .trim()
        .parse()
        .expect("the recorded pid is a number");
    // Give the signal a moment to be reaped, then check /proc.
    std::thread::sleep(Duration::from_millis(200));
    assert!(
        !Path::new(&format!("/proc/{child_pid}")).exists(),
        "the grandchild {child_pid} was killed with the tree"
    );
}

#[test]
fn cache_location_is_inside_the_crate() {
    let cache = servo::cache_dir();
    assert!(
        cache.starts_with(env!("CARGO_MANIFEST_DIR")),
        "{} is inside the crate",
        cache.display()
    );
    assert!(cache.ends_with("servo-0.8.0"));
}

fn cached_servo() -> Option<Servo> {
    match servo::locate_cached() {
        Ok(servo) => Some(servo),
        Err(reason) => {
            eprintln!("skipping: {reason}");
            None
        }
    }
}

#[test]
fn servo_renders_the_fixtures_when_the_binary_is_available() {
    let Some(servo) = cached_servo() else {
        return;
    };
    let scratch = common::Scratch::new("servo-render");

    for name in ["newsletter.html", "complex-tables.html"] {
        let fixture = fixture::load(&common::fixture_path(name)).expect("fixture loads");
        let output = scratch.join(&format!("{name}.png"));
        let run = servo::render(
            &servo,
            &fixture,
            Size::new(320, 240),
            &output,
            servo::DEFAULT_TIMEOUT,
        )
        .expect("servoshell renders the fixture");

        assert_eq!(run.exit_code, Some(0));
        assert_eq!(run.cid_references, 0, "{name} has no cid: references");
        let bytes = std::fs::read(&output).expect("raster exists");
        assert_eq!(&bytes[..8], b"\x89PNG\r\n\x1a\n");
        assert!(bytes.len() > 512, "{name} produced a real raster");
    }
}

#[test]
fn servo_reports_that_cid_images_are_not_resolved() {
    let Some(servo) = cached_servo() else {
        return;
    };
    let scratch = common::Scratch::new("servo-cid");
    let fixture = fixture::load(&common::fixture_path("cid-image.eml")).expect("fixture loads");
    let output = scratch.join("cid.png");
    let run = servo::render(
        &servo,
        &fixture,
        Size::new(320, 240),
        &output,
        servo::DEFAULT_TIMEOUT,
    )
    .expect("servoshell renders the message");

    assert_eq!(run.cid_references, 1, "the message carries one cid: image");
    assert!(run.cid_unresolved());
    assert!(output.exists(), "the rest of the message still renders");
}

#[test]
fn servo_bench_measures_the_process_tree() {    let Some(servo) = cached_servo() else {
        return;
    };
    let fixture = fixture::load(&common::fixture_path("newsletter.html")).expect("fixture loads");
    let report = servo::bench(&servo, &fixture, Size::new(525, 958), servo::DEFAULT_TIMEOUT)
        .expect("bench runs");

    assert_eq!(report.engine, "servo");
    assert_eq!(report.process.runs, 3);
    assert!(report.warm_render_ms > 0.0);
    assert!(report.warm_render_repeat_ms > 0.0);
    assert!(report.cold_start_ms.is_some_and(|value| value > 0.0));

    let ids: Vec<&str> = report.targets.iter().map(|target| target.id).collect();
    assert_eq!(
        ids,
        vec![
            "S3-cold-start",
            "S3-base-memory",
            "S3-viewer-memory",
            "S3-message-render",
        ]
    );
    for target in &report.targets {
        match target.measured {
            Some(measured) => assert_eq!(target.pass, Some(measured < target.limit)),
            None => assert_eq!(target.pass, None),
        }
    }

    match report.peak_rss_mb {
        Some(peak) => {
            assert!(peak > 0.0);
            // The whole point of the comparison: a browser engine is far over
            // the 100 MB target. This asserts the measurement exists and is
            // reported, not that it passes.
            assert_eq!(report.targets[2].measured, Some(peak));
        }
        None => assert_eq!(report.targets[2].pass, None),
    }
}

/// `fixtures/js-control.html` starts green and a script turns it red.
const JS_CONTROL_MARKER: (u32, u32) = (100, 50);
const JS_CONTROL_GREEN: [u8; 4] = [0, 255, 0, 255];
const JS_CONTROL_RED: [u8; 4] = [255, 0, 0, 255];

#[test]
fn blitz_keeps_the_javascript_control_green() {
    let raster = common::raster("js-control.html", 240, 160);
    let png = common::decode_png(&png_bytes(&raster));
    assert_eq!(
        png.pixel(JS_CONTROL_MARKER.0, JS_CONTROL_MARKER.1),
        JS_CONTROL_GREEN,
        "Blitz never runs the script"
    );
}

#[test]
fn servo_paints_the_javascript_control_red() {
    let Some(servo) = cached_servo() else {
        return;
    };
    let scratch = common::Scratch::new("servo-js-control");
    let fixture = fixture::load(&common::fixture_path("js-control.html")).expect("fixture loads");
    let output = scratch.join("js.png");
    servo::render(
        &servo,
        &fixture,
        Size::new(240, 160),
        &output,
        servo::DEFAULT_TIMEOUT,
    )
    .expect("servoshell renders the control");

    let png = common::decode_png(&std::fs::read(&output).expect("raster exists"));
    assert_eq!(
        png.pixel(JS_CONTROL_MARKER.0, JS_CONTROL_MARKER.1),
        JS_CONTROL_RED,
        "Servo runs the script, so this backend cannot honour the no-JavaScript rule"
    );
}

fn png_bytes(raster: &Raster) -> Vec<u8> {
    let scratch = common::Scratch::new("png-encode");
    let path = scratch.join("raster.png");
    mailrail_renderer_poc::render::write_png(&path, raster).expect("PNG is written");
    std::fs::read(&path).expect("PNG is readable")
}
