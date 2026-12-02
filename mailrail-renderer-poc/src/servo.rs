//! Servo backend: raster through the official prebuilt `servoshell` binary.
//!
//! Servo ships no embeddable layout API for this use case, so the proof of
//! concept drives the released CLI: `servoshell -z -x -o out.png
//! --window-size=WxH file://<fixture>`. That gives a raster and nothing else,
//! which is why [`outline`] reports geometry as unavailable instead of
//! inventing text runs, links or image boxes.
//!
//! The binary is never built locally. It comes from
//! `https://github.com/servo/servo/releases/download/v0.8.0/servo-x86_64-linux-gnu.tar.gz`,
//! is cached inside the crate under `vendor/servo-0.8.0/` (git-ignored), or is
//! taken from `MAILRAIL_SERVOSHELL` when that variable points at an existing
//! binary. `curl` and `tar` are used for the download; when either is missing or
//! the download fails, the backend reports the exact error and stays unavailable.
//!
//! Every run is bounded by a timeout that kills the whole process tree, and its
//! stdout and stderr are captured to files: server noise never reaches the
//! proof of concept's stdout.

use std::io::Read;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::atomic::{AtomicUsize, Ordering};
use std::time::{Duration, Instant};

use blitz_traits::net::Url;
use serde::Serialize;

use crate::bench::TargetCheck;
use crate::fixture::{Fixture, FixtureKind};
use crate::geometry::{ImageBox, LinkBox, TextRun, ViewportJson};
use crate::render::Size;

/// Servo release the backend knows how to fetch.
pub const RELEASE: &str = "v0.8.0";

/// Prebuilt Linux x86_64 archive for [`RELEASE`].
pub const DIST_URL: &str =
    "https://github.com/servo/servo/releases/download/v0.8.0/servo-x86_64-linux-gnu.tar.gz";

/// Environment variable that points at an existing `servoshell`.
pub const ENV_VAR: &str = "MAILRAIL_SERVOSHELL";

/// Default bound for a single render.
pub const DEFAULT_TIMEOUT: Duration = Duration::from_secs(60);

/// Where the binary came from, for the report.
#[derive(Debug, Clone, Copy, PartialEq, Eq, Serialize)]
#[serde(rename_all = "kebab-case")]
pub enum BinarySource {
    /// `MAILRAIL_SERVOSHELL` pointed at it.
    Environment,
    /// It was already in the crate's `vendor/` cache.
    Cache,
    /// It was downloaded from the release archive during this run.
    Downloaded,
}

impl BinarySource {
    pub fn as_str(self) -> &'static str {
        match self {
            BinarySource::Environment => "environment",
            BinarySource::Cache => "cache",
            BinarySource::Downloaded => "downloaded",
        }
    }
}

/// A usable `servoshell`.
#[derive(Debug, Clone)]
pub struct Servo {
    binary: PathBuf,
    source: BinarySource,
}

impl Servo {
    /// Use an existing binary, validating that it is a file we can execute.
    pub fn from_path(path: impl Into<PathBuf>, source: BinarySource) -> Result<Self, String> {
        let path = path.into();
        match std::fs::metadata(&path) {
            Ok(metadata) if metadata.is_file() && is_executable(&path) => Ok(Self {
                binary: path,
                source,
            }),
            Ok(_) => Err(format!(
                "servo: {} is not an executable file",
                path.display()
            )),
            Err(error) => Err(format!("servo: cannot use {}: {error}", path.display())),
        }
    }

    pub fn binary(&self) -> &Path {
        &self.binary
    }

    pub fn source(&self) -> BinarySource {
        self.source
    }
}

/// Directory the download and the extracted archive are cached in.
pub fn cache_dir() -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("vendor")
        .join("servo-0.8.0")
}

/// The binary named by [`ENV_VAR`], when the variable is set.
///
/// A variable that is set but unusable is an error, never a silent fallback:
/// pointing at a broken binary is a configuration mistake worth reporting.
fn from_environment() -> Result<Option<Servo>, String> {
    let Some(raw) = std::env::var_os(ENV_VAR) else {
        return Ok(None);
    };
    let path = PathBuf::from(&raw);
    Servo::from_path(&path, BinarySource::Environment)
        .map(Some)
        .map_err(|error| format!("{error} (from {ENV_VAR}={})", path.display()))
}

