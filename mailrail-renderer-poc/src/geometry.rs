//! The geometry a terminal UI needs, read back from Blitz's layout.
//!
//! Everything here is measured from the laid-out document: text runs come from
//! parley's glyph runs, image boxes from taffy's `final_layout`, and colour,
//! font size and link identity from the computed style of the element each run
//! belongs to. Coordinates are viewport CSS pixels: the document origin minus
//! the scroll offset Blitz actually applied.
//!
//! Two fields are not a direct Blitz box and are labelled as such:
//!
//! * link rectangles are derived, because taffy keeps `final_layout` only for
//!   block-level boxes and an inline `<a>` reports a zero-size box;
//! * an image has no pixels unless the fixture carried them, which the
//!   `available` flag states instead of drawing an invented placeholder.

use std::collections::BTreeMap;

use blitz_dom::local_name;
use blitz_dom::util::ToColorColor;
use blitz_dom::{BaseDocument, Node};
use parley::PositionedLayoutItem;
use serde::Serialize;
use style::properties::generated::longhands::visibility::computed_value::T as StyloVisibility;
use style::values::computed::FontStyle as StyloFontStyle;
use style::values::specified::box_::{DisplayInside, DisplayOutside};

use crate::fixture::Fixture;
use crate::render::{Scene, Size};

/// One box in viewport CSS pixels.
#[derive(Debug, Clone, Copy, PartialEq)]
pub struct Rect {
    pub x: f64,
    pub y: f64,
    pub width: f64,
    pub height: f64,
}

impl Rect {
    fn union(self, other: Rect) -> Rect {
        let left = self.x.min(other.x);
        let top = self.y.min(other.y);
        let right = (self.x + self.width).max(other.x + other.width);
        let bottom = (self.y + self.height).max(other.y + other.height);
        Rect {
            x: left,
            y: top,
            width: right - left,
            height: bottom - top,
        }
    }
}

/// A style value plus whether the engine could resolve it.
///
/// The flag exists so a caller can tell "Blitz resolved 400" from "Blitz said
/// nothing": the second case must not turn into a plausible default. It is
/// serialised as `{"available": bool, "value": …}`; `value` is null only when
/// `available` is false.
#[derive(Debug, Clone, Copy, PartialEq, Serialize)]
pub struct Reported<T> {
    pub available: bool,
    pub value: Option<T>,
}

impl<T> Reported<T> {
    const fn resolved(value: T) -> Self {
        Reported {
            available: true,
            value: Some(value),
        }
    }

    const fn unavailable() -> Self {
        Reported {
            available: false,
            value: None,
        }
    }
}

/// A shaped run of text with the box a terminal UI would draw it in.
#[derive(Debug, Clone, Serialize)]
pub struct TextRun {
    /// Source text of the run.
    pub text: String,
    pub x: f64,
    pub y: f64,
    pub width: f64,
    pub height: f64,
    /// Computed `font-size` in CSS pixels.
    pub font_size: f32,
    /// Computed `font-weight`, the CSS numeric weight (1–1000).
    pub font_weight: Reported<f32>,
    /// Computed `font-style`: true for `italic` and for `oblique`.
    pub italic: Reported<bool>,
    /// Computed colour as `#rrggbb` or `#rrggbbaa`.
    pub color: Option<String>,
    /// `href` of the anchor the run belongs to, when it is clickable.
    pub href: Option<String>,
    /// Whether the box intersects the viewport after scrolling.
    pub in_viewport: bool,
}

/// A clickable area.
#[derive(Debug, Clone, Serialize)]
pub struct LinkBox {
    pub href: String,
    pub x: f64,
    pub y: f64,
    pub width: f64,
    pub height: f64,
    /// Where the rectangle comes from; Blitz has no inline link box.
    pub source: &'static str,
    pub in_viewport: bool,
}

