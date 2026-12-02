//! Local resources for a controlled comparison.
//!
//! A comparison is only meaningful when both engines see the same bytes. This
//! module is the single source of those bytes: a [`ResourceMap`] resolves a URL
//! the document references to a file on disk, and the same map feeds the local
//! HTTP server that Chromium loads the document from. Nothing here opens a
//! socket, and the map never learns anything from the network: a URL that has no
//! entry stays blocked.
//!
//! A map comes from either a directory (every file under it, keyed by its
//! path, `/img/logo.png` for `img/logo.png`) or a mapping file (`<url-or-path>`
//! TAB `<local path>`, `#` for comments). Both produce the same lookup: a URL is
//! matched by its whole string first, then by its path, so the same map works
//! for `https://example.invalid/a.png` and for
//! `http://127.0.0.1:8787/a.png`.
//!
//! `data:` URIs are not resources and are not fetched: they are decoded from
//! the document itself. See [`decode_data_url`].

use std::collections::BTreeMap;
use std::path::{Path, PathBuf};

use base64::Engine as _;

/// The placeholder a generated document uses for the local origin.
///
/// A derivative in `fixtures/variants/` is written once and must stay
/// reproducible, so it cannot hard-code a port. The comparison substitutes the
/// origin of the server it started, and a plain `render` substitutes
/// [`DEFAULT_ORIGIN`]. Lookups are by path, so the value never decides which
/// bytes are used.
pub const ORIGIN_TOKEN: &str = "{{RESOURCE_ORIGIN}}";

/// The origin a plain `render`/`outline` run substitutes for [`ORIGIN_TOKEN`].
pub const DEFAULT_ORIGIN: &str = "http://127.0.0.1:8787";

/// Where one URL's bytes came from.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ResourceOrigin {
    /// A file listed in the resource map.
    Map,
    /// A `data:` URI carried by the document.
    DataUri,
    /// A `cid:` part carried by the message itself.
    Cid,
}

impl ResourceOrigin {
    pub fn as_str(self) -> &'static str {
        match self {
            ResourceOrigin::Map => "resource-map",
            ResourceOrigin::DataUri => "data-uri",
            ResourceOrigin::Cid => "fixture-cid",
        }
    }
}

/// Un recurso cuyos bytes llegaron por el canal IPC en vez de un archivo.
#[derive(Debug, Clone)]
struct InlineResource {
    bytes: Vec<u8>,
    media_type: String,
}

/// URL or path to local file, with the media type the file declares.
#[derive(Debug, Clone, Default)]
pub struct ResourceMap {
    /// Keyed by an absolute URL (`https://…`, `http://…`) when the key contains
    /// a scheme, or by a path (`/img/logo.png`) otherwise.
    entries: BTreeMap<String, PathBuf>,
    /// Bytes entregados por el llamador por el canal binario del protocolo. No
    /// tocan el sistema de archivos y tienen prioridad sobre un archivo con la
    /// misma clave.
    inline: BTreeMap<String, InlineResource>,
    /// Where the map was read from, for the evidence.
    source: Option<String>,
}

impl ResourceMap {
    /// A map with no entries: every request is refused.
    pub fn empty() -> Self {
        Self::default()
    }

    /// Every file under `directory`, keyed by its path relative to it.
    pub fn from_directory(directory: &Path) -> Result<Self, String> {
        if !directory.is_dir() {
            return Err(format!(
                "resources: {} is not a directory",
                directory.display()
            ));
        }
        let mut entries = BTreeMap::new();
        collect(directory, directory, &mut entries)?;
        if entries.is_empty() {
            return Err(format!(
                "resources: {} holds no files",
                directory.display()
            ));
        }
        Ok(Self {
            entries,
            inline: BTreeMap::new(),
            source: Some(format!("directory {}", directory.display())),
        })
    }