fn from_cache() -> Result<Servo, String> {
    let cached = cache_dir().join("servo").join("servoshell");
    if cached.is_file() {
        return Servo::from_path(&cached, BinarySource::Cache);
    }
    Err(format!(
        "servo: no servoshell found; set {ENV_VAR} or run `render-poc render --engine servo` once to download {RELEASE} into {}",
        cache_dir().display()
    ))
}

/// Find the binary without touching the network.
///
/// Order: `MAILRAIL_SERVOSHELL`, then the crate cache.
pub fn locate_cached() -> Result<Servo, String> {
    match from_environment()? {
        Some(servo) => Ok(servo),
        None => from_cache(),
    }
}

/// Find the binary, downloading and extracting it when the cache is empty.
pub fn locate() -> Result<Servo, String> {
    match from_environment()? {
        Some(servo) => Ok(servo),
        None => from_cache().or_else(|_| download()),
    }
}

/// Download and extract the release archive into the crate cache.
fn download() -> Result<Servo, String> {
    let cache = cache_dir();
    std::fs::create_dir_all(&cache)
        .map_err(|error| format!("servo: cannot create {}: {error}", cache.display()))?;
    let archive = cache.join("servo-x86_64-linux-gnu.tar.gz");

    let curl = Command::new("curl")
        .args(["-fsSL", "--retry", "2", "-o"])
        .arg(&archive)
        .arg(DIST_URL)
        .output()
        .map_err(|error| {
            format!("servo: cannot run curl to download {DIST_URL}: {error}; set {ENV_VAR} instead")
        })?;
    if !curl.status.success() {
        return Err(format!(
            "servo: curl failed with {}: {}",
            curl.status,
            tail(&String::from_utf8_lossy(&curl.stderr))
        ));
    }

    let tar = Command::new("tar")
        .args(["-xzf"])
        .arg(&archive)
        .arg("-C")
        .arg(&cache)
        .output()
        .map_err(|error| format!("servo: cannot run tar: {error}"))?;
    if !tar.status.success() {
        return Err(format!(
            "servo: tar failed with {}: {}",
            tar.status,
            tail(&String::from_utf8_lossy(&tar.stderr))
        ));
    }

    let binary = cache.join("servo").join("servoshell");
    make_executable(&binary)
        .map_err(|error| format!("servo: cannot mark {} executable: {error}", binary.display()))?;
    Servo::from_path(&binary, BinarySource::Downloaded)
}

#[cfg(unix)]
fn is_executable(path: &Path) -> bool {
    use std::os::unix::fs::PermissionsExt;
    std::fs::metadata(path)
        .map(|metadata| metadata.permissions().mode() & 0o111 != 0)
        .unwrap_or(false)
}

#[cfg(not(unix))]
fn is_executable(path: &Path) -> bool {
    path.is_file()
}

#[cfg(unix)]
fn make_executable(path: &Path) -> std::io::Result<()> {
    use std::os::unix::fs::PermissionsExt;
    let mut permissions = std::fs::metadata(path)?.permissions();
    permissions.set_mode(permissions.mode() | 0o111);
    std::fs::set_permissions(path, permissions)
}

#[cfg(not(unix))]
fn make_executable(_path: &Path) -> std::io::Result<()> {
    Ok(())
}

/// One completed `servoshell` run.
#[derive(Debug, Clone)]
pub struct RenderRun {
    /// Exit code, when the process exited on its own.
    pub exit_code: Option<i32>,
    /// Wall time from spawn to exit.
    pub duration: Duration,
    /// First sample of the process tree's resident set, in MB.
    pub base_tree_rss_mb: Option<f64>,
    /// Largest sampled sum of `VmHWM` over the process tree, in MB.
    pub peak_tree_rss_mb: Option<f64>,
    /// Captured stdout. Never printed by this crate.
    pub stdout: String,
    /// Captured stderr. Included in errors, never printed otherwise.
    pub stderr: String,
    /// `cid:` references the document contains. Servo does not resolve them.
    pub cid_references: usize,
}

impl RenderRun {
    /// Whether the document carried `cid:` images Servo could not resolve.
    pub fn cid_unresolved(&self) -> bool {
        self.cid_references > 0
    }
}