/// One `<img>` and the space reserved for it.
#[derive(Debug, Clone, Serialize)]
pub struct ImageBox {
    pub src: String,
    pub x: f64,
    pub y: f64,
    pub width: f64,
    pub height: f64,
    /// Whether Blitz holds pixels for this box.
    pub available: bool,
    /// Size in bytes of the local resource, when the fixture carried one.
    pub bytes: Option<usize>,
    /// Media type declared by the fixture, when it carried one.
    pub media_type: Option<String>,
    /// Why the bytes are missing, when they are.
    pub blocked_reason: Option<String>,
    pub in_viewport: bool,
    /// Encoded bytes of the image, ready to be sent in a binary frame. It never
    /// travels in the JSON outline: the protocol sends it as its own frame and
    /// only when the request asks for it, so `render-poc outline` keeps its shape
    /// and a client that wants boxes pays for boxes.
    #[serde(skip)]
    pub payload: Option<std::sync::Arc<Vec<u8>>>,
}

/// Viewport in CSS pixels.
#[derive(Debug, Clone, Copy, Serialize)]
pub struct ViewportJson {
    pub width: u32,
    pub height: u32,
}

/// Scroll state for this layout pass.
#[derive(Debug, Clone, Copy, Serialize)]
pub struct ScrollJson {
    /// Offset the caller asked for.
    pub requested: f64,
    /// Offset Blitz applied after clamping to the document.
    pub applied: f64,
}

/// Document size in CSS pixels.
#[derive(Debug, Clone, Copy, Serialize)]
pub struct DocumentJson {
    pub width: u32,
    pub height: u32,
}

/// One URL this process answered from local bytes.
#[derive(Debug, Clone, Serialize)]
pub struct DeliveryJson {
    pub url: String,
    pub bytes: usize,
    pub media_type: String,
    /// `resource-map`, `data-uri` or `fixture-cid`.
    pub origin: &'static str,
}

/// What this process did with resource requests.
#[derive(Debug, Clone, Serialize)]
pub struct NetworkJson {
    /// Every URL Blitz asked for, in order.
    pub requests: Vec<String>,
    /// Bytes delivered over the network; always zero here.
    pub bytes_delivered: usize,
    /// Local bytes handed to the renderer, per URL.
    pub deliveries: Vec<DeliveryJson>,
    /// Local total, so "nothing was fetched" is not confused with "nothing was
    /// available".
    pub local_bytes_delivered: usize,
    /// Requests answered with bytes the decoder rejected.
    pub failures: Vec<FailureJson>,
    /// How the resources were supplied, when a map was used.
    pub resource_map: Option<String>,
    /// The provider that answered the requests.
    pub provider: &'static str,
}

/// A request whose local bytes could not be used.
#[derive(Debug, Clone, Serialize)]
pub struct FailureJson {
    pub url: String,
    pub reason: String,
}

/// Scripting state for this render.
#[derive(Debug, Clone, Copy, Serialize)]
pub struct ScriptJson {
    /// Always false: the dependency set holds no script engine.
    pub enabled: bool,
    /// Scripting-enabled parsing, which affects `<noscript>` handling.
    pub parser_scripting: bool,
}

/// Where one field comes from, and whether Blitz can provide it at all.
#[derive(Debug, Clone, Serialize)]
pub struct FieldSource {
    pub field: String,
    /// False when Blitz has no such box and the value is derived or absent.
    pub available: bool,
    pub source: String,
    pub reason: String,
}

/// The complete geometry document printed by `render-poc outline`.
#[derive(Debug, Clone, Serialize)]
pub struct Outline {
    /// Which renderer produced this geometry.
    pub engine: &'static str,
    pub fixture: String,
    pub fixture_kind: &'static str,
    pub viewport: ViewportJson,
    pub scroll: ScrollJson,
    pub document: DocumentJson,
    pub text_runs: Vec<TextRun>,
    pub links: Vec<LinkBox>,
    pub images: Vec<ImageBox>,
    pub network: NetworkJson,
    pub script: ScriptJson,
    /// Mailrail's blocked-image policy applied to this render, plus the
    /// markers it drew.
    pub blocked_images: BlockedImagesJson,
    pub field_sources: Vec<FieldSource>,
}

