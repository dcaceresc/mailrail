//! `render-poc`: Blitz and Servo rasters (plus Blitz geometry) for the Mailrail
//! fixture corpus, and the controlled comparison against Chromium.
//!
//! ```text
//! render-poc render   [--engine blitz|servo] [--resources <dir>|--map <file>]
//!                     [--blocked-images none|markers] <fixture> <out.png> [width] [height] [offset-y]
//! render-poc outline  [--engine blitz|servo] [--resources <dir>|--map <file>]
//!                     [--blocked-images none|markers] <fixture> [width] [height] [offset-y]
//! render-poc bench    [--engine blitz|servo] <fixture> [width] [height]
//! render-poc compare  [--resources <dir>|--map <file>] [--results <dir>] [--port <n>]
//!                     [--chromium <path>] <fixture> <config> [width] [height]
//! render-poc variants [--out <dir>] [--resources <dir>] [<source>]
//! render-poc serve    [--resources <dir>|--map <file>] [--document <file>] [--port <n>]
//! render-poc ipc      --stdio [--root <dir>] [--sandbox-root <dir>]
//!                     [--resources <dir>|--map <file>] [--idle-timeout-ms <n>]
//!                     [--max-frame-bytes <n>]
//! render-poc probe    [--chromium <path>]
//! render-poc socket-probe [--sandbox-root <dir>] <host> <port>
//! ```
//!
//! `blitz` is the default engine, so the commands keep their original
//! behaviour. `servo` drives the official prebuilt `servoshell` binary, renders
//! a raster only, and reports that it has no layout geometry to read back.
//! `compare` renders one document with Blitz and with Chromium under the same
//! policy and writes the evidence described in `results/README.md`.
//!
//! Exit codes: `0` success, `1` runtime failure, `2` bad usage, `3` the sandbox
//! requested with `--sandbox-root` could not be applied — the process refuses to
//! run unsandboxed while claiming a sandbox. Diagnostics go to stderr.
//! `outline`, `bench`, `compare`, `variants` and `probe` print one JSON
//! object; with the default engine `outline` prints it last because `blitz-html`
//! writes HTML5 parse diagnostics to stdout that this process cannot redirect
//! (see `lib.rs`).

use std::collections::BTreeSet;
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::time::Duration;

use mailrail_renderer_poc::sandbox::{self, SandboxStatus};

use mailrail_renderer_poc::bench;
use mailrail_renderer_poc::compare;
use mailrail_renderer_poc::fixture;
use mailrail_renderer_poc::geometry;
use mailrail_renderer_poc::ipc_server::{self, ServerConfig};
use mailrail_renderer_poc::reference;
use mailrail_renderer_poc::render::{self, BlockedImages, RenderOptions, Size};
use mailrail_renderer_poc::resources::{self, ResourceMap};
use mailrail_renderer_poc::server::Server;
use mailrail_renderer_poc::servo;
use mailrail_renderer_poc::sha256;
use mailrail_renderer_poc::stdio_channel;
use mailrail_renderer_poc::variants;

const DEFAULT_WIDTH: u32 = 525;
const DEFAULT_HEIGHT: u32 = 958;

const USAGE: &str = "\
usage:
  render-poc render   [--engine blitz|servo] [--resources <dir>|--map <file>]
                      [--blocked-images none|markers] <fixture> <out.png> [width] [height] [offset-y]
  render-poc outline  [--engine blitz|servo] [--resources <dir>|--map <file>]
                      [--blocked-images none|markers] <fixture> [width] [height] [offset-y]
  render-poc bench    [--engine blitz|servo] <fixture> [width] [height]
  render-poc compare  [--resources <dir>|--map <file>] [--results <dir>] [--port <n>]
                      [--chromium <path>] <fixture> <config> [width] [height]
  render-poc variants [--out <dir>] [--resources <dir>] [<source>]
  render-poc serve    [--resources <dir>|--map <file>] [--document <file>] [--port <n>]
  render-poc ipc      --stdio [--root <dir>] [--resources <dir>|--map <file>]
                      [--idle-timeout-ms <n>] [--max-frame-bytes <n>]
  render-poc probe    [--chromium <path>]
  render-poc socket-probe [--sandbox-root <dir>] <host> <port>