/// Render one fixture through `servoshell`.
///
/// Writes `output` and returns what the run cost. The document is loaded from a
/// `file://` URL; an `.eml` fixture is written to a temporary file first, because
/// `servoshell` takes a URL rather than a string. That temporary file lives in
/// the system temp directory and is removed before returning.
pub fn render(
    servo: &Servo,
    fixture: &Fixture,
    viewport: Size,
    output: &Path,
    timeout: Duration,
) -> Result<RenderRun, String> {
    if viewport.width == 0 || viewport.height == 0 {
        return Err(format!(
            "servo: viewport must have a visible size, got {}x{}",
            viewport.width, viewport.height
        ));
    }
    if let Some(parent) = output.parent() {
        if !parent.as_os_str().is_empty() {
            std::fs::create_dir_all(parent)
                .map_err(|error| format!("servo: cannot create {}: {error}", parent.display()))?;
        }
    }

    let scratch = Scratch::new();
    let document = scratch.write_document(fixture)?;
    let url = Url::from_file_path(&document)
        .map_err(|_| format!("servo: cannot build a file URL for {}", document.display()))?;

    let mut run = spawn(servo, viewport, output, url.as_str(), &scratch, timeout)?;
    run.cid_references = count_cid_references(&fixture.html);
    scratch.remove();

    if run.exit_code != Some(0) {
        return Err(format!(
            "servo: servoshell exited with {:?}{}",
            run.exit_code,
            tail_note(&run.stderr)
        ));
    }
    let bytes = std::fs::read(output)
        .map_err(|error| format!("servo: servoshell wrote no {}: {error}", output.display()))?;
    if bytes.len() < 8 || &bytes[..8] != b"\x89PNG\r\n\x1a\n" {
        return Err(format!(
            "servo: servoshell wrote {} but it is not a PNG ({} bytes)",
            output.display(),
            bytes.len()
        ));
    }
    Ok(run)
}

/// The geometry Servo cannot give us.
#[derive(Debug, Clone, Serialize)]
pub struct GeometryAvailability {
    /// Always false: the prebuilt binary exposes no layout.
    pub available: bool,
    pub reason: String,
}

/// What `render-poc outline --engine servo` prints.
#[derive(Debug, Clone, Serialize)]
pub struct ServoOutline {
    pub engine: &'static str,
    pub engine_release: &'static str,
    pub fixture: String,
    pub fixture_kind: &'static str,
    pub viewport: ViewportJson,
    pub geometry: GeometryAvailability,
    /// Empty: no run can be read from `servoshell`.
    pub text_runs: Vec<TextRun>,
    /// Empty: no link box can be read from `servoshell`.
    pub links: Vec<LinkBox>,
    /// Empty: no image box can be read from `servoshell`.
    pub images: Vec<ImageBox>,
    pub limitations: Vec<String>,
    pub binary: BinaryInfo,
}

/// Whether the backend can run here, and from where.
#[derive(Debug, Clone, Serialize)]
pub struct BinaryInfo {
    pub available: bool,
    pub path: Option<String>,
    pub source: Option<&'static str>,
    /// Why the backend is unavailable, when it is.
    pub reason: Option<String>,
}

/// Describe the geometry Servo cannot provide, without running it.
///
/// `outline` never needs the binary: there is nothing to read back from a
/// headless screenshot, so the honest answer does not depend on the download.
pub fn outline(fixture: &Fixture, viewport: Size) -> ServoOutline {
    let binary = match locate_cached() {
        Ok(servo) => BinaryInfo {
            available: true,
            path: Some(servo.binary().display().to_string()),
            source: Some(servo.source().as_str()),
            reason: None,
        },
        Err(reason) => BinaryInfo {
            available: false,
            path: None,
            source: None,
            reason: Some(reason),
        },
    };

    let mut limitations = vec![
        "servoshell exposes no layout geometry: -z -x -o writes an image and exits, and there is no supported API in the prebuilt binary to read text runs, link rectangles or image boxes.".to_string(),
        "text_runs, links and images are therefore empty; geometry.available is false rather than an invented box.".to_string(),
        "servoshell executes JavaScript: a synthetic fixture whose script recolours a div renders the recoloured div. No released flag or preference disables scripting.".to_string(),
        "servoshell fetches remote resources: the newsletter's remote images are drawn from the network when it is reachable, where Blitz keeps them blocked.".to_string(),
        "there is no scroll or offset argument: a servoshell render always starts at the top of the document.".to_string(),
    ];
    if fixture.kind == FixtureKind::Eml {
        let references = count_cid_references(&fixture.html);
        limitations.push(format!(
            "cid: references are not resolved: this message carries {references} cid: image reference(s) and servoshell draws none of them."
        ));
    }

    ServoOutline {
        engine: "servo",
        engine_release: RELEASE,
        fixture: fixture.path.display().to_string(),
        fixture_kind: match fixture.kind {
            FixtureKind::Html => "html",
            FixtureKind::Eml => "eml",
        },
        viewport: ViewportJson {
            width: viewport.width,
            height: viewport.height,
        },
        geometry: GeometryAvailability {
            available: false,
            reason: "servoshell has no layout output: it renders to an image and exits, so no text run, link rectangle or image box can be read. Servo would have to be embedded as a library to expose layout, which is not what the released binary does.".to_string(),
        },
        text_runs: Vec::new(),
        links: Vec::new(),
        images: Vec::new(),
        limitations,
        binary,
    }
}

