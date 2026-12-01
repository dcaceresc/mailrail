//! HTML to terminal geometry for Mailrail.
//!
//! The engine reads one request line on stdin and writes one result line on
//! stdout, then exits. It never fetches anything: images and other resources
//! arrive inside the request, already resolved by the caller.
//!
//! Geometry is expressed in terminal cells so the TUI keeps ownership of the
//! screen, scrolling and key handling.

use base64::Engine as _;
use serde::{Deserialize, Serialize};

pub mod blitz_png;

#[derive(Debug, Deserialize)]
pub struct Request {
    pub document: Document,
    pub viewport: Viewport,
}

#[derive(Debug, Deserialize)]
pub struct Document {
    #[serde(default)]
    pub name: String,
    /// Base64: the caller writes Go byte slices, which marshal that way.
    #[serde(default)]
    pub html: String,
    #[serde(default)]
    pub resources: std::collections::BTreeMap<String, String>,
}

#[derive(Debug, Clone, Copy, Deserialize, PartialEq, Eq)]
pub struct Viewport {
    pub cols: i64,
    pub rows: i64,
}

#[derive(Debug, Default, Serialize, PartialEq, Eq)]
pub struct Answer {
    #[serde(skip_serializing_if = "Capabilities::is_empty")]
    pub capabilities: Capabilities,
    pub width: i64,
    pub height: i64,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub text: Vec<TextBlock>,
}

#[derive(Debug, Default, Serialize, PartialEq, Eq)]
pub struct Capabilities {
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub text: bool,
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub links: bool,
}

impl Capabilities {
    fn is_empty(&self) -> bool {
        !self.text && !self.links
    }
}

#[derive(Debug, Serialize, PartialEq, Eq)]
pub struct TextBlock {
    pub row: i64,
    #[serde(skip_serializing_if = "is_zero")]
    pub col: i64,
    pub spans: Vec<Span>,
}

#[derive(Debug, Serialize, PartialEq, Eq)]
pub struct Span {
    pub text: String,
}

fn is_zero(value: &i64) -> bool {
    *value == 0
}

/// Characters that must never reach a terminal: C0, DEL and the C1 range.
/// Message text is untrusted and an unconverted control rune could drive the
/// terminal itself.
fn is_control(c: char) -> bool {
    (c as u32) < 0x20 || c as u32 == 0x7f || (0x80..=0x9f).contains(&(c as u32))
}

pub fn sanitize(text: &str) -> String {
    text.chars().filter(|c| !is_control(*c)).collect()
}

pub fn decode_html(document: &Document) -> Result<String, String> {
    if document.html.is_empty() {
        return Ok(String::new());
    }
    let bytes = base64::engine::general_purpose::STANDARD
        .decode(document.html.as_bytes())
        .map_err(|error| format!("renderer: document is not base64: {error}"))?;
    String::from_utf8(bytes).map_err(|error| format!("renderer: document is not UTF-8: {error}"))
}

/// Extract the readable text of a message and fold it into the viewport.
pub fn render(request: &Request) -> Result<Answer, String> {
    if request.viewport.cols <= 0 || request.viewport.rows <= 0 {
        return Err(format!(
            "renderer: viewport must be visible, got {}x{}",
            request.viewport.cols, request.viewport.rows
        ));
    }
    let html = decode_html(&request.document)?;
    let cols = request.viewport.cols as usize;
    let rows = request.viewport.rows as usize;
    let viewport = html2text::from_read(html.as_bytes(), cols)
        .map_err(|error| format!("renderer: cannot lay out the document: {error}"))?;
    let mut out = Answer {
        capabilities: Capabilities {
            text: true,
            links: false,
        },
        width: request.viewport.cols,
        height: request.viewport.rows,
        text: Vec::new(),
    };
    for (row, line) in fold(&viewport, rows, cols).into_iter().enumerate() {
        if line.trim().is_empty() {
            continue;
        }
        out.text.push(TextBlock {
            row: row as i64,
            col: 0,
            spans: vec![Span { text: line }],
        });
    }
    Ok(out)
}

/// Reduce the decorated rendering to plain cells. Styling and clickable links
/// are a later capability; this engine reports text only.
pub fn simplify(rendered: &str) -> Vec<String> {
    let mut body = Vec::new();
    for line in rendered.lines() {
        let trimmed = line.trim_start();
        // A reference definition would otherwise be drawn as body text.
        if let Some(rest) = trimmed.strip_prefix('[') {
            if let Some((label, _)) = rest.split_once("]: ") {
                if label.chars().all(|c| c.is_ascii_digit()) {
                    continue;
                }
            }
        }
        body.push(line);
    }
    body.into_iter()
        .filter(|line| !is_table_rule(line))
        .filter_map(|line| {
            let plain = strip_link_markers(&strip_emphasis(line)).replace('\u{2502}', " ");
            let trimmed = plain.trim();
            if is_reference_noise(trimmed) {
                return None;
            }
            Some(plain)
        })
        .collect()
}

