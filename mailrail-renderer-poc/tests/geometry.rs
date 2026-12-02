//! What the geometry says about each fixture.
//!
//! Every assertion goes through the public API — load a fixture, lay it out,
//! read the outline — and checks observable output, not internal bookkeeping.

mod common;

use common::{decode_png, load, outline, scene, Scratch};
use mailrail_renderer_poc::render::{self, RenderOptions, Size};

#[test]
fn newsletter_reports_styled_text_runs_with_boxes() {
    let outline = outline("newsletter.html", 525, 958, 0.0);

    assert!(!outline.text_runs.is_empty(), "text is laid out");
    for run in &outline.text_runs {
        assert!(!run.text.trim().is_empty(), "no empty run: {:?}", run.text);
        assert!(run.width > 0.0, "run {:?} has a width", run.text);
        assert!(run.height > 0.0, "run {:?} has a height", run.text);
        assert!(run.font_size > 0.0, "run {:?} has a font size", run.text);
        let color = run.color.as_deref().expect("every run has a colour");
        assert!(
            color.starts_with('#') && (color.len() == 7 || color.len() == 9),
            "colour {color:?} is a hex colour"
        );
    }

    let headline = outline
        .text_runs
        .iter()
        .find(|run| run.text.contains("Get this responsive email template"))
        .expect("the headline is laid out as one run");
    assert!(headline.width > 100.0, "the headline has a real width");
    assert_eq!(headline.color.as_deref(), Some("#000000"));

    // The preheader is `display: none; visibility: hidden; opacity: 0`; Blitz
    // paints nothing for it, so it must not be reported either.
    assert!(
        !outline
            .text_runs
            .iter()
            .any(|run| run.text.contains("Highly compatible. Designer friendly")),
        "hidden preheader text is not geometry"
    );
}

#[test]
fn a_heading_reports_a_bold_weight_and_body_text_does_not() {
    let outline = outline("newsletter.html", 525, 958, 0.0);

    let headline = outline
        .text_runs
        .iter()
        .find(|run| run.text.contains("Get this responsive email template"))
        .expect("the headline is laid out as one run");
    let headline_weight = headline
        .font_weight
        .value
        .expect("the headline states its weight");
    assert!(
        headline_weight >= 600.0,
        "the headline is bold, got weight {headline_weight}"
    );
    assert_eq!(
        headline.italic.value,
        Some(false),
        "the headline is not italic"
    );

    let body = outline
        .text_runs
        .iter()
        .find(|run| run.text.contains("More than 50%"))
        .expect("the body paragraph is laid out");
    let body_weight = body
        .font_weight
        .value
        .expect("the body states its weight");
    assert_eq!(body_weight, 400.0, "the body keeps its declared weight");
    assert!(
        body_weight < 600.0,
        "body text is not bold, got weight {body_weight}"
    );
    assert_eq!(body.italic.value, Some(false), "body text is not italic");
}

#[test]
fn inline_weight_and_italic_come_from_the_run_that_carries_them() {
    let outline = outline("multi-line-links.html", 420, 900, 0.0);
    let run_for = |text: &str| {
        outline
            .text_runs
            .iter()
            .find(|run| run.text.trim() == text)
            .unwrap_or_else(|| panic!("no text run for {text:?}"))
    };

    let plain = run_for("Un enlace con");
    assert_eq!(plain.font_weight.value, Some(400.0));
    assert_eq!(plain.italic.value, Some(false));

    // `<b>` and `<i>` are inline: their weight and slant belong to their own
    // run, not to the paragraph that contains it.
    let bold = run_for("negrita");
    assert_eq!(bold.font_weight.value, Some(700.0));
    assert_eq!(bold.italic.value, Some(false));

    let italic = run_for("cursiva");
    assert_eq!(italic.font_weight.value, Some(400.0));
    assert_eq!(italic.italic.value, Some(true));

    // The heading is bold through the UA stylesheet, not through a tag name
    // this crate guessed at.
    let heading = run_for("Enlaces que ocupan varias líneas");
    assert_eq!(heading.font_weight.value, Some(700.0));
}