/// What `render-poc bench --engine servo` prints.
#[derive(Debug, Clone, Serialize)]
pub struct ServoBenchReport {
    pub engine: &'static str,
    pub engine_release: &'static str,
    pub fixture: String,
    pub viewport: ViewportJson,
    /// Wall time of the first `servoshell` run: process start, load, render, exit.
    pub cold_start_ms: Option<f64>,
    /// Wall time of a second `servoshell` run.
    pub warm_render_ms: f64,
    /// Wall time of a third `servoshell` run.
    pub warm_render_repeat_ms: f64,
    /// Resident set of the tree at the first sample of the first run, in MB.
    pub base_rss_mb: Option<f64>,
    /// Largest sampled sum of `VmHWM` over the whole tree, in MB.
    pub peak_rss_mb: Option<f64>,
    pub memory_source: &'static str,
    /// Whether the fixture's `cid:` images were drawn. Always false for Servo.
    pub cid_resolved: bool,
    /// `cid:` references the document contains.
    pub cid_references: usize,
    /// Every target from the spec, with its measurement.
    pub targets: Vec<TargetCheck>,
    pub process: ProcessInfo,
}

/// How the backend was invoked.
#[derive(Debug, Clone, Serialize)]
pub struct ProcessInfo {
    pub binary: String,
    pub binary_source: &'static str,
    /// The argument vector used for every run, minus the output path.
    pub args: Vec<String>,
    pub timeout_ms: u64,
    pub runs: usize,
}

/// Measure Servo against the same S3 targets as Blitz.
///
/// Each measurement is a whole `servoshell` process: unlike Blitz there is no
/// in-process second render to separate warm-up from rendering, so "cold start"
/// and "render time" are both spawn-to-exit wall time and the table says so.
pub fn bench(
    servo: &Servo,
    fixture: &Fixture,
    viewport: Size,
    timeout: Duration,
) -> Result<ServoBenchReport, String> {
    let scratch = Scratch::new();
    let mut runs = Vec::new();
    for index in 0..3 {
        let output = scratch.path().join(format!("bench-{index}.png"));
        runs.push(render(servo, fixture, viewport, &output, timeout)?);
    }
    let cid_references = runs[0].cid_references;
    scratch.remove();

    let cold_start_ms = Some(per_run_ms(&runs[0]));
    let warm_render_ms = per_run_ms(&runs[1]);
    let warm_render_repeat_ms = per_run_ms(&runs[2]);
    let base_rss_mb = runs[0].base_tree_rss_mb;
    let peak_rss_mb = runs
        .iter()
        .filter_map(|run| run.peak_tree_rss_mb)
        .fold(None, |peak: Option<f64>, value| {
            Some(peak.map_or(value, |peak| peak.max(value)))
        });

    Ok(ServoBenchReport {
        engine: "servo",
        engine_release: RELEASE,
        fixture: fixture.path.display().to_string(),
        viewport: ViewportJson {
            width: viewport.width,
            height: viewport.height,
        },
        cold_start_ms,
        warm_render_ms,
        warm_render_repeat_ms,
        base_rss_mb,
        peak_rss_mb,
        memory_source: "sum of VmHWM over the servoshell process tree, sampled while it runs",
        cid_resolved: cid_references == 0,
        cid_references,
        targets: vec![
            TargetCheck::new("S3-cold-start", "cold start", cold_start_ms, "ms", 500.0),
            TargetCheck::new("S3-base-memory", "base memory", base_rss_mb, "MB", 50.0),
            TargetCheck::new(
                "S3-viewer-memory",
                "memory with the HTML viewer",
                peak_rss_mb,
                "MB",
                100.0,
            ),
            TargetCheck::new(
                "S3-message-render",
                "message render",
                Some(warm_render_ms),
                "ms",
                100.0,
            ),
        ],
        process: ProcessInfo {
            binary: servo.binary().display().to_string(),
            binary_source: servo.source().as_str(),
            args: vec![
                "-z".to_string(),
                "-x".to_string(),
                "-o".to_string(),
                "<out.png>".to_string(),
                format!("--window-size={}x{}", viewport.width, viewport.height),
                "file://<fixture>".to_string(),
            ],
            timeout_ms: timeout.as_millis() as u64,
            runs: runs.len(),
        },
    })
}

