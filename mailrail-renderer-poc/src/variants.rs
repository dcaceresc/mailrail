//! The four comparison variants, generated from the corpus document.
//!
//! The corpus document is not hand-edited for each variant: this module derives
//! all four from one source file, so the only difference between them is the
//! policy under test.
//!
//! | Variant | What it changes |
//! | --- | --- |
//! | `blocked` | nothing: the document keeps its remote URLs, and both engines are told to block images |
//! | `local` | each remote `src` becomes `{{RESOURCE_ORIGIN}}/<path>`, a URL the local server and the resource map both answer |
//! | `placeholders` | each `<img>` becomes a Mailrail marker with the declared dimensions and the alt text (no URL is loaded at all) |
//! | `no-images` | each `<img>` is removed |
//!
//! The bytes for `local` cannot be the upstream artwork: this lab fetches
//! nothing, and the corpus document points at nine images on the public
//! internet. They are **generated stand-ins** with the declared dimensions of
//! each image, drawn deterministically from the URL, so both engines receive
//! exactly the same bytes and a box that has the size the markup declares. The
//! report states this: the `local` comparison measures box geometry, spacing and
//! painting, not the artwork of images that are not available offline.

use std::collections::BTreeMap;

use crate::markers;
use crate::render::{encode_png, Raster};
use crate::resources::ORIGIN_TOKEN;
use crate::sha256;

/// The configurations, in the order the report uses them.
pub const VARIANTS: [&str; 4] = ["blocked", "local", "placeholders", "no-images"];

/// One generated document.
#[derive(Debug, Clone)]
pub struct GeneratedDocument {
    /// `blocked`, `local`, `placeholders` or `no-images`.
    pub variant: &'static str,
    /// File contents, written as `fixtures/variants/<stem>.<variant>.html`.
    pub document: String,
    /// The stand-ins this variant needs, when it needs any.
    pub standins: Vec<StandIn>,
    /// The mapping file contents, when the variant uses local resources.
    pub mapping: Option<String>,
}

/// One generated image and where it lives.
#[derive(Debug, Clone)]
pub struct StandIn {
    /// Resource key, also the path the local server answers on: `/img/x.png`.
    pub key: String,
    /// Path inside the resources directory: `<stem>/img/x.png`.
    pub file: String,
    /// PNG bytes.
    pub png: Vec<u8>,
    /// Declared width, or the documented fallback.
    pub width: u32,
    /// Declared height, or the documented fallback.
    pub height: u32,
    /// The URL the corpus document used.
    pub source_url: String,
    /// Whether a dimension came from the markup or from the fallback.
    pub dimensions: &'static str,
}

/// The variant a name refers to, if it is one of the four.
pub fn variant(name: &str) -> Option<&'static str> {
    VARIANTS
        .iter()
        .copied()
        .find(|candidate| *candidate == name)
}

/// Derive the four documents from `source`.
///
/// `stem` names the fixture the resources belong to (`newsletter`), so the
/// generated files all carry the same identity.
pub fn generate(source: &str, stem: &str) -> Vec<GeneratedDocument> {
    let tags = markers::image_tags(source);
    let standins = standins_for(&tags, stem);

    // (a) Remote images blocked: the document is the corpus document.
    let blocked = source.to_string();

    // (b) The original images available locally: each remote URL becomes a URL
    // the local server answers, and the bytes come from the stand-ins.
    let local = rewrite_sources(source, &tags);

    // (c) Placeholders with the declared dimensions: the marker policy itself.
    let placeholders = markers::apply(source, &|_src: &str| false).html;

    // (d) No images at all.
    let no_images = remove_images(source, &tags);

    let mapping = mapping_for(&standins);

    vec![
        GeneratedDocument {
            variant: "blocked",
            document: blocked,
            standins: Vec::new(),
            mapping: None,
        },
        GeneratedDocument {
            variant: "local",
            document: local,
            standins: standins.clone(),
            mapping: Some(mapping),
        },
        GeneratedDocument {
            variant: "placeholders",
            document: placeholders,
            standins: Vec::new(),
            mapping: None,
        },
        GeneratedDocument {
            variant: "no-images",
            document: no_images,
            standins: Vec::new(),
            mapping: None,
        },
    ]
}

