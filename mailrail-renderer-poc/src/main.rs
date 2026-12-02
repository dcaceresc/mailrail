//! `render-poc`: Blitz and Servo rasters (plus Blitz geometry) for the Mailrail
//! fixture corpus.
//!
//! ```text
//! render-poc render  [--engine blitz|servo] <fixture> <out.png> [width] [height] [offset-y]
//! render-poc outline [--engine blitz|servo] <fixture> [width] [height] [offset-y]
//! render-poc bench   [--engine blitz|servo] <fixture> [width] [height]
//! ```
//!
//! `blitz` is the default engine, so the commands keep their original
//! behaviour. `servo` drives the official prebuilt `servoshell` binary, renders
//! a raster only, and reports that it has no layout geometry to read back.
//!
//! Exit codes: `0` success, `1` runtime failure, `2` bad usage. Diagnostics go to
//! stderr. `outline` and `bench` print one JSON object; with the default engine
//! `outline` prints it last because `blitz-html` writes HTML5 parse diagnostics
//! to stdout that this process cannot redirect (see `lib.rs`).

use std::path::PathBuf;
use std::process::ExitCode;

use mailrail_renderer_poc::bench;
use mailrail_renderer_poc::fixture;
use mailrail_renderer_poc::geometry;
use mailrail_renderer_poc::render::{self, RenderOptions, Size};
use mailrail_renderer_poc::servo;

const DEFAULT_WIDTH: u32 = 525;
const DEFAULT_HEIGHT: u32 = 958;

const USAGE: &str = "\
usage:
  render-poc render  [--engine blitz|servo] <fixture> <out.png> [width] [height] [offset-y]
  render-poc outline [--engine blitz|servo] <fixture> [width] [height] [offset-y]
  render-poc bench   [--engine blitz|servo] <fixture> [width] [height]

engine: blitz (default, CPU raster plus geometry) or servo (prebuilt servoshell,
        raster only, no layout geometry)
fixture: a .html file or an .eml message; .eml supplies its own cid: images to
        Blitz, while Servo cannot resolve cid: references
width/height: viewport in CSS pixels, default 525x958
offset-y: document-space y of the first visible row, default 0; Blitz only

Blitz fetches nothing: remote images stay blocked and are reported in the JSON.
Servo is a browser engine: it runs scripts and fetches remote resources, and the
JSON says so. Its binary comes from MAILRAIL_SERVOSHELL or a cached download.";

/// Which renderer a command uses.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum Engine {
    Blitz,
    Servo,
}

impl Engine {
    fn parse(raw: &str) -> Option<Self> {
        match raw {
            "blitz" => Some(Engine::Blitz),
            "servo" => Some(Engine::Servo),
            _ => None,
        }
    }
}

fn main() -> ExitCode {
    let mut args = std::env::args().skip(1);
    let Some(command) = args.next() else {
        eprintln!("{USAGE}");
        return ExitCode::from(2);
    };
    let rest: Vec<String> = args.collect();

    let (engine, positional) = match engine_flag(&rest) {
        Ok(parsed) => parsed,
        Err(failure) => {
            eprintln!("render-poc: {}", failure.message);
            return ExitCode::from(failure.code);
        }
    };

    let result = match command.as_str() {
        "render" => render(engine, &positional),
        "outline" => outline(engine, &positional),
        "bench" => bench(engine, &positional),
        "-h" | "--help" | "help" => {
            println!("{USAGE}");
            return ExitCode::SUCCESS;
        }
        other => Err(Failure::usage(format!("unknown command {other:?}\n\n{USAGE}"))),
    };

    match result {
        Ok(()) => ExitCode::SUCCESS,
        Err(failure) => {
            eprintln!("render-poc: {}", failure.message);
            ExitCode::from(failure.code)
        }
    }
}

struct Failure {
    code: u8,
    message: String,
}

impl Failure {
    fn usage(message: impl Into<String>) -> Self {
        Self {
            code: 2,
            message: message.into(),
        }
    }

    fn runtime(message: impl Into<String>) -> Self {
        Self {
            code: 1,
            message: message.into(),
        }
    }
}

/// Take `--engine <name>` / `--engine=<name>` out of the argument list.
fn engine_flag(args: &[String]) -> Result<(Engine, Vec<String>), Failure> {
    let mut engine = Engine::Blitz;
    let mut positional = Vec::with_capacity(args.len());
    let mut index = 0;
    while index < args.len() {
        let argument = &args[index];
        if let Some(value) = argument.strip_prefix("--engine=") {
            engine = parse_engine(value)?;
            index += 1;
            continue;
        }
        if argument == "--engine" {
            let Some(value) = args.get(index + 1) else {
                return Err(Failure::usage("--engine needs a value: blitz or servo"));
            };
            engine = parse_engine(value)?;
            index += 2;
            continue;
        }
        positional.push(argument.clone());
        index += 1;
    }
    Ok((engine, positional))
}

fn parse_engine(raw: &str) -> Result<Engine, Failure> {
    Engine::parse(raw).ok_or_else(|| {
        Failure::usage(format!(
            "unknown engine {raw:?}; expected blitz or servo\n\n{USAGE}"
        ))
    })
}