/// Which blocked-image policy ran, and what it drew.
#[derive(Debug, Clone, Serialize)]
pub struct BlockedImagesJson {
    /// `none` or `markers`.
    pub policy: &'static str,
    /// Number of `<img>` elements the policy replaced.
    pub markers: usize,
    /// Markers left alone because the document hides them.
    pub hidden: usize,
    pub details: Vec<MarkerJson>,
}

/// One marker Mailrail drew.
#[derive(Debug, Clone, Serialize)]
pub struct MarkerJson {
    pub src: String,
    pub label: String,
    /// `declared-both`, `declared-width`, `declared-height`, `no-declared-size`
    /// or `hidden`.
    pub sizing: &'static str,
    pub declared_width: Option<u32>,
    pub declared_height: Option<u32>,
}

/// Read the geometry back from a laid-out scene.
pub fn outline(scene: &Scene, fixture: &Fixture) -> Outline {
    let viewport = scene.viewport;
    let mut collector = Collector {
        document: scene.document(),
        scene,
        viewport,
        scroll_y: scene.scroll_y,
        text_runs: Vec::new(),
        links: BTreeMap::new(),
        inline_boxes: BTreeMap::new(),
        images: Vec::new(),
    };
    collector.walk(scene.document().root_element().id);

    let fixture_kind = match fixture.kind {
        crate::fixture::FixtureKind::Html => "html",
        crate::fixture::FixtureKind::Eml => "eml",
    };

    Outline {
        engine: "blitz",
        fixture: fixture.path.display().to_string(),
        fixture_kind,
        viewport: ViewportJson {
            width: viewport.width,
            height: viewport.height,
        },
        scroll: ScrollJson {
            requested: scene.requested_offset_y,
            applied: scene.scroll_y,
        },
        document: DocumentJson {
            width: scene.document_size.width,
            height: scene.document_size.height,
        },
        links: collector
            .links
            .into_iter()
            .map(|(_, (href, rect))| LinkBox {
                href,
                x: round(rect.x),
                y: round(rect.y - scene.scroll_y),
                width: rect.width,
                height: rect.height,
                source: "derived-from-text-runs-and-images",
                in_viewport: rect_intersects(rect, viewport, scene.scroll_y),
            })
            .collect(),
        text_runs: collector.text_runs,
        images: collector.images,
        network: NetworkJson {
            requests: scene.network.requests(),
            bytes_delivered: scene.network.bytes_delivered(),
            local_bytes_delivered: scene.network.deliveries().iter().map(|d| d.bytes).sum(),
            deliveries: scene
                .network
                .deliveries()
                .into_iter()
                .map(|delivery| DeliveryJson {
                    url: delivery.url,
                    bytes: delivery.bytes,
                    media_type: delivery.media_type,
                    origin: delivery.origin.as_str(),
                })
                .collect(),
            failures: scene
                .network
                .failures()
                .into_iter()
                .map(|(url, reason)| FailureJson { url, reason })
                .collect(),
            resource_map: scene.network.map_source(),
            provider: scene.network.provider(),
        },
        script: ScriptJson {
            enabled: false,
            parser_scripting: false,
        },
        blocked_images: BlockedImagesJson {
            policy: scene.blocked_images.as_str(),
            markers: scene.markers.iter().filter(|m| m.sizing != crate::markers::MarkerSizing::Hidden).count(),
            hidden: scene
                .markers
                .iter()
                .filter(|m| m.sizing == crate::markers::MarkerSizing::Hidden)
                .count(),
            details: scene
                .markers
                .iter()
                .map(|marker| MarkerJson {
                    src: marker.src.clone(),
                    label: marker.label.clone(),
                    sizing: marker.sizing.as_str(),
                    declared_width: marker.declared_width,
                    declared_height: marker.declared_height,
                })
                .collect(),
        },
        field_sources: field_sources(),
    }
}