/// Table decoration drawn by the text renderer only repeats the separators the
/// TUI already draws, so it is dropped before the text reaches the panel.
fn is_table_rule(line: &str) -> bool {
    let trimmed = line.trim();
    trimmed.chars().count() > 3
        && trimmed
            .chars()
            .all(|c| "\u{2500}\u{2501}\u{2502}\u{250c}\u{2510}\u{2514}\u{2518}\u{251c}\u{2524}\u{252c}\u{2534}\u{253c}-+| ".contains(c))
}

/// A leftover link number on its own row carries no meaning once the reference
/// is resolved, so it is dropped instead of drawn as text.
fn is_reference_noise(line: &str) -> bool {
    let trimmed = line.trim();
    !trimmed.is_empty() && trimmed.len() <= 3 && trimmed.chars().all(|c| c.is_ascii_digit())
}

/// Turn `label[1]` into `label`: the reference is what makes the marker useful,
/// and it belongs to a link block, not to the readable text.
fn strip_link_markers(line: &str) -> String {
    let mut out = String::new();
    let mut rest = line;
    while let Some(open) = rest.find('[') {
        out.push_str(&rest[..open]);
        let Some(close) = rest[open..].find(']') else {
            rest = &rest[open..];
            break;
        };
        let inner = &rest[open + 1..open + close];
        rest = &rest[open + close + 1..];
        if rest.starts_with('[') {
            if let Some(end) = rest.find(']') {
                let marker = &rest[1..end];
                if marker.chars().all(|c| c.is_ascii_digit()) {
                    rest = &rest[end + 1..];
                }
            }
        }
        out.push_str(inner);
    }
    out.push_str(rest);
    out
}

fn strip_emphasis(line: &str) -> String {
    line.replace("**", "").replace("__", "")
}

pub fn fold(rendered: &str, rows: usize, cols: usize) -> Vec<String> {
    let mut previous = String::new();
    simplify(rendered)
        .into_iter()
        .filter(|line| {
            let repeated = *line == previous;
            previous = line.clone();
            !repeated || line.trim().is_empty()
        })
        .take(rows)
        .map(|line| {
            let clean = sanitize(line.trim_end());
            clean.chars().take(cols).collect()
        })
        .collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    fn encoded(html: &str) -> String {
        base64::engine::general_purpose::STANDARD.encode(html.as_bytes())
    }

    fn request(html: &str, cols: i64, rows: i64) -> Request {
        Request {
            document: Document {
                name: "uno.eml".into(),
                html: encoded(html),
                resources: Default::default(),
            },
            viewport: Viewport { cols, rows },
        }
    }

    #[test]
    fn renders_text_and_paragraphs() {
        let result = render(&request("<p>Hola <b>mundo</b></p><p>Segunda</p>", 40, 10)).unwrap();
        assert_eq!(result.width, 40);
        assert_eq!(result.height, 10);
        assert!(result.capabilities.text);
        assert!(!result.capabilities.links);
        let rows: Vec<&str> = result
            .text
            .iter()
            .map(|block| block.spans[0].text.as_str())
            .collect();
        assert_eq!(rows[0], "Hola mundo");
        assert_eq!(rows[1], "Segunda");
    }

    #[test]
    fn drops_control_characters_and_hidden_markup() {
        let result = render(&request(
            "<style>p{color:red}</style><script>alert(1)</script><p>a\u{1b}[31mb&#27;]8;;x&#7; c</p>",
            40,
            5,
        ))
        .unwrap();
        let text = &result.text[0].spans[0].text;
        assert!(!text.chars().any(is_control), "controls survived: {text:?}");
        assert!(text.contains('a') && text.contains('c'));
        assert!(!text.contains("color:red"));
        assert!(!text.contains("alert"));
    }

    #[test]
    fn requires_a_visible_viewport() {
        assert!(render(&request("<p>x</p>", 0, 5)).is_err());
        assert!(render(&request("<p>x</p>", 20, 0)).is_err());
    }

    #[test]
    fn rejects_a_document_that_is_not_base64() {
        let mut broken = request("<p>x</p>", 20, 5);
        broken.document.html = "no es base64".into();
        assert!(render(&broken).is_err());
    }

    #[test]
    fn keeps_the_result_inside_the_viewport() {
        let html = "<p>".to_string() + &"palabra ".repeat(200) + "</p>";
        let result = render(&request(&html, 20, 4)).unwrap();
        assert!(result.text.len() <= 4);
        for block in &result.text {
            assert!(block.row < 4);
            assert!(block.spans[0].text.chars().count() <= 20, "row too wide");
        }
    }

    #[test]
    fn wire_format_matches_the_go_contract() {
        let answer = serde_json::to_string(&render(&request("<p>x</p>", 2, 1)).unwrap()).unwrap();
        assert!(answer.contains("\"capabilities\""));
        assert!(answer.contains("\"width\":2"));
        assert!(answer.contains("\"height\":1"));
        assert!(answer.contains("\"row\":0"));
    }
}
