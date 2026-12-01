//! Headless Blitz probe (odd/tasks/blitz-engine.md, T1/S1).
//!
//! These tests rasterise a real email to a pixel buffer with no window and no
//! GPU, so the only requirement is a CPU and the fonts the machine already has.

use std::collections::BTreeSet;

use mailrail_renderer::blitz_png::{layout, outline, render_html, ImageState, Kind};

fn prueba_html() -> String {
    let path =
        std::path::Path::new(env!("CARGO_MANIFEST_DIR")).join("../testdata/renderer/prueba.html");
    std::fs::read_to_string(&path).unwrap_or_else(|error| {
        panic!("cannot read {}: {error}", path.display());
    })
}

fn distinct(bitmap: &[u8]) -> BTreeSet<[u8; 4]> {
    bitmap
        .chunks_exact(4)
        .map(|pixel| [pixel[0], pixel[1], pixel[2], pixel[3]])
        .collect()
}

#[test]
fn renders_the_email_at_the_requested_size() {
    let image = render_html(&prueba_html(), 525, 958).expect("blitz must rasterise the email");
    assert_eq!(image.width, 525);
    assert_eq!(image.height, 958);
    assert_eq!(image.rgba.len(), 525 * 958 * 4);
    assert!(
        image.rgba.chunks_exact(4).all(|pixel| pixel[3] == 255),
        "the email paints an opaque background, so no pixel may stay transparent"
    );
}

#[test]
fn paints_a_non_trivial_image() {
    let image = render_html(&prueba_html(), 525, 958).expect("blitz must rasterise the email");

    let colors = distinct(&image.rgba);
    assert!(
        colors.len() > 8,
        "expected boxes and glyph antialiasing, found only {} distinct colors",
        colors.len()
    );

    // The corner is the page background (#F0F0F0); glyphs and rules are dark.
    let background = &image.rgba[..4];
    assert_eq!(
        [background[0], background[1], background[2]],
        [0xF0, 0xF0, 0xF0],
        "the email body background must reach the bitmap"
    );
    let ink = image
        .rgba
        .chunks_exact(4)
        .filter(|pixel| pixel[0] < 0x80 && pixel[1] < 0x80 && pixel[2] < 0x80)
        .count();
    assert!(
        ink > 500,
        "expected dark text and rules, found only {ink} dark pixels"
    );
}

#[test]
fn exposes_text_links_and_images_with_geometry() {
    let document = layout(&prueba_html(), 525, 958).expect("blitz must lay the email out");
    let outline = outline(&document);

    let text: Vec<&str> = outline
        .iter()
        .filter(|entry| entry.kind == Kind::Text)
        .map(|entry| entry.detail.as_str())
        .collect();
    assert!(
        text.iter()
            .any(|run| run.contains("Get this responsive email template")),
        "no headline in {text:#?}"
    );
    assert!(
        text.iter()
            .any(|run| { run.starts_with("Have a") && run.ends_with("support@ourteam.com") }),
        "link text is not part of the text runs: {text:#?}"
    );

    let links: Vec<_> = outline
        .iter()
        .filter(|entry| entry.kind == Kind::Link)
        .collect();
    let hrefs: Vec<&str> = links.iter().map(|link| link.detail.as_str()).collect();
    assert!(
        hrefs.contains(&"https://github.com/konsav/email-templates/"),
        "no logo href in {hrefs:#?}"
    );
    assert!(
        hrefs.contains(&"mailto:support@ourteam.com"),
        "no mailto href in {hrefs:#?}"
    );
    assert!(
        links
            .iter()
            .all(|link| link.width > 0.0 && link.height > 0.0),
        "every link needs a clickable box: {links:#?}"
    );
    // An `<a>` that wraps only an image carries no glyph runs, so it has no box
    // of its own: the image box below is the clickable area.
    assert!(
        links.len() < 10,
        "expected only the text links, got {links:#?}"
    );

    let images: Vec<_> = outline
        .iter()
        .filter(|entry| entry.kind == Kind::Image)
        .collect();
    assert!(
        images.iter().any(|image| image
            .detail
            .contains("raw.githubusercontent.com/konsav/email-templates")),
        "no logo image in {images:#?}"
    );
    assert!(
        images
            .iter()
            .all(|image| image.image_state == Some(ImageState::Missing)),
        "nothing may be fetched, so every image stays unresolved: {images:#?}"
    );
    // Explicit width/height attributes still reserve a box without any pixels.
    assert!(
        images
            .iter()
            .any(|image| image.width > 0.0 && image.height > 0.0),
        "an image with explicit dimensions must reserve a box: {images:#?}"
    );
}

#[test]
fn the_binary_writes_a_png_for_an_html_file() {
    let scratch = std::env::temp_dir().join(format!("mailrail-blitz-png-{}", std::process::id()));
    let output = scratch.join("prueba.png");
    let status = std::process::Command::new(env!("CARGO_BIN_EXE_blitz-png"))
        .arg(
            std::path::Path::new(env!("CARGO_MANIFEST_DIR"))
                .join("../testdata/renderer/prueba.html"),
        )
        .arg(&output)
        .arg("525")
        .arg("958")
        .status()
        .expect("the probe binary must start");
    assert!(status.success(), "blitz-png exited with {status}");

    let png = std::fs::read(&output).expect("the probe must write the PNG");
    std::fs::remove_dir_all(&scratch).expect("cleanup of the probe scratch directory");
    assert_eq!(&png[1..4], b"PNG", "output is not a PNG file");
    let width = u32::from_be_bytes(png[16..20].try_into().unwrap());
    let height = u32::from_be_bytes(png[20..24].try_into().unwrap());
    assert_eq!((width, height), (525, 958));
}