fn field_sources() -> Vec<FieldSource> {
    vec![
        FieldSource {
            field: "text_runs[].x/y/width/height".to_string(),
            available: true,
            source: "parley glyph run offset/advance plus line metrics".to_string(),
            reason: "taffy stores text boxes per inline root, so per-run boxes come from parley."
                .to_string(),
        },
        FieldSource {
            field: "text_runs[].font_size".to_string(),
            available: true,
            source: "computed style font-size of the run's element".to_string(),
            reason: "parley's Style carries no font size; the brush id names the element."
                .to_string(),
        },
        FieldSource {
            field: "text_runs[].font_weight".to_string(),
            available: true,
            source: "computed style font-weight of the run's element".to_string(),
            reason: "parley's Run carries no weight; the value is the absolute computed weight (1–1000) of the same element that names the font size, and available:false is stated instead of assuming 400.".to_string(),
        },
        FieldSource {
            field: "text_runs[].italic".to_string(),
            available: true,
            source: "computed style font-style of the run's element".to_string(),
            reason: "true for italic and for oblique, the two slanted styles a terminal can render with one attribute; available:false when Blitz resolves no style for the run.".to_string(),
        },
        FieldSource {
            field: "text_runs[].color".to_string(),
            available: true,
            source: "computed style color of the run's element".to_string(),
            reason: "null only when the element has no computed style.".to_string(),
        },
        FieldSource {
            field: "links[].x/y/width/height".to_string(),
            available: false,
            source: "union of the text runs and image boxes of the anchor".to_string(),
            reason: "Blitz keeps final_layout for block-level boxes only; an inline <a> reports a zero-size box, so no link box exists to read.".to_string(),
        },
        FieldSource {
            field: "images[].available".to_string(),
            available: true,
            source: "Blitz ImageData plus the fixture's own bytes".to_string(),
            reason: "true only when the fixture carried the bytes; remote images stay blocked and report blocked_reason.".to_string(),
        },
        FieldSource {
            field: "images[].data".to_string(),
            available: true,
            source: "the encoded bytes the local net provider delivered".to_string(),
            reason: "only get_images sends them, only in a binary frame, and only when the request names a selection; otherwise data is null and data_reason says why.".to_string(),
        },
    ]
}

struct Collector<'a> {
    document: &'a BaseDocument,
    scene: &'a Scene,
    viewport: Size,
    scroll_y: f64,
    text_runs: Vec<TextRun>,
    /// Anchor node id to its href and document-space box.
    links: BTreeMap<usize, (String, Rect)>,
    /// Boxes of inline replaced elements, keyed by node id.
    inline_boxes: BTreeMap<usize, Rect>,
    images: Vec<ImageBox>,
}