    /// Read a mapping file: one `<url-or-path>` TAB `<local path>` per line.
    pub fn from_file(path: &Path) -> Result<Self, String> {
        let text = std::fs::read_to_string(path)
            .map_err(|error| format!("resources: cannot read {}: {error}", path.display()))?;
        let base = path
            .parent()
            .filter(|parent| !parent.as_os_str().is_empty())
            .unwrap_or_else(|| Path::new("."));
        let mut entries = BTreeMap::new();
        for (index, line) in text.lines().enumerate() {
            let line = line.trim_end();
            if line.trim().is_empty() || line.trim_start().starts_with('#') {
                continue;
            }
            let number = index + 1;
            let mut fields = line.split('\t');
            let (Some(key), Some(file)) = (fields.next(), fields.next()) else {
                return Err(format!(
                    "resources: {}:{number} needs a URL or path, a TAB and a local path",
                    path.display()
                ));
            };
            if fields.next().is_some() {
                return Err(format!(
                    "resources: {}:{number} has more than two columns",
                    path.display()
                ));
            }
            let key = key.trim();
            let file = file.trim();
            if key.is_empty() || file.is_empty() {
                return Err(format!(
                    "resources: {}:{number} has an empty key or path",
                    path.display()
                ));
            }
            if !key.starts_with('/') && !key.contains("://") {
                return Err(format!(
                    "resources: {}:{number} key {key:?} must start with '/' or be an absolute URL",
                    path.display()
                ));
            }
            let file = base.join(file);
            if !file.is_file() {
                return Err(format!(
                    "resources: {}:{number} points at {}, which is not a file",
                    path.display(),
                    file.display()
                ));
            }
            if entries.insert(key.to_string(), file.clone()).is_some() {
                return Err(format!(
                    "resources: {}:{number} repeats the key {key:?}",
                    path.display()
                ));
            }
        }
        if entries.is_empty() {
            return Err(format!("resources: {} has no entries", path.display()));
        }
        Ok(Self {
            entries,
            inline: BTreeMap::new(),
            source: Some(format!("mapping file {}", path.display())),
        })
    }

    /// Añade bytes entregados por el canal IPC. La clave debe ser una ruta o una
    /// URL absoluta, la misma forma que acepta un archivo de mapeo.
    pub fn insert_bytes(
        &mut self,
        key: &str,
        bytes: Vec<u8>,
        media_type: String,
    ) -> Result<(), String> {
        let key = key.trim();
        if key.is_empty() {
            return Err("resources: an inline resource needs a URL or path".to_string());
        }
        if !key.starts_with('/') && !key.contains("://") {
            return Err(format!(
                "resources: inline key {key:?} must start with '/' or be an absolute URL"
            ));
        }
        if bytes.is_empty() {
            return Err(format!("resources: inline resource {key:?} has no bytes"));
        }
        self.inline.insert(
            key.to_string(),
            InlineResource {
                bytes,
                media_type,
            },
        );
        Ok(())
    }

    /// Cuántos recursos llegaron por el canal IPC.
    pub fn inline_len(&self) -> usize {
        self.inline.len()
    }

    pub fn is_empty(&self) -> bool {
        self.entries.is_empty() && self.inline.is_empty()
    }

    pub fn len(&self) -> usize {
        self.entries.len() + self.inline.len()
    }

    /// Si `url` tiene bytes, de un archivo o de una entrega inline.
    pub fn contains_url(&self, url: &str) -> bool {
        self.lookup(url).is_some() || self.inline_lookup(url).is_some()
    }

    /// How this map was loaded, for the evidence.
    pub fn source(&self) -> Option<&str> {
        self.source.as_deref()
    }

    /// Entries in key order: the key and the file it resolves to.
    pub fn entries(&self) -> impl Iterator<Item = (&str, &Path)> {
        self.entries
            .iter()
            .map(|(key, file)| (key.as_str(), file.as_path()))
    }

    /// The file a URL resolves to, by whole URL first and then by its path.
    pub fn lookup(&self, url: &str) -> Option<&Path> {
        if let Some(file) = self.entries.get(url) {
            return Some(file.as_path());
        }
        let path = url_path(url)?;
        self.entries.get(&path).map(PathBuf::as_path)
    }

    /// The entry key a URL resolves to, which is also the path the local server
    /// answers on.
    pub fn key_for(&self, url: &str) -> Option<&str> {
        if let Some(key) = self.entries.get_key_value(url) {
            return Some(key.0.as_str());
        }
        let path = url_path(url)?;
        self.entries
            .get_key_value(&path)
            .map(|(key, _)| key.as_str())
    }

    /// Bytes and media type for `url`, when the map holds it.
    pub fn read(&self, url: &str) -> Result<Option<(Vec<u8>, String)>, String> {
        if let Some(resource) = self.inline_lookup(url) {
            return Ok(Some((resource.bytes.clone(), resource.media_type.clone())));
        }
        let Some(file) = self.lookup(url) else {
            return Ok(None);
        };
        let bytes = std::fs::read(file)
            .map_err(|error| format!("resources: cannot read {}: {error}", file.display()))?;
        Ok(Some((bytes, media_type_for(file))))
    }

    /// Bytes inline para una URL o ruta, con la clave completa primero y luego
    /// por ruta de URL, igual que las entradas de archivo.
    fn inline_lookup(&self, url: &str) -> Option<&InlineResource> {
        if let Some(resource) = self.inline.get(url) {
            return Some(resource);
        }
        let path = url_path(url)?;
        self.inline.get(&path)
    }

