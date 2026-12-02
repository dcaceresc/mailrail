//! A controlled comparison: Blitz and Chromium, the same document, the same
//! bytes, no network, and evidence written to disk.
//!
//! One run produces, under `results/blitz/<fixture>/<config>/<width>x<height>/`
//! and `results/chromium/<fixture>/<config>/<width>x<height>/`:
//!
//! | File | What it holds |
//! | --- | --- |
//! | `document.html` | the exact bytes both engines rendered |
//! | `render.png` | the Blitz raster |
//! | `reference.png` | the Chromium screenshot |
//! | `diff.png` | the amplified per-pixel difference |
//! | `layout.json` | Blitz geometry, or Chromium's explicit "no geometry" |
//! | `metrics.json` | pixel difference, SSIM, ink agreement, per-image regions |
//! | `capabilities.json` | what each engine can and cannot do, with the method |
//! | `manifest.json` | engine, version, commit, fixture, config, OS, hardware, command, results, limitations, evidence |
//! | `command.txt` | the exact Chromium command line |
//!
//! Both directories hold the whole set, so either one explains the comparison
//! on its own. The copies are byte-identical and the manifests say so.

use std::path::{Path, PathBuf};
use std::time::Duration;

use serde::Serialize;

use crate::fixture::{self, Fixture};
use crate::geometry;
use crate::markers::MarkerSizing;
use crate::metrics;
use crate::reference::{self, Chromium, Policy, Shot};
use crate::render::{self, BlockedImages, RenderOptions, Raster, Size};
use crate::resources::{self, ResourceMap};
use crate::server::Server;
use crate::sha256;

/// One comparison configuration.
#[derive(Debug, Clone, Copy)]
pub struct Config {
    /// Directory name and CLI name.
    pub name: &'static str,
    /// Mailrail's blocked-image policy for the Blitz render.
    pub blitz_blocked_images: BlockedImages,
    /// Whether the reference browser is allowed to draw images.
    pub reference_images: bool,
    /// What makes this configuration equal on both sides.
    pub policy: &'static str,
    /// What cannot be equal, stated instead of hidden.
    pub limitation: &'static str,
}

/// The four configurations, in report order.
pub const CONFIGS: [Config; 4] = [
    Config {
        name: "blocked",
        blitz_blocked_images: BlockedImages::None,
        reference_images: false,
        policy: "the document keeps its remote URLs; Blitz delivers no bytes and Chromium is told not to load images (profile.default_content_setting_values.images = 2), and no host resolves except the local server",
        limitation: "Blitz reserves the declared box and leaves it empty; Chromium draws its own broken-image indicator and the alt text in that box. The indicator is Chromium's policy, not a fidelity defect.",
    },
    Config {
        name: "local",
        blitz_blocked_images: BlockedImages::None,
        reference_images: true,
        policy: "every remote src resolves to a local file through the resource map; Blitz reads the file and Chromium fetches the same bytes from the local server",
        limitation: "the corpus document points at images on the public internet, which this lab does not fetch: the local bytes are generated stand-ins with the declared dimensions, so the comparison measures box geometry, spacing and painting, not the artwork",
    },
    Config {
        name: "placeholders",
        blitz_blocked_images: BlockedImages::Markers,
        reference_images: false,
        policy: "the document carries Mailrail markers instead of images, so both engines render the same bytes and neither loads anything",
        limitation: "the marker is Mailrail's representation; the comparison checks that it keeps the declared box and shows the alt text, not that it looks like the original image",
    },
    Config {
        name: "no-images",
        blitz_blocked_images: BlockedImages::None,
        reference_images: true,
        policy: "the document has no <img> elements, so the image policy cannot influence either side",
        limitation: "none beyond the engines themselves: this is the closest pair of conditions the two engines can be given",
    },
];

/// The configuration a name refers to.
pub fn config(name: &str) -> Option<Config> {
    CONFIGS.iter().copied().find(|config| config.name == name)
}

/// Everything one comparison needs.
pub struct Request {
    /// The document to compare (a corpus fixture or a generated variant).
    pub document: PathBuf,
    pub config: Config,
    pub viewport: Size,
    /// Root of the evidence tree, normally `<crate>/results`.
    pub results: PathBuf,
    /// Resources supplied locally: a directory or a mapping file.
    pub resources: Option<PathBuf>,
    pub port: u16,
    pub offset_y: f64,
    pub timeout: Duration,
    /// The reference browser this run uses.
    pub chromium: Chromium,
}

/// A summary of one comparison, printed as JSON by the CLI.
#[derive(Debug, Clone, Serialize)]
pub struct Summary {
    pub fixture: String,
    pub config: &'static str,
    pub viewport: ViewportJson,
    pub document_sha256: String,
    pub evidence: EvidenceJson,
    pub pixel: PixelJson,
    pub ssim: f64,
    pub ink: InkJson,
    pub images: Vec<ImageJson>,
    pub text_run_ink: TextRunInkJson,
    pub composite: CompositeJson,
    pub server_origin: Option<String>,
    pub chromium_command: Option<String>,
}