/// The resource path a URL maps to: after `images/` when it is there, else the
/// last segment, always under `/img/`.
pub fn resource_path(url: &str) -> Option<String> {
    let path = url_path(url);
    let tail = match path.find("images/") {
        Some(index) => &path[index + "images/".len()..],
        None => path.rsplit('/').next()?,
    };
    let tail = tail.trim_start_matches('/');
    if tail.is_empty() {
        return None;
    }
    Some(format!("/img/{tail}"))
}

fn url_path(url: &str) -> String {
    match url.find("://") {
        Some(index) => {
            let after = &url[index + 3..];
            match after.find('/') {
                Some(slash) => after[slash..].to_string(),
                None => "/".to_string(),
            }
        }
        None => url.to_string(),
    }
}

/// Replace each image URL with the local one, keeping the rest of the tag.
fn rewrite_sources(source: &str, tags: &[markers::ImageTag]) -> String {
    let mut out = source.to_string();
    // Back to front, so an earlier replacement cannot move a later span.
    for tag in tags.iter().rev() {
        let Some(path) = resource_path(&tag.src) else {
            continue;
        };
        let raw = &source[tag.start..tag.end];
        if !raw.contains(&tag.src) {
            continue;
        }
        let replaced = raw.replace(
            &tag.src,
            &format!("{ORIGIN_TOKEN}{path}"),
        );
        out.replace_range(tag.start..tag.end, &replaced);
    }
    out
}

/// Remove every `<img>` from the document.
fn remove_images(source: &str, tags: &[markers::ImageTag]) -> String {
    let mut out = source.to_string();
    for tag in tags.iter().rev() {
        out.replace_range(tag.start..tag.end, "");
    }
    out
}

/// Stand-ins for every distinct image URL, at the declared dimensions.
fn standins_for(tags: &[markers::ImageTag], stem: &str) -> Vec<StandIn> {
    let mut seen: BTreeMap<String, StandIn> = BTreeMap::new();
    for tag in tags {
        let Some(key) = resource_path(&tag.src) else {
            continue;
        };
        if seen.contains_key(&key) {
            continue;
        }
        let (width, height, dimensions) = match (tag.width, tag.height) {
            (Some(width), Some(height)) => (width, height, "declared-both"),
            // The intrinsic ratio of an image that is not available offline is
            // exactly what is unknown. A width-only declaration gets a 2:1
            // stand-in, recorded as a fallback so no reader mistakes it for the
            // original ratio.
            (Some(width), None) => (width, (width / 2).max(1), "declared-width-fallback-height"),
            (None, Some(height)) => (height, height, "declared-height-fallback-width"),
            (None, None) => (88, 44, "no-declared-size-fallback"),
        };
        let file = format!("{stem}{key}");
        seen.insert(
            key.clone(),
            StandIn {
                key,
                file,
                png: draw(width, height, &tag.src),
                width,
                height,
                source_url: tag.src.clone(),
                dimensions,
            },
        );
    }
    seen.into_values().collect()
}

/// A deterministic stand-in: a solid colour from the URL, a border, and a
/// darker band across the bottom quarter, so a scaled or clipped box is visible
/// in the raster.
fn draw(width: u32, height: u32, url: &str) -> Vec<u8> {
    let seed = seed_of(url);
    let (red, green, blue) = (60 + seed % 150, 60 + (seed / 7) % 150, 60 + (seed / 13) % 150);
    let border: [u8; 4] = [(red / 3) as u8, (green / 3) as u8, (blue / 3) as u8, 255];
    let fill: [u8; 4] = [red as u8, green as u8, blue as u8, 255];
    let band: [u8; 4] = [
        ((red + 200) % 256) as u8,
        ((green + 200) % 256) as u8,
        ((blue + 200) % 256) as u8,
        255,
    ];

    let mut rgba = Vec::with_capacity((width * height * 4) as usize);
    for y in 0..height {
        for x in 0..width {
            let edge = x == 0 || y == 0 || x + 1 == width || y + 1 == height;
            let pixel = if edge {
                border
            } else if y * 4 >= height * 3 {
                band
            } else {
                fill
            };
            rgba.extend_from_slice(&pixel);
        }
    }
    let raster = Raster {
        width,
        height,
        rgba,
    };
    encode_png(&raster).unwrap_or_default()
}

fn seed_of(url: &str) -> u32 {
    // FNV-1a over the URL: deterministic, and different per image.
    let mut hash: u32 = 0x811c9dc5;
    for byte in url.as_bytes() {
        hash ^= u32::from(*byte);
        hash = hash.wrapping_mul(0x0100_0193);
    }
    hash
}

