//! Mailrail's own marker policy for blocked images.
//!
//! Blitz draws nothing where an image has no bytes: it keeps whatever box the
//! markup declared and leaves it empty, and the reader sees a hole with no
//! explanation. That is an engine limitation, not a security decision. The
//! decision Mailrail makes is this one: a blocked image becomes a visible
//! placeholder with the alt text, sized from the dimensions the markup already
//! declares — computed here, before layout, so no engine change is involved and
//! no request is ever made to learn a size.
//!
//! The policy, in full:
//!
//! 1. **Declared pixel dimensions are kept.** A length comes from the `width`/
//!    `height` attributes, else from an inline `style` declaration in `px`. A
//!    percentage (`width: 100%`) is not a pixel size and is ignored.
//! 2. **Both known**: the marker is a box of exactly that size, so the
//!    surrounding content does not move compared with the same image loaded.
//! 3. **One known**: the marker keeps the known side and uses one text line for
//!    the other, which is the documented fallback. It is not invented from an
//!    aspect ratio, because the ratio is exactly what is unknown.
//! 4. **None known**: an inline text marker with the alt text and no box: the
//!    fallback for a document that declares no dimensions. It takes the space
//!    of its own text, which is what an `alt` would occupy anyway.
//! 5. **The alt text is the label**: `alt`, else `title`, else a fixed
//!    `[imagen bloqueada]`. The marker also carries the alt as `aria-label`.
//! 6. **Visibility is respected**: an image its own inline style hides
//!    (`display: none`, `visibility: hidden`, `opacity: 0`) gets no marker, so
//!    a hidden preheader or tracker is not exposed as a marker.
//! 7. **The original URL is kept** in `data-mailrail-blocked-src`, so an
//!    explicit "load this image" action can add that URL to the resource map and
//!    render again. Nothing is fetched to render the marker.
//!
//! What the policy deliberately does not do: it does not draw the image, does
//! not guess a size, and does not claim the content is absent — the marker is an
//! explicit statement that Mailrail refused the resource.

use std::fmt::Write as _;

/// Whether an image URL will have local bytes, so no marker is needed.
pub trait Availability {
    fn available(&self, src: &str) -> bool;
}

impl<F: Fn(&str) -> bool> Availability for F {
    fn available(&self, src: &str) -> bool {
        self(src)
    }
}

/// The stylesheet the marker markup refers to.
const MARKER_STYLE: &str = "<style id=\"mailrail-blocked-images\">\
.mailrail-blocked-image{box-sizing:border-box;display:inline-block;overflow:hidden;\
border:1px dashed #9aa0a6;background:#f1f3f4;color:#5f6368;font:11px/1.2 sans-serif;\
text-align:center;vertical-align:middle;padding:0;margin:0}\
.mailrail-blocked-image::before{content:\"\";}\
</style>";

/// Label used when the markup offers neither `alt` nor `title`.
pub const FALLBACK_LABEL: &str = "[imagen bloqueada]";

/// What the policy did to one `<img>`.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum MarkerSizing {
    /// Both declared dimensions known: a box of exactly that size.
    BothDimensions,
    /// Width known, height falling back to one text line.
    WidthOnly,
    /// Height known, width falling back to one text line.
    HeightOnly,
    /// No declared dimensions: inline text only.
    TextOnly,
    /// Hidden by its own inline style: no marker at all.
    Hidden,
}

impl MarkerSizing {
    pub fn as_str(self) -> &'static str {
        match self {
            MarkerSizing::BothDimensions => "declared-both",
            MarkerSizing::WidthOnly => "declared-width",
            MarkerSizing::HeightOnly => "declared-height",
            MarkerSizing::TextOnly => "no-declared-size",
            MarkerSizing::Hidden => "hidden",
        }
    }
}

/// One image the policy replaced.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Marker {
    /// `src` exactly as the document declared it.
    pub src: String,
    /// Label shown to the reader.
    pub label: String,
    /// Declared width in CSS pixels, when the markup declares one.
    pub declared_width: Option<u32>,
    /// Declared height in CSS pixels, when the markup declares one.
    pub declared_height: Option<u32>,
    pub sizing: MarkerSizing,
}

impl Marker {
    /// The width written into the marker's inline style.
    pub fn box_width(&self) -> Option<u32> {
        self.declared_width
    }

    /// The height written into the marker's inline style.
    pub fn box_height(&self) -> Option<u32> {
        self.declared_height
    }
}

/// The prepared document plus the markers it contains.
#[derive(Debug, Clone)]
pub struct MarkedDocument {
    pub html: String,
    pub markers: Vec<Marker>,
}