#[derive(Debug, Clone, Copy, Serialize)]
pub struct ViewportJson {
    pub width: u32,
    pub height: u32,
}

#[derive(Debug, Clone, Serialize)]
pub struct EvidenceJson {
    pub blitz: String,
    pub chromium: String,
}

#[derive(Debug, Clone, Serialize)]
pub struct PixelJson {
    pub different: u64,
    pub total: u64,
    pub fraction: Option<f64>,
    pub beyond_noise: u64,
    pub bounds: Option<[u32; 4]>,
}

#[derive(Debug, Clone, Serialize)]
pub struct InkJson {
    pub rows: Option<f64>,
    pub columns: Option<f64>,
    /// Pixels the reference has to be shifted down to match Blitz best.
    pub best_row_shift: Option<i32>,
    pub rows_at_best_shift: Option<f64>,
    /// Pixels the reference has to be shifted right to match Blitz best.
    pub best_column_shift: Option<i32>,
    pub columns_at_best_shift: Option<f64>,
    pub threshold: f64,
    pub ink_blitz: f64,
    pub ink_reference: f64,
}

#[derive(Debug, Clone, Serialize)]
pub struct ImageJson {
    pub src: String,
    pub box_px: [f64; 4],
    pub available_to_blitz: bool,
    pub blocked_reason: Option<String>,
    pub blitz_mean_rgb: Option<[f64; 3]>,
    pub reference_mean_rgb: Option<[f64; 3]>,
    pub mean_absolute_difference: Option<f64>,
    pub reference_ink: Option<f64>,
}

#[derive(Debug, Clone, Serialize)]
pub struct TextRunInkJson {
    pub runs: usize,
    pub runs_with_reference_ink: usize,
    pub fraction: Option<f64>,
    /// Mean ink density inside the same boxes in each raster: text that sits in
    /// the same place has a similar density, text that moved does not.
    pub mean_ink_blitz: Option<f64>,
    pub mean_ink_reference: Option<f64>,
    pub mean_ink_difference: Option<f64>,
    /// The widest run: the extent of its glyphs in both rasters, which is how a
    /// font-metric difference is measured without an exported layout.
    pub widest_run: Option<RunExtentJson>,
    /// The same measurement for every in-viewport run, in layout order, so a
    /// font difference can be read per line instead of guessed from one.
    pub extents: Vec<RunExtentJson>,
}

#[derive(Debug, Clone, Serialize)]
pub struct RunExtentJson {
    pub text: String,
    pub box_px: [f64; 4],
    /// Horizontal span of the ink inside the box, in pixels.
    pub blitz_ink_width: Option<u32>,
    pub reference_ink_width: Option<u32>,
    /// Vertical span of the ink inside the box.
    pub blitz_ink_height: Option<u32>,
    pub reference_ink_height: Option<u32>,
}