    /// The routes the local server answers: path to bytes and media type.
    pub fn routes(&self) -> Result<Vec<(String, Vec<u8>, String)>, String> {
        let mut routes = Vec::with_capacity(self.entries.len());
        for (key, file) in self.entries() {
            let path = if key.contains("://") {
                // An absolute-URL key still needs a path to be requestable.
                match url_path(key) {
                    Some(path) => path,
                    None => continue,
                }
            } else {
                key.to_string()
            };
            let bytes = std::fs::read(file).map_err(|error| {
                format!("resources: cannot read {}: {error}", file.display())
            })?;
            routes.push((path, bytes, media_type_for(file)));
        }
        Ok(routes)
    }
}

fn collect(root: &Path, directory: &Path, out: &mut BTreeMap<String, PathBuf>) -> Result<(), String> {
    let entries = std::fs::read_dir(directory)
        .map_err(|error| format!("resources: cannot list {}: {error}", directory.display()))?;
    let mut paths: Vec<PathBuf> = Vec::new();
    for entry in entries {
        let entry = entry.map_err(|error| {
            format!("resources: cannot list {}: {error}", directory.display())
        })?;
        paths.push(entry.path());
    }
    paths.sort();
    for path in paths {
        if path.is_dir() {
            collect(root, &path, out)?;
            continue;
        }
        if !path.is_file() {
            continue;
        }
        let relative = path.strip_prefix(root).unwrap_or(&path);
        let key = format!("/{}", relative.to_string_lossy().replace('\\', "/"));
        out.insert(key, path);
    }
    Ok(())
}

/// The path part of a URL, or `None` when the string is not a URL.
fn url_path(url: &str) -> Option<String> {
    let rest = match url.find("://") {
        Some(index) => {
            let after = &url[index + 3..];
            match after.find('/') {
                Some(slash) => &after[slash..],
                None => "/",
            }
        }
        None => {
            if url.starts_with('/') {
                url
            } else {
                return None;
            }
        }
    };
    let path = rest.split(['?', '#']).next().unwrap_or(rest);
    Some(percent_decode(path))
}

/// Percent-decode a URL path, leaving anything invalid as it is.
fn percent_decode(path: &str) -> String {
    let bytes = path.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut index = 0;
    while index < bytes.len() {
        if bytes[index] == b'%' && index + 2 < bytes.len() {
            let hex = std::str::from_utf8(&bytes[index + 1..index + 3]).ok();
            if let Some(value) = hex.and_then(|hex| u8::from_str_radix(hex, 16).ok()) {
                out.push(value);
                index += 3;
                continue;
            }
        }
        out.push(bytes[index]);
        index += 1;
    }
    String::from_utf8_lossy(&out).into_owned()
}

/// Media type for a file, by extension.
pub fn media_type_for(path: &Path) -> String {
    let extension = path
        .extension()
        .map(|value| value.to_string_lossy().to_ascii_lowercase())
        .unwrap_or_default();
    let media = match extension.as_str() {
        "png" => "image/png",
        "jpg" | "jpeg" => "image/jpeg",
        "gif" => "image/gif",
        "webp" => "image/webp",
        "svg" => "image/svg+xml",
        "css" => "text/css",
        "html" | "htm" => "text/html",
        "txt" | "tsv" => "text/plain",
        "woff2" => "font/woff2",
        "woff" => "font/woff",
        "ttf" => "font/ttf",
        "otf" => "font/otf",
        _ => "application/octet-stream",
    };
    media.to_string()
}

/// Decode an inline `data:` URI.
///
/// Only base64 payloads are accepted; a percent-encoded payload is reported as
/// undecodable instead of being guessed at. Both parts come from the document,
/// so this never fetches anything.
pub fn decode_data_url(url: &str) -> Result<(Vec<u8>, String), String> {
    let rest = url
        .strip_prefix("data:")
        .or_else(|| url.strip_prefix("DATA:"))
        .ok_or_else(|| "not a data: URI".to_string())?;
    let (meta, payload) = rest
        .split_once(',')
        .ok_or_else(|| "data: URI has no comma".to_string())?;
    let is_base64 = meta
        .split(';')
        .any(|part| part.eq_ignore_ascii_case("base64"));
    if !is_base64 {
        return Err("data: URI is not base64-encoded".to_string());
    }
    let media = meta
        .split(';')
        .next()
        .filter(|value| !value.is_empty())
        .unwrap_or("text/plain")
        .to_ascii_lowercase();
    let decoded = base64::engine::general_purpose::STANDARD
        .decode(payload.trim())
        .or_else(|_| base64::engine::general_purpose::STANDARD_NO_PAD.decode(payload.trim()))
        .map_err(|error| format!("data: URI payload is not base64: {error}"))?;
    Ok((decoded, media))
}