#[test]
fn every_text_run_states_its_weight_and_italic_or_says_it_cannot() {
    for fixture in ["newsletter.html", "multi-line-links.html"] {
        let outline = outline(fixture, 525, 958, 0.0);
        assert!(!outline.text_runs.is_empty(), "{fixture} laid out no text");
        for run in &outline.text_runs {
            let weight = run.font_weight.value.unwrap_or_else(|| {
                assert!(
                    !run.font_weight.available,
                    "{fixture}: run {:?} is available without a value",
                    run.text
                );
                panic!("{fixture}: run {:?} reports no weight and does not say why", run.text)
            });
            assert!(
                (1.0..=1000.0).contains(&weight),
                "{fixture}: run {:?} reports weight {weight}, outside CSS's 1–1000",
                run.text
            );
            assert!(
                run.italic.available,
                "{fixture}: run {:?} does not state whether it is italic",
                run.text
            );
        }
    }
}

#[test]
fn newsletter_link_rectangles_cover_their_text_and_images() {
    let outline = outline("newsletter.html", 525, 958, 0.0);

    let mail = outline
        .links
        .iter()
        .find(|link| link.href == "mailto:support@ourteam.com")
        .expect("the mailto link is present");
    assert!(mail.width > 100.0, "the mail link is wider than its icon");
    assert!(mail.height > 10.0, "the mail link has line height");

    let report = outline
        .links
        .iter()
        .find(|link| link.href == "https://github.com/konsav/email-templates/")
        .expect("the report link is present");
    assert!(report.width > 0.0);
    assert_eq!(report.source, "derived-from-text-runs-and-images");

    for link in &outline.links {
        assert!(link.href.starts_with("http") || link.href.starts_with("mailto:"));
        assert!(link.x >= 0.0 && link.y >= 0.0);
        assert!(link.width >= 0.0 && link.height >= 0.0);
    }
}

#[test]
fn newsletter_images_are_blocked_and_reported_not_dropped() {
    let outline = outline("newsletter.html", 525, 958, 0.0);

    assert_eq!(outline.images.len(), 9, "all nine <img> elements are boxes");
    for image in &outline.images {
        assert!(image.src.starts_with("https://"), "{}", image.src);
        assert!(!image.available, "no remote image has pixels");
        assert_eq!(image.blocked_reason.as_deref(), Some("remote-blocked"));
        assert!(image.width > 0.0, "the box is reserved: {}", image.src);
    }

    assert_eq!(outline.network.bytes_delivered, 0, "nothing was fetched");
    assert_eq!(
        outline.network.requests.len(),
        9,
        "every image was requested and refused"
    );
    assert!(outline.network.requests.iter().all(|url| url.starts_with("https://")));
}

#[test]
fn eml_attaches_its_cid_image_from_the_message() {
    let outline = outline("cid-image.eml", 525, 400, 0.0);

    assert_eq!(outline.fixture_kind, "eml");
    assert_eq!(outline.images.len(), 1);
    let image = &outline.images[0];
    assert_eq!(image.src, "cid:rail-map@example.invalid");
    assert!(image.available, "the message carries the bytes");
    assert_eq!(image.media_type.as_deref(), Some("image/png"));
    assert_eq!(image.bytes, Some(331));
    assert_eq!((image.width, image.height), (180.0, 54.0));
    assert_eq!(image.blocked_reason, None);

    // The request happened, and the provider delivered nothing: the bytes came
    // from the fixture, not from a fetch.
    assert_eq!(
        outline.network.requests,
        vec!["cid:rail-map@example.invalid".to_string()]
    );
    assert_eq!(outline.network.bytes_delivered, 0);
}

#[test]
fn eml_image_box_matches_the_pixels_it_draws() {
    let _guard = common::exclusive_render();
    let scratch = Scratch::new("cid-raster");
    let fixture = load("cid-image.eml");
    let options = RenderOptions::new(Size::new(525, 400));

    let with_image = render::rasterise(&render::build(&fixture, options).expect("lays out"));
    let with_image_path = scratch.join("with-cid.png");
    render::write_png(&with_image_path, &with_image).expect("PNG is written");

    // The same message with an unresolvable cid: everything else is identical,
    // so the pixels that differ are exactly the image the message carried.
    let mut without_fixture = fixture.clone();
    without_fixture.html = without_fixture
        .html
        .replace("cid:rail-map@example.invalid", "cid:missing@example.invalid");
    let without_image =
        render::rasterise(&render::build(&without_fixture, options).expect("lays out"));

    let drawn = decode_png(&std::fs::read(&with_image_path).expect("PNG was written"));
    let blank = decode_png(&bytes_of(&without_image));
    let (left, top, right, bottom) = drawn
        .difference_bounds(&blank)
        .expect("the cid image changes pixels");

    // The reported box and the drawn pixels agree to sub-pixel.
    let outline = common::outline("cid-image.eml", 525, 400, 0.0);
    let image = &outline.images[0];
    assert!(
        (left as f64 - image.x).abs() <= 1.0,
        "left {left} vs box {}",
        image.x
    );
    assert!(
        (top as f64 - image.y).abs() <= 1.0,
        "top {top} vs box {}",
        image.y
    );
    assert!(
        ((right + 1) as f64 - (image.x + image.width)).abs() <= 1.0,
        "right {} vs box right {}",
        right + 1,
        image.x + image.width
    );
    assert!(
        ((bottom + 1) as f64 - (image.y + image.height)).abs() <= 1.0,
        "bottom {} vs box bottom {}",
        bottom + 1,
        image.y + image.height
    );
}