fn per_run_ms(run: &RenderRun) -> f64 {
    (run.duration.as_secs_f64() * 1000.0 * 100.0).round() / 100.0
}

fn count_cid_references(html: &str) -> usize {
    html.matches("cid:").count()
}

fn tail_note(stderr: &str) -> String {
    let tail = tail(stderr);
    if tail.is_empty() {
        String::new()
    } else {
        format!("; stderr tail: {tail}")
    }
}

pub(crate) fn tail(text: &str) -> String {
    const LIMIT: usize = 800;
    let trimmed = text.trim();
    if trimmed.len() <= LIMIT {
        return trimmed.to_string();
    }
    let start = trimmed.len() - LIMIT;
    format!("…{}", &trimmed[start..])
}

/// One render invocation, with the process tree bound to a timeout.
fn spawn(
    servo: &Servo,
    viewport: Size,
    output: &Path,
    url: &str,
    scratch: &Scratch,
    timeout: Duration,
) -> Result<RenderRun, String> {
    let stdout_path = scratch.path().join("servoshell.stdout");
    let stderr_path = scratch.path().join("servoshell.stderr");
    let stdout_file = std::fs::File::create(&stdout_path)
        .map_err(|error| format!("servo: cannot capture stdout: {error}"))?;
    let stderr_file = std::fs::File::create(&stderr_path)
        .map_err(|error| format!("servo: cannot capture stderr: {error}"))?;

    let started = Instant::now();
    let mut child = Command::new(servo.binary())
        .args(["-z", "-x", "-o"])
        .arg(output)
        .arg(format!(
            "--window-size={}x{}",
            viewport.width, viewport.height
        ))
        .arg(url)
        .stdin(Stdio::null())
        .stdout(Stdio::from(stdout_file))
        .stderr(Stdio::from(stderr_file))
        .spawn()
        .map_err(|error| {
            format!(
                "servo: cannot start {}: {error}",
                servo.binary().display()
            )
        })?;

    let pid = child.id();
    let mut base_tree_rss_mb = None;
    let mut peak_tree_rss_mb: Option<f64> = None;
    let mut timed_out = false;

    loop {
        if let Some(sample) = tree_resident_mb(pid) {
            base_tree_rss_mb.get_or_insert(sample);
            peak_tree_rss_mb = Some(peak_tree_rss_mb.map_or(sample, |peak| peak.max(sample)));
        }
        match child.try_wait() {
            Ok(Some(_)) => break,
            Ok(None) => {}
            Err(error) => return Err(format!("servo: cannot wait for servoshell: {error}")),
        }
        if started.elapsed() > timeout {
            timed_out = true;
            kill_tree(pid, &mut child);
            break;
        }
        std::thread::sleep(Duration::from_millis(2));
    }

    let status = child
        .wait()
        .map_err(|error| format!("servo: cannot reap servoshell: {error}"))?;
    let duration = started.elapsed();
    let stdout = read_captured(&stdout_path);
    let stderr = read_captured(&stderr_path);

    if timed_out {
        return Err(format!(
            "servo: servoshell exceeded the {} ms timeout and its process tree was killed{}",
            timeout.as_millis(),
            tail_note(&stderr)
        ));
    }

    Ok(RenderRun {
        exit_code: status.code(),
        duration,
        base_tree_rss_mb,
        peak_tree_rss_mb,
        stdout,
        stderr,
        cid_references: 0,
    })
}

pub(crate) fn read_captured(path: &Path) -> String {
    let mut text = String::new();
    if let Ok(mut file) = std::fs::File::open(path) {
        let mut bytes = Vec::new();
        if file.read_to_end(&mut bytes).is_ok() {
            text = String::from_utf8_lossy(&bytes).into_owned();
        }
    }
    text
}

/// Kill `root` and every descendant: children first, so nothing is reparented
/// away before it is killed.
pub(crate) fn kill_tree(root: u32, child: &mut std::process::Child) {
    let mut descendants = descendants_of(root);
    descendants.reverse();
    for pid in descendants {
        signal_kill(pid);
    }
    let _ = child.kill();
}

fn signal_kill(pid: u32) {
    // `/usr/bin/kill` (procps) or the shell builtin; both accept -9.
    let _ = Command::new("kill")
        .arg("-9")
        .arg(pid.to_string())
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .status();
}

