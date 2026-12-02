//! Cost of one render, compared against the targets in the spec.
//!
//! Numbers are measured, never estimated:
//!
//! * cold start is the process age at the end of the first raster, read from
//!   `/proc/self/stat` against `/proc/uptime`, so it includes process start,
//!   font discovery, parsing, style, layout and paint;
//! * warm render is a second, freshly parsed document in the same process;
//! * memory is the peak resident set (`VmHWM`) and the resident set before the
//!   first render (`VmRSS`) from `/proc/self/status`.
//!
//! On a platform without `/proc`, the memory and cold-start fields are reported
//! as unavailable instead of being guessed.

use std::time::Instant;

use serde::Serialize;

use crate::fixture::Fixture;
use crate::render::{self, RenderOptions, Scene, Size};

/// A target from the spec and what it measured.
#[derive(Debug, Clone, Serialize)]
pub struct TargetCheck {
    pub id: &'static str,
    pub label: &'static str,
    /// Measured value, or `null` when the platform cannot measure it.
    pub measured: Option<f64>,
    pub unit: &'static str,
    pub limit: f64,
    pub comparison: &'static str,
    /// `null` when `measured` is `null`; never assumed.
    pub pass: Option<bool>,
    /// Why the value is missing, when it is.
    pub note: Option<&'static str>,
}

impl TargetCheck {
    /// Compare one measurement with one target from the spec.
    pub fn new(id: &'static str, label: &'static str, measured: Option<f64>, unit: &'static str, limit: f64) -> Self {
        Self {
            id,
            label,
            measured,
            unit,
            limit,
            comparison: "under",
            pass: measured.map(|value| value < limit),
            note: measured
                .is_none()
                .then_some("not measurable on this platform: /proc is unavailable"),
        }
    }
}

/// The measurements printed by `render-poc bench`.
#[derive(Debug, Clone, Serialize)]
pub struct BenchReport {
    /// Which renderer produced these numbers.
    pub engine: &'static str,
    pub fixture: String,
    pub viewport: Viewport,
    /// Process age when the first raster finished, in milliseconds.
    pub cold_start_ms: Option<f64>,
    /// A second render of a freshly parsed document, in milliseconds.
    pub warm_render_ms: f64,
    /// A third render, to show the warm figure is stable.
    pub warm_render_repeat_ms: f64,
    /// Resident set before the first render, in MB.
    pub base_rss_mb: Option<f64>,
    /// Peak resident set for the whole run, in MB.
    pub peak_rss_mb: Option<f64>,
    /// Where the memory numbers come from.
    pub memory_source: &'static str,
    /// Every target from the spec, with its measurement.
    pub targets: Vec<TargetCheck>,
}

/// Viewport used by a benchmark.
#[derive(Debug, Clone, Copy, Serialize)]
pub struct Viewport {
    pub width: u32,
    pub height: u32,
}

/// Measure one fixture against the spec targets.
///
/// The caller must pass a fixture it has not rendered yet: cold start is the
/// age of this process, so a prior render would make it meaningless.
pub fn bench(fixture: &Fixture, viewport: Size) -> Result<BenchReport, String> {
    let base_rss_mb = resident_rss_mb();

    let options = RenderOptions::new(viewport);
    let first: Scene = render::build(fixture, options)?;
    let _ = render::rasterise(&first);
    // Cold start is the process age, so it is only measurable where `/proc`
    // exists. Timing from here would exclude process start and overstate it.
    let cold_start_ms = process_age_ms();

    let warm_started = Instant::now();
    let second = render::build(fixture, options)?;
    let _ = render::rasterise(&second);
    let warm_render_ms = instant_ms(warm_started);

    let repeat_started = Instant::now();
    let third = render::build(fixture, options)?;
    let _ = render::rasterise(&third);
    let warm_render_repeat_ms = instant_ms(repeat_started);

    let peak_rss_mb = peak_rss_mb();

    Ok(BenchReport {
        engine: "blitz",
        fixture: fixture.path.display().to_string(),
        viewport: Viewport {
            width: viewport.width,
            height: viewport.height,
        },
        cold_start_ms,
        warm_render_ms,
        warm_render_repeat_ms,
        base_rss_mb,
        peak_rss_mb,
        memory_source: if peak_rss_mb.is_some() {
            "peak resident set from /proc/self/status VmHWM"
        } else {
            "unavailable: /proc/self/status is not readable on this platform"
        },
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
    })
}

fn instant_ms(started: Instant) -> f64 {
    started.elapsed().as_secs_f64() * 1000.0
}

/// Resident set size in MB, read from `/proc/self/status`.
fn resident_rss_mb() -> Option<f64> {
    status_mb("VmRSS:")
}

/// Peak resident set size in MB, read from `/proc/self/status`.
fn peak_rss_mb() -> Option<f64> {
    status_mb("VmHWM:")
}

fn status_mb(key: &str) -> Option<f64> {
    let status = std::fs::read_to_string("/proc/self/status").ok()?;
    let line = status
        .lines()
        .find(|line| line.starts_with(key))?
        .split_whitespace()
        .nth(1)?
        .parse::<f64>()
        .ok()?;
    Some((line / 1024.0 * 100.0).round() / 100.0)
}

/// Age of this process in milliseconds, from `/proc` start time.
fn process_age_ms() -> Option<f64> {
    let stat = std::fs::read_to_string("/proc/self/stat").ok()?;
    // The command name is parenthesised and may contain spaces.
    let after_command = stat.rsplit_once(')')?.1;
    let start_ticks = after_command.split_whitespace().nth(19)?.parse::<f64>().ok()?;
    let uptime = std::fs::read_to_string("/proc/uptime")
        .ok()?
        .split_whitespace()
        .next()?
        .parse::<f64>()
        .ok()?;
    // `/proc/<pid>/stat` starttime is in clock ticks of 10 ms.
    const TICKS_PER_SECOND: f64 = 100.0;
    let age = uptime - start_ticks / TICKS_PER_SECOND;
    Some((age * 1000.0 * 100.0).round() / 100.0)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn target_check_never_assumes_a_pass() {
        let check = TargetCheck::new("id", "label", None, "ms", 500.0);
        assert_eq!(check.pass, None);
        assert!(check.note.is_some());
    }

    #[test]
    fn target_check_compares_against_the_limit() {
        let under = TargetCheck::new("id", "label", Some(499.9), "ms", 500.0);
        let over = TargetCheck::new("id", "label", Some(500.0), "ms", 500.0);
        assert_eq!(under.pass, Some(true));
        assert_eq!(over.pass, Some(false));
    }
}