/// Run one comparison and write its evidence.
pub fn run(request: &Request) -> Result<Summary, String> {
    let source = std::fs::read_to_string(&request.document).map_err(|error| {
        format!(
            "compare: cannot read {}: {error}",
            request.document.display()
        )
    })?;
    // A message is not a document: the `.eml` goes through the same fixture
    // layer Mailrail uses, and both engines receive the resulting markup.
    let loaded = fixture::load(&request.document)?;

    let resources = match request.resources.as_deref() {
        Some(path) if path.is_dir() => Some(ResourceMap::from_directory(path)?),
        Some(path) => Some(ResourceMap::from_file(path)?),
        None => None,
    };

    // The reference needs an origin to substitute into a generated document, so
    // the server is started first and the document is built from its origin.
    let base_html = loaded.html.clone();
    let mut document = String::new();
    let mut origin = resources::DEFAULT_ORIGIN.to_string();
    let mut routes: Vec<(String, Vec<u8>, String)> = Vec::new();
    if let Some(map) = resources.as_ref() {
        routes.extend(map.routes()?);
    }

    let chromium = request.chromium.clone();
    let scratch = Scratch::new(&config_scratch_name(&request.document, request.config.name))?;

    // Bind, then build the document from the origin that was actually given.
    let server = Server::start_with(request.port, |origin_of_server| {
        origin = origin_of_server.to_string();
        let substituted = resources::substitute_origin(&base_html, origin_of_server);
        document = substituted.clone();
        let mut routes = routes.clone();
        routes.push((
            "/document.html".to_string(),
            substituted.into_bytes(),
            "text/html; charset=utf-8".to_string(),
        ));
        routes
    })?;

    // Blitz renders the same bytes, from memory, without HTTP, and keeps the
    // `cid:` resources the message carries.
    let fixture = Fixture {
        path: request.document.clone(),
        kind: loaded.kind,
        html: document.clone(),
        resources: loaded.resources.clone(),
        plain_text: loaded.plain_text,
    };
    let options = RenderOptions::new(request.viewport)
        .with_offset_y(request.offset_y)
        .with_blocked_images(request.config.blitz_blocked_images);
    let scene = render::build_with_resources(&fixture, options, resources.as_ref(), &origin)?;
    let layout = geometry::outline(&scene, &fixture);
    let raster = render::rasterise(&scene);

    // Chromium renders the same bytes from the local server under the equal
    // policy, and never resolves any other host.
    let policy = Policy::reference(request.config.reference_images);
    let shot: Shot = reference::capture(
        &chromium,
        &server.url_for("/document.html"),
        request.viewport,
        policy,
        &scratch.join("profile"),
        &scratch.join("work"),
        request.timeout,
    )?;
    let reference_raster = render::decode_png(&shot.png).map_err(|error| {
        format!("compare: the reference screenshot is not a usable PNG: {error}")
    })?;
    if (reference_raster.width, reference_raster.height)
        != (request.viewport.width, request.viewport.height)
    {
        return Err(format!(
            "compare: the reference screenshot is {}x{} but the viewport is {}x{}; a comparison of different crops is not a comparison",
            reference_raster.width,
            reference_raster.height,
            request.viewport.width,
            request.viewport.height
        ));
    }

    // Blitz leaves the canvas transparent where a document declares no
    // background; Chromium paints it white. The comparison is made on white on
    // both sides — what a reader sees — and the transparent pixel counts are
    // reported so the choice is visible.
    let transparent_blitz = metrics::transparent_pixels(&raster);
    let transparent_reference = metrics::transparent_pixels(&reference_raster);
    let white_blitz = metrics::over_white(&raster);
    let white_reference = metrics::over_white(&reference_raster);

    let difference = metrics::pixel_difference(&white_blitz, &white_reference)?;
    let ssim = metrics::ssim(&white_blitz, &white_reference)?;
    let ink = metrics::ink_agreement(&white_blitz, &white_reference, INK_THRESHOLD)?;
    let diff_png = render::encode_png(&metrics::difference_image(&white_blitz, &white_reference)?)?;
    let render_png = render::encode_png(&raster)?;

    let images = image_measurements(&layout, &white_blitz, &white_reference);
    let text_run_ink = text_run_measurement(&layout, &white_blitz, &white_reference);

    let environment = Environment::measure();
    let stem = document_stem(&request.document);
    // The viewport is part of the identity of an evidence directory: a 958 px
    // and a 1600 px comparison are different measurements of the same fixture.
    let scale = format!("{}x{}", request.viewport.width, request.viewport.height);
    let blitz_dir = request
        .results
        .join("blitz")
        .join(&stem)
        .join(request.config.name)
        .join(&scale);
    let chromium_dir = request
        .results
        .join("chromium")
        .join(&stem)
        .join(request.config.name)
        .join(&scale);
    for directory in [&blitz_dir, &chromium_dir] {
        std::fs::create_dir_all(directory).map_err(|error| {
            format!("compare: cannot create {}: {error}", directory.display())
        })?;
    }

    let document_sha = sha256::hex(document.as_bytes());
    let render_sha = sha256::hex(&render_png);
    let reference_sha = sha256::hex(&shot.png);
    let diff_sha = sha256::hex(&diff_png);

    let metrics_json = MetricsFile {
        engine_note: "the same measurements are written in both engine directories",
        render_engine: "blitz",
        reference_engine: chromium.version().to_string(),
        pixel: PixelJson {
            different: difference.different,
            total: difference.total,
            fraction: difference.fraction,
            beyond_noise: difference.different_beyond_noise,
            bounds: difference
                .bounds
                .map(|(left, top, right, bottom)| [left, top, right, bottom]),
        },
        ssim,
        ink: InkJson {
            rows: ink.rows,
            columns: ink.columns,
            best_row_shift: ink.best_row_shift,
            rows_at_best_shift: ink.rows_at_best_shift,
            best_column_shift: ink.best_column_shift,
            columns_at_best_shift: ink.columns_at_best_shift,
            threshold: ink.threshold,
            ink_blitz: ink.ink_left,
            ink_reference: ink.ink_right,
        },
        images: images.clone(),
        text_run_ink: text_run_ink.clone(),
        composite: CompositeJson {
            background: "white",
            note: "both rasters are composited over opaque white before any measurement: Blitz leaves the canvas transparent where the document declares no background, Chromium paints it white, and a reader sees the composite",
            transparent_pixels_blitz: transparent_blitz,
            transparent_pixels_reference: transparent_reference,
        },
        tool: format!(
            "mailrail-renderer-poc {} compare (in-crate metrics: exact RGBA difference, SSIM over 8x8 luma windows, luma-threshold ink profiles)",
            env!("CARGO_PKG_VERSION")
        ),
        acceptance:
            "no single number decides acceptance: SSIM and the pixel counts are inputs, and the layout, region and run-ink measurements decide what the difference is made of",
    };

    for (directory, engine) in [(&blitz_dir, "blitz"), (&chromium_dir, "chromium")] {
        write_evidence(
            directory,
            engine,
            &document,
            &render_png,
            &shot.png,
            &diff_png,
            &layout,
            &metrics_json,
            &capabilities(engine, &chromium, request.config, &policy, &scene, &shot, &environment),
            &Manifest {
                engine,
                engine_version: engine_version(engine, &chromium, &environment),
                commit: environment.commit.clone(),
                fixture: request.document.display().to_string(),
                fixture_sha256: sha256::hex(source.as_bytes()),
                document_sha256: document_sha.clone(),
                render_sha256: render_sha.clone(),
                reference_sha256: reference_sha.clone(),
                diff_sha256: diff_sha.clone(),
                config: request.config.name,
                config_policy: request.config.policy,
                config_limitation: request.config.limitation,
                viewport: request.viewport,
                offset_y: request.offset_y,
                os: environment.os.clone(),
                hardware: environment.hardware.clone(),
                command: shot.command_line.clone(),
                blitz_command: format!(
                    "render-poc render --blocked-images={} --resources={} {} {}x{} (in-process; no HTTP)",
                    request.config.blitz_blocked_images.as_str(),
                    request
                        .resources
                        .as_ref()
                        .map(|path| path.display().to_string())
                        .unwrap_or_else(|| "none".to_string()),
                    request.document.display(),
                    request.viewport.width,
                    request.viewport.height
                ),
                server_origin: server.origin().to_string(),
                resources: resources.as_ref().and_then(|map| map.source()).map(str::to_string),
                measured: Measured {
                    pixel_different: difference.different,
                    pixel_total: difference.total,
                    pixel_fraction: difference.fraction,
                    pixel_beyond_noise: difference.different_beyond_noise,
                    ssim,
                    ink_rows: ink.rows,
                    ink_columns: ink.columns,
                    ink_threshold: ink.threshold,
                    images_available: layout.images.iter().filter(|image| image.available).count(),
                    images_total: layout.images.len(),
                    markers_drawn: scene
                        .markers
                        .iter()
                        .filter(|marker| marker.sizing != MarkerSizing::Hidden)
                        .count(),
                    text_runs: layout.text_runs.len(),
                    document_height: layout.document.height,
                    reference_render_ms: shot.duration.as_secs_f64() * 1000.0,
                    transparent_pixels_blitz: transparent_blitz,
                    transparent_pixels_reference: transparent_reference,
                },
                limitations: limitations(request.config, &layout, &scene, &environment),
                evidence: EVIDENCE_FILES.iter().map(|name| name.to_string()).collect(),
            },
            &format!(
                "# Chromium reference command line, exactly as executed\n{}\n\n# exit code\n{}\n\n# duration\n{:.1} ms\n",
                shot.command_line,
                shot.exit_code
                    .map(|code| code.to_string())
                    .unwrap_or_else(|| "none".to_string()),
                shot.duration.as_secs_f64() * 1000.0
            ),
        )?;
    }

    Ok(Summary {
        fixture: request.document.display().to_string(),
        config: request.config.name,
        viewport: ViewportJson {
            width: request.viewport.width,
            height: request.viewport.height,
        },
        document_sha256: document_sha,
        evidence: EvidenceJson {
            blitz: blitz_dir.display().to_string(),
            chromium: chromium_dir.display().to_string(),
        },
        pixel: PixelJson {
            different: difference.different,
            total: difference.total,
            fraction: difference.fraction,
            beyond_noise: difference.different_beyond_noise,
            bounds: difference
                .bounds
                .map(|(left, top, right, bottom)| [left, top, right, bottom]),
        },
        ssim,
        ink: InkJson {
            rows: ink.rows,
            columns: ink.columns,
            best_row_shift: ink.best_row_shift,
            rows_at_best_shift: ink.rows_at_best_shift,
            best_column_shift: ink.best_column_shift,
            columns_at_best_shift: ink.columns_at_best_shift,
            threshold: ink.threshold,
            ink_blitz: ink.ink_left,
            ink_reference: ink.ink_right,
        },
        images,
        text_run_ink,
        composite: CompositeJson {
            background: "white",
            note: "both rasters are composited over opaque white before any measurement: Blitz leaves the canvas transparent where the document declares no background, Chromium paints it white, and a reader sees the composite",
            transparent_pixels_blitz: transparent_blitz,
            transparent_pixels_reference: transparent_reference,
        },
        server_origin: Some(server.origin().to_string()),
        chromium_command: Some(shot.command_line.clone()),
    })
}

