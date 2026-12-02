//! The controlled comparison, end to end: evidence files, manifest fields, and
//! the numbers it reports.
//!
//! The reference half needs a Chromium binary; the test says so and skips when
//! there is none, instead of pretending the comparison ran.

mod common;

use std::path::{Path, PathBuf};
use std::time::Duration;

use mailrail_renderer_poc::compare;
use mailrail_renderer_poc::reference;
use mailrail_renderer_poc::render::Size;

fn fixture(name: &str) -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("fixtures")
        .join(name)
}

fn chromium() -> Option<reference::Chromium> {
    match reference::locate() {
        Ok(chromium) => Some(chromium),
        Err(error) => {
            eprintln!("skipping the comparison test: {error}");
            None
        }
    }
}

fn request(
    document: &Path,
    config: compare::Config,
    results: &Path,
    chromium: reference::Chromium,
    width: u32,
    height: u32,
) -> compare::Request {
    compare::Request {
        document: document.to_path_buf(),
        config,
        viewport: Size::new(width, height),
        results: results.to_path_buf(),
        resources: None,
        port: 0,
        offset_y: 0.0,
        timeout: Duration::from_secs(90),
        chromium,
    }
}

const EVIDENCE: [&str; 9] = [
    "document.html",
    "render.png",
    "reference.png",
    "diff.png",
    "layout.json",
    "metrics.json",
    "capabilities.json",
    "manifest.json",
    "command.txt",
];

#[test]
fn a_comparison_writes_the_whole_evidence_set_for_both_engines() {
    let Some(chromium) = chromium() else {
        return;
    };
    let _guard = common::exclusive_render();
    let scratch = common::Scratch::new("compare-evidence");
    let config = compare::config("no-images").expect("the config exists");

    let summary = compare::run(&request(
        &fixture("base64-images.html"),
        config,
        scratch.path(),
        chromium,
        400,
        300,
    ))
    .expect("the comparison runs");

    assert_eq!(summary.config, "no-images");
    assert_eq!((summary.viewport.width, summary.viewport.height), (400, 300));
    assert_eq!(summary.pixel.total, 400 * 300);
    assert!(
        summary.pixel.different <= summary.pixel.total,
        "a difference cannot exceed the raster"
    );
    assert!(
        summary.ssim <= 1.0 && summary.ssim > -1.0,
        "SSIM stays in range: {}",
        summary.ssim
    );
    assert!(
        summary.ink.rows.is_some() || summary.ink.columns.is_some(),
        "a document with text has an ink profile"
    );

    let blitz = PathBuf::from(&summary.evidence.blitz);
    let chromium_dir = PathBuf::from(&summary.evidence.chromium);
    assert!(blitz.starts_with(scratch.path()), "{}", blitz.display());
    for directory in [&blitz, &chromium_dir] {
        for name in EVIDENCE {
            let path = directory.join(name);
            assert!(path.is_file(), "{} is missing", path.display());
        }
    }

    // Both directories hold the same document and the same pair of rasters: the
    // comparison is verifiable from either side.
    for name in ["document.html", "render.png", "reference.png", "diff.png"] {
        let left = std::fs::read(blitz.join(name)).expect("readable");
        let right = std::fs::read(chromium_dir.join(name)).expect("readable");
        assert_eq!(left, right, "{name} is identical in both directories");
    }

    let manifest: serde_json::Value =
        serde_json::from_str(&std::fs::read_to_string(blitz.join("manifest.json")).expect("readable"))
            .expect("the manifest is JSON");
    for field in [
        "engine",
        "engine_version",
        "commit",
        "fixture",
        "config",
        "os",
        "hardware",
        "command",
        "blitz_command",
        "measured",
        "limitations",
        "evidence",
    ] {
        assert!(
            manifest.get(field).is_some(),
            "the manifest names {field}: {manifest}"
        );
    }
    assert_eq!(manifest["engine"], "blitz");
    assert_eq!(manifest["config"], "no-images");
    assert!(manifest["command"].as_str().unwrap().contains("--headless=new"));
    assert!(manifest["measured"]["ssim"].is_number());

    let chromium_manifest: serde_json::Value = serde_json::from_str(
        &std::fs::read_to_string(chromium_dir.join("manifest.json")).expect("readable"),
    )
    .expect("the manifest is JSON");
    assert_eq!(chromium_manifest["engine"], "chromium");
    assert!(chromium_manifest["engine_version"]
        .as_str()
        .unwrap()
        .starts_with("Chromium"));

    let layout: serde_json::Value =
        serde_json::from_str(&std::fs::read_to_string(chromium_dir.join("layout.json")).expect("readable"))
            .expect("readable JSON");
    assert_eq!(layout["geometry"]["available"], false, "no invented geometry");
    assert!(!layout["geometry"]["reason"].as_str().unwrap().is_empty());

    let metrics: serde_json::Value = serde_json::from_str(
        &std::fs::read_to_string(blitz.join("metrics.json")).expect("readable"),
    )
    .expect("readable JSON");
    assert!(metrics["tool"].as_str().unwrap().contains("mailrail-renderer-poc"));
    assert!(metrics["acceptance"]
        .as_str()
        .unwrap()
        .contains("no single number"));
}