engine: blitz (default, CPU raster plus geometry) or servo (prebuilt servoshell,
        raster only, no layout geometry)
fixture: a .html file or an .eml message; .eml supplies its own cid: images to
        Blitz, while Servo cannot resolve cid: references
width/height: viewport in CSS pixels, default 525x958
offset-y: document-space y of the first visible row, default 0; Blitz only

--resources <dir>|--map <file>: local bytes for the document's URLs. Blitz reads
        them from disk; `compare` and `serve` hand the same bytes to Chromium
        from a local HTTP server. Nothing is fetched from the internet.
--blocked-images none|markers: Mailrail's marker policy for images without local
        bytes. `none` (the default) keeps the engine's empty box.
compare config: blocked, local, placeholders or no-images
serve: prints one JSON line with the origin, then answers until the process is
        stopped; only 127.0.0.1 is bound
ipc: the persistent renderer over stdin/stdout. `--stdio` is required. Protocol
        frames use a private descriptor, so Blitz's parse diagnostics cannot
        corrupt them; they go to stderr. --idle-timeout-ms 0 disables the idle
        exit. See docs/renderer/ipc-protocol.md.
--sandbox-root <dir>: Linux-only, opt-in confinement. Before reading the
        document or any resource map, the renderer applies a Landlock ruleset
        that allows reading and executing only under <dir> (plus the font and
        library paths the engine needs to run) and denies everything else,
        writes included, and installs a seccomp filter that denies creating
        sockets with EAFNOSUPPORT and connecting with EACCES. If either cannot
        be applied the process exits with code 3 instead of running
        unsandboxed. `outline`, `bench` and `socket-probe` accept it; `render`
        does not, because it writes the output PNG.
        See docs/renderer/security-validation.md §5.3.
socket-probe <host> <port>: attempts one TCP connection and prints one JSON
        object with the outcome; the attempt is the experiment. With
        --sandbox-root the kernel denies the socket creation (EAFNOSUPPORT,
        os error 97) and the connection never leaves the process; without the
        flag the connection goes out, which is what the filter prevents.

Blitz fetches nothing: remote images stay blocked and are reported in the JSON.
Servo is a browser engine: it runs scripts and fetches remote resources, and the
JSON says so. Its binary comes from MAILRAIL_SERVOSHELL or a cached download.
Chromium is the visual reference; its binary comes from MAILRAIL_CHROMIUM or PATH.";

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

/// The flags every command may see, and the ones each command accepts.
#[derive(Debug, Default)]
struct Flags {
    engine: Option<Engine>,
    resources: Option<PathBuf>,
    map: Option<PathBuf>,
    blocked_images: Option<BlockedImages>,
    results: Option<PathBuf>,
    port: Option<u16>,
    chromium: Option<PathBuf>,
    document: Option<PathBuf>,
    out: Option<PathBuf>,
    stdio: bool,
    idle_timeout_ms: Option<u64>,
    max_frame_bytes: Option<usize>,
    root: Option<PathBuf>,
    sandbox_root: Option<PathBuf>,
    seen: BTreeSet<String>,
}

const KNOWN_FLAGS: [&str; 14] = [
    "engine",
    "resources",
    "map",
    "blocked-images",
    "results",
    "port",
    "chromium",
    "document",
    "out",
    "stdio",
    "idle-timeout-ms",
    "max-frame-bytes",
    "root",
    "sandbox-root",
];