/// Ink threshold for every profile in this module: luma below this counts as
/// ink. Documented so a reader can reproduce the numbers.
const INK_THRESHOLD: f64 = 160.0;

/// The files every evidence directory holds.
const EVIDENCE_FILES: [&str; 9] = [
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

fn document_stem(path: &Path) -> String {
    path.file_stem()
        .map(|stem| stem.to_string_lossy().to_string())
        .unwrap_or_else(|| "document".to_string())
}

fn config_scratch_name(path: &Path, config: &str) -> String {
    format!("compare-{}-{config}", document_stem(path))
}

fn engine_version(engine: &str, chromium: &Chromium, environment: &Environment) -> String {
    match engine {
        "blitz" => format!(
            "blitz-dom 0.2.4, blitz-html 0.2.0, blitz-paint 0.2.1, anyrender_vello_cpu 0.8.1, parley 0.6.0 (crate {}, {})",
            env!("CARGO_PKG_VERSION"),
            environment.rustc
        ),
        _ => format!("{} ({} of {})", chromium.version(), engine, chromium.binary().display()),
    }
}

fn image_measurements(
    layout: &geometry::Outline,
    raster: &Raster,
    reference: &Raster,
) -> Vec<ImageJson> {
    layout
        .images
        .iter()
        .map(|image| {
            let region =
                metrics::Region::from_box(image.x, image.y, image.width, image.height, raster);
            let blitz_mean = region.and_then(|region| metrics::region_mean(raster, region));
            let reference_mean = region.and_then(|region| metrics::region_mean(reference, region));
            ImageJson {
                src: image.src.clone(),
                box_px: [image.x, image.y, image.width, image.height],
                available_to_blitz: image.available,
                blocked_reason: image.blocked_reason.clone(),
                blitz_mean_rgb: blitz_mean.map(|mean| [mean.red, mean.green, mean.blue]),
                reference_mean_rgb: reference_mean.map(|mean| [mean.red, mean.green, mean.blue]),
                mean_absolute_difference: region
                    .and_then(|region| metrics::region_difference(raster, reference, region)),
                reference_ink: region.and_then(|region| {
                    metrics::region_ink(reference, region, INK_THRESHOLD)
                }),
            }
        })
        .collect()
}

fn text_run_measurement(
    layout: &geometry::Outline,
    blitz: &Raster,
    reference: &Raster,
) -> TextRunInkJson {
    let runs: Vec<&geometry::TextRun> = layout
        .text_runs
        .iter()
        .filter(|run| run.in_viewport && run.width > 0.5 && run.height > 0.5)
        .collect();
    let mut with_ink = 0;
    let mut densities = Vec::new();
    for run in &runs {
        let Some(region) =
            metrics::Region::from_box(run.x, run.y, run.width, run.height, reference)
        else {
            continue;
        };
        let reference_ink = metrics::region_ink(reference, region, INK_THRESHOLD);
        if reference_ink.is_some_and(|ink| ink > 0.0) {
            with_ink += 1;
        }
        if let (Some(reference_ink), Some(blitz_ink)) = (
            reference_ink,
            metrics::region_ink(blitz, region, INK_THRESHOLD),
        ) {
            densities.push((blitz_ink, reference_ink));
        }
    }

    let mean = |index: usize| -> Option<f64> {
        (!densities.is_empty()).then(|| densities.iter().map(|pair| if index == 0 { pair.0 } else { pair.1 }).sum::<f64>() / densities.len() as f64)
    };
    let mean_ink_blitz = mean(0);
    let mean_ink_reference = mean(1);
    let mean_ink_difference = match (mean_ink_blitz, mean_ink_reference) {
        (Some(left), Some(right)) => Some((left - right).abs()),
        _ => None,
    };

    let widest = runs
        .iter()
        .filter(|run| run.text.trim().chars().count() > 8)
        .max_by(|left, right| left.width.total_cmp(&right.width));

    let extent_of = |run: &geometry::TextRun| -> Option<RunExtentJson> {
        let region =
            metrics::Region::from_box(run.x, run.y, run.width, run.height, reference)?;
        let blitz_bounds = metrics::ink_bounds(blitz, region, INK_THRESHOLD);
        let reference_bounds = metrics::ink_bounds(reference, region, INK_THRESHOLD);
        Some(RunExtentJson {
            text: run.text.clone(),
            box_px: [run.x, run.y, run.width, run.height],
            blitz_ink_width: blitz_bounds.map(|(left, _, right, _)| right - left + 1),
            reference_ink_width: reference_bounds.map(|(left, _, right, _)| right - left + 1),
            blitz_ink_height: blitz_bounds.map(|(_, top, _, bottom)| bottom - top + 1),
            reference_ink_height: reference_bounds.map(|(_, top, _, bottom)| bottom - top + 1),
        })
    };
    let widest_run = widest.and_then(|run| extent_of(run));
    let extents: Vec<RunExtentJson> = runs.iter().take(48).filter_map(|run| extent_of(run)).collect();

    TextRunInkJson {
        runs: runs.len(),
        runs_with_reference_ink: with_ink,
        fraction: (runs.len() > 0).then(|| with_ink as f64 / runs.len() as f64),
        mean_ink_blitz,
        mean_ink_reference,
        mean_ink_difference,
        widest_run,
        extents,
    }
}

#[derive(Debug, Clone, Serialize)]
struct MetricsFile {
    engine_note: &'static str,
    render_engine: &'static str,
    reference_engine: String,
    composite: CompositeJson,
    pixel: PixelJson,
    ssim: f64,
    ink: InkJson,
    images: Vec<ImageJson>,
    text_run_ink: TextRunInkJson,
    tool: String,
    acceptance: &'static str,
}

/// What the rasters were composited over before measuring.
#[derive(Debug, Clone, Serialize)]
pub struct CompositeJson {
    pub background: &'static str,
    pub note: &'static str,
    pub transparent_pixels_blitz: u64,
    pub transparent_pixels_reference: u64,
}

#[derive(Debug, Clone, Serialize)]
struct Manifest {
    engine: &'static str,
    engine_version: String,
    commit: Option<String>,
    fixture: String,
    fixture_sha256: String,
    document_sha256: String,
    render_sha256: String,
    reference_sha256: String,
    diff_sha256: String,
    config: &'static str,
    config_policy: &'static str,
    config_limitation: &'static str,
    viewport: Size,
    offset_y: f64,
    os: String,
    hardware: String,
    command: String,
    blitz_command: String,
    server_origin: String,
    resources: Option<String>,
    measured: Measured,
    limitations: Vec<String>,
    evidence: Vec<String>,
}

#[derive(Debug, Clone, Serialize)]
struct Measured {
    pixel_different: u64,
    pixel_total: u64,
    pixel_fraction: Option<f64>,
    pixel_beyond_noise: u64,
    ssim: f64,
    ink_rows: Option<f64>,
    ink_columns: Option<f64>,
    ink_threshold: f64,
    images_available: usize,
    images_total: usize,
    markers_drawn: usize,
    text_runs: usize,
    document_height: u32,
    reference_render_ms: f64,
    transparent_pixels_blitz: u64,
    transparent_pixels_reference: u64,
}

impl Serialize for Size {
    fn serialize<S: serde::Serializer>(&self, serializer: S) -> Result<S::Ok, S::Error> {
        use serde::ser::SerializeStruct;
        let mut state = serializer.serialize_struct("Size", 2)?;
        state.serialize_field("width", &self.width)?;
        state.serialize_field("height", &self.height)?;
        state.end()
    }
}

fn limitations(
    config: Config,
    layout: &geometry::Outline,
    scene: &render::Scene,
    environment: &Environment,
) -> Vec<String> {
    let mut limitations = vec![
        config.limitation.to_string(),
        "Chromium cannot resolve `cid:` references, so a message that embeds its images is not an equal-policy pair for those images".to_string(),
        "Blitz exports layout geometry and Chromium does not: the reference side of a layout comparison is its raster, measured through ink profiles and per-run ink presence, not an exported box".to_string(),
        "glyph antialiasing differs between the two engines on every glyph, so the global pixel difference and SSIM are dominated by text rendering".to_string(),
        format!(
            "ink is a luma threshold of {} on both rasters; an area darker than that counts as ink on both sides",
            INK_THRESHOLD
        ),
    ];
    if config.name == "blocked" {
        limitations.push(
            "a blocked image keeps the box the markup declares; an image with no declared size collapses in both engines, which is measured rather than corrected"
                .to_string(),
        );
    }
    if config.blitz_blocked_images == BlockedImages::Markers {
        limitations.push(
            "the marker is Mailrail markup prepared before layout: it keeps declared pixel dimensions and shows the alt text, and it falls back to one text line when only one dimension is declared"
                .to_string(),
        );
        let text_only = scene
            .markers
            .iter()
            .filter(|marker| marker.sizing == MarkerSizing::TextOnly)
            .count();
        if text_only > 0 {
            limitations.push(format!(
                "{text_only} marker(s) had no declared size and are inline text only"
            ));
        }
    }
    if environment.rustc.starts_with("unavailable") {
        limitations.push(
            "the rustc version could not be read at run time, so the manifest says so instead of naming one"
                .to_string(),
        );
    }
    if layout.document.height > layout.viewport.height {
        limitations.push(format!(
            "the document is {} px tall and the evidence covers the top {} px (the viewport); nothing below it is compared",
            layout.document.height, layout.viewport.height
        ));
    }
    limitations
}

#[derive(Debug, Clone, Serialize)]
struct Capabilities {
    engine: String,
    engine_version: String,
    javascript: Capability,
    network: Capability,
    images: Capability,
    alt_text: Capability,
    geometry: Capability,
    scroll: Capability,
    fonts: Capability,
    notes: Vec<String>,
}

#[derive(Debug, Clone, Serialize)]
struct Capability {
    available: bool,
    detail: String,
    method: String,
}

fn capabilities(
    engine: &str,
    chromium: &Chromium,
    config: Config,
    policy: &Policy,
    scene: &render::Scene,
    shot: &Shot,
    environment: &Environment,
) -> Capabilities {
    let (version, javascript, network, images, alt_text, geometry_capability, scroll) = match engine {
        "blitz" => (
            "blitz-dom 0.2.4".to_string(),
            Capability {
                available: false,
                detail: "no script engine is linked into the renderer".to_string(),
                method: "the dependency graph contains no JavaScript engine, so a <script> is parsed as an element"
                    .to_string(),
            },
            Capability {
                available: false,
                detail: format!(
                    "{} request(s), {} local byte(s), {} network byte(s)",
                    scene.network.requests().len(),
                    scene.network.deliveries().iter().map(|delivery| delivery.bytes).sum::<usize>(),
                    scene.network.bytes_delivered()
                ),
                method: "the renderer's own net provider records every request and answers only from local bytes"
                    .to_string(),
            },
            Capability {
                available: true,
                detail: format!(
                    "policy {}: {} available of {} image boxes",
                    config.blitz_blocked_images.as_str(),
                    scene.images.values().filter(|image| image.available).count(),
                    scene.images.len()
                ),
                method: "a local source (resource map, data: URI or cid: part) is decoded by Blitz; anything else keeps its declared box and reports a reason"
                    .to_string(),
            },
            Capability {
                available: scene.blocked_images == BlockedImages::Markers,
                detail: if scene.blocked_images == BlockedImages::Markers {
                    format!("{} marker(s) with the alt text", scene.markers.len())
                } else {
                    "the alt text of a blocked image is not drawn by the engine".to_string()
                },
                method: "only with --blocked-images=markers, which prepares the document before layout"
                    .to_string(),
            },
            Capability {
                available: true,
                detail: "text runs, derived link rectangles, image boxes and document size as JSON"
                    .to_string(),
                method: "parley glyph runs and taffy layout read back from the laid-out document"
                    .to_string(),
            },
            Capability {
                available: true,
                detail: "offset-y scrolls the viewport before painting".to_string(),
                method: "BaseDocument::scroll_viewport_by, clamped to the document".to_string(),
            },
        ),
        _ => (
            chromium.version().to_string(),
            Capability {
                available: policy.javascript,
                detail: "disabled in the reference profile".to_string(),
                method: "profile.default_content_setting_values.javascript = 2; verified by a probe page"
                    .to_string(),
            },
            Capability {
                available: false,
                detail: "only the local server can be reached; every other host fails to resolve".to_string(),
                method: "--host-resolver-rules=\"MAP * ~NOTFOUND, EXCLUDE 127.0.0.1\"".to_string(),
            },
            Capability {
                available: policy.images,
                detail: if policy.images {
                    "images drawn from the local server".to_string()
                } else {
                    "images blocked: the declared box is kept and Chromium draws its own indicator".to_string()
                },
                method: "profile.default_content_setting_values.images = 1 or 2".to_string(),
            },
            Capability {
                available: !policy.images,
                detail: "a blocked image shows Chromium's own broken-image indicator with the alt text".to_string(),
                method: "measured in the reference raster".to_string(),
            },
            Capability {
                available: false,
                detail: "no layout export: the reference is a raster only".to_string(),
                method: "headless screenshot mode writes a PNG and nothing else".to_string(),
            },
            Capability {
                available: false,
                detail: "the screenshot covers the top of the document only".to_string(),
                method: "no scroll argument is used; the viewport is the crop".to_string(),
            },
        ),
    };

    Capabilities {
        engine: engine.to_string(),
        engine_version: version,
        javascript,
        network,
        images,
        alt_text,
        geometry: geometry_capability,
        scroll,
        fonts: Capability {
            available: true,
            detail: "system fonts, no remote font is fetched on either side".to_string(),
            method: format!("both engines read the same font collection on {}", environment.os),
        },
        notes: vec![
            format!("reference command: {}", shot.command_line),
            format!(
                "reference duration: {:.1} ms, exit code {}",
                shot.duration.as_secs_f64() * 1000.0,
                shot.exit_code
                    .map(|code| code.to_string())
                    .unwrap_or_else(|| "none".to_string())
            ),
        ],
    }
}

#[allow(clippy::too_many_arguments)]
fn write_evidence(
    directory: &Path,
    engine: &str,
    document: &str,
    render_png: &[u8],
    reference_png: &[u8],
    diff_png: &[u8],
    layout: &geometry::Outline,
    metrics_file: &MetricsFile,
    capabilities: &Capabilities,
    manifest: &Manifest,
    command_txt: &str,
) -> Result<(), String> {
    let write = |name: &str, bytes: &[u8]| -> Result<(), String> {
        let path = directory.join(name);
        std::fs::write(&path, bytes)
            .map_err(|error| format!("compare: cannot write {}: {error}", path.display()))
    };

    write("document.html", document.as_bytes())?;
    write("render.png", render_png)?;
    write("reference.png", reference_png)?;
    write("diff.png", diff_png)?;
    write("command.txt", command_txt.as_bytes())?;

    let layout_json = match engine {
        "blitz" => json(layout)?,
        _ => json(&serde_json::json!({
            "engine": "chromium",
            "geometry": {
                "available": false,
                "reason": "headless screenshot mode exports a raster, not a layout: no text runs, link boxes or image boxes can be read back, and this file does not invent them",
            },
            "reference_png": "reference.png",
        }))?,
    };
    write("layout.json", layout_json.as_bytes())?;
    write("metrics.json", json(metrics_file)?.as_bytes())?;
    write("capabilities.json", json(capabilities)?.as_bytes())?;
    write("manifest.json", json(manifest)?.as_bytes())
}

fn json<T: Serialize>(value: &T) -> Result<String, String> {
    serde_json::to_string_pretty(value)
        .map(|mut text| {
            text.push('\n');
            text
        })
        .map_err(|error| format!("compare: cannot serialise the evidence: {error}"))
}

/// Where a comparison run happens: the system temp directory, removed on drop.
struct Scratch {
    path: PathBuf,
}

impl Scratch {
    fn new(name: &str) -> Result<Self, String> {
        let path = std::env::temp_dir().join(format!(
            "mailrail-renderer-poc-{}-{name}",
            std::process::id()
        ));
        let _ = std::fs::remove_dir_all(&path);
        std::fs::create_dir_all(&path)
            .map_err(|error| format!("compare: cannot create {}: {error}", path.display()))?;
        Ok(Self { path })
    }

    fn join(&self, name: &str) -> PathBuf {
        self.path.join(name)
    }
}

impl Drop for Scratch {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.path);
    }
}