#[test]
fn the_same_document_and_the_same_bytes_reach_both_engines() {
    let Some(chromium) = chromium() else {
        return;
    };
    let _guard = common::exclusive_render();
    let scratch = common::Scratch::new("compare-conditions");
    let config = compare::config("blocked").expect("the config exists");

    let summary = compare::run(&request(
        &fixture("password-reset.html"),
        config,
        scratch.path(),
        chromium,
        525,
        700,
    ))
    .expect("the comparison runs");

    let blitz = PathBuf::from(&summary.evidence.blitz);
    let document = std::fs::read_to_string(blitz.join("document.html")).expect("readable");
    assert!(
        document.contains("https://cdn.example.invalid/brand/logo.png"),
        "the blocked configuration keeps the remote URL on both sides"
    );

    let layout: serde_json::Value =
        serde_json::from_str(&std::fs::read_to_string(blitz.join("layout.json")).expect("readable"))
            .expect("readable JSON");
    assert_eq!(layout["network"]["bytes_delivered"], 0);
    assert_eq!(
        layout["blocked_images"]["policy"], "none",
        "the blocked configuration does not apply Mailrail's markers"
    );
    let images = layout["images"].as_array().expect("images is an array");
    assert_eq!(images.len(), 1);
    assert_eq!(images[0]["available"], false);
    assert_eq!(images[0]["blocked_reason"], "remote-blocked");

    let command = std::fs::read_to_string(blitz.join("command.txt")).expect("readable");
    assert!(command.contains("--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1"));
    assert!(command.contains("--force-device-scale-factor=1"));
    assert!(command.contains("--window-size=525,700"));
}

#[test]
fn the_comparison_is_deterministic_for_the_renderer() {
    let Some(chromium) = chromium() else {
        return;
    };
    let _guard = common::exclusive_render();
    let first = common::Scratch::new("compare-determinism-a");
    let second = common::Scratch::new("compare-determinism-b");
    let config = compare::config("no-images").expect("the config exists");

    let mut renders = Vec::new();
    for scratch in [&first, &second] {
        let summary = compare::run(&request(
            &fixture("unicode-emoji.html"),
            config,
            scratch.path(),
            chromium.clone(),
            380,
            260,
        ))
        .expect("the comparison runs");
        renders.push(std::fs::read(Path::new(&summary.evidence.blitz).join("render.png")).expect("readable"));
    }
    assert_eq!(
        renders[0], renders[1],
        "two runs of the same document produce the same raster"
    );
}

#[test]
fn a_missing_reference_browser_is_an_error_not_a_silent_pass() {
    let error = reference::locate_at(Path::new("/nonexistent/chromium-binary"))
        .expect_err("a missing binary is an error");
    assert!(error.contains("cannot run"), "{error}");
}

#[test]
fn an_unknown_configuration_is_rejected() {
    assert!(compare::config("servo").is_none());
    assert_eq!(
        compare::CONFIGS.iter().map(|config| config.name).collect::<Vec<_>>(),
        vec!["blocked", "local", "placeholders", "no-images"]
    );
}