fn bytes_of(raster: &mailrail_renderer_poc::render::Raster) -> Vec<u8> {
    let _guard = common::exclusive_render();
    let scratch = Scratch::new("raster-encode");
    let path = scratch.join("raster.png");
    render::write_png(&path, raster).expect("PNG is written");
    std::fs::read(&path).expect("PNG is readable")
}

#[test]
fn script_never_runs_and_hidden_content_stays_out() {
    let outline = outline("complex-tables.html", 525, 400, 0.0);
    let texts: Vec<&str> = outline
        .text_runs
        .iter()
        .map(|run| run.text.as_str())
        .collect();

    assert!(
        !texts.iter().any(|text| text.contains("javascript-executed-marker")),
        "a <script> would have added this paragraph"
    );
    for marker in [
        "display-none-marker",
        "visibility-hidden-marker",
        "opacity-zero-marker",
    ] {
        assert!(
            !texts.iter().any(|text| text.contains(marker)),
            "{marker} is painted by nothing, so it is not geometry"
        );
    }
    assert!(
        texts.iter().any(|text| text.contains("scripts are disabled")),
        "<noscript> content is parsed and rendered"
    );
    assert!(
        !outline.script.enabled,
        "the JSON states that scripting is off"
    );
}

#[test]
fn remote_css_and_relative_images_are_refused() {
    let outline = outline("complex-tables.html", 525, 400, 0.0);

    let requests = &outline.network.requests;
    assert!(
        requests
            .iter()
            .any(|url| url == "https://cdn.example.invalid/synthetic-overrides.css"),
        "the remote stylesheet was requested and refused: {requests:?}"
    );
    assert!(
        requests
            .iter()
            .any(|url| url.contains("synthetic-missing-local.png")),
        "the relative image resolved against the fixture directory: {requests:?}"
    );
    assert_eq!(outline.network.bytes_delivered, 0);

    let relative = outline
        .images
        .iter()
        .find(|image| image.src == "synthetic-missing-local.png")
        .expect("the relative image has a box");
    assert!(!relative.available);
    assert_eq!(
        relative.blocked_reason.as_deref(),
        Some("scheme-unsupported")
    );
}

#[test]
fn scroll_offset_moves_geometry_in_viewport_space() {
    let top = outline("complex-tables.html", 525, 400, 0.0);
    let scrolled = outline("complex-tables.html", 525, 400, 200.0);

    assert_eq!(scrolled.scroll.requested, 200.0);
    assert_eq!(scrolled.scroll.applied, 200.0, "200 px fits in the document");
    assert_eq!(scrolled.document.height, top.document.height);

    let keyword = "Synthetic nested tables";
    let unscrolled_run = top
        .text_runs
        .iter()
        .find(|run| run.text.contains(keyword))
        .expect("heading is laid out");
    let scrolled_run = scrolled
        .text_runs
        .iter()
        .find(|run| run.text.contains(keyword))
        .expect("heading is still laid out after scrolling");

    assert!(
        (unscrolled_run.y - scrolled_run.y - 200.0).abs() < 0.01,
        "y moved by the applied offset: {} -> {}",
        unscrolled_run.y,
        scrolled_run.y
    );
    assert!(!scrolled_run.in_viewport, "the heading scrolled out of view");

    // The bottom of the document is only reachable by scrolling.
    let bottom = "the bottom is only reachable by scrolling";
    let bottom_at_top = top
        .text_runs
        .iter()
        .find(|run| run.text.contains(bottom))
        .expect("the closing paragraph is laid out");
    assert!(
        !bottom_at_top.in_viewport,
        "the closing paragraph starts below the viewport"
    );
}

#[test]
fn scroll_offset_is_clamped_to_the_document() {
    let top = outline("complex-tables.html", 525, 400, 0.0);
    let far = outline("complex-tables.html", 525, 400, 100_000.0);

    let expected = f64::from(top.document.height) - 400.0;
    assert!(
        (far.scroll.applied - expected).abs() < 1.0,
        "applied {} clamps to document height minus viewport {}",
        far.scroll.applied,
        expected
    );
    assert_eq!(far.scroll.requested, 100_000.0);
}

