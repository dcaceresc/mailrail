//! Blitz on the CPU: layout, local resources and rasterisation.
//!
//! No window, no display server, no GPU and no network. The document is built
//! with a [`BlockingNetProvider`] that records every fetch Blitz attempts and
//! delivers nothing, which is what makes "remote resources stay blocked" an
//! observable fact instead of a promise. Embedded `cid:` images are attached
//! from the fixture bytes after the first layout pass, so the renderer never has
//! to open a URL.
//!
//! JavaScript never runs: the dependency set contains no script engine. Blitz
//! parses `<script>` as an element and stops there.

use std::collections::BTreeMap;
use std::path::Path;
use std::sync::{Arc, Mutex};

use anyrender_vello_cpu::VelloCpuImageRenderer;
use blitz_dom::net::Resource as BlitzResource;
use blitz_dom::node::{ImageData, RasterImageData, SpecialElementData};
use blitz_dom::{local_name, BaseDocument, DocumentConfig};
use blitz_html::HtmlDocument;
use blitz_traits::net::{BoxedHandler, NetProvider, Request, Url};
use blitz_traits::shell::{ColorScheme, Viewport};

use crate::fixture::{Fixture, FixtureKind};

/// A viewport in CSS pixels.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Size {
    pub width: u32,
    pub height: u32,
}

impl Size {
    pub fn new(width: u32, height: u32) -> Self {
        Self { width, height }
    }
}

/// How one document should be laid out.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct RenderOptions {
    pub viewport: Size,
    /// Requested document-space y of the first visible row, as a scroll offset.
    pub offset_y: f64,
}

impl RenderOptions {
    pub fn new(viewport: Size) -> Self {
        Self {
            viewport,
            offset_y: 0.0,
        }
    }

    pub fn with_offset_y(mut self, offset_y: f64) -> Self {
        self.offset_y = offset_y;
        self
    }
}

/// Every URL Blitz asked for, plus how many bytes this process delivered.
///
/// The provider below never delivers any, so `bytes_delivered` is always zero;
/// the field exists so the JSON can state that instead of implying it.
#[derive(Debug, Clone, Default)]
pub struct NetworkLog {
    inner: Arc<Mutex<NetworkLogData>>,
}

#[derive(Debug, Clone, Default)]
struct NetworkLogData {
    requests: Vec<String>,
    bytes_delivered: usize,
}

impl NetworkLog {
    /// URLs in the order Blitz requested them.
    pub fn requests(&self) -> Vec<String> {
        self.inner
            .lock()
            .expect("network log poisoned")
            .requests
            .clone()
    }

    pub fn bytes_delivered(&self) -> usize {
        self.inner
            .lock()
            .expect("network log poisoned")
            .bytes_delivered
    }

    fn record(&self, url: String) {
        self.inner
            .lock()
            .expect("network log poisoned")
            .requests
            .push(url);
    }
}

/// A net provider that records the request and delivers nothing.
///
/// The handler is dropped without being called, so Blitz keeps the reserved
/// box and no image bytes exist. There is no HTTP client in this process.
#[derive(Debug, Clone, Default)]
pub struct BlockingNetProvider {
    log: NetworkLog,
}

impl BlockingNetProvider {
    pub fn new(log: NetworkLog) -> Self {
        Self { log }
    }
}

impl NetProvider<BlitzResource> for BlockingNetProvider {
    fn fetch(&self, _doc_id: usize, request: Request, _handler: BoxedHandler<BlitzResource>) {
        self.log.record(request.url.to_string());
    }
}

/// Why an `<img>` has no bytes.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum BlockReason {
    /// An `http`, `https` or protocol-relative URL: blocked by design.
    Remote,
    /// A `cid:` reference the fixture does not carry.
    UnresolvedCid,
    /// Bytes were attached but the decoder rejected them.
    Undecodable,
    /// A URL scheme this proof of concept never resolves (`file:`, `data:`).
    UnsupportedScheme,
}

impl BlockReason {
    /// Stable identifier used in the JSON output.
    pub fn as_str(self) -> &'static str {
        match self {
            BlockReason::Remote => "remote-blocked",
            BlockReason::UnresolvedCid => "cid-unresolved",
            BlockReason::Undecodable => "image-undecodable",
            BlockReason::UnsupportedScheme => "scheme-unsupported",
        }
    }
}

/// One `<img>` in the document and whether bytes were available for it.
#[derive(Debug, Clone)]
pub struct ImageResource {
    pub src: String,
    pub available: bool,
    pub bytes: Option<usize>,
    pub media_type: Option<String>,
    pub block_reason: Option<BlockReason>,
}

/// A laid-out document, ready to be inspected or painted.
pub struct Scene {
    document: HtmlDocument,
    pub viewport: Size,
    /// Offset the caller asked for, before Blitz clamped it.
    pub requested_offset_y: f64,
    /// Scroll offset Blitz actually applied after clamping to the document.
    pub scroll_y: f64,
    /// Document size in CSS pixels.
    pub document_size: Size,
    pub network: NetworkLog,
    /// `src` of every `<img>`, keyed by node id.
    pub images: BTreeMap<usize, ImageResource>,
}

