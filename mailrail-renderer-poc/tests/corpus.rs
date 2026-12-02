//! The extended corpus: the synthetic fixtures and what each one proves.
//!
//! Every assertion goes through the public API and checks observable output.

mod common;

use common::{fixture_path, load, outline};
use mailrail_renderer_poc::fixture::FixtureKind;

#[test]
fn plain_text_message_is_rendered_without_html() {
    let fixture = load("plain-text.eml");
    assert_eq!(fixture.kind, FixtureKind::Eml);
    assert!(
        fixture.html.contains("solo texto"),
        "a text/plain body becomes the document: {}",
        fixture.html
    );
    assert!(
        fixture.html.contains("<pre"),
        "plain text is preformatted, not reflowed as HTML prose: {}",
        fixture.html
    );
    assert!(
        fixture.html.contains("acci&#243;n") || fixture.html.contains("acción"),
        "quoted-printable is decoded and the text is not lost: {}",
        fixture.html
    );
    assert!(
        fixture.html.contains("&lt;") || !fixture.html.contains("<b>"),
        "plain text cannot inject markup: {}",
        fixture.html
    );

    let outline = outline("plain-text.eml", 420, 600, 0.0);
    assert!(outline.images.is_empty(), "a text message has no image boxes");
    assert_eq!(outline.network.requests.len(), 0, "nothing was requested");
    // El ancho de línea depende de la fuente instalada, así que la frase puede
    // quedar repartida entre varias tiradas: se compara el texto concatenado.
    let body: String = outline
        .text_runs
        .iter()
        .map(|run| run.text.as_str())
        .collect::<Vec<_>>()
        .join(" ")
        .split_whitespace()
        .collect::<Vec<_>>()
        .join(" ");
    assert!(
        body.contains("correo de solo texto"),
        "the body is laid out: {body}"
    );
}

#[test]
fn base64_images_are_decoded_in_process_and_the_broken_one_is_reported() {
    let outline = outline("base64-images.html", 525, 600, 0.0);

    assert_eq!(outline.images.len(), 2);
    let good = &outline.images[0];
    assert!(good.src.starts_with("data:image/png;base64,"));
    assert!(good.available, "the embedded PNG is decoded: {good:?}");
    assert_eq!(good.media_type.as_deref(), Some("image/png"));
    assert_eq!(good.blocked_reason, None);
    assert!(good.bytes.unwrap_or(0) > 0, "the payload has bytes");

    let broken = &outline.images[1];
    assert!(!broken.available, "a payload that is not base64 is refused");
    assert_eq!(
        broken.blocked_reason.as_deref(),
        Some("image-undecodable"),
        "the reason is reported, not guessed: {broken:?}"
    );

    assert_eq!(outline.network.bytes_delivered, 0, "nothing is fetched");
    assert_eq!(
        outline.network.deliveries.len(),
        1,
        "only the valid data: URI is delivered as an image"
    );
    assert_eq!(outline.network.deliveries[0].origin, "data-uri");
}

#[test]
fn invalid_html_is_recovered_and_its_script_never_runs() {
    let outline = outline("invalid-html.html", 525, 800, 0.0);

    let all: String = outline
        .text_runs
        .iter()
        .map(|run| run.text.as_str())
        .collect::<Vec<_>>()
        .join("");
    assert!(
        all.contains("Recuperación de HTML inválido"),
        "the malformed document still produces text: {all}"
    );
    assert!(
        !outline
            .text_runs
            .iter()
            .any(|run| run.text.contains("javascript-executed-marker")),
        "the script did not run"
    );
    assert!(!outline.script.enabled);
    assert!(
        outline
            .text_runs
            .iter()
            .any(|run| run.text.contains("Celda con atributo sin comillas")),
        "recovery keeps the table content"
    );
}

#[test]
fn responsive_css_reflows_between_viewports() {
    let wide = outline("responsive-css.html", 720, 600, 0.0);
    let narrow = outline("responsive-css.html", 400, 600, 0.0);

    assert_ne!(
        wide.document.height, narrow.document.height,
        "the media queries change the layout"
    );

    let wide_columns = wide
        .text_runs
        .iter()
        .filter(|run| run.text.contains("Columna"))
        .count();
    let narrow_columns = narrow
        .text_runs
        .iter()
        .filter(|run| run.text.contains("Columna"))
        .count();
    assert_eq!(wide_columns, 2, "both column headings are laid out");

    let _ = narrow_columns;
    let wide_left = wide
        .text_runs
        .iter()
        .find(|run| run.text.contains("Columna izquierda"))
        .expect("left column heading");
    let wide_right = wide
        .text_runs
        .iter()
        .find(|run| run.text.contains("Columna derecha"))
        .expect("right column heading");
    assert!(
        (wide_left.y - wide_right.y).abs() < 1.0,
        "at 720 px the columns share a row: {} vs {}",
        wide_left.y,
        wide_right.y
    );

    // Below 480 px the media query turns each `<td class="column">` into a
    // block. Blitz then loses the content of those cells entirely: the measured
    // behaviour is pinned here so a later engine upgrade has to change it
    // deliberately. See docs/renderer/visual-fidelity.md.
    assert!(
        narrow
            .text_runs
            .iter()
            .all(|run| !run.text.contains("Columna")),
        "Blitz drops the display:block table cells at 400 px: {:?}",
        narrow.text_runs.iter().map(|run| run.text.clone()).collect::<Vec<_>>()
    );
    assert!(
        narrow
            .text_runs
            .iter()
            .any(|run| run.text.contains("documentación del diseño")),
        "the rest of the narrow layout is still laid out"
    );
}