/// The machine the measurement was taken on, read from the system.
#[derive(Debug, Clone)]
pub struct Environment {
    pub os: String,
    pub hardware: String,
    pub rustc: String,
    pub commit: Option<String>,
}

impl Environment {
    pub fn measure() -> Self {
        Self {
            os: os_description(),
            hardware: hardware_description(),
            rustc: rustc_version(),
            commit: repo_commit(),
        }
    }
}

fn os_description() -> String {
    let kernel = std::fs::read_to_string("/proc/sys/kernel/osrelease")
        .ok()
        .map(|value| value.trim().to_string());
    let distribution = std::fs::read_to_string("/etc/os-release")
        .ok()
        .and_then(|text| {
            text.lines()
                .find(|line| line.starts_with("PRETTY_NAME="))
                .map(|line| {
                    line.trim_start_matches("PRETTY_NAME=")
                        .trim_matches('"')
                        .to_string()
                })
        });
    match (distribution, kernel) {
        (Some(distribution), Some(kernel)) => format!("{distribution} (Linux {kernel}, {})", std::env::consts::ARCH),
        (None, Some(kernel)) => format!("Linux {kernel} ({})", std::env::consts::ARCH),
        (Some(distribution), None) => format!("{distribution} ({})", std::env::consts::ARCH),
        (None, None) => format!("{} {}", std::env::consts::OS, std::env::consts::ARCH),
    }
}