impl MarkedDocument {
    /// Markers the policy actually drew.
    pub fn drawn(&self) -> impl Iterator<Item = &Marker> {
        self.markers
            .iter()
            .filter(|marker| marker.sizing != MarkerSizing::Hidden)
    }

    /// Markers left alone because the document hides them.
    pub fn hidden(&self) -> impl Iterator<Item = &Marker> {
        self.markers
            .iter()
            .filter(|marker| marker.sizing == MarkerSizing::Hidden)
    }
}

/// Replace every `<img>` that has no local bytes with a Mailrail marker.
///
/// `available` answers "will this image URL have bytes". Images it accepts are
/// left untouched; nothing is fetched to decide.
pub fn apply(html: &str, available: &impl Availability) -> MarkedDocument {
    let mut markers = Vec::new();
    let mut out = String::with_capacity(html.len() + 512);
    let mut cursor = 0;

    loop {
        let Some(offset) = html[cursor..].find('<') else {
            out.push_str(&html[cursor..]);
            break;
        };
        let start = cursor + offset;
        out.push_str(&html[cursor..start]);

        // Comments are copied verbatim: they may contain `<img>` in prose.
        if let Some(rest) = html[start..].strip_prefix("<!--") {
            let end = rest
                .find("-->")
                .map(|index| start + 4 + index + 3)
                .unwrap_or(html.len());
            out.push_str(&html[start..end]);
            cursor = end;
            continue;
        }

        let Some(end) = tag_end(html, start) else {
            // An unterminated `<`: copy the rest and stop.
            out.push_str(&html[start..]);
            break;
        };
        let raw = &html[start..end];
        cursor = end;

        let (name, attributes) = parse_tag(raw);
        if name != "img" || attributes.is_empty() {
            out.push_str(raw);
            continue;
        }

        let src = attribute(&attributes, "src").unwrap_or_default().to_string();
        if src.trim().is_empty() {
            // An `<img>` with no `src` requests nothing; leave it alone.
            out.push_str(raw);
            continue;
        }
        if available.available(&src) {
            out.push_str(raw);
            continue;
        }

        let label = attribute(&attributes, "alt")
            .filter(|value| !value.trim().is_empty())
            .or_else(|| attribute(&attributes, "title"))
            .filter(|value| !value.trim().is_empty())
            .unwrap_or(FALLBACK_LABEL)
            .to_string();
        let style = attribute(&attributes, "style").unwrap_or_default();
        let marker = Marker {
            src: src.clone(),
            label: label.clone(),
            declared_width: dimension(attribute(&attributes, "width"), style, "width"),
            declared_height: dimension(attribute(&attributes, "height"), style, "height"),
            sizing: sizing(style, &attributes),
        };
        out.push_str(&marker_html(&marker, style));
        markers.push(marker);
    }

    let html = if markers.iter().any(|marker| marker.sizing != MarkerSizing::Hidden) {
        insert_style(&out)
    } else {
        out
    };

    MarkedDocument { html, markers }
}

/// One `<img>` the policy considered, with the spans it occupied.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ImageTag {
    /// Byte offset of `<img` in the document.
    pub start: usize,
    /// Byte offset just past the closing `>`.
    pub end: usize,
    pub src: String,
    pub alt: Option<String>,
    pub width: Option<u32>,
    pub height: Option<u32>,
    /// Hidden by its own inline style.
    pub hidden: bool,
}

/// Every `<img>` in a document, in document order, without changing anything.
///
/// The comparison's variant generator uses this to derive its documents from
/// the corpus file instead of a hand-edited copy.
pub fn image_tags(html: &str) -> Vec<ImageTag> {
    let mut tags = Vec::new();
    let mut cursor = 0;
    loop {
        let Some(offset) = html[cursor..].find('<') else {
            return tags;
        };
        let start = cursor + offset;
        if html[start..].starts_with("<!--") {
            let end = html[start..]
                .find("-->")
                .map(|index| start + index + 3)
                .unwrap_or(html.len());
            cursor = end;
            continue;
        }
        let Some(end) = tag_end(html, start) else {
            return tags;
        };
        cursor = end;
        let (name, attributes) = parse_tag(&html[start..end]);
        if name != "img" || attributes.is_empty() {
            continue;
        }
        let Some(src) = attribute(&attributes, "src") else {
            continue;
        };
        if src.trim().is_empty() {
            continue;
        }
        let style = attribute(&attributes, "style").unwrap_or_default();
        tags.push(ImageTag {
            start,
            end,
            src: src.to_string(),
            alt: attribute(&attributes, "alt").map(|value| value.to_string()),
            width: dimension(attribute(&attributes, "width"), style, "width"),
            height: dimension(attribute(&attributes, "height"), style, "height"),
            hidden: sizing(style, &attributes) == MarkerSizing::Hidden,
        });
    }
}