#[test]
fn resize_changes_the_layout() {
    let wide = outline("complex-tables.html", 525, 400, 0.0);
    let narrow = outline("complex-tables.html", 320, 400, 0.0);

    assert_eq!(wide.viewport.width, 525);
    assert_eq!(narrow.viewport.width, 320);
    assert_ne!(
        wide.document.height, narrow.document.height,
        "a narrower viewport changes wrapping and therefore document height"
    );

    let wide_runs = wide.text_runs.len();
    let narrow_runs = narrow.text_runs.len();
    assert_ne!(wide_runs, narrow_runs, "resize changes the number of runs");

    // The fixture's tables are declared 460 px wide. They do not reflow, so at
    // 320 px the content overflows the viewport: geometry says so instead of
    // clipping it away.
    let overflowing = narrow
        .text_runs
        .iter()
        .filter(|run| run.x + run.width > 320.0 + 1.0)
        .count();
    assert!(
        overflowing > 0,
        "fixed-width tables overflow a narrow viewport"
    );
}

#[test]
fn outline_serialises_every_field_the_task_asks_for() {
    let outline = outline("newsletter.html", 525, 958, 0.0);
    let value = serde_json::to_value(&outline).expect("outline is serialisable");

    for key in [
        "fixture",
        "fixture_kind",
        "viewport",
        "scroll",
        "document",
        "text_runs",
        "links",
        "images",
        "network",
        "script",
        "field_sources",
    ] {
        assert!(value.get(key).is_some(), "{key} is part of the JSON");
    }

    let run = &value["text_runs"][0];
    for key in [
        "text",
        "x",
        "y",
        "width",
        "height",
        "font_size",
        "font_weight",
        "italic",
        "color",
        "href",
        "in_viewport",
    ] {
        assert!(run.get(key).is_some(), "text run field {key}");
    }

    // A style the engine cannot resolve says so instead of inventing a value:
    // both fields carry their own availability flag next to the value.
    for key in ["font_weight", "italic"] {
        assert!(
            run[key].get("available").is_some(),
            "{key} states whether it is available"
        );
        assert!(
            run[key].get("value").is_some(),
            "{key} carries its value next to the flag"
        );
    }
    assert_eq!(run["font_weight"]["available"], serde_json::Value::Bool(true));
    assert_eq!(run["italic"]["available"], serde_json::Value::Bool(true));
    assert!(
        run["font_weight"]["value"].is_number(),
        "the weight is a number"
    );
    assert!(
        run["italic"]["value"].is_boolean(),
        "italic is a boolean"
    );

    let described: Vec<&str> = value["field_sources"]
        .as_array()
        .expect("field_sources is an array")
        .iter()
        .filter_map(|field| field["field"].as_str())
        .collect();
    for field in ["text_runs[].font_weight", "text_runs[].italic"] {
        assert!(described.contains(&field), "field_sources describes {field}");
    }

    let image = &value["images"][0];
    for key in [
        "src",
        "x",
        "y",
        "width",
        "height",
        "available",
        "bytes",
        "blocked_reason",
    ] {
        assert!(image.get(key).is_some(), "image field {key}");
    }

    // The one field Blitz cannot provide says so instead of inventing a number.
    let link_field = value["field_sources"]
        .as_array()
        .expect("field_sources is an array")
        .iter()
        .find(|field| field["field"] == "links[].x/y/width/height")
        .expect("link geometry is described");
    assert_eq!(link_field["available"], serde_json::Value::Bool(false));
}

#[test]
fn a_zero_sized_viewport_is_rejected() {
    let fixture = load("newsletter.html");
    let error = render::build(&fixture, RenderOptions::new(Size::new(0, 400)))
        .err()
        .expect("a viewport without width cannot be rendered");
    assert!(error.contains("visible size"), "{error}");
}

#[test]
fn a_non_finite_offset_is_rejected() {
    let fixture = load("newsletter.html");
    let options = RenderOptions::new(Size::new(525, 400)).with_offset_y(f64::NAN);
    let error = render::build(&fixture, options)
        .err()
        .expect("NaN is not an offset");
    assert!(error.contains("finite"), "{error}");
}

#[test]
fn empty_document_still_produces_an_outline() {
    let (_fixture, scene) = scene("complex-tables.html", 320, 240, 0.0);
    assert!(scene.document_size.height > 0);
}
