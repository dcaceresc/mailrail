//! Headless Blitz rasterisation.
//!
//! This is a probe, not the engine: it proves that Blitz can paint a document
//! to pixels without a window, a display server or a GPU. Blitz's own entry
//! points (`blitz::launch_static_html`) only exist to drive a winit window; the
//! library crates below it are usable headlessly:
//!
//! ```text
//! blitz_html::HtmlDocument::from_html(html, DocumentConfig { viewport, .. })
//!     -> doc.resolve(0.0)                       // style + layout, no event loop
//!     -> blitz_paint::paint_scene(&mut scene, &doc, scale, w, h)
//!     -> anyrender_vello_cpu::VelloCpuImageRenderer  // CPU raster, RGBA8
//! ```
//!
//! Nothing here touches the network: the document gets Blitz's default
//! `DummyNetProvider`, so remote resources stay unresolved instead of being
//! fetched.

use anyrender_vello_cpu::VelloCpuImageRenderer;
use blitz_dom::{local_name, DocumentConfig, Node};
use blitz_html::HtmlDocument;
use blitz_traits::shell::{ColorScheme, Viewport};
use parley::PositionedLayoutItem;

/// A rasterised document: straight (not premultiplied) RGBA8, top row first.
pub struct Raster {
    pub width: u32,
    pub height: u32,
    pub rgba: Vec<u8>,
}

/// Parse and style/lay out `html` at `width` by `height` CSS pixels.
///
/// The document is not painted, so callers can read the layout back before
/// turning it into pixels.
pub fn layout(html: &str, width: u32, height: u32) -> Result<HtmlDocument, String> {
    if width == 0 || height == 0 {
        return Err(format!(
            "renderer: image must be visible, got {width}x{height}"
        ));
    }
    let mut document = HtmlDocument::from_html(
        html,
        DocumentConfig {
            viewport: Some(Viewport::new(width, height, 1.0, ColorScheme::Light)),
            ..Default::default()
        },
    );
    // Style, layout and text shaping. The argument is the animation clock; the
    // probe paints a still frame, so zero is enough.
    document.resolve(0.0);
    Ok(document)
}

/// Rasterise a laid-out document at scale 1.0.
pub fn rasterise(document: &HtmlDocument, width: u32, height: u32) -> Raster {
    let mut rgba = anyrender::render_to_buffer::<VelloCpuImageRenderer, _>(
        |scene| blitz_paint::paint_scene(scene, document, 1.0, width, height),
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

/// Lay out and rasterise `html` in one step.
pub fn render_html(html: &str, width: u32, height: u32) -> Result<Raster, String> {
    let document = layout(html, width, height)?;
    Ok(rasterise(&document, width, height))
}

/// Encode straight RGBA8 as a PNG file.
pub fn write_png(path: &std::path::Path, raster: &Raster) -> Result<(), String> {
    if let Some(parent) = path.parent() {
        std::fs::create_dir_all(parent)
            .map_err(|error| format!("renderer: cannot create {}: {error}", parent.display()))?;
    }
    let file = std::fs::File::create(path)
        .map_err(|error| format!("renderer: cannot create {}: {error}", path.display()))?;
    let mut encoder = png::Encoder::new(std::io::BufWriter::new(file), raster.width, raster.height);
    encoder.set_color(png::ColorType::Rgba);
    encoder.set_depth(png::BitDepth::Eight);
    let mut writer = encoder
        .write_header()
        .map_err(|error| format!("renderer: cannot write {}: {error}", path.display()))?;
    writer
        .write_image_data(&raster.rgba)
        .map_err(|error| format!("renderer: cannot write {}: {error}", path.display()))
}

/// What a piece of the laid-out document is.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Kind {
    /// A run of shaped text belonging to one inline root.
    Text,
    /// An `<a href>` box the caller can make clickable.
    Link,
    /// An `<img>` box.
    Image,
}

/// Whether Blitz holds pixels for an image box.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ImageState {
    /// Pixels arrived through a `NetProvider` or were inlined as a data URL.
    Ready,
    /// No bytes were ever supplied, so only the reserved box exists.
    Missing,
}

/// One laid-out box, in CSS pixels, relative to the document origin.
#[derive(Debug, Clone, PartialEq)]
pub struct Outlined {
    pub kind: Kind,
    /// Text content, `href` or `src`, depending on `kind`.
    pub detail: String,
    pub x: f64,
    pub y: f64,
    pub width: f64,
    pub height: f64,
    pub image_state: Option<ImageState>,
}