/// Marker markup for one image.
fn marker_html(marker: &Marker, original_style: &str) -> String {
    if marker.sizing == MarkerSizing::Hidden {
        // Keep the element out of the way exactly as the document asked.
        return format!(
            "<span data-mailrail-blocked=\"hidden\" style=\"display:none\" aria-hidden=\"true\"></span>"
        );
    }

    let mut style = String::from("display:inline-block");
    if let Some(width) = marker.box_width() {
        let _ = write!(style, ";width:{width}px");
    }
    if let Some(height) = marker.box_height() {
        let _ = write!(style, ";height:{height}px");
    }
    // Honour a block declaration so a block image does not become a baseline
    // inline box, which would move the lines around it.
    match display_of(original_style) {
        Some(display @ ("block" | "inline-block" | "table" | "table-cell")) => {
            let _ = write!(style, ";display:{display}");
        }
        _ => {}
    }

    format!(
        "<span class=\"mailrail-blocked-image\" role=\"img\" aria-label=\"{label}\" data-mailrail-blocked=\"{sizing}\" data-mailrail-blocked-src=\"{src}\" title=\"{label}\" style=\"{style}\"><span class=\"mailrail-blocked-image-label\">{label}</span></span>",
        label = escape(&marker.label),
        sizing = marker.sizing.as_str(),
        src = escape(&marker.src),
        style = style,
    )
}

fn sizing(style: &str, attributes: &[(String, String)]) -> MarkerSizing {
    match display_of(style) {
        Some("none") => return MarkerSizing::Hidden,
        _ => {}
    }
    if visibility_hidden(style) {
        return MarkerSizing::Hidden;
    }
    let width = dimension(attribute(attributes, "width"), style, "width");
    let height = dimension(attribute(attributes, "height"), style, "height");
    match (width, height) {
        (Some(_), Some(_)) => MarkerSizing::BothDimensions,
        (Some(_), None) => MarkerSizing::WidthOnly,
        (None, Some(_)) => MarkerSizing::HeightOnly,
        (None, None) => MarkerSizing::TextOnly,
    }
}

fn display_of(style: &str) -> Option<&str> {
    let (_, value) = declaration(style, "display")?;
    match value.trim() {
        "none" => Some("none"),
        "block" => Some("block"),
        "inline-block" => Some("inline-block"),
        "table" => Some("table"),
        "table-cell" => Some("table-cell"),
        "inline" => Some("inline"),
        _ => None,
    }
}

fn visibility_hidden(style: &str) -> bool {
    declaration(style, "visibility").is_some_and(|(_, value)| value.trim() == "hidden")
        || declaration(style, "opacity").is_some_and(|(_, value)| {
            value.trim().parse::<f64>().is_ok_and(|value| value == 0.0)
        })
}

/// A declared pixel dimension: the attribute first, then an inline `px` length.
fn dimension(attribute: Option<&str>, style: &str, property: &str) -> Option<u32> {
    if let Some(value) = attribute {
        let trimmed = value.trim();
        let digits = trimmed.strip_suffix("px").unwrap_or(trimmed).trim();
        if let Ok(pixels) = digits.parse::<u32>() {
            if pixels > 0 {
                return Some(pixels);
            }
        }
    }
    let (_, value) = declaration(style, property)?;
    let value = value.trim();
    let pixels = value.strip_suffix("px")?.trim();
    let pixels = pixels.parse::<f64>().ok()?;
    if pixels > 0.0 && pixels <= 10_000.0 {
        // The policy states whole pixels: a fractional declared size rounds to
        // the nearest CSS pixel instead of inventing sub-pixel behaviour.
        return Some(pixels.round() as u32);
    }
    None
}

/// One `property: value` pair from an inline style, lowercased property.
fn declaration<'a>(style: &'a str, property: &str) -> Option<(&'a str, &'a str)> {
    for part in style.split(';') {
        let Some((name, value)) = part.split_once(':') else {
            continue;
        };
        if name.trim().eq_ignore_ascii_case(property) {
            return Some((name, value));
        }
    }
    None
}