#[test]
fn a_long_message_is_taller_than_its_viewport_and_scrolls() {
    let top = outline("long-message.html", 525, 958, 0.0);
    assert!(
        top.document.height > 3_000,
        "forty sections are a long document: {}",
        top.document.height
    );
    let far = outline("long-message.html", 525, 958, 100_000.0);
    let expected = f64::from(top.document.height) - 958.0;
    assert!(
        (far.scroll.applied - expected).abs() < 1.0,
        "the offset clamps to the document: {} vs {}",
        far.scroll.applied,
        expected
    );
    assert!(
        far.text_runs.iter().any(|run| run.text.contains("Sección 40")),
        "the last section is reachable by scrolling"
    );
}

#[test]
fn a_link_that_wraps_covers_more_than_one_line() {
    let outline = outline("multi-line-links.html", 420, 800, 0.0);

    let wrapped = outline
        .links
        .iter()
        .find(|link| link.href.contains("terminos-y-condiciones"))
        .expect("the long link is derived");
    assert!(
        wrapped.height > 40.0,
        "the link box spans several lines: {wrapped:?}"
    );
    assert!(wrapped.width > 200.0);

    // A link that wraps a *blocked* block image: the image keeps its declared
    // box, and the derived link rectangle has no height, because the image it
    // wraps has no pixels. That is the documented limitation of derived link
    // geometry, measured here rather than hidden.
    let banner = outline
        .images
        .iter()
        .find(|image| image.src.contains("banner.png"))
        .expect("the banner image keeps a box");
    // Measured, not assumed: a blocked inline image in Blitz keeps the width
    // its inline box gets and loses its height, so the declared 360x90 is *not*
    // preserved. The report states this as a finding, and Mailrail's marker
    // policy (fixtures/variants/newsletter.placeholders.html) is what keeps a
    // real box instead.
    assert_eq!((banner.width, banner.height), (376.0, 0.0));
    assert!(!banner.available, "the remote banner is blocked");
    let image_link = outline
        .links
        .iter()
        .find(|link| link.href == "https://example.invalid/banner")
        .expect("the banner link is derived");
    assert_eq!(image_link.height, 0.0, "the documented zero-height case");

    let mail = outline
        .links
        .iter()
        .find(|link| link.href == "mailto:ejemplo@example.invalid")
        .expect("the mailto link is derived");
    assert!(mail.width > 0.0);
}

#[test]
fn unicode_and_emoji_text_is_not_lost() {
    let outline = outline("unicode-emoji.html", 460, 900, 0.0);
    let all: String = outline
        .text_runs
        .iter()
        .map(|run| run.text.as_str())
        .collect::<Vec<_>>()
        .join(" ");

    for expected in ["acción", "Καλημέρα", "Доброе", "日本語", "😀", "🎉"] {
        assert!(all.contains(expected), "{expected} is missing from {all}");
    }
    // Hebrew and Arabic come back in visual order, so the logical string
    // "שלום" is not a substring of the run text: the characters are there, the
    // order is what parley shaped.
    for character in ['ש', 'ל', 'ו', 'ם', 'م', 'ر', 'ح'] {
        assert!(
            all.contains(character),
            "the character {character:?} is missing from {all}"
        );
    }
}

#[test]
fn every_new_fixture_is_labelled_synthetic_and_listed() {
    let readme = std::fs::read_to_string(
        std::path::Path::new(env!("CARGO_MANIFEST_DIR")).join("fixtures/README.md"),
    )
    .expect("the fixtures README is readable");

    for name in [
        "password-reset.html",
        "plain-text.eml",
        "base64-images.html",
        "invalid-html.html",
        "responsive-css.html",
        "long-message.html",
        "multi-line-links.html",
        "unicode-emoji.html",
    ] {
        let text = std::fs::read_to_string(fixture_path(name)).expect("fixture is readable");
        assert!(
            text.contains("SYNTHETIC FIXTURE"),
            "{name} labels itself as synthetic"
        );
        assert!(readme.contains(name), "{name} is listed in fixtures/README.md");
    }
}
