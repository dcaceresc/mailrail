//! Standalone Blitz proof of concept for Mailrail.
//!
//! The crate answers one question: can a Rust renderer produce, on the CPU, the
//! geometry a terminal UI needs within Mailrail's time and memory targets? It is
//! not imported by the Go application and no command in it touches the network.
//!
//! Module map:
//!
//! * [`fixture`] loads a `.html` file or an `.eml` message into markup plus the
//!   local `cid:` resources the message carries;
//! * [`render`] lays that out with Blitz and paints it with `anyrender_vello_cpu`;
//! * [`geometry`] reads the text, link and image boxes back as JSON;
//! * [`bench`] measures cold start, warm render and resident memory against the
//!   spec targets;
//! * [`servo`] adds Servo as a second backend: a raster through the official
//!   prebuilt `servoshell`, with time and process-tree memory measured and the
//!   geometry it cannot expose stated instead of invented.
//!
//! Two backend behaviours are worth knowing up front. Blitz writes to stdout:
//! `blitz-html` prints HTML5 parse diagnostics with `println!` in its parse
//! sink, so a document with parse errors writes `ERROR: ...` lines to stdout
//! before any caller output. The crate cannot intercept that, so `render-poc`
//! prints its JSON as the last line and the README says so. And Servo is a
//! browser engine: it runs scripts and fetches remote resources, which Blitz
//! never does, so `outline --engine servo` reports geometry as unavailable and
//! the README states the difference per engine.

pub mod bench;
pub mod compare;
pub mod fixture;
pub mod geometry;
pub mod markers;
pub mod metrics;
pub mod mime;
pub mod reference;
pub mod render;
pub mod resources;
pub mod server;
pub mod sha256;
pub mod servo;
pub mod variants;

pub use fixture::{Fixture, FixtureKind};
pub use geometry::Outline;
pub use markers::{Marker, MarkerSizing, MarkedDocument};
pub use render::{BlockedImages, RenderOptions, Raster, Scene, Size};
pub use resources::{ResourceMap, ResourceOrigin};
pub use server::Server;
