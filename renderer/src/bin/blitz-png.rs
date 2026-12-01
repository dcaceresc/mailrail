//! Probe binary: render one HTML file to a PNG with Blitz on the CPU.
//!
//! ```text
//! cargo run --bin blitz-png -- <input.html> <output.png> [width] [height]
//! cargo run --bin blitz-png -- --inspect <input.html> [width] [height]
//! ```
//!
//! The second form prints the text, link and image geometry Blitz produced,
//! without painting anything.
//!
//! No window, no display server, no GPU and no network. This binary exists to
//! answer whether Blitz can paint a real email headlessly; the product engine
//! still speaks the line-JSON protocol over stdin.

use std::ffi::OsString;
use std::path::PathBuf;

use mailrail_renderer::blitz_png::{layout, outline, render_html, write_png};

const DEFAULT_WIDTH: u32 = 525;
const DEFAULT_HEIGHT: u32 = 958;

fn main() {
    let mut args: Vec<OsString> = std::env::args_os().skip(1).collect();
    let inspect_mode = args
        .first()
        .is_some_and(|first| first == std::ffi::OsStr::new("--inspect"));
    if inspect_mode {
        args.remove(0);
        inspect(args.into_iter());
    } else {
        render(args.into_iter());
    }
}

/// `--inspect <input.html> [width] [height]`
fn inspect(mut args: impl Iterator<Item = OsString>) {
    let Some(input) = args.next() else {
        fail("usage: blitz-png --inspect <input.html> [width] [height]");
    };
    let width = number(args.next(), DEFAULT_WIDTH);
    let height = number(args.next(), DEFAULT_HEIGHT);
    let input = PathBuf::from(input);

    let document = layout(&read(&input), width, height).unwrap_or_else(|error| fail(&error));
    println!("viewport {width}x{height}");
    for entry in outline(&document) {
        println!(
            "{:<5} {:>7.1},{:<7.1} {:>6.1}x{:<6.1} {}",
            format!("{:?}", entry.kind).to_lowercase(),
            entry.x,
            entry.y,
            entry.width,
            entry.height,
            entry.detail
        );
        if let Some(state) = entry.image_state {
            println!("      image data: {state:?}");
        }
    }
}

/// `<input.html> <output.png> [width] [height]`
fn render(mut args: impl Iterator<Item = OsString>) {
    let (Some(input), Some(output)) = (args.next(), args.next()) else {
        fail("usage: blitz-png <input.html> <output.png> [width] [height]");
    };
    let width = number(args.next(), DEFAULT_WIDTH);
    let height = number(args.next(), DEFAULT_HEIGHT);
    let input = PathBuf::from(input);
    let output = PathBuf::from(output);

    let raster = render_html(&read(&input), width, height).unwrap_or_else(|error| fail(&error));
    if let Err(error) = write_png(&output, &raster) {
        fail(&error);
    }
    println!("{} {}x{}", output.display(), raster.width, raster.height);
}

fn read(path: &std::path::Path) -> String {
    std::fs::read_to_string(path).unwrap_or_else(|error| {
        fail(&format!(
            "blitz-png: cannot read {}: {error}",
            path.display()
        ))
    })
}

fn number(arg: Option<OsString>, fallback: u32) -> u32 {
    match arg {
        Some(value) => match value.to_string_lossy().parse() {
            Ok(number) if number > 0 => number,
            _ => fail(&format!("blitz-png: invalid size {:?}", value)),
        },
        None => fallback,
    }
}

fn fail(message: &str) -> ! {
    eprintln!("{message}");
    std::process::exit(1);
}