/// Resident set of the process tree rooted at `root`, in MB.
///
/// Returns `None` where `/proc` is unavailable, so the caller reports an
/// unmeasured value instead of a zero.
fn tree_resident_mb(root: u32) -> Option<f64> {
    let tree = process_tree(root);
    if tree.is_empty() {
        return None;
    }
    let mut total_kb = 0.0;
    let mut measured = false;
    for pid in tree {
        if let Some(kb) = status_kb(pid, "VmHWM:") {
            total_kb += kb;
            measured = true;
        }
    }
    measured.then(|| (total_kb / 1024.0 * 100.0).round() / 100.0)
}

fn descendants_of(root: u32) -> Vec<u32> {
    let mut children = process_tree(root);
    children.remove(0);
    children
}

/// `root` plus every descendant, parents before children.
fn process_tree(root: u32) -> Vec<u32> {
    let Some(parents) = parent_map() else {
        return vec![root];
    };
    let mut tree = vec![root];
    let mut index = 0;
    while index < tree.len() {
        let parent = tree[index];
        index += 1;
        for (pid, ppid) in &parents {
            if *ppid == parent && !tree.contains(pid) {
                tree.push(*pid);
            }
        }
    }
    tree
}

fn parent_map() -> Option<Vec<(u32, u32)>> {
    let entries = std::fs::read_dir("/proc").ok()?;
    let mut map = Vec::new();
    for entry in entries.flatten() {
        let Some(name) = entry.file_name().to_str().map(|name| name.to_string()) else {
            continue;
        };
        let Ok(pid) = name.parse::<u32>() else {
            continue;
        };
        let stat = match std::fs::read_to_string(format!("/proc/{pid}/stat")) {
            Ok(stat) => stat,
            Err(_) => continue,
        };
        let Some(after_command) = stat.rsplit_once(')').map(|(_, rest)| rest) else {
            continue;
        };
        let mut fields = after_command.split_whitespace();
        // state, ppid, pgrp, ...
        let _state = fields.next();
        let Some(ppid) = fields.next().and_then(|value| value.parse::<u32>().ok()) else {
            continue;
        };
        map.push((pid, ppid));
    }
    Some(map)
}

fn status_kb(pid: u32, key: &str) -> Option<f64> {
    let status = std::fs::read_to_string(format!("/proc/{pid}/status")).ok()?;
    status
        .lines()
        .find(|line| line.starts_with(key))?
        .split_whitespace()
        .nth(1)?
        .parse::<f64>()
        .ok()
}

/// A run-scoped directory in the system temp directory, removed on drop.
struct Scratch {
    path: PathBuf,
}

impl Scratch {
    fn new() -> Self {
        static COUNTER: AtomicUsize = AtomicUsize::new(0);
        let id = COUNTER.fetch_add(1, Ordering::Relaxed);
        let path = std::env::temp_dir().join(format!(
            "mailrail-renderer-poc-servo-{}-{id}",
            std::process::id()
        ));
        let _ = std::fs::create_dir_all(&path);
        Self { path }
    }

    fn path(&self) -> &Path {
        &self.path
    }

    /// Write the document `servoshell` should load and return its absolute path.
    fn write_document(&self, fixture: &Fixture) -> Result<PathBuf, String> {
        if fixture.kind == FixtureKind::Html {
            return std::path::absolute(&fixture.path).map_err(|error| {
                format!("servo: cannot resolve {}: {error}", fixture.path.display())
            });
        }
        let path = self.path.join("fixture.html");
        std::fs::write(&path, &fixture.html)
            .map_err(|error| format!("servo: cannot write {}: {error}", path.display()))?;
        Ok(path)
    }

    fn remove(&self) {
        let _ = std::fs::remove_dir_all(&self.path);
    }
}

impl Drop for Scratch {
    fn drop(&mut self) {
        self.remove();
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn counts_cid_references_in_markup() {
        let html = r#"<img src="cid:one"><img src="cid:two"><img src="x.png">"#;
        assert_eq!(count_cid_references(html), 2);
    }

    #[test]
    fn rejects_a_missing_binary() {
        let error = Servo::from_path("/does/not/exist/servoshell", BinarySource::Cache).unwrap_err();
        assert!(error.contains("cannot use"), "{error}");
    }

    #[test]
    fn process_tree_includes_the_root() {
        let tree = process_tree(std::process::id());
        assert_eq!(tree.first(), Some(&std::process::id()));
    }
}
