//! The generated comparison variants and the resource map they use.
//!
//! These tests are the reason `fixtures/variants/` cannot drift: they regenerate
//! every document from the corpus fixture and compare bytes.

mod common;

use std::path::{Path, PathBuf};

use mailrail_renderer_poc::render::{self, BlockedImages, RenderOptions, Size};
use mailrail_renderer_poc::resources::{self, ResourceMap};
use mailrail_renderer_poc::variants;

fn fixture(name: &str) -> PathBuf {
    Path::new(env!("CARGO_MANIFEST_DIR")).join("fixtures").join(name)
}

fn newsletter() -> String {
    std::fs::read_to_string(fixture("newsletter.html")).expect("the corpus fixture is readable")
}

#[test]
fn the_committed_variants_are_byte_identical_to_the_generator() {
    let generated = variants::generate(&newsletter(), "newsletter");
    assert_eq!(generated.len(), 4);

    for variant in &generated {
        let path = fixture(&format!("variants/newsletter.{}.html", variant.variant));
        let committed = std::fs::read_to_string(&path)
            .unwrap_or_else(|error| panic!("{} is readable: {error}", path.display()));
        assert_eq!(
            committed, variant.document,
            "{} must be regenerated with `render-poc variants`, not edited by hand",
            path.display()
        );
    }
}

#[test]
fn the_committed_resources_and_mapping_are_generated_too() {
    let generated = variants::generate(&newsletter(), "newsletter");
    let local = generated
        .iter()
        .find(|variant| variant.variant == "local")
        .expect("the local variant exists");

    let mapping_path = fixture("resources/newsletter.tsv");
    let mapping = std::fs::read_to_string(&mapping_path).expect("the mapping is readable");
    assert_eq!(Some(&mapping), local.mapping.as_ref());

    let map = ResourceMap::from_file(&mapping_path).expect("the mapping loads");
    assert_eq!(map.len(), 8, "eight distinct images, nine references");

    for standin in &local.standins {
        let path = Path::new(env!("CARGO_MANIFEST_DIR"))
            .join("fixtures/resources")
            .join(&standin.file);
        let bytes = std::fs::read(&path)
            .unwrap_or_else(|error| panic!("{} is readable: {error}", path.display()));
        assert_eq!(
            mailrail_renderer_poc::sha256::hex(&bytes),
            mailrail_renderer_poc::sha256::hex(&standin.png),
            "{} is a generated stand-in, not a hand edit",
            path.display()
        );
        assert_eq!(&bytes[..8], b"\x89PNG\r\n\x1a\n");
    }

    // The same bytes are reachable through the directory form, which is the
    // other way to supply them.
    let directory = ResourceMap::from_directory(&fixture("resources/newsletter"))
        .expect("the resources directory loads");
    for (key, _) in map.entries() {
        assert!(
            directory.lookup(key).is_some(),
            "{key} is reachable from the directory form too"
        );
    }
}

#[test]
fn the_local_variant_renders_every_image_from_a_local_map() {
    let _guard = common::exclusive_render();
    let map = ResourceMap::from_file(&fixture("resources/newsletter.tsv")).expect("map loads");
    let document = std::fs::read_to_string(fixture("variants/newsletter.local.html"))
        .expect("the local variant is readable");
    // A fixed origin: the lookup is by path, so nothing depends on a port.
    let html = resources::substitute_origin(&document, "http://127.0.0.1:8787");
    let fixture = mailrail_renderer_poc::fixture::Fixture {
        path: fixture("variants/newsletter.local.html"),
        kind: mailrail_renderer_poc::fixture::FixtureKind::Html,
        html,
        resources: Default::default(),
        plain_text: false,
    };
    let scene = render::build_with_resources(
        &fixture,
        RenderOptions::new(Size::new(525, 958)),
        Some(&map),
        resources::DEFAULT_ORIGIN,
    )
    .expect("the variant lays out");

    assert_eq!(scene.images.len(), 9, "nine image boxes");
    for image in scene.images.values() {
        assert!(
            image.available,
            "{} has bytes from the map: {image:?}",
            image.src
        );
        assert_eq!(image.block_reason, None);
        assert!(image.bytes.unwrap_or(0) > 0);
        assert_eq!(image.media_type.as_deref(), Some("image/png"));
    }
    assert_eq!(
        scene.network.bytes_delivered(),
        0,
        "nothing came from the network"
    );
    let local: usize = scene
        .network
        .deliveries()
        .iter()
        .map(|delivery| delivery.bytes)
        .sum();
    assert!(local > 1_000, "local bytes were delivered: {local}");
    assert!(scene
        .network
        .deliveries()
        .iter()
        .all(|delivery| delivery.origin == mailrail_renderer_poc::ResourceOrigin::Map));
}

#[test]
fn the_blocked_variant_is_the_corpus_document_and_keeps_nine_blocks() {
    let _guard = common::exclusive_render();
    let committed = std::fs::read_to_string(fixture("variants/newsletter.blocked.html"))
        .expect("the blocked variant is readable");
    assert_eq!(committed, newsletter());

    let loaded = mailrail_renderer_poc::fixture::load(&fixture(
        "variants/newsletter.blocked.html",
    ))
    .expect("it loads");
    let scene =
        render::build(&loaded, RenderOptions::new(Size::new(525, 958))).expect("it lays out");
    assert_eq!(scene.images.len(), 9);
    assert!(scene.images.values().all(|image| !image.available));
    assert_eq!(scene.network.bytes_delivered(), 0);
    assert_eq!(
        scene.network.deliveries().len(),
        0,
        "no local source either: the config blocks everything"
    );
}

