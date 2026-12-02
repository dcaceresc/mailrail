//! Loading a fixture into the two things Blitz needs: HTML and local resources.
//!
//! A fixture is either a standalone `.html` file or an `.eml` message. Nothing
//! is fetched: an `.eml` supplies its own `cid:` resources, and a standalone
//! `.html` file supplies only its markup, so every external image stays blocked
//! and is reported as such.

use std::collections::BTreeMap;
use std::path::{Path, PathBuf};

use crate::mime;

/// What kind of file a fixture came from.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum FixtureKind {
    /// A standalone HTML document.
    Html,
    /// A MIME message whose `text/html` part is rendered.
    Eml,
}

/// A loaded fixture: markup plus the resources Blitz may attach locally.
#[derive(Debug, Clone)]
pub struct Fixture {
    /// Path the fixture was read from.
    pub path: PathBuf,
    /// What kind of file it is.
    pub kind: FixtureKind,
    /// The HTML document Blitz parses.
    pub html: String,
    /// `cid:` resources keyed by `Content-ID` without angle brackets.
    /// Local image bytes available to the renderer, keyed by `cid:` id.
    pub resources: BTreeMap<String, Resource>,
    /// True when the message carried no `text/html` part and its `text/plain`
    /// body became the document.
    pub plain_text: bool,
}

/// One local resource carried by the fixture itself.
#[derive(Debug, Clone)]
pub struct Resource {
    /// Media type declared by the fixture, for example `image/png`.
    pub content_type: String,
    /// Decoded bytes.
    pub bytes: Vec<u8>,
}

/// Load a fixture from disk.
pub fn load(path: &Path) -> Result<Fixture, String> {
    let raw = std::fs::read(path)
        .map_err(|error| format!("fixture: cannot read {}: {error}", path.display()))?;

    match extension(path).as_deref() {
        Some("eml") => load_eml(path, &raw),
        Some("html") | Some("htm") => Ok(Fixture {
            path: path.to_path_buf(),
            kind: FixtureKind::Html,
            html: String::from_utf8(raw)
                .map_err(|error| format!("fixture: {} is not UTF-8: {error}", path.display()))?,
            resources: BTreeMap::new(),
            plain_text: false,
        }),
        other => Err(format!(
            "fixture: {} has unsupported extension {:?}; expected .html or .eml",
            path.display(),
            other.unwrap_or_default()
        )),
    }
}

fn load_eml(path: &Path, raw: &[u8]) -> Result<Fixture, String> {
    let mail = mime::parse_message(raw).map_err(|error| format!("fixture: {error}"))?;

    // A message either carries an HTML body or it is plain text. A plain text
    // body is represented as preformatted text and never parsed as markup: an
    // email that says `<b>` must show `<b>`.
    let (html, plain_text) = match mail.html() {
        Some(part) => (part_body(path, part, "text/html")?, false),
        None => match mail.text() {
            Some(part) => {
                let text = part_body(path, part, "text/plain")?;
                (plain_text_document(&text), true)
            }
            None => {
                return Err(format!(
                    "fixture: {} has neither a text/html nor a text/plain part",
                    path.display()
                ))
            }
        },
    };

    let mut resources = BTreeMap::new();
    for part in mail.images() {
        if let Some(content_id) = part.content_id.clone() {
            resources.insert(
                content_id,
                Resource {
                    content_type: part.content_type.clone(),
                    bytes: part.body.clone(),
                },
            );
        }
    }

    Ok(Fixture {
        path: path.to_path_buf(),
        kind: FixtureKind::Eml,
        html,
        resources,
        plain_text,
    })
}

/// The UTF-8 body of one part, with the charset checked rather than assumed.
fn part_body(path: &Path, part: &mime::MimePart, media: &str) -> Result<String, String> {
    if let Some(charset) = part.charset.as_deref() {
        if charset != "utf-8" && charset != "us-ascii" {
            return Err(format!(
                "fixture: {} uses charset {charset}; only UTF-8 is supported",
                path.display()
            ));
        }
    }
    String::from_utf8(part.body.clone()).map_err(|error| {
        format!(
            "fixture: {media} part of {} is not UTF-8: {error}",
            path.display()
        )
    })
}

/// A `text/plain` body as a document: escaped, preformatted, monospaced.
///
/// Nothing is interpreted: no tag becomes markup, no link becomes clickable, and
/// no line break is invented. The style is Mailrail's, and it says so.
pub fn plain_text_document(text: &str) -> String {
    format!(
        "<!doctype html><html><head><meta charset=\"utf-8\"><title>text/plain message</title>\
<style>body{{margin:0}}.mailrail-plain-text{{margin:0;padding:16px;background:#ffffff;color:#1b1f23;\
font-family:monospace;font-size:13px;line-height:145%;white-space:pre-wrap;word-wrap:break-word;\
overflow-wrap:break-word}}</style></head><body><pre class=\"mailrail-plain-text\">{}</pre></body></html>",
        escape(text)
    )
}

fn escape(text: &str) -> String {
    let mut out = String::with_capacity(text.len() + 16);
    for character in text.chars() {
        match character {
            '&' => out.push_str("&amp;"),
            '<' => out.push_str("&lt;"),
            '>' => out.push_str("&gt;"),
            '\u{0}' => {}
            other => out.push(other),
        }
    }
    out
}

fn extension(path: &Path) -> Option<String> {
    path.extension()
        .map(|value| value.to_string_lossy().to_ascii_lowercase())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn rejects_unknown_extension() {
        let path = std::env::temp_dir().join(format!(
            "mailrail-renderer-poc-fixture-{}.txt",
            std::process::id()
        ));
        std::fs::write(&path, b"not a fixture").expect("temp file is writable");
        let error = load(&path).unwrap_err();
        let _ = std::fs::remove_file(&path);
        assert!(error.contains("unsupported extension"), "{error}");
    }

    #[test]
    fn rejects_missing_file() {
        let path = Path::new("does-not-exist.html");
        let error = load(path).unwrap_err();
        assert!(error.contains("cannot read"), "{error}");
    }
}
