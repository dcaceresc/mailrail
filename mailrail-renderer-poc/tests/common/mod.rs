//! Shared helpers for the integration tests.
//!
//! Test state lives in the system temp directory, never in the worktree, and
//! every test removes the directory it created.
//!
//! Rendering is serialised per test binary. `blitz-paint` keeps its layer
//! accounting in process-global `AtomicUsize` statics, so two paints running in
//! parallel threads corrupt the counters and a debug build panics with an
//! arithmetic overflow in `blitz-paint/src/layers.rs`. The crate documents the
//! same constraint: paint one document at a time.

#![allow(dead_code)]

use std::cell::Cell;
use std::path::{Path, PathBuf};
use std::sync::{Mutex, MutexGuard, OnceLock};

use mailrail_renderer_poc::fixture::{self, Fixture};
use mailrail_renderer_poc::geometry::{self, Outline};
use mailrail_renderer_poc::render::{self, RenderOptions, Raster, Scene, Size};

fn lock() -> MutexGuard<'static, ()> {
    static LOCK: OnceLock<Mutex<()>> = OnceLock::new();
    LOCK.get_or_init(|| Mutex::new(()))
        .lock()
        .unwrap_or_else(|poisoned| poisoned.into_inner())
}

thread_local! {
    /// Depth of re-entrant render locks held by this thread.
    static DEPTH: Cell<usize> = const { Cell::new(0) };
}

/// A re-entrant render lock: helpers can call each other while a test holds it.
pub struct RenderLock {
    guard: Option<MutexGuard<'static, ()>>,
}

impl Drop for RenderLock {
    fn drop(&mut self) {
        DEPTH.with(|depth| depth.set(depth.get().saturating_sub(1)));
        self.guard.take();
    }
}

/// Hold the render lock for direct `render` calls in a test.
pub fn exclusive_render() -> RenderLock {
    let depth = DEPTH.with(Cell::get);
    if depth > 0 {
        DEPTH.with(|depth| depth.set(depth.get() + 1));
        return RenderLock { guard: None };
    }
    let guard = lock();
    DEPTH.with(|depth| depth.set(1));
    RenderLock { guard: Some(guard) }
}

pub fn fixture_path(name: &str) -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("fixtures")
        .join(name)
}

pub fn load(name: &str) -> Fixture {
    fixture::load(&fixture_path(name)).expect("fixture loads")
}

pub fn build(fixture: &Fixture, width: u32, height: u32, offset_y: f64) -> Scene {
    let options = RenderOptions::new(Size::new(width, height)).with_offset_y(offset_y);
    render::build(fixture, options).expect("document lays out")
}

pub fn scene(name: &str, width: u32, height: u32, offset_y: f64) -> (Fixture, Scene) {
    let _guard = exclusive_render();
    let fixture = load(name);
    let scene = build(&fixture, width, height, offset_y);
    (fixture, scene)
}

pub fn outline(name: &str, width: u32, height: u32, offset_y: f64) -> Outline {
    let _guard = exclusive_render();
    let fixture = load(name);
    let scene = build(&fixture, width, height, offset_y);
    geometry::outline(&scene, &fixture)
}

/// A raster plus the PNG bytes written for it.
pub fn raster(name: &str, width: u32, height: u32) -> Raster {
    let _guard = exclusive_render();
    let fixture = load(name);
    let scene = build(&fixture, width, height, 0.0);
    render::rasterise(&scene)
}

/// Decoded PNG pixels of a rendered fixture, as straight RGBA8.
pub struct Png {
    pub width: u32,
    pub height: u32,
    pub rgba: Vec<u8>,
}

pub fn decode_png(bytes: &[u8]) -> Png {
    let mut reader = png::Decoder::new(bytes)
        .read_info()
        .expect("PNG header is readable");
    let mut buffer = vec![0; reader.output_buffer_size()];
    let info = reader.next_frame(&mut buffer).expect("PNG data is readable");
    buffer.truncate(info.buffer_size());
    assert_eq!(
        info.color_type,
        png::ColorType::Rgba,
        "render-poc writes RGBA PNGs"
    );
    Png {
        width: info.width,
        height: info.height,
        rgba: buffer,
    }
}

impl Png {
    pub fn pixel(&self, x: u32, y: u32) -> [u8; 4] {
        let index = ((y * self.width + x) * 4) as usize;
        let pixel = &self.rgba[index..index + 4];
        [pixel[0], pixel[1], pixel[2], pixel[3]]
    }

    /// Bounding box of the pixels that differ between two rasters of the same
    /// size: `(left, top, right, bottom)`.
    pub fn difference_bounds(&self, other: &Png) -> Option<(u32, u32, u32, u32)> {
        assert_eq!((self.width, self.height), (other.width, other.height));
        let mut bounds: Option<(u32, u32, u32, u32)> = None;
        for y in 0..self.height {
            for x in 0..self.width {
                if self.pixel(x, y) == other.pixel(x, y) {
                    continue;
                }
                bounds = Some(match bounds {
                    None => (x, y, x, y),
                    Some((left, top, right, bottom)) => {
                        (left.min(x), top.min(y), right.max(x), bottom.max(y))
                    }
                });
            }
        }
        bounds
    }

    pub fn distinct_colors(&self) -> usize {
        let mut colors: Vec<[u8; 4]> = Vec::new();
        for chunk in self.rgba.chunks_exact(4) {
            let pixel = [chunk[0], chunk[1], chunk[2], chunk[3]];
            if !colors.contains(&pixel) {
                colors.push(pixel);
            }
        }
        colors.len()
    }
}

/// A test-scoped directory inside the system temp directory.
pub struct Scratch {
    path: PathBuf,
}

impl Scratch {
    pub fn new(name: &str) -> Self {
        let path = std::env::temp_dir().join(format!(
            "mailrail-renderer-poc-{}-{name}",
            std::process::id()
        ));
        std::fs::create_dir_all(&path).expect("scratch directory is creatable");
        Self { path }
    }

    pub fn path(&self) -> &Path {
        &self.path
    }

    pub fn join(&self, name: &str) -> PathBuf {
        self.path.join(name)
    }
}

impl Drop for Scratch {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.path);
    }
}