fn hardware_description() -> String {
    let cpu = std::fs::read_to_string("/proc/cpuinfo")
        .ok()
        .and_then(|text| {
            text.lines()
                .find(|line| line.starts_with("model name"))
                .and_then(|line| line.split_once(':'))
                .map(|(_, value)| value.trim().to_string())
        });
    let threads = std::fs::read_to_string("/proc/cpuinfo")
        .ok()
        .map(|text| text.lines().filter(|line| line.starts_with("processor")).count())
        .filter(|count| *count > 0);
    let memory = std::fs::read_to_string("/proc/meminfo")
        .ok()
        .and_then(|text| {
            text.lines()
                .find(|line| line.starts_with("MemTotal:"))
                .and_then(|line| line.split_whitespace().nth(1))
                .and_then(|value| value.parse::<f64>().ok())
                .map(|kilobytes| kilobytes / 1024.0 / 1024.0)
        });

    match (cpu, threads, memory) {
        (Some(cpu), Some(threads), Some(memory)) => {
            format!("{cpu}, {threads} threads, {memory:.1} GB RAM")
        }
        (Some(cpu), _, _) => cpu,
        _ => "unavailable".to_string(),
    }
}

fn rustc_version() -> String {
    std::process::Command::new("rustc")
        .arg("--version")
        .output()
        .ok()
        .filter(|output| output.status.success())
        .map(|output| String::from_utf8_lossy(&output.stdout).trim().to_string())
        .filter(|version| !version.is_empty())
        .unwrap_or_else(|| "unavailable".to_string())
}