fn insert_style(html: &str) -> String {
    // After `<head>` when there is one, so the stylesheet is not part of the
    // body's content; otherwise in front of everything.
    let lower = html.to_ascii_lowercase();
    if let Some(index) = lower.find("<head>") {
        let at = index + "<head>".len();
        let mut out = String::with_capacity(html.len() + MARKER_STYLE.len());
        out.push_str(&html[..at]);
        out.push_str(MARKER_STYLE);
        out.push_str(&html[at..]);
        return out;
    }
    format!("{MARKER_STYLE}{html}")
}

/// The index just past the `>` that closes the tag starting at `start`.
///
/// Quoted attribute values may contain `>`, so the scan tracks quotes.
fn tag_end(html: &str, start: usize) -> Option<usize> {
    let bytes = html.as_bytes();
    let mut quote: Option<u8> = None;
    let mut index = start + 1;
    while index < bytes.len() {
        let byte = bytes[index];
        match quote {
            Some(open) if byte == open => quote = None,
            Some(_) => {}
            None if byte == b'"' || byte == b'\'' => quote = Some(byte),
            None if byte == b'>' => return Some(index + 1),
            None => {}
        }
        index += 1;
    }
    None
}

/// Tag name in lowercase plus its attributes, as written.
fn parse_tag(raw: &str) -> (String, Vec<(String, String)>) {
    let body = raw
        .strip_prefix('<')
        .and_then(|rest| rest.strip_suffix('>'))
        .unwrap_or(raw);
    let body = body.trim_end_matches('/');
    let split = body
        .find(|character: char| character.is_whitespace())
        .unwrap_or(body.len());
    let name = body[..split].to_ascii_lowercase();
    (name, parse_attributes(&body[split..]))
}

fn parse_attributes(source: &str) -> Vec<(String, String)> {
    let bytes = source.as_bytes();
    let mut attributes = Vec::new();
    let mut index = 0;
    while index < bytes.len() {
        while index < bytes.len() && (bytes[index] as char).is_whitespace() {
            index += 1;
        }
        let name_start = index;
        while index < bytes.len()
            && !(bytes[index] as char).is_whitespace()
            && bytes[index] != b'='
        {
            index += 1;
        }
        if name_start == index {
            index += 1;
            continue;
        }
        let name = source[name_start..index].to_ascii_lowercase();
        while index < bytes.len() && (bytes[index] as char).is_whitespace() {
            index += 1;
        }
        if index < bytes.len() && bytes[index] == b'=' {
            index += 1;
            while index < bytes.len() && (bytes[index] as char).is_whitespace() {
                index += 1;
            }
            let value = if index < bytes.len() && (bytes[index] == b'"' || bytes[index] == b'\'') {
                let quote = bytes[index];
                index += 1;
                let value_start = index;
                while index < bytes.len() && bytes[index] != quote {
                    index += 1;
                }
                let value = source[value_start..index].to_string();
                if index < bytes.len() {
                    index += 1;
                }
                value
            } else {
                let value_start = index;
                while index < bytes.len() && !(bytes[index] as char).is_whitespace() {
                    index += 1;
                }
                source[value_start..index].to_string()
            };
            attributes.push((name, value));
        } else {
            // A bare attribute (`disabled`) has an empty value.
            attributes.push((name, String::new()));
        }
    }
    attributes
}

fn attribute<'a>(attributes: &'a [(String, String)], name: &str) -> Option<&'a str> {
    attributes
        .iter()
        .find(|(key, _)| key == name)
        .map(|(_, value)| value.as_str())
}

