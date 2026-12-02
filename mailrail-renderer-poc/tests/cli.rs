//! The binary: commands, exit codes, and the JSON a caller parses.

mod common;

use std::process::Command;

use common::Scratch;

const BIN: &str = env!("CARGO_BIN_EXE_render-poc");

fn run(args: &[&str]) -> std::process::Output {
    Command::new(BIN)
        .args(args)
        .output()
        .expect("render-poc runs")
}

#[test]
fn outline_prints_json_on_the_last_stdout_line() {
    let fixture = common::fixture_path("newsletter.html");
    let output = run(&["outline", fixture.to_str().unwrap(), "525", "958"]);
    assert!(output.status.success(), "{:?}", output);

    let stdout = String::from_utf8(output.stdout).expect("stdout is UTF-8");
    // blitz-html writes HTML5 parse diagnostics to stdout before our JSON; the
    // contract is that the JSON object is the last line.
    let last = stdout.lines().last().expect("there is output");
    let value: serde_json::Value = serde_json::from_str(last).expect("last line is JSON");
    assert_eq!(value["fixture_kind"], "html");
    assert_eq!(value["viewport"]["width"], 525);
    assert!(value["text_runs"].as_array().unwrap().len() > 5);
    assert_eq!(value["network"]["bytes_delivered"], 0);
}

#[test]
fn outline_accepts_an_offset_argument() {
    let fixture = common::fixture_path("complex-tables.html");
    let output = run(&["outline", fixture.to_str().unwrap(), "525", "400", "200"]);
    assert!(output.status.success(), "{:?}", output);

    let stdout = String::from_utf8(output.stdout).expect("stdout is UTF-8");
    let last = stdout.lines().last().expect("there is output");
    let value: serde_json::Value = serde_json::from_str(last).expect("last line is JSON");
    assert_eq!(value["scroll"]["requested"], 200.0);
    assert_eq!(value["scroll"]["applied"], 200.0);
}

#[test]
fn render_writes_the_requested_png() {
    let scratch = Scratch::new("cli-render");
    let output_path = scratch.join("cli.png");
    let fixture = common::fixture_path("cid-image.eml");
    let output = run(&[
        "render",
        fixture.to_str().unwrap(),
        output_path.to_str().unwrap(),
        "320",
        "240",
    ]);
    assert!(output.status.success(), "{:?}", output);

    let bytes = std::fs::read(&output_path).expect("the PNG exists");
    assert_eq!(&bytes[..8], b"\x89PNG\r\n\x1a\n", "PNG signature");
    let stdout = String::from_utf8(output.stdout).expect("stdout is UTF-8");
    assert!(stdout.contains("320x240"), "{stdout}");
}

#[test]
fn bench_prints_measurements_and_targets() {
    let fixture = common::fixture_path("newsletter.html");
    let output = run(&["bench", fixture.to_str().unwrap(), "525", "958"]);
    assert!(output.status.success(), "{:?}", output);

    let stdout = String::from_utf8(output.stdout).expect("stdout is UTF-8");
    let last = stdout.lines().last().expect("there is output");
    let value: serde_json::Value = serde_json::from_str(last).expect("last line is JSON");
    assert!(value["warm_render_ms"].as_f64().unwrap() > 0.0);
    assert!(value["warm_render_repeat_ms"].as_f64().unwrap() > 0.0);
    assert_eq!(value["targets"].as_array().unwrap().len(), 4);
    for target in value["targets"].as_array().unwrap() {
        let limit = target["limit"].as_f64().expect("limit is a number");
        match target["measured"].as_f64() {
            Some(measured) => assert_eq!(
                target["pass"].as_bool(),
                Some(measured < limit),
                "{}",
                target["label"]
            ),
            None => assert!(target["pass"].is_null(), "missing measurements never pass"),
        }
    }
}

#[test]
fn a_missing_command_is_a_usage_error() {
    let output = run(&[]);
    assert_eq!(output.status.code(), Some(2));
    let stderr = String::from_utf8_lossy(&output.stderr);
    assert!(stderr.contains("usage:"), "{stderr}");
}

#[test]
fn an_unknown_command_is_a_usage_error() {
    let output = run(&["paint"]);
    assert_eq!(output.status.code(), Some(2));
    let stderr = String::from_utf8_lossy(&output.stderr);
    assert!(stderr.contains("unknown command"), "{stderr}");
}

#[test]
fn a_missing_fixture_is_a_runtime_error() {
    let output = run(&["outline", "fixtures/does-not-exist.html"]);
    assert_eq!(output.status.code(), Some(1));
    let stderr = String::from_utf8_lossy(&output.stderr);
    assert!(stderr.contains("cannot read"), "{stderr}");
}

#[test]
fn a_bad_offset_is_a_usage_error() {
    let fixture = common::fixture_path("newsletter.html");
    let output = run(&["outline", fixture.to_str().unwrap(), "525", "958", "-4"]);
    assert_eq!(output.status.code(), Some(2));
    let stderr = String::from_utf8_lossy(&output.stderr);
    assert!(stderr.contains("non-negative"), "{stderr}");
}

#[test]
fn help_lists_every_command() {
    let output = run(&["--help"]);
    assert!(output.status.success());
    let stdout = String::from_utf8(output.stdout).expect("stdout is UTF-8");
    for command in ["render", "outline", "bench"] {
        assert!(stdout.contains(command), "{command} is documented in {stdout}");
    }
    assert!(stdout.contains("servo"), "the servo engine is documented");
}