fn repo_commit() -> Option<String> {
    let root = Path::new(env!("CARGO_MANIFEST_DIR"));
    let output = std::process::Command::new("git")
        .args(["rev-parse", "HEAD"])
        .current_dir(root)
        .output()
        .ok()?;
    if !output.status.success() {
        return None;
    }
    let commit = String::from_utf8_lossy(&output.stdout).trim().to_string();
    (!commit.is_empty()).then_some(commit)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn every_configuration_has_a_name_and_a_stated_limitation() {
        let names: Vec<&str> = CONFIGS.iter().map(|config| config.name).collect();
        assert_eq!(names, vec!["blocked", "local", "placeholders", "no-images"]);
        for config in CONFIGS {
            assert!(!config.policy.is_empty(), "{} states its policy", config.name);
            assert!(
                !config.limitation.is_empty(),
                "{} states what cannot be equal",
                config.name
            );
        }
        assert_eq!(config("local").map(|config| config.reference_images), Some(true));
        assert_eq!(config("blocked").map(|config| config.reference_images), Some(false));
        assert_eq!(
            config("placeholders").map(|config| config.blitz_blocked_images),
            Some(BlockedImages::Markers)
        );
        assert!(config("servo-equivalent").is_none());
    }

    #[test]
    fn the_environment_is_measured_or_says_it_is_unavailable() {
        let environment = Environment::measure();
        assert!(!environment.os.is_empty());
        assert!(!environment.hardware.is_empty());
        assert!(!environment.rustc.is_empty());
        if let Some(commit) = environment.commit.as_deref() {
            assert_eq!(commit.len(), 40, "a git commit id is 40 hex characters");
        }
    }
}
