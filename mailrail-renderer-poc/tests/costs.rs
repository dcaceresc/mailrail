//! Cost and provenance: the numbers, and where the fixtures came from.

mod common;

use std::path::Path;

use mailrail_renderer_poc::bench;
use mailrail_renderer_poc::render::Size;

#[test]
fn bench_measures_every_spec_target() {
    let _guard = common::exclusive_render();
    let fixture = common::load("newsletter.html");
    let report = bench::bench(&fixture, Size::new(525, 958)).expect("bench runs");

    assert!(report.warm_render_ms > 0.0, "warm render was timed");
    assert!(report.warm_render_repeat_ms > 0.0, "the repeat was timed");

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

    let limits: Vec<f64> = report.targets.iter().map(|target| target.limit).collect();
    assert_eq!(limits, vec![500.0, 50.0, 100.0, 100.0]);

    for target in &report.targets {
        match target.measured {
            Some(measured) => assert_eq!(target.pass, Some(measured < target.limit)),
            None => assert_eq!(target.pass, None, "an unmeasured target never passes"),
        }
    }

    let message_render = &report.targets[3];
    assert_eq!(message_render.measured, Some(report.warm_render_ms));
}

#[test]
fn bench_reports_memory_from_the_process_itself() {
    let _guard = common::exclusive_render();
    let fixture = common::load("newsletter.html");
    let report = bench::bench(&fixture, Size::new(525, 958)).expect("bench runs");

    // This test asserts the shape, not a threshold: the numbers themselves are
    // reported in the README and must not be rounded into a pass.
    match (report.base_rss_mb, report.peak_rss_mb) {
        (Some(base), Some(peak)) => {
            assert!(base > 0.0);
            assert!(peak >= base, "{peak} MB peak >= {base} MB base");
        }
        (None, None) => {
            assert!(report.targets[1].pass.is_none());
            assert!(report.targets[2].pass.is_none());
        }
        other => panic!("memory is either measured or unavailable, got {other:?}"),
    }
}

#[test]
fn fixtures_copied_from_the_repository_are_byte_identical() {
    let corpus = Path::new(env!("CARGO_MANIFEST_DIR")).join("../testdata/renderer");
    if !corpus.is_dir() {
        // The crate stands alone; provenance is re-checked when the repository
        // corpus is next to it.
        eprintln!("skipping: {} is not present", corpus.display());
        return;
    }

    for (ours, theirs) in [
        ("newsletter.html", "prueba.html"),
        ("cid-image.eml", "receipt.eml"),
    ] {
        let ours = std::fs::read(common::fixture_path(ours)).expect("fixture is readable");
        let theirs = std::fs::read(corpus.join(theirs)).expect("corpus file is readable");
        assert_eq!(ours, theirs, "{ours:?} is a copy", ours = ours.len());
    }
}

#[test]
fn the_synthetic_fixture_says_it_is_synthetic() {
    let html = std::fs::read_to_string(common::fixture_path("complex-tables.html"))
        .expect("fixture is readable");
    assert!(
        html.contains("SYNTHETIC FIXTURE"),
        "the file labels itself as synthetic"
    );
    assert!(
        html.contains("javascript-executed-marker"),
        "the script would leave a marker if anything executed it"
    );

    let readme = std::fs::read_to_string(
        Path::new(env!("CARGO_MANIFEST_DIR")).join("fixtures/README.md"),
    )
    .expect("fixtures README is readable");
    for name in [
        "newsletter.html",
        "cid-image.eml",
        "complex-tables.html",
        "js-control.html",
    ] {
        assert!(readme.contains(name), "{name} is listed in the fixture README");
    }
}