#[test]
fn outline_with_servo_states_that_geometry_is_unavailable() {
    let fixture = common::fixture_path("newsletter.html");
    let output = run(&["outline", "--engine", "servo", fixture.to_str().unwrap()]);
    assert!(output.status.success(), "{:?}", output);

    let stdout = String::from_utf8(output.stdout).expect("stdout is UTF-8");
    let last = stdout.lines().last().expect("there is output");
    let value: serde_json::Value = serde_json::from_str(last).expect("last line is JSON");
    assert_eq!(value["engine"], "servo");
    assert_eq!(value["geometry"]["available"], serde_json::Value::Bool(false));
    assert!(value["geometry"]["reason"].as_str().unwrap().len() > 20);
    assert_eq!(value["text_runs"], serde_json::Value::Array(Vec::new()));
    assert_eq!(value["links"], serde_json::Value::Array(Vec::new()));
    assert_eq!(value["images"], serde_json::Value::Array(Vec::new()));
}

#[test]
fn an_unknown_engine_is_a_usage_error() {
    let fixture = common::fixture_path("newsletter.html");
    let output = run(&["outline", "--engine", "webkit", fixture.to_str().unwrap()]);
    assert_eq!(output.status.code(), Some(2));
    let stderr = String::from_utf8_lossy(&output.stderr);
    assert!(stderr.contains("unknown engine"), "{stderr}");
    assert!(stderr.contains("blitz"), "{stderr}");
    assert!(stderr.contains("servo"), "{stderr}");
}

#[test]
fn servo_render_rejects_an_offset_argument() {
    let fixture = common::fixture_path("newsletter.html");
    let output = run(&[
        "render",
        "--engine",
        "servo",
        fixture.to_str().unwrap(),
        "unused.png",
        "525",
        "958",
        "10",
    ]);
    assert_eq!(output.status.code(), Some(2));
    let stderr = String::from_utf8_lossy(&output.stderr);
    assert!(stderr.contains("Blitz-only"), "{stderr}");
}

#[test]
fn engine_blitz_still_behaves_like_the_default() {
    let fixture = common::fixture_path("newsletter.html");
    let explicit = run(&[
        "outline",
        "--engine",
        "blitz",
        fixture.to_str().unwrap(),
        "320",
        "240",
    ]);
    let implicit = run(&["outline", fixture.to_str().unwrap(), "320", "240"]);
    assert!(explicit.status.success() && implicit.status.success());

    fn last(output: &std::process::Output) -> serde_json::Value {
        let stdout = String::from_utf8(output.stdout.clone()).expect("stdout is UTF-8");
        let line = stdout.lines().last().expect("there is output").to_string();
        serde_json::from_str(&line).expect("last line is JSON")
    }
    let explicit = last(&explicit);
    let implicit = last(&implicit);
    assert_eq!(explicit["engine"], "blitz");
    assert_eq!(implicit["engine"], "blitz");
    assert_eq!(explicit["text_runs"], implicit["text_runs"]);
    assert_eq!(explicit["links"], implicit["links"]);
    assert_eq!(explicit["images"], implicit["images"]);
}

#[cfg(unix)]
#[test]
fn servo_render_uses_the_environment_binary_and_keeps_its_noise_off_stdout() {
    use std::os::unix::fs::PermissionsExt;

    let scratch = Scratch::new("cli-servo-env");
    // A tiny valid PNG the fake binary copies into the requested path.
    let png = scratch.join("tiny.png");
    let raster = mailrail_renderer_poc::render::Raster {
        width: 2,
        height: 2,
        rgba: vec![0, 0, 0, 255].repeat(4),
    };
    mailrail_renderer_poc::render::write_png(&png, &raster).expect("PNG is written");

    let script = scratch.join("servoshell.sh");
    let body = format!(
        concat!(
            "#!/bin/sh\n",
            "echo 'SERVER NOISE'\n",
            "out=''\n",
            "while [ $# -gt 0 ]; do\n",
            "  case \"$1\" in\n",
            "    -o) out=\"$2\"; shift 2 ;;\n",
            "    *) shift ;;\n",
            "  esac\n",
            "done\n",
            "cp '{}' \"$out\"\n"
        ),
        png.display()
    );
    std::fs::write(&script, body).expect("fake servoshell is written");
    let mut permissions = std::fs::metadata(&script)
        .expect("script exists")
        .permissions();
    permissions.set_mode(0o755);
    std::fs::set_permissions(&script, permissions).expect("script is executable");

    let output_path = scratch.join("servo.png");
    let fixture = common::fixture_path("cid-image.eml");
    let output = Command::new(BIN)
        .args([
            "render",
            "--engine=servo",
            fixture.to_str().unwrap(),
            output_path.to_str().unwrap(),
            "525",
            "400",
        ])
        .env("MAILRAIL_SERVOSHELL", &script)
        .output()
        .expect("render-poc runs");
    assert!(output.status.success(), "{:?}", output);

    let stdout = String::from_utf8(output.stdout).expect("stdout is UTF-8");
    assert!(
        !stdout.contains("SERVER NOISE"),
        "the child's stdout never reaches ours: {stdout}"
    );
    assert!(stdout.contains("engine=servo"), "{stdout}");
    assert!(stdout.contains("cid_references_unresolved=1"), "{stdout}");
    assert!(output_path.exists(), "the raster was written");
}