impl Scene {
    /// The laid-out document.
    pub fn document(&self) -> &HtmlDocument {
        &self.document
    }
}

/// Lay out `fixture.at` `options.viewport`, attaching local `cid:` images.
pub fn build(fixture: &Fixture, options: RenderOptions) -> Result<Scene, String> {
    let Size { width, height } = options.viewport;
    if width == 0 || height == 0 {
        return Err(format!(
            "render: viewport must have a visible size, got {width}x{height}"
        ));
    }
    if !options.offset_y.is_finite() {
        return Err(format!(
            "render: offset must be a finite number, got {}",
            options.offset_y
        ));
    }

    let network = NetworkLog::default();
    let provider = BlockingNetProvider::new(network.clone());
    let base_url = base_url(fixture)?;

    let mut document = HtmlDocument::from_html(
        &fixture.html,
        DocumentConfig {
            viewport: Some(Viewport::new(width, height, 1.0, ColorScheme::Light)),
            base_url: Some(base_url),
            net_provider: Some(Arc::new(provider)),
            ..Default::default()
        },
    );

    // First pass: style, layout and shaping. Every remote resource is requested
    // here and refused, so images keep their reserved box and no bytes.
    document.resolve(0.0);

    // Second pass: attach the resources the fixture itself carries, then lay out
    // again so intrinsic sizes take part in the result.
    let images = attach_local_images(&mut document, fixture);
    if images.values().any(|image| image.available) {
        document.resolve(0.0);
    }

    // Scroll after layout: Blitz clamps the offset to the document it just laid
    // out, which is what makes the reported offset trustworthy.
    if options.offset_y != 0.0 {
        document.scroll_viewport_by(0.0, -options.offset_y);
    }
    let scroll_y = document.viewport_scroll().y;
    let root_layout = document.root_element().final_layout.size;

    Ok(Scene {
        viewport: Size::new(width, height),
        requested_offset_y: options.offset_y,
        scroll_y,
        document_size: Size::new(
            root_layout.width.max(0.0).round() as u32,
            root_layout.height.max(0.0).round() as u32,
        ),
        network,
        images,
        document,
    })
}

/// Attach every `cid:` image the fixture carries; leave the rest blocked.
fn attach_local_images(
    document: &mut HtmlDocument,
    fixture: &Fixture,
) -> BTreeMap<usize, ImageResource> {
    let mut report = BTreeMap::new();
    let mut pending: Vec<(usize, String)> = Vec::new();
    collect_images(document, document.root_element().id, &mut pending);

    for (node_id, src) in pending {
        let resource = if fixture.kind == FixtureKind::Eml {
            cid_key(&src)
        } else {
            None
        };
        let entry = match resource {
            Some(key) => match fixture.resources.get(&key) {
                Some(resource) => match decode_rgba(&resource.bytes) {
                    Ok(decoded) => {
                        attach_raster(document, node_id, decoded);
                        ImageResource {
                            src: src.clone(),
                            available: true,
                            bytes: Some(resource.bytes.len()),
                            media_type: Some(resource.content_type.clone()),
                            block_reason: None,
                        }
                    }
                    Err(_) => ImageResource {
                        src: src.clone(),
                        available: false,
                        bytes: Some(resource.bytes.len()),
                        media_type: Some(resource.content_type.clone()),
                        block_reason: Some(BlockReason::Undecodable),
                    },
                },
                None => ImageResource {
                    src: src.clone(),
                    available: false,
                    bytes: None,
                    media_type: None,
                    block_reason: Some(BlockReason::UnresolvedCid),
                },
            },
            None => ImageResource {
                src: src.clone(),
                available: false,
                bytes: None,
                media_type: None,
                block_reason: Some(block_reason_for(&src)),
            },
        };
        report.insert(node_id, entry);
    }

    report
}

fn block_reason_for(src: &str) -> BlockReason {
    let lower = src.trim().to_ascii_lowercase();
    if lower.starts_with("http://")
        || lower.starts_with("https://")
        || lower.starts_with("//")
        || lower.starts_with("www.")
    {
        BlockReason::Remote
    } else if lower.starts_with("cid:") {
        BlockReason::UnresolvedCid
    } else {
        BlockReason::UnsupportedScheme
    }
}

/// The `cid:` id a URL points at, if it points at one.
fn cid_key(src: &str) -> Option<String> {
    let rest = src.trim().strip_prefix("cid:")?;
    let trimmed = rest.trim_start_matches('<').trim_end_matches('>');
    Some(trimmed.trim().to_string())
}

fn collect_images(document: &BaseDocument, node_id: usize, out: &mut Vec<(usize, String)>) {
    let Some(node) = document.get_node(node_id) else {
        return;
    };
    if let Some(element) = node.element_data() {
        if element.name.local == local_name!("img") {
            let src = element.attr(local_name!("src")).unwrap_or_default().to_string();
            out.push((node_id, src));
        }
    }
    for child in &node.children {
        collect_images(document, *child, out);
    }
}

struct Decoded {
    width: u32,
    height: u32,
    rgba: Arc<Vec<u8>>,
}