/// The mapping file: resource path TAB file, relative to the mapping file.
fn mapping_for(standins: &[StandIn]) -> String {
    let mut out = String::from(
        "# Generated by `render-poc variants`; do not edit by hand.\n\
         # <resource path>\t<local file, relative to this file>\n",
    );
    for standin in standins {
        out.push_str(&format!("{}\t{}\n", standin.key, standin.file));
    }
    out
}

/// The digest of a generated document, for the manifest.
pub fn digest(document: &str) -> String {
    sha256::hex(document.as_bytes())
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::sha256;

    fn source() -> String {
        std::fs::read_to_string(
            std::path::Path::new(env!("CARGO_MANIFEST_DIR")).join("fixtures/newsletter.html"),
        )
        .expect("the corpus fixture is readable")
    }

    #[test]
    fn four_documents_are_derived_from_one_source() {
        let source = source();
        let generated = generate(&source, "newsletter");
        let names: Vec<&str> = generated.iter().map(|item| item.variant).collect();
        assert_eq!(names, vec!["blocked", "local", "placeholders", "no-images"]);

        let blocked = &generated[0];
        assert_eq!(blocked.document, source, "the blocked variant is the corpus file");

        let local = &generated[1];
        assert!(local.document.contains(&format!("{ORIGIN_TOKEN}/img/logo-black.png")));
        assert!(
            !local.document.contains("src=\"https://"),
            "no image is fetched from the internet in the local variant"
        );
        assert!(
            local.document.contains("href=\"https://"),
            "links keep their href: they are never fetched"
        );
        assert!(local.mapping.as_deref().unwrap().contains("/img/list-item.png"));

        let placeholders = &generated[2];
        assert!(!placeholders.document.contains("<img"));
        assert!(placeholders.document.contains("mailrail-blocked-image"));
        assert!(placeholders.document.contains("width:50px;height:50px"));

        let no_images = &generated[3];
        assert!(!no_images.document.contains("<img"));
        assert!(no_images.document.contains("Get this responsive email template"));
    }

    #[test]
    fn eight_standins_cover_nine_references_at_declared_sizes() {
        let generated = generate(&source(), "newsletter");
        let standins = &generated[1].standins;
        assert_eq!(standins.len(), 8, "list-item.png is referenced twice");

        let logo = standins
            .iter()
            .find(|standin| standin.key == "/img/logo-black.png")
            .expect("the logo is generated");
        assert_eq!((logo.width, logo.height), (100, 30));
        assert_eq!(logo.dimensions, "declared-both");
        assert_eq!(&logo.png[..8], b"\x89PNG\r\n\x1a\n");

        let hero = standins
            .iter()
            .find(|standin| standin.key == "/img/hero-wide.png")
            .expect("the hero is generated");
        assert_eq!(hero.width, 560);
        assert_eq!(hero.dimensions, "declared-width-fallback-height");

        let tracker = standins
            .iter()
            .find(|standin| standin.key == "/img/tracker.png")
            .expect("the tracker is generated");
        assert_eq!((tracker.width, tracker.height), (1, 1));
    }

    #[test]
    fn generation_is_deterministic() {
        let source = source();
        let first = generate(&source, "newsletter");
        let second = generate(&source, "newsletter");
        for (left, right) in first.iter().zip(second.iter()) {
            assert_eq!(left.document, right.document);
            assert_eq!(digest(&left.document), digest(&right.document));
            let left_pngs: Vec<&Vec<u8>> = left.standins.iter().map(|s| &s.png).collect();
            let right_pngs: Vec<&Vec<u8>> = right.standins.iter().map(|s| &s.png).collect();
            assert_eq!(left_pngs.len(), right_pngs.len());
            for (a, b) in left_pngs.iter().zip(right_pngs.iter()) {
                assert_eq!(sha256::hex(a), sha256::hex(b));
            }
        }
    }

    #[test]
    fn a_resource_path_keeps_the_shape_of_the_original_url() {
        assert_eq!(
            resource_path("https://raw.githubusercontent.com/konsav/email-templates/master/images/social-icons/facebook.png").as_deref(),
            Some("/img/social-icons/facebook.png")
        );
        assert_eq!(
            resource_path("https://raw.githubusercontent.com/konsav/email-templates/master/images/logo-black.png").as_deref(),
            Some("/img/logo-black.png")
        );
        assert_eq!(
            resource_path("/static/a.png").as_deref(),
            Some("/img/a.png")
        );
    }
}
