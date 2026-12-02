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
    let html_part = mail
        .html()
        .ok_or_else(|| format!("fixture: {} has no text/html part", path.display()))?;
    if let Some(charset) = html_part.charset.as_deref() {
        if charset != "utf-8" && charset != "us-ascii" {
            return Err(format!(
                "fixture: {} uses charset {charset}; only UTF-8 is supported",
                path.display()
            ));
        }
    }
    let html = String::from_utf8(html_part.body.clone()).map_err(|error| {
        format!(
            "fixture: text/html part of {} is not UTF-8: {error}",
            path.display()
        )
    })?;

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
    })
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