/// Read back the text, link and image geometry Blitz produced.
///
/// This is the part that matters for Mailrail: the caller gets shaped text runs
/// with boxes, clickable link boxes and reserved image boxes without painting.
///
/// Link boxes are *not* taken from `final_layout`: Blitz only maintains taffy
/// boxes for block-level elements, so an inline `<a>` reports a zero-size box.
/// The clickable geometry comes from the parley run brushes instead, where
/// `TextBrush::id` names the styled element of each run.
pub fn outline(document: &HtmlDocument) -> Vec<Outlined> {
    let mut outline = Vec::new();
    walk(document, document.root_element().id, &mut outline);
    outline
}

fn walk(document: &HtmlDocument, id: usize, outline: &mut Vec<Outlined>) {
    let Some(node) = document.get_node(id) else {
        return;
    };

    // Shaped text lives on the inline root (element or anonymous block), not on
    // the individual text nodes.
    if let Some(text_layout) = node
        .element_data()
        .and_then(|element| element.inline_layout_data.as_deref())
    {
        let text = text_layout.text.trim();
        if !text.is_empty() {
            outline.push(boxed(document, Kind::Text, text.to_string(), node));
        }
        push_links(document, node, outline);
    }

    if let Some(element) = node.element_data() {
        if element.name.local == local_name!("img") {
            let source = element.attr(local_name!("src")).unwrap_or_default();
            let state = match element.image_data() {
                Some(blitz_dom::node::ImageData::None) | None => ImageState::Missing,
                Some(_) => ImageState::Ready,
            };
            let mut entry = boxed(document, Kind::Image, source.to_string(), node);
            entry.image_state = Some(state);
            outline.push(entry);
        }
    }

    for child in &node.children {
        walk(document, *child, outline);
    }
}

/// Collect the runs of one inline root, grouped by the element their brush
/// points at, and turn the link ones into clickable boxes.
fn push_links(document: &HtmlDocument, inline_root: &Node, outline: &mut Vec<Outlined>) {
    let Some(text_layout) = inline_root
        .element_data()
        .and_then(|element| element.inline_layout_data.as_deref())
    else {
        return;
    };
    let origin = absolute_origin(document, inline_root);
    let mut boxes: std::collections::BTreeMap<usize, (f64, f64, f64, f64)> = Default::default();

    for line in text_layout.layout.lines() {
        let metrics = line.metrics();
        let top = origin.1 + (metrics.baseline - metrics.ascent) as f64;
        let height = metrics.line_height as f64;
        for item in line.items() {
            let PositionedLayoutItem::GlyphRun(run) = item else {
                continue;
            };
            let brushed = run.style().brush.id;
            if href_of(document, brushed).is_none() {
                continue;
            }
            let left = origin.0 + run.offset() as f64;
            let right = left + run.advance() as f64;
            boxes
                .entry(brushed)
                .and_modify(|box_| {
                    box_.0 = box_.0.min(left);
                    box_.1 = box_.1.min(top);
                    box_.2 = box_.2.max(right);
                    box_.3 = box_.3.max(top + height);
                })
                .or_insert((left, top, right, top + height));
        }
    }

    for (node_id, (left, top, right, bottom)) in boxes {
        let Some(href) = href_of(document, node_id) else {
            continue;
        };
        outline.push(Outlined {
            kind: Kind::Link,
            detail: href.to_string(),
            x: left,
            y: top,
            width: right - left,
            height: bottom - top,
            image_state: None,
        });
    }
}

fn href_of<'a>(document: &'a HtmlDocument, id: usize) -> Option<&'a str> {
    let element = document.get_node(id)?.element_data()?;
    if element.name.local != local_name!("a") {
        return None;
    }
    element.attr(local_name!("href"))
}

fn boxed(document: &HtmlDocument, kind: Kind, detail: String, node: &Node) -> Outlined {
    let (x, y) = absolute_origin(document, node);
    Outlined {
        kind,
        detail,
        x,
        y,
        width: node.final_layout.size.width as f64,
        height: node.final_layout.size.height as f64,
        image_state: None,
    }
}

/// taffy lays each node out relative to its parent, so the absolute position of
/// a box is the sum of the locations along its ancestor chain.
fn absolute_origin(document: &HtmlDocument, node: &Node) -> (f64, f64) {
    let mut x = 0.0;
    let mut y = 0.0;
    let mut current = Some(node);
    while let Some(node) = current {
        x += node.final_layout.location.x as f64;
        y += node.final_layout.location.y as f64;
        current = node.parent.and_then(|id| document.get_node(id));
    }
    (x, y)
}