/// Decode PNG bytes into straight RGBA8.
///
/// Only PNG is accepted: that is the format the corpus carries, and a widish
/// decoder would be a dependency this proof of concept does not need. Any other
/// format is reported as `image-undecodable` instead of being guessed at.
fn decode_rgba(bytes: &[u8]) -> Result<Decoded, String> {
    let decoder = png::Decoder::new(bytes);
    let mut reader = decoder
        .read_info()
        .map_err(|error| format!("png: {error}"))?;
    let mut buffer = vec![0; reader.output_buffer_size()];
    let info = reader
        .next_frame(&mut buffer)
        .map_err(|error| format!("png: {error}"))?;
    buffer.truncate(info.buffer_size());

    let rgba = match info.color_type {
        png::ColorType::Rgba => buffer,
        png::ColorType::Rgb => expand(&buffer, 3),
        png::ColorType::Grayscale => expand(&buffer, 1),
        png::ColorType::GrayscaleAlpha => {
            let mut out = Vec::with_capacity(buffer.len() / 2 * 4);
            for pixel in buffer.chunks_exact(2) {
                out.extend_from_slice(&[pixel[0], pixel[0], pixel[0], pixel[1]]);
            }
            out
        }
        png::ColorType::Indexed => {
            return Err("png: indexed colour needs a palette expansion".to_string())
        }
    };

    Ok(Decoded {
        width: info.width,
        height: info.height,
        rgba: Arc::new(rgba),
    })
}

fn expand(source: &[u8], channels: usize) -> Vec<u8> {
    let mut out = Vec::with_capacity(source.len() / channels * 4);
    for pixel in source.chunks_exact(channels) {
        match channels {
            1 => out.extend_from_slice(&[pixel[0], pixel[0], pixel[0], 0xff]),
            3 => out.extend_from_slice(&[pixel[0], pixel[1], pixel[2], 0xff]),
            _ => unreachable!("only greyscale and RGB are expanded"),
        }
    }
    out
}

fn attach_raster(document: &mut HtmlDocument, node_id: usize, decoded: Decoded) {
    let Some(node) = document.get_node_mut(node_id) else {
        return;
    };
    let Some(element) = node.element_data_mut() else {
        return;
    };
    element.special_data = SpecialElementData::Image(Box::new(ImageData::Raster(
        RasterImageData::new(decoded.width, decoded.height, decoded.rgba),
    )));
}

/// A rasterised document: straight (not premultiplied) RGBA8, top row first.
pub struct Raster {
    pub width: u32,
    pub height: u32,
    pub rgba: Vec<u8>,
}

/// Paint a laid-out scene at scale 1.0.
pub fn rasterise(scene: &Scene) -> Raster {
    let Size { width, height } = scene.viewport;
    let mut rgba = anyrender::render_to_buffer::<VelloCpuImageRenderer, _>(
        |painter| blitz_paint::paint_scene(painter, scene.document(), 1.0, width, height),
        width,
        height,
    );

    // vello_cpu rasterises premultiplied alpha; PNG consumers expect straight.
    for pixel in rgba.chunks_exact_mut(4) {
        let alpha = pixel[3] as u32;
        if alpha != 0 && alpha != 0xff {
            for channel in &mut pixel[..3] {
                *channel = ((*channel as u32 * 255 + alpha / 2) / alpha).min(255) as u8;
            }
        }
    }

    Raster {
        width,
        height,
        rgba,
    }
}

/// Encode straight RGBA8 as a PNG file.
pub fn write_png(path: &Path, raster: &Raster) -> Result<(), String> {
    if let Some(parent) = path.parent() {
        if !parent.as_os_str().is_empty() {
            std::fs::create_dir_all(parent)
                .map_err(|error| format!("render: cannot create {}: {error}", parent.display()))?;
        }
    }
    let file = std::fs::File::create(path)
        .map_err(|error| format!("render: cannot create {}: {error}", path.display()))?;
    let mut encoder = png::Encoder::new(std::io::BufWriter::new(file), raster.width, raster.height);
    encoder.set_color(png::ColorType::Rgba);
    encoder.set_depth(png::BitDepth::Eight);
    let mut writer = encoder
        .write_header()
        .map_err(|error| format!("render: cannot write {}: {error}", path.display()))?;
    writer
        .write_image_data(&raster.rgba)
        .map_err(|error| format!("render: cannot write {}: {error}", path.display()))
}

/// The base URL relative references resolve against.
///
/// It is a `file:` directory so Blitz can resolve a relative `src` without
/// panicking. Nothing is read through it: the net provider refuses every request.
fn base_url(fixture: &Fixture) -> Result<String, String> {
    let directory = fixture
        .path
        .parent()
        .filter(|parent| !parent.as_os_str().is_empty())
        .unwrap_or_else(|| Path::new("."));
    let absolute = std::path::absolute(directory)
        .map_err(|error| format!("render: cannot resolve {}: {error}", directory.display()))?;
    Url::from_directory_path(&absolute)
        .map(|url| url.to_string())
        .map_err(|_| {
            format!(
                "render: cannot build a file URL for {}",
                absolute.display()
            )
        })
}
