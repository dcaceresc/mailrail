//! Raster output: the PNG on disk is the pixels Blitz painted.

mod common;

use common::{decode_png, raster, Scratch};

#[test]
fn render_writes_a_png_of_the_requested_size() {
    let scratch = Scratch::new("render-size");
    let path = scratch.join("newsletter.png");
    let raster = raster("complex-tables.html", 320, 480);
    mailrail_renderer_poc::render::write_png(&path, &raster).expect("PNG is written");

    let bytes = std::fs::read(&path).expect("PNG exists");
    let png = decode_png(&bytes);
    assert_eq!((png.width, png.height), (320, 480));
    assert!(
        png.distinct_colors() > 4,
        "the page paints text, borders and backgrounds: {} colours",
        png.distinct_colors()
    );
}

#[test]
fn rendering_the_same_fixture_twice_is_deterministic() {
    let first = raster("newsletter.html", 400, 600);
    let second = raster("newsletter.html", 400, 600);
    assert_eq!(first.rgba, second.rgba, "no timestamps or animation run");
}

#[test]
fn scroll_offset_changes_the_pixels() {
    let _guard = common::exclusive_render();
    let fixture = common::load("complex-tables.html");
    let top = mailrail_renderer_poc::render::build(
        &fixture,
        mailrail_renderer_poc::render::RenderOptions::new(
            mailrail_renderer_poc::render::Size::new(400, 300),
        ),
    )
    .expect("lays out");
    let scrolled = mailrail_renderer_poc::render::build(
        &fixture,
        mailrail_renderer_poc::render::RenderOptions::new(
            mailrail_renderer_poc::render::Size::new(400, 300),
        )
        .with_offset_y(150.0),
    )
    .expect("lays out");

    let top = mailrail_renderer_poc::render::rasterise(&top);
    let scrolled = mailrail_renderer_poc::render::rasterise(&scrolled);
    assert_ne!(top.rgba, scrolled.rgba, "the scroll offset moves the raster");
}