impl Collector<'_> {
    fn walk(&mut self, node_id: usize) {
        let Some(node) = self.document.get_node(node_id) else {
            return;
        };
        if !is_rendered(node) {
            // Blitz's painter returns early for these nodes, so the geometry
            // must not describe anything the raster does not show.
            return;
        }

        self.collect_text(node);
        self.collect_image(node);

        for child in node.children.clone() {
            self.walk(child);
        }
    }

    fn collect_text(&mut self, node: &Node) {
        let Some(text_layout) = node
            .element_data()
            .and_then(|element| element.inline_layout_data.as_deref())
        else {
            return;
        };
        let origin = self.content_origin(node);

        for line in text_layout.layout.lines() {
            let metrics = line.metrics();
            let top = origin.1 + f64::from(metrics.baseline - metrics.ascent);
            let height = f64::from(metrics.line_height);
            // A parley run can be split into several glyph runs when the font
            // falls back mid-run. Their boxes are already per segment, so the
            // text is taken per segment too: record where each run starts on
            // this line and slice its clusters by advance.
            let mut run_start: BTreeMap<(usize, usize), f32> = BTreeMap::new();
            for item in line.items() {
                let run = match item {
                    PositionedLayoutItem::GlyphRun(run) => run,
                    // Inline replaced elements (`img`, `input`, `button`) are
                    // parley inline boxes: their position is only here, not in
                    // taffy's final_layout.
                    PositionedLayoutItem::InlineBox(inline) => {
                        self.inline_boxes.insert(
                            inline.id as usize,
                            Rect {
                                x: origin.0 + f64::from(inline.x),
                                y: origin.1 + f64::from(inline.y),
                                width: f64::from(inline.width),
                                height: f64::from(inline.height),
                            },
                        );
                        continue;
                    }
                };
                let brush = run.style().brush.id;
                let range = run.run().text_range();
                let base = *run_start
                    .entry((range.start, range.end))
                    .or_insert_with(|| run.offset());
                let text = segment_text(&text_layout.text, &run, base);
                if text.trim().is_empty() {
                    continue;
                }
                let rect = Rect {
                    x: origin.0 + f64::from(run.offset()),
                    y: top,
                    width: f64::from(run.advance()),
                    height,
                };
                self.push_text_run(&text, rect, brush);
                self.accumulate_link(brush, rect);
            }
        }
    }

    fn push_text_run(&mut self, text: &str, rect: Rect, brush: usize) {
        let style = style_of(self.document, brush);
        self.text_runs.push(TextRun {
            text: text.to_string(),
            x: self.viewport_x(rect.x),
            y: self.viewport_y(rect.y),
            width: rect.width,
            height: rect.height,
            font_size: style.font_size,
            font_weight: style.font_weight,
            italic: style.italic,
            color: style.color,
            href: self.nearest_href(brush),
            in_viewport: self.intersects_viewport(rect),
        });
    }

    fn collect_image(&mut self, node: &Node) {
        let Some(element) = node.element_data() else {
            return;
        };
        if element.name.local != local_name!("img") {
            return;
        }
        let src = element.attr(local_name!("src")).unwrap_or_default().to_string();
        // An inline image lives in parley's inline box; a block image has a
        // taffy box. Preferring the inline box is what puts `cid:` receipts
        // pixels at the right place instead of at the document origin.
        let rect = match self.inline_boxes.get(&node.id) {
            Some(rect) => *rect,
            None => {
                let (x, y) = self.border_box_origin(node);
                Rect {
                    x,
                    y,
                    width: f64::from(node.final_layout.size.width),
                    height: f64::from(node.final_layout.size.height),
                }
            }
        };
        let resource = self.scene.images.get(&node.id);
        self.images.push(ImageBox {
            src: src.clone(),
            x: self.viewport_x(rect.x),
            y: self.viewport_y(rect.y),
            width: rect.width,
            height: rect.height,
            available: resource.is_some_and(|image| image.available),
            bytes: resource.and_then(|image| image.bytes),
            media_type: resource.and_then(|image| image.media_type.clone()),
            blocked_reason: resource
                .and_then(|image| image.block_reason)
                .map(|reason| reason.as_str().to_string()),
            in_viewport: self.intersects_viewport(rect),
            payload: resource.and_then(|image| image.payload.clone()),
        });
        if let Some(anchor) = self.nearest_anchor(node.id) {
            self.accumulate_link(anchor, rect);
        }
    }

    /// Grow the anchor's document-space box with one of its runs or images.
    fn accumulate_link(&mut self, brush: usize, rect: Rect) {
        let Some(anchor) = self.nearest_anchor(brush) else {
            return;
        };
        let Some(href) = self.href_of(anchor) else {
            return;
        };
        self.links
            .entry(anchor)
            .and_modify(|(_, existing)| *existing = existing.union(rect))
            .or_insert((href, rect));
    }

    fn nearest_href(&self, node_id: usize) -> Option<String> {
        let anchor = self.nearest_anchor(node_id)?;
        self.href_of(anchor)
    }

    fn href_of(&self, node_id: usize) -> Option<String> {
        let element = self.document.get_node(node_id)?.element_data()?;
        element
            .attr(local_name!("href"))
            .map(|href| href.trim().to_string())
            .filter(|href| !href.is_empty())
    }

    /// Walk up from `node_id` to the nearest `<a href>`.
    fn nearest_anchor(&self, node_id: usize) -> Option<usize> {
        let mut current = Some(node_id);
        while let Some(id) = current {
            let node = self.document.get_node(id)?;
            if let Some(element) = node.element_data() {
                if element.name.local == local_name!("a")
                    && element.attr(local_name!("href")).is_some()
                {
                    return Some(id);
                }
            }
            current = node.parent;
        }
        None
    }

    /// Border-box origin in document coordinates.
    ///
    /// Two details matter here and both come from Blitz's painter:
    /// positions accumulate over `layout_parent`, not over the DOM parent
    /// (an inline element lives under a generated anonymous block, so the DOM
    /// chain would report the body's origin), and the painter uses
    /// `unrounded_layout`, so this does too and the boxes agree with the raster
    /// to sub-pixel rather than to the nearest whole pixel.
    fn border_box_origin(&self, node: &Node) -> (f64, f64) {
        let mut x = 0.0;
        let mut y = 0.0;
        let mut current = Some(node.id);
        while let Some(id) = current {
            let Some(node) = self.document.get_node(id) else {
                break;
            };
            x += f64::from(node.unrounded_layout.location.x);
            y += f64::from(node.unrounded_layout.location.y);
            current = node.layout_parent.get().or(node.parent);
        }
        (x, y)
    }

    /// Content-box origin: the border box plus padding and border, which is
    /// where Blitz's painter starts drawing text.
    fn content_origin(&self, node: &Node) -> (f64, f64) {
        let (x, y) = self.border_box_origin(node);
        let layout = node.unrounded_layout;
        (
            x + f64::from(layout.padding.left + layout.border.left),
            y + f64::from(layout.padding.top + layout.border.top),
        )
    }

    fn viewport_x(&self, x: f64) -> f64 {
        round(x)
    }

    fn viewport_y(&self, y: f64) -> f64 {
        round(y - self.scroll_y)
    }

    fn intersects_viewport(&self, rect: Rect) -> bool {
        rect_intersects(rect, self.viewport, self.scroll_y)
    }
}