#[test]
fn the_placeholder_variant_keeps_declared_boxes_and_the_alt_text() {
    let _guard = common::exclusive_render();
    let loaded =
        mailrail_renderer_poc::fixture::load(&fixture("variants/newsletter.placeholders.html"))
            .expect("it loads");
    let scene = render::build(&loaded, RenderOptions::new(Size::new(525, 958)))
        .expect("it lays out");

    assert!(scene.images.is_empty(), "no <img> element is left");
    assert_eq!(
        scene.network.requests().len(),
        0,
        "nothing was requested: the markers carry no URL the renderer resolves"
    );
    assert_eq!(scene.network.bytes_delivered(), 0);

    let outline = mailrail_renderer_poc::geometry::outline(&scene, &loaded);
    let texts: String = outline
        .text_runs
        .iter()
        .map(|run| run.text.as_str())
        .collect::<Vec<_>>()
        .join(" ");
    for label in [
        "Logo",
        "Please enable images",
        "Highly compatible",
        // The social icons declare a single-letter alt and a `title` that names
        // the network. The policy shows the alt, which is the author's text
        // alternative; the title stays in the tooltip.
        "F",
        "T",
        "G",
        "I",
    ] {
        assert!(texts.contains(label), "{label} is missing from {texts}");
    }
    let words: String = texts.split_whitespace().collect::<Vec<_>>().join(" ");
    assert!(
        words.contains("imagen bloqueada"),
        "an image with no alt and no title gets the documented fallback text: {texts}"
    );

    // The policy is pinned by the generator, not by this render: a document that
    // already carries markers needs no second pass.
    assert_eq!(outline.blocked_images.policy, "none");
    assert_eq!(outline.blocked_images.markers, 0);

    // A marker with both declared dimensions occupies a real box: the social
    // icons are 44x44 text boxes inside their cells, not zero-height holes.
    let icon = outline
        .text_runs
        .iter()
        .find(|run| run.text == "F")
        .expect("the Facebook marker label is a run");
    assert!(icon.width > 5.0 && icon.height > 5.0, "{icon:?}");
}

#[test]
fn the_no_images_variant_has_no_image_and_no_request() {
    let _guard = common::exclusive_render();
    let loaded = mailrail_renderer_poc::fixture::load(&fixture("variants/newsletter.no-images.html"))
        .expect("it loads");
    let scene =
        render::build(&loaded, RenderOptions::new(Size::new(525, 958))).expect("it lays out");
    assert!(scene.images.is_empty());
    assert_eq!(scene.network.requests().len(), 0);
    assert_eq!(scene.network.bytes_delivered(), 0);

    let outline = mailrail_renderer_poc::geometry::outline(&scene, &loaded);
    assert!(!outline.text_runs.is_empty(), "the text is still there");
    assert_eq!(outline.blocked_images.policy, "none");
}

#[test]
fn the_cli_renders_the_same_document_from_a_directory_or_a_mapping_file() {
    let scratch = common::Scratch::new("variants-cli");
    let binary = env!("CARGO_BIN_EXE_render-poc");
    let mut outputs = Vec::new();
    for (index, source) in ["resources/newsletter", "resources/newsletter.tsv"].iter().enumerate() {
        let path = fixture(source);
        let flag = if path.is_dir() { "--resources" } else { "--map" };
        let png = scratch.join(&format!("variant-{index}.png"));
        let output = std::process::Command::new(binary)
            .args([
                "render",
                flag,
                path.to_str().unwrap(),
                fixture("variants/newsletter.local.html").to_str().unwrap(),
                png.to_str().unwrap(),
                "525",
                "958",
            ])
            .output()
            .expect("render-poc runs");
        assert!(output.status.success(), "{:?}", output);
        let stdout = String::from_utf8_lossy(&output.stdout);
        assert!(
            stdout.contains("images_available=9"),
            "every image resolved: {stdout}"
        );
        outputs.push(std::fs::read(&png).expect("the PNG exists"));
    }
    assert_eq!(
        outputs[0], outputs[1],
        "a directory and a mapping file supply the same bytes, so the raster is identical"
    );
}

#[test]
fn markers_are_off_by_default_and_on_when_asked() {
    let _guard = common::exclusive_render();
    let loaded = common::load("newsletter.html");

    let default = render::build(&loaded, RenderOptions::new(Size::new(525, 958)))
        .expect("it lays out");
    assert_eq!(default.blocked_images, BlockedImages::None);
    assert!(default.markers.is_empty(), "the default does not mark");
    assert_eq!(default.images.len(), 9, "the default still reserves boxes");

    let marked = render::build(
        &loaded,
        RenderOptions::new(Size::new(525, 958)).with_blocked_images(BlockedImages::Markers),
    )
    .expect("it lays out");
    assert_eq!(marked.blocked_images, BlockedImages::Markers);
    assert_eq!(marked.markers.len(), 9);
    assert!(marked.images.is_empty(), "the images became markers");
    assert_eq!(marked.network.requests().len(), 0, "nothing is requested");

    // The marker policy keeps the declared width of the social icons, so the
    // social row occupies real space instead of collapsing.
    let icons: Vec<&mailrail_renderer_poc::Marker> = marked
        .markers
        .iter()
        .filter(|marker| marker.label.starts_with('F') || marker.label.starts_with('T'))
        .collect();
    assert!(!icons.is_empty());
    for marker in icons {
        assert_eq!((marker.declared_width, marker.declared_height), (Some(44), Some(44)));
    }
}