/// `render [--engine …] <fixture> <out.png> [width] [height] [offset-y]`
fn render(engine: Engine, args: &[String]) -> Result<(), Failure> {
    let (Some(fixture_path), Some(output)) = (args.first(), args.get(1)) else {
        return Err(Failure::usage(format!(
            "render needs a fixture and an output path\n\n{USAGE}"
        )));
    };
    let viewport = viewport(args.get(2), args.get(3))?;
    let fixture = load(fixture_path)?;
    let output = PathBuf::from(output);

    match engine {
        Engine::Blitz => {
            let offset = offset(args.get(4))?;
            let scene = render::build(&fixture, RenderOptions::new(viewport).with_offset_y(offset))
                .map_err(Failure::runtime)?;
            let raster = render::rasterise(&scene);
            render::write_png(&output, &raster).map_err(Failure::runtime)?;
            println!(
                "{} {}x{} engine=blitz scroll={:.1}",
                output.display(),
                raster.width,
                raster.height,
                scene.scroll_y
            );
        }
        Engine::Servo => {
            if args.get(4).is_some() {
                return Err(Failure::usage(
                    "offset-y is Blitz-only: servoshell has no scroll offset argument",
                ));
            }
            let servo = servo::locate().map_err(Failure::runtime)?;
            let run = servo::render(
                &servo,
                &fixture,
                viewport,
                &output,
                servo::DEFAULT_TIMEOUT,
            )
            .map_err(Failure::runtime)?;
            println!(
                "{} {}x{} engine=servo render_ms={:.1} cid_references_unresolved={} servoshell_stdout={}B servoshell_stderr={}B",
                output.display(),
                viewport.width,
                viewport.height,
                run.duration.as_secs_f64() * 1000.0,
                run.cid_references,
                run.stdout.len(),
                run.stderr.len()
            );
        }
    }
    Ok(())
}

/// `outline [--engine …] <fixture> [width] [height] [offset-y]`
fn outline(engine: Engine, args: &[String]) -> Result<(), Failure> {
    let Some(fixture_path) = args.first() else {
        return Err(Failure::usage(format!(
            "outline needs a fixture\n\n{USAGE}"
        )));
    };
    let viewport = viewport(args.get(1), args.get(2))?;
    let fixture = load(fixture_path)?;

    match engine {
        Engine::Blitz => {
            let offset = offset(args.get(3))?;
            let scene = render::build(&fixture, RenderOptions::new(viewport).with_offset_y(offset))
                .map_err(Failure::runtime)?;
            print_json(&geometry::outline(&scene, &fixture));
        }
        Engine::Servo => {
            if args.get(3).is_some() {
                return Err(Failure::usage(
                    "offset-y is Blitz-only: servoshell has no scroll offset argument",
                ));
            }
            print_json(&servo::outline(&fixture, viewport));
        }
    }
    Ok(())
}

/// `bench [--engine …] <fixture> [width] [height]`
fn bench(engine: Engine, args: &[String]) -> Result<(), Failure> {
    let Some(fixture_path) = args.first() else {
        return Err(Failure::usage(format!("bench needs a fixture\n\n{USAGE}")));
    };
    let viewport = viewport(args.get(1), args.get(2))?;
    let fixture = load(fixture_path)?;

    match engine {
        Engine::Blitz => {
            let report = bench::bench(&fixture, viewport).map_err(Failure::runtime)?;
            print_json(&report);
        }
        Engine::Servo => {
            let servo = servo::locate().map_err(Failure::runtime)?;
            let report = servo::bench(&servo, &fixture, viewport, servo::DEFAULT_TIMEOUT)
                .map_err(Failure::runtime)?;
            print_json(&report);
        }
    }
    Ok(())
}

fn print_json<T: serde::Serialize>(value: &T) {
    match serde_json::to_string(value) {
        Ok(json) => println!("{json}"),
        Err(error) => eprintln!("render-poc: cannot serialise result: {error}"),
    }
}

fn load(path: &str) -> Result<fixture::Fixture, Failure> {
    fixture::load(std::path::Path::new(path)).map_err(Failure::runtime)
}

fn viewport(width: Option<&String>, height: Option<&String>) -> Result<Size, Failure> {
    let width = number(width, "width", DEFAULT_WIDTH)?;
    let height = number(height, "height", DEFAULT_HEIGHT)?;
    Ok(Size::new(width, height))
}

fn number(raw: Option<&String>, name: &str, default: u32) -> Result<u32, Failure> {
    let Some(raw) = raw else {
        return Ok(default);
    };
    match raw.parse::<u32>() {
        Ok(value) if value > 0 => Ok(value),
        Ok(_) => Err(Failure::usage(format!("{name} must be greater than zero"))),
        Err(_) => Err(Failure::usage(format!(
            "{name} must be a whole number of pixels, got {raw:?}"
        ))),
    }
}

fn offset(raw: Option<&String>) -> Result<f64, Failure> {
    let Some(raw) = raw else {
        return Ok(0.0);
    };
    match raw.parse::<f64>() {
        Ok(value) if value.is_finite() && value >= 0.0 => Ok(value),
        Ok(_) => Err(Failure::usage(
            "offset-y must be a non-negative number".to_string(),
        )),
        Err(_) => Err(Failure::usage(format!(
            "offset-y must be a number of CSS pixels, got {raw:?}"
        ))),
    }
}