/// Qué toca un punto del viewport. Cada caja ya está en píxeles CSS de viewport:
/// el origen del documento menos el scroll que aplicó Blitz.
#[derive(Debug, Clone, Serialize)]
pub struct HitTest {
    pub x: f64,
    pub y: f64,
    pub in_viewport: bool,
    /// El primer rectángulo clicable que contiene el punto, en orden de documento.
    pub link: Option<LinkBox>,
    /// La primera caja de imagen que contiene el punto.
    pub image: Option<ImageBox>,
    /// La primera tirada de texto que contiene el punto.
    pub text_run: Option<TextRun>,
}

/// Hit-test sobre un documento maquetado. Los enlaces ganan a imágenes y texto
/// cuando sus cajas se solapan, porque el enlace es el único objetivo interactivo.
pub fn hit_test(outline: &Outline, x: f64, y: f64) -> HitTest {
    let inside = x >= 0.0
        && y >= 0.0
        && x <= f64::from(outline.viewport.width)
        && y <= f64::from(outline.viewport.height);
    HitTest {
        x,
        y,
        in_viewport: inside,
        link: outline
            .links
            .iter()
            .find(|box_| contains(box_.x, box_.y, box_.width, box_.height, x, y))
            .cloned(),
        image: outline
            .images
            .iter()
            .find(|box_| contains(box_.x, box_.y, box_.width, box_.height, x, y))
            .cloned(),
        text_run: outline
            .text_runs
            .iter()
            .find(|run| contains(run.x, run.y, run.width, run.height, x, y))
            .cloned(),
    }
}

fn contains(left: f64, top: f64, width: f64, height: f64, x: f64, y: f64) -> bool {
    width > 0.0 && height > 0.0 && x >= left && x <= left + width && y >= top && y <= top + height
}