fn main() -> ExitCode {
    let mut args = std::env::args().skip(1);
    let Some(command) = args.next() else {
        eprintln!("{USAGE}");
        return ExitCode::from(2);
    };
    let rest: Vec<String> = args.collect();

    if matches!(command.as_str(), "-h" | "--help" | "help") {
        println!("{USAGE}");
        return ExitCode::SUCCESS;
    }

    let result = match command.as_str() {
        "render" => render_command(&rest),
        "outline" => outline_command(&rest),
        "bench" => bench_command(&rest),
        "compare" => compare_command(&rest),
        "variants" => variants_command(&rest),
        "serve" => serve_command(&rest),
        "ipc" => ipc_command(&rest),
        "probe" => probe_command(&rest),
        "socket-probe" => socket_probe_command(&rest),
        other => Err(Failure::usage(format!(
            "unknown command {other:?}\n\n{USAGE}"
        ))),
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

    /// El confinamiento pedido con `--sandbox-root` no se pudo aplicar: el
    /// código 3 es distinto de los fallos de ejecución para que el llamador
    /// pueda saber que la sesión no va a existir, no que falló un render.
    fn sandbox(message: impl Into<String>) -> Self {
        Self {
            code: 3,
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

/// Split `--flag value` / `--flag=value` out of the argument list.
fn parse_flags(args: &[String], allowed: &[&str]) -> Result<(Flags, Vec<String>), Failure> {
    let mut flags = Flags::default();
    let mut positional = Vec::with_capacity(args.len());
    let mut index = 0;
    while index < args.len() {
        let argument = &args[index];
        let Some(body) = argument.strip_prefix("--") else {
            positional.push(argument.clone());
            index += 1;
            continue;
        };
        let (name, inline) = match body.split_once('=') {
            Some((name, value)) => (name.to_string(), Some(value.to_string())),
            None => (body.to_string(), None),
        };
        if !KNOWN_FLAGS.contains(&name.as_str()) {
            return Err(Failure::usage(format!(
                "unknown flag --{name}\n\n{USAGE}"
            )));
        }
        if !allowed.contains(&name.as_str()) {
            return Err(Failure::usage(format!(
                "--{name} is not an option of this command\n\n{USAGE}"
            )));
        }
        if name == "stdio" {
            match inline.as_deref() {
                None | Some("true") => flags.stdio = true,
                Some(other) => {
                    return Err(Failure::usage(format!(
                        "--stdio takes no value, got {other:?}"
                    )))
                }
            }
            flags.seen.insert(name);
            index += 1;
            continue;
        }
        let value = match inline {
            Some(value) => value,
            None => {
                let Some(value) = args.get(index + 1) else {
                    return Err(Failure::usage(format!("--{name} needs a value")));
                };
                index += 1;
                value.clone()
            }
        };

        match name.as_str() {
            "engine" => {
                flags.engine = Some(Engine::parse(&value).ok_or_else(|| {
                    Failure::usage(format!(
                        "unknown engine {value:?}; expected blitz or servo\n\n{USAGE}"
                    ))
                })?);
            }
            "blocked-images" => {
                flags.blocked_images = Some(BlockedImages::parse(&value).ok_or_else(|| {
                    Failure::usage(format!(
                        "unknown blocked-image policy {value:?}; expected none or markers"
                    ))
                })?);
            }
            "resources" => flags.resources = Some(PathBuf::from(value)),
            "map" => flags.map = Some(PathBuf::from(value)),
            "results" => flags.results = Some(PathBuf::from(value)),
            "chromium" => flags.chromium = Some(PathBuf::from(value)),
            "document" => flags.document = Some(PathBuf::from(value)),
            "out" => flags.out = Some(PathBuf::from(value)),
            "root" => flags.root = Some(PathBuf::from(value)),
            "sandbox-root" => flags.sandbox_root = Some(PathBuf::from(value)),
            "idle-timeout-ms" => {
                flags.idle_timeout_ms = Some(value.parse::<u64>().map_err(|_| {
                    Failure::usage(format!(
                        "--idle-timeout-ms must be a whole number, got {value:?}"
                    ))
                })?);
            }
            "max-frame-bytes" => {
                flags.max_frame_bytes = Some(value.parse::<usize>().map_err(|_| {
                    Failure::usage(format!(
                        "--max-frame-bytes must be a whole number, got {value:?}"
                    ))
                })?);
            }
            "port" => {
                flags.port = Some(value.parse::<u16>().map_err(|_| {
                    Failure::usage(format!("--port must be a whole number, got {value:?}"))
                })?);
            }
            _ => unreachable!("every known flag is handled"),
        }
        flags.seen.insert(name);
        index += 1;
    }

    if flags.resources.is_some() && flags.map.is_some() {
        return Err(Failure::usage(
            "--resources and --map are two ways to supply the same bytes: pick one",
        ));
    }
    Ok((flags, positional))
}

/// `render [flags] <fixture> <out.png> [width] [height] [offset-y]`
fn render_command(args: &[String]) -> Result<(), Failure> {
    let (flags, args) = parse_flags(
        args,
        &["engine", "resources", "map", "blocked-images"],
    )?;
    let (Some(fixture_path), Some(output)) = (args.first(), args.get(1)) else {
        return Err(Failure::usage(format!(
            "render needs a fixture and an output path\n\n{USAGE}"
        )));
    };
    let viewport = viewport(args.get(2), args.get(3))?;
    let fixture = load(fixture_path)?;
    let output = PathBuf::from(output);
    let engine = flags.engine.unwrap_or(Engine::Blitz);

    match engine {
        Engine::Blitz => {
            let offset = offset(args.get(4))?;
            let options = RenderOptions::new(viewport)
                .with_offset_y(offset)
                .with_blocked_images(flags.blocked_images.unwrap_or_default());
            let resources = resource_map(&flags)?;
            let scene = render::build_with_resources(
                &fixture,
                options,
                resources.as_ref(),
                resources::DEFAULT_ORIGIN,
            )
            .map_err(Failure::runtime)?;
            let raster = render::rasterise(&scene);
            render::write_png(&output, &raster).map_err(Failure::runtime)?;
            println!(
                "{} {}x{} engine=blitz scroll={:.1} blocked-images={} images_available={} markers={}",
                output.display(),
                raster.width,
                raster.height,
                scene.scroll_y,
                flags.blocked_images.unwrap_or_default().as_str(),
                scene.images.values().filter(|image| image.available).count(),
                scene.markers.len()
            );
        }
        Engine::Servo => {
            if args.get(4).is_some() {
                return Err(Failure::usage(
                    "offset-y is Blitz-only: servoshell has no scroll offset argument",
                ));
            }
            if flags.resources.is_some() || flags.map.is_some() {
                return Err(Failure::usage(
                    "--resources/--map are Blitz-only: servoshell has no way to receive local bytes",
                ));
            }
            if flags.blocked_images.is_some() {
                return Err(Failure::usage(
                    "--blocked-images is Blitz-only: the marker policy is Mailrail markup prepared before layout",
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

/// `outline [flags] <fixture> [width] [height] [offset-y]`
fn outline_command(args: &[String]) -> Result<(), Failure> {
    let (flags, args) = parse_flags(
        args,
        &["engine", "resources", "map", "blocked-images", "sandbox-root"],
    )?;
    apply_sandbox(&flags)?;
    let Some(fixture_path) = args.first() else {
        return Err(Failure::usage(format!(
            "outline needs a fixture\n\n{USAGE}"
        )));
    };
    let viewport = viewport(args.get(1), args.get(2))?;
    let fixture = load(fixture_path)?;
    let engine = flags.engine.unwrap_or(Engine::Blitz);

    match engine {
        Engine::Blitz => {
            let offset = offset(args.get(3))?;
            let options = RenderOptions::new(viewport)
                .with_offset_y(offset)
                .with_blocked_images(flags.blocked_images.unwrap_or_default());
            let resources = resource_map(&flags)?;
            let scene = render::build_with_resources(
                &fixture,
                options,
                resources.as_ref(),
                resources::DEFAULT_ORIGIN,
            )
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
fn bench_command(args: &[String]) -> Result<(), Failure> {
    let (flags, args) = parse_flags(args, &["engine", "sandbox-root"])?;
    apply_sandbox(&flags)?;
    let Some(fixture_path) = args.first() else {
        return Err(Failure::usage(format!("bench needs a fixture\n\n{USAGE}")));
    };
    let viewport = viewport(args.get(1), args.get(2))?;
    let fixture = load(fixture_path)?;

    match flags.engine.unwrap_or(Engine::Blitz) {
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

/// `compare [flags] <fixture> <config> [width] [height]`
fn compare_command(args: &[String]) -> Result<(), Failure> {
    let (flags, args) = parse_flags(
        args,
        &["resources", "map", "results", "port", "chromium"],
    )?;
    let (Some(fixture_path), Some(config_name)) = (args.first(), args.get(1)) else {
        return Err(Failure::usage(format!(
            "compare needs a fixture and a config (blocked, local, placeholders or no-images)\n\n{USAGE}"
        )));
    };
    let Some(config) = compare::config(config_name) else {
        return Err(Failure::usage(format!(
            "unknown config {config_name:?}; expected blocked, local, placeholders or no-images"
        )));
    };
    let viewport = viewport(args.get(2), args.get(3))?;
    let chromium = match flags.chromium.as_deref() {
        Some(path) => reference::locate_at(path).map_err(Failure::runtime)?,
        None => reference::locate().map_err(Failure::runtime)?,
    };
    let request = compare::Request {
        document: PathBuf::from(fixture_path),
        config,
        viewport,
        results: flags
            .results
            .unwrap_or_else(|| fixture_defaults::results_directory()),
        resources: flags.resources.or(flags.map),
        port: flags.port.unwrap_or(0),
        offset_y: 0.0,
        timeout: reference::DEFAULT_TIMEOUT,
        chromium,
    };
    let summary = compare::run(&request).map_err(Failure::runtime)?;
    print_json(&summary);
    Ok(())
}

/// `variants [--out <dir>] [--resources <dir>] [<source>]`
fn variants_command(args: &[String]) -> Result<(), Failure> {
    let (flags, args) = parse_flags(args, &["out", "resources"])?;
    let source_path = args
        .first()
        .map(PathBuf::from)
        .unwrap_or_else(fixture_defaults::newsletter_document);
    let out = flags
        .out
        .unwrap_or_else(fixture_defaults::variants_directory);
    let resources_root = flags
        .resources
        .unwrap_or_else(fixture_defaults::resources_directory);
    if args.len() > 1 {
        return Err(Failure::usage(format!(
            "variants takes at most one source document\n\n{USAGE}"
        )));
    }

    let source = std::fs::read_to_string(&source_path)
        .map_err(|error| Failure::runtime(format!("variants: cannot read {}: {error}", source_path.display())))?;
    let stem = source_path
        .file_stem()
        .map(|stem| stem.to_string_lossy().to_string())
        .unwrap_or_else(|| "document".to_string());
    let generated = variants::generate(&source, &stem);

    std::fs::create_dir_all(&out).map_err(|error| {
        Failure::runtime(format!("variants: cannot create {}: {error}", out.display()))
    })?;
    let mut written = Vec::new();
    for variant in &generated {
        let path = out.join(format!("{stem}.{}.html", variant.variant));
        std::fs::write(&path, &variant.document).map_err(|error| {
            Failure::runtime(format!("variants: cannot write {}: {error}", path.display()))
        })?;
        written.push(serde_json::json!({
            "file": path.display().to_string(),
            "variant": variant.variant,
            "sha256": sha256::hex(variant.document.as_bytes()),
            "bytes": variant.document.len(),
        }));
    }

    let mut standins = Vec::new();
    let mut mapping_file = None;
    for variant in &generated {
        for standin in &variant.standins {
            let path = resources_root.join(&standin.file);
            if let Some(parent) = path.parent() {
                std::fs::create_dir_all(parent).map_err(|error| {
                    Failure::runtime(format!("variants: cannot create {}: {error}", parent.display()))
                })?;
            }
            std::fs::write(&path, &standin.png).map_err(|error| {
                Failure::runtime(format!("variants: cannot write {}: {error}", path.display()))
            })?;
            standins.push(serde_json::json!({
                "file": path.display().to_string(),
                "key": standin.key,
                "source_url": standin.source_url,
                "width": standin.width,
                "height": standin.height,
                "dimensions": standin.dimensions,
                "sha256": sha256::hex(&standin.png),
            }));
        }
        if let Some(mapping) = &variant.mapping {
            let path = resources_root.join(format!("{stem}.tsv"));
            std::fs::write(&path, mapping).map_err(|error| {
                Failure::runtime(format!("variants: cannot write {}: {error}", path.display()))
            })?;
            mapping_file = Some(serde_json::json!({
                "file": path.display().to_string(),
                "sha256": sha256::hex(mapping.as_bytes()),
            }));
        }
    }

    print_json(&serde_json::json!({
        "source": source_path.display().to_string(),
        "source_sha256": sha256::hex(source.as_bytes()),
        "documents": written,
        "standins": standins,
        "mapping": mapping_file,
    }));
    Ok(())
}

/// `serve [--resources <dir>|--map <file>] [--document <file>] [--port <n>]`
fn serve_command(args: &[String]) -> Result<(), Failure> {
    let (flags, args) = parse_flags(args, &["resources", "map", "document", "port"])?;
    if !args.is_empty() {
        return Err(Failure::usage(format!(
            "serve takes no positional arguments\n\n{USAGE}"
        )));
    }
    let document = flags
        .document
        .as_deref()
        .map(std::fs::read_to_string)
        .transpose()
        .map_err(|error| Failure::runtime(format!("serve: cannot read the document: {error}")))?;

    let mut routes = Vec::new();
    if let Some(map) = resource_map(&flags)? {
        routes.extend(map.routes().map_err(Failure::runtime)?);
    }

    let server = Server::start_with(flags.port.unwrap_or(0), move |origin| {
        let mut routes = routes;
        if let Some(document) = document {
            routes.push((
                "/document.html".to_string(),
                resources::substitute_origin(&document, origin).into_bytes(),
                "text/html; charset=utf-8".to_string(),
            ));
        }
        routes
    })
    .map_err(Failure::runtime)?;

    let paths: Vec<&str> = server.routes().map(|(path, _)| path).collect();
    print_json(&serde_json::json!({
        "origin": server.origin(),
        "document": format!("{}/document.html", server.origin()),
        "routes": paths,
        "note": "127.0.0.1 only; stop the process to stop serving",
    }));
    // Nothing above this line is buffered: a caller reads the origin and starts
    // Chromium while this process keeps answering.
    loop {
        std::thread::sleep(Duration::from_secs(3600));
    }
}

/// `ipc --stdio [...]`: el renderizador persistente que usa Mailrail.
fn ipc_command(args: &[String]) -> Result<(), Failure> {
    let (flags, args) = parse_flags(
        args,
        &[
            "stdio",
            "root",
            "sandbox-root",
            "resources",
            "map",
            "idle-timeout-ms",
            "max-frame-bytes",
        ],
    )?;
    if !args.is_empty() {
        return Err(Failure::usage(format!(
            "ipc takes no positional arguments\n\n{USAGE}"
        )));
    }
    if !flags.stdio {
        return Err(Failure::usage(format!(
            "ipc needs --stdio: the protocol runs on stdin/stdout\n\n{USAGE}"
        )));
    }
    // El confinamiento se aplica antes de leer nada: ni el documento ni el
    // mapa de recursos. Un mapa fuera de la raíz falla cerrado en vez de
    // quedarse sin confinamiento.
    let sandbox = apply_sandbox(&flags)?;
    let resources = resource_map(&flags)?;
    let root = match flags.root {
        Some(root) => root,
        None => std::env::current_dir().map_err(|error| {
            Failure::runtime(format!("ipc: cannot read the current directory: {error}"))
        })?,
    };
    let idle_timeout = Duration::from_millis(flags.idle_timeout_ms.unwrap_or(300_000));
    let max_frame_bytes = flags
        .max_frame_bytes
        .unwrap_or(mailrail_renderer_poc::protocol::DEFAULT_MAX_FRAME_BYTES);
    if max_frame_bytes == 0 {
        return Err(Failure::usage("--max-frame-bytes must be greater than zero"));
    }

    let output = stdio_channel::take_protocol_stdout().map_err(Failure::runtime)?;
    ipc_server::run(
        ServerConfig {
            max_frame_bytes,
            idle_timeout,
            root,
            resources,
            sandbox: sandbox.unwrap_or_else(sandbox::probe_status),
        },
        output,
    )
    .map_err(Failure::runtime)
}

/// Aplica el confinamiento de `--sandbox-root` antes de leer cualquier
/// documento o mapa de recursos. Sin la bandera no hay confinamiento: es un
/// cambio opt-in y reversible.
fn apply_sandbox(flags: &Flags) -> Result<Option<SandboxStatus>, Failure> {
    let Some(root) = flags.sandbox_root.as_deref() else {
        return Ok(None);
    };
    for (flag, path) in [
        ("--resources", flags.resources.as_deref()),
        ("--map", flags.map.as_deref()),
    ] {
        let Some(path) = path else { continue };
        if let Ok(canonical_root) = std::fs::canonicalize(root) {
            if let Ok(canonical) = std::fs::canonicalize(path) {
                if !canonical.starts_with(&canonical_root) {
                    return Err(Failure::sandbox(format!(
                        "sandbox: {} {} is outside the sandbox root {}; the renderer \
                         refuses to run with resources it could never read",
                        flag,
                        canonical.display(),
                        canonical_root.display()
                    )));
                }
            }
            // Un recurso que no se puede resolver ya fallará con el error del
            // kernel tras el confinamiento; no hace falta predecirlo aquí.
        }
    }
    sandbox::apply(Path::new(root))
        .map(Some)
        .map_err(Failure::sandbox)
}

/// `socket-probe [--sandbox-root <dir>] <host> <port>`: intenta una conexión
/// TCP y reporta el resultado en una línea JSON, siempre con código 0 cuando
/// el intento se puede informar. El intento es el experimento: con el sandbox
/// el kernel deniega la creación del socket (EAFNOSUPPORT) y la conexión no
/// sale del proceso; sin la bandera la conexión sale. Un nombre de host que
/// necesite resolución falla igual dentro del sandbox: Landlock deniega
/// `/etc/hosts` y el filtro deniega el socket de DNS.
fn socket_probe_command(args: &[String]) -> Result<(), Failure> {
    let (flags, args) = parse_flags(args, &["sandbox-root"])?;
    apply_sandbox(&flags)?;
    if args.len() != 2 {
        return Err(Failure::usage(format!(
            "socket-probe needs a host and a port\n\n{USAGE}"
        )));
    }
    let host = args[0].clone();
    let port: u16 = args[1].parse().map_err(|_| {
        Failure::usage(format!(
            "socket-probe needs a port number, got {:?}\n\n{USAGE}",
            args[1]
        ))
    })?;

    // Una IP literal no consulta el resolver: el intento es exactamente un
    // `socket()` y un `connect()`, que es lo que el filtro deniega.
    let attempt = match host.parse::<std::net::IpAddr>() {
        Ok(ip) => std::net::TcpStream::connect(std::net::SocketAddr::new(ip, port)),
        Err(_) => std::net::TcpStream::connect((host.as_str(), port)),
    };
    let (connected, peer, error) = match attempt {
        Ok(stream) => (
            true,
            stream.peer_addr().ok().map(|peer| peer.to_string()),
            None,
        ),
        Err(error) => (false, None, Some(error.to_string())),
    };
    println!(
        "{}",
        serde_json::json!({
            "host": host,
            "port": port,
            "connected": connected,
            "peer": peer,
            "error": error,
        })
    );
    Ok(())
}

/// `probe [--chromium <path>]`: measured evidence that both engines ignore
/// scripts under the comparison policy.
fn probe_command(args: &[String]) -> Result<(), Failure> {
    let (flags, args) = parse_flags(args, &["chromium"])?;
    if !args.is_empty() {
        return Err(Failure::usage(format!(
            "probe takes no positional arguments\n\n{USAGE}"
        )));
    }
    let fixture_path = fixture_defaults::js_control_document();
    let fixture = fixture::load(&fixture_path)
        .map_err(|error| Failure::runtime(format!("probe: {error}")))?;
    let viewport = Size::new(240, 160);

    // Blitz: the div stays green, so the script never ran.
    let scene = render::build(&fixture, RenderOptions::new(viewport))
        .map_err(Failure::runtime)?;
    let raster = render::rasterise(&scene);
    let blitz_pixel = pixel(&raster, 100, 50);

    let chromium = match flags.chromium.as_deref() {
        Some(path) => reference::locate_at(path).map_err(Failure::runtime)?,
        None => reference::locate().map_err(Failure::runtime)?,
    };
    let scratch = std::env::temp_dir().join(format!(
        "mailrail-renderer-poc-probe-{}",
        std::process::id()
    ));
    let _ = std::fs::remove_dir_all(&scratch);

    let server = Server::start(
        0,
        [(
            "/js-control.html".to_string(),
            fixture.html.clone().into_bytes(),
            "text/html; charset=utf-8".to_string(),
        )],
    )
    .map_err(Failure::runtime)?;
    let url = server.url_for("/js-control.html");

    let disabled = reference::capture(
        &chromium,
        &url,
        viewport,
        reference::Policy::reference(true),
        &scratch.join("profile-disabled"),
        &scratch.join("work-disabled"),
        reference::DEFAULT_TIMEOUT,
    )
    .map_err(Failure::runtime)?;
    let enabled = reference::capture(
        &chromium,
        &url,
        viewport,
        reference::Policy {
            javascript: true,
            images: true,
        },
        &scratch.join("profile-enabled"),
        &scratch.join("work-enabled"),
        reference::DEFAULT_TIMEOUT,
    )
    .map_err(Failure::runtime)?;
    let disabled_pixel = pixel_of_png(&disabled.png)?;
    let enabled_pixel = pixel_of_png(&enabled.png)?;
    let _ = std::fs::remove_dir_all(&scratch);

    let green = [0_u8, 255, 0, 255];
    let red = [255_u8, 0, 0, 255];
    print_json(&serde_json::json!({
        "fixture": fixture_path.display().to_string(),
        "viewport": {"width": viewport.width, "height": viewport.height},
        "probe": "the page paints a green div at (100,50); a script turns it red",
        "blitz": {
            "pixel": blitz_pixel,
            "script_ran": blitz_pixel == red,
            "expected": "green: no script engine is linked",
        },
        "chromium": {
            "version": chromium.version(),
            "pixel_with_reference_policy": disabled_pixel,
            "script_ran_with_reference_policy": disabled_pixel == red,
            "pixel_with_javascript_enabled": enabled_pixel,
            "script_ran_with_javascript_enabled": enabled_pixel == red,
            "expected": "green under the reference policy and red as the control, which proves the policy is what stops the script",
            "command": disabled.command_line,
        },
        "passed": blitz_pixel == green
            && disabled_pixel == green
            && enabled_pixel == red,
    }));
    Ok(())
}

fn pixel(raster: &render::Raster, x: u32, y: u32) -> [u8; 4] {
    let index = ((y * raster.width + x) * 4) as usize;
    [
        raster.rgba[index],
        raster.rgba[index + 1],
        raster.rgba[index + 2],
        raster.rgba[index + 3],
    ]
}

fn pixel_of_png(png: &[u8]) -> Result<[u8; 4], Failure> {
    let raster = render::decode_png(png)
        .map_err(|error| Failure::runtime(format!("probe: {error}")))?;
    Ok(pixel(&raster, 100, 50))
}

fn resource_map(flags: &Flags) -> Result<Option<ResourceMap>, Failure> {
    if let Some(directory) = flags.resources.as_deref() {
        return ResourceMap::from_directory(directory)
            .map(Some)
            .map_err(Failure::runtime);
    }
    if let Some(file) = flags.map.as_deref() {
        return ResourceMap::from_file(file).map(Some).map_err(Failure::runtime);
    }
    Ok(None)
}

fn print_json<T: serde::Serialize>(value: &T) {
    match serde_json::to_string(value) {
        Ok(json) => println!("{json}"),
        Err(error) => eprintln!("render-poc: cannot serialise result: {error}"),
    }
}

fn load(path: &str) -> Result<fixture::Fixture, Failure> {
    fixture::load(Path::new(path)).map_err(Failure::runtime)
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

/// Defaults anchored on the crate, so a command behaves the same from any
/// working directory.
mod fixture_defaults {
    use std::path::PathBuf;

    pub fn crate_root() -> PathBuf {
        PathBuf::from(env!("CARGO_MANIFEST_DIR"))
    }

    pub fn results_directory() -> PathBuf {
        crate_root().join("results")
    }

    pub fn variants_directory() -> PathBuf {
        crate_root().join("fixtures/variants")
    }

    pub fn resources_directory() -> PathBuf {
        crate_root().join("fixtures/resources")
    }

    pub fn newsletter_document() -> PathBuf {
        crate_root().join("fixtures/newsletter.html")
    }

    pub fn js_control_document() -> PathBuf {
        crate_root().join("fixtures/js-control.html")
    }
}