/// Replace the origin token in a generated document.
pub fn substitute_origin(html: &str, origin: &str) -> String {
    html.replace(ORIGIN_TOKEN, origin)
}

/// Whether a document still carries the origin token.
pub fn has_origin_token(html: &str) -> bool {
    html.contains(ORIGIN_TOKEN)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn scratch(name: &str) -> PathBuf {
        let path = std::env::temp_dir().join(format!(
            "mailrail-renderer-poc-resources-{}-{name}",
            std::process::id()
        ));
        std::fs::create_dir_all(&path).expect("scratch directory is creatable");
        path
    }

    #[test]
    fn a_directory_map_keys_files_by_path() {
        let root = scratch("dir-map");
        std::fs::create_dir_all(root.join("img")).expect("nested directory");
        std::fs::write(root.join("document.html"), b"<html></html>").expect("document");
        std::fs::write(root.join("img/logo.png"), b"png").expect("image");
        let map = ResourceMap::from_directory(&root).expect("map loads");
        let logo = root.join("img/logo.png");

        assert_eq!(map.len(), 2);
        assert_eq!(map.lookup("http://127.0.0.1:8787/img/logo.png"), Some(logo.as_path()));
        assert_eq!(
            map.lookup("https://example.invalid/img/logo.png"),
            Some(logo.as_path()),
            "lookup is by path, so any origin finds the same bytes"
        );
        assert_eq!(map.lookup("http://127.0.0.1:8787/img/missing.png"), None);
        let _ = std::fs::remove_dir_all(&root);
    }

    #[test]
    fn a_mapping_file_resolves_remote_urls_and_reports_errors() {
        let root = scratch("map-file");
        std::fs::write(root.join("logo.png"), b"png").expect("image");
        let map_path = root.join("map.tsv");
        std::fs::write(
            &map_path,
            "# a comment\nhttps://cdn.example.invalid/logo.png\tlogo.png\n/img/list.png\tlogo.png\n",
        )
        .expect("map file");
        let map = ResourceMap::from_file(&map_path).expect("map loads");
        let logo = root.join("logo.png");

        assert_eq!(map.len(), 2);
        assert_eq!(
            map.lookup("https://cdn.example.invalid/logo.png"),
            Some(logo.as_path()),
            "an absolute-URL key matches its own URL"
        );
        assert_eq!(
            map.lookup("https://cdn.example.invalid/img/list.png"),
            Some(logo.as_path()),
            "the path key matches any origin"
        );
        assert_eq!(map.lookup("https://cdn.example.invalid/other.png"), None);
        let (bytes, media) = map
            .read("https://cdn.example.invalid/logo.png")
            .expect("readable")
            .expect("present");
        assert_eq!(bytes, b"png");
        assert_eq!(media, "image/png");

        std::fs::write(&map_path, "logo.png\tlogo.png\n").expect("map file");
        let error = ResourceMap::from_file(&map_path).unwrap_err();
        assert!(error.contains("must start with '/'"), "{error}");

        std::fs::write(&map_path, "/gone.png\tgone.png\n").expect("map file");
        let error = ResourceMap::from_file(&map_path).unwrap_err();
        assert!(error.contains("is not a file"), "{error}");

        let _ = std::fs::remove_dir_all(&root);
    }

    #[test]
    fn a_data_uri_is_decoded_from_the_document() {
        let (bytes, media) = decode_data_url("data:image/png;base64,aGVsbG8=").expect("decodes");
        assert_eq!(bytes, b"hello");
        assert_eq!(media, "image/png");

        let error = decode_data_url("data:image/gif,hello").unwrap_err();
        assert!(error.contains("not base64"), "{error}");
        let error = decode_data_url("data:image/png;base64,!!!").unwrap_err();
        assert!(error.contains("not base64"), "{error}");
    }

    #[test]
    fn the_origin_token_is_substituted_not_fetched() {
        let html = format!("<img src=\"{ORIGIN_TOKEN}/img/logo.png\">");
        assert!(has_origin_token(&html));
        let substituted = substitute_origin(&html, "http://127.0.0.1:9000");
        assert!(!has_origin_token(&substituted));
        assert!(substituted.contains("http://127.0.0.1:9000/img/logo.png"));
    }
}