/// Text of one glyph run segment.
///
/// `base` is the line offset where the parley run containing this segment
/// starts; the segment covers `[run.offset() - base, that + run.advance())` of
/// the run's own advance axis, so the clusters inside that interval are exactly
/// this segment's text.
fn segment_text(source: &str, run: &parley::GlyphRun<'_, blitz_dom::node::TextBrush>, base: f32) -> String {
    let start = f64::from(run.offset() - base);
    let end = start + f64::from(run.advance());
    let mut cursor = 0.0_f64;
    let mut text = String::new();
    for cluster in run.run().visual_clusters() {
        let cluster_start = cursor;
        cursor += f64::from(cluster.advance());
        // Half a pixel of slack absorbs float noise at segment edges.
        if cursor <= start + 0.001 || cluster_start >= end - 0.001 {
            continue;
        }
        text.push_str(source.get(cluster.text_range()).unwrap_or_default());
    }
    text
}

fn rect_intersects(rect: Rect, viewport: Size, scroll_y: f64) -> bool {
    let x = round(rect.x);
    let y = round(rect.y - scroll_y);
    x + rect.width >= 0.0
        && y + rect.height >= 0.0
        && x <= f64::from(viewport.width)
        && y <= f64::from(viewport.height)
}

fn round(value: f64) -> f64 {
    // Three decimals keep the JSON readable without a 250 px box turning into
    // 250.00000000000003.
    (value * 1000.0).round() / 1000.0
}

/// The computed style of the element a text run belongs to.
struct RunStyle {
    font_size: f32,
    font_weight: Reported<f32>,
    italic: Reported<bool>,
    color: Option<String>,
}

impl RunStyle {
    /// What a run whose element has no computed style reports: no value, and
    /// no invented default either.
    const fn unresolved() -> Self {
        RunStyle {
            font_size: 0.0,
            font_weight: Reported::unavailable(),
            italic: Reported::unavailable(),
            color: None,
        }
    }
}

/// The computed font size, weight, slant and colour of one element.
///
/// Parley's `Run` carries no font attributes — its `Style` holds only the brush
/// and text decorations — so weight and slant are read from the computed style
/// of the element the run's brush names, the same source as the font size and
/// colour. `font-weight` is already the absolute computed value (`bolder` and
/// `lighter` are resolved in the cascade), so this is what the run was shaped
/// with rather than a guess from the tag name.
fn style_of(document: &BaseDocument, node_id: usize) -> RunStyle {
    let Some(node) = document.get_node(node_id) else {
        return RunStyle::unresolved();
    };
    let Some(style) = node.primary_styles() else {
        return RunStyle::unresolved();
    };
    let font = style.get_font();
    let font_size = font.font_size.used_size.0.px();
    let color = style.clone_color().as_color_color().to_rgba8();
    let hex = if color.a == 0xff {
        format!("#{:02x}{:02x}{:02x}", color.r, color.g, color.b)
    } else {
        format!("#{:02x}{:02x}{:02x}{:02x}", color.r, color.g, color.b, color.a)
    };
    RunStyle {
        font_size,
        font_weight: Reported::resolved(round_f32(font.font_weight.value())),
        // A terminal has one slanted attribute, so `oblique` reports as italic.
        italic: Reported::resolved(font.font_style != StyloFontStyle::NORMAL),
        color: Some(hex),
    }
}

/// Three decimals keep a JSON weight readable without float noise.
fn round_f32(value: f32) -> f32 {
    (value * 1000.0).round() / 1000.0
}

/// Whether Blitz's painter would draw this node at all.
fn is_rendered(node: &Node) -> bool {
    let Some(style) = node.primary_styles() else {
        return false;
    };
    if style.clone_display().inside() == DisplayInside::None {
        return false;
    }
    if style.clone_display().outside() == DisplayOutside::None {
        return false;
    }
    if style.get_inherited_box().visibility != StyloVisibility::Visible {
        return false;
    }
    if style.get_effects().opacity == 0.0 {
        return false;
    }
    // Blitz hides these in the painter rather than in the style engine.
    let hidden_input = node.element_data().is_some_and(|element| {
        element.name.local == local_name!("input")
            && element.attr(local_name!("type")) == Some("hidden")
    });
    if hidden_input {
        return false;
    }
    true
}