fn escape(value: &str) -> String {
    let mut out = String::with_capacity(value.len());
    for character in value.chars() {
        match character {
            '&' => out.push_str("&amp;"),
            '<' => out.push_str("&lt;"),
            '>' => out.push_str("&gt;"),
            '"' => out.push_str("&quot;"),
            '\'' => out.push_str("&#39;"),
            other => out.push(other),
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn declared_dimensions_are_kept_and_the_alt_is_shown() {
        let html = "<html><head></head><body><img src=\"https://x.invalid/a.png\" width=\"87\" height=\"87\" alt=\"Logo de prueba\"></body></html>";
        let marked = apply(html, &|_src: &str| false);

        assert_eq!(marked.markers.len(), 1);
        let marker = &marked.markers[0];
        assert_eq!(marker.sizing, MarkerSizing::BothDimensions);
        assert_eq!((marker.box_width(), marker.box_height()), (Some(87), Some(87)));
        assert!(marked.html.contains("width:87px;height:87px"), "{}", marked.html);
        assert!(marked.html.contains("Logo de prueba"), "{}", marked.html);
        assert!(marked.html.contains("data-mailrail-blocked-src=\"https://x.invalid/a.png\""));
        assert!(!marked.html.contains("<img"), "{}", marked.html);
        assert!(marked.html.contains("mailrail-blocked-image"), "the style is added");
    }

    #[test]
    fn an_available_image_is_left_alone() {
        let html = "<img src=\"/img/logo.png\" width=\"10\" height=\"10\" alt=\"x\">";
        let marked = apply(html, &|src: &str| src == "/img/logo.png");
        assert_eq!(marked.markers.len(), 0);
        assert_eq!(marked.html, html);
    }

    #[test]
    fn a_missing_dimension_falls_back_to_one_text_line_and_never_guesses() {
        let html = "<img src=\"https://x.invalid/hero.png\" width=\"560\" alt=\"Hero\">";
        let marked = apply(html, &|_src: &str| false);
        let marker = &marked.markers[0];
        assert_eq!(marker.sizing, MarkerSizing::WidthOnly);
        assert_eq!(marker.box_width(), Some(560));
        assert_eq!(marker.box_height(), None);
        assert!(
            marked.html.contains("width:560px") && !marked.html.contains("height:"),
            "{}",
            marked.html
        );
    }

    #[test]
    fn no_declared_size_gives_an_inline_text_marker() {
        let html = "<p>before <img src=\"https://x.invalid/x.png\"> after</p>";
        let marked = apply(html, &|_src: &str| false);
        assert_eq!(marked.markers[0].sizing, MarkerSizing::TextOnly);
        assert!(marked.html.contains(FALLBACK_LABEL), "{}", marked.html);
        assert!(!marked.html.contains("width:"), "{}", marked.html);
    }

    #[test]
    fn a_percentage_width_is_not_a_declared_pixel_size() {
        let html = "<img src=\"https://x.invalid/a.png\" style=\"width: 100%; max-width: 560px\">";
        let marked = apply(html, &|_src: &str| false);
        assert_eq!(marked.markers[0].sizing, MarkerSizing::TextOnly);
    }

    #[test]
    fn an_inline_pixel_style_is_a_declared_size() {
        let html = "<img src=\"https://x.invalid/a.png\" style=\"width:50px;height:40px\">";
        let marked = apply(html, &|_src: &str| false);
        let marker = &marked.markers[0];
        assert_eq!(marker.sizing, MarkerSizing::BothDimensions);
        assert_eq!((marker.box_width(), marker.box_height()), (Some(50), Some(40)));
    }

    #[test]
    fn a_hidden_image_gets_no_visible_marker() {
        let html = "<img src=\"https://x.invalid/x.png\" style=\"display:none\" alt=\"tracker\">";
        let marked = apply(html, &|_src: &str| false);
        assert_eq!(marked.markers.len(), 1);
        assert_eq!(marked.markers[0].sizing, MarkerSizing::Hidden);
        assert_eq!(marked.drawn().count(), 0);
        assert_eq!(marked.hidden().count(), 1);
        assert!(!marked.html.contains("mailrail-blocked-image"), "{}", marked.html);
    }

    #[test]
    fn title_is_the_label_when_alt_is_missing_and_values_are_escaped() {
        let html = "<img src=\"https://x.invalid/a.png?a=1&b=2\" width=\"10\" height=\"10\" title=\"A & B\">";
        let marked = apply(html, &|_src: &str| false);
        assert_eq!(marked.markers[0].label, "A & B");
        assert!(marked.html.contains("A &amp; B"), "{}", marked.html);
        assert!(
            marked.html.contains("a=1&amp;b=2"),
            "the src attribute is escaped: {}",
            marked.html
        );
    }

    #[test]
    fn a_pointer_inside_an_attribute_value_does_not_end_the_tag() {
        let html = "<img alt=\"a > b\" src=\"https://x.invalid/a.png\" width=\"5\" height=\"5\"><p>after</p>";
        let marked = apply(html, &|_src: &str| false);
        assert_eq!(marked.markers[0].label, "a > b");
        assert!(marked.html.contains("<p>after</p>"), "{}", marked.html);
    }

    #[test]
    fn the_document_around_the_image_is_unchanged() {
        let html = "<html><head><title>t</title></head><body><a href=\"https://e.invalid/\"><img src=\"https://x.invalid/a.png\" width=\"44\" height=\"44\" alt=\"F\"></a><p>tail</p></body></html>";
        let marked = apply(html, &|_src: &str| false);
        assert!(marked.html.starts_with("<html><head><style"), "{}", marked.html);
        assert!(marked.html.contains("<a href=\"https://e.invalid/\">"));
        assert!(marked.html.ends_with("<p>tail</p></body></html>"), "{}", marked.html);
    }
}
