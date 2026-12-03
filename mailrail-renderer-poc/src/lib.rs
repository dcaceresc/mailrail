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
//!   geometry it cannot expose stated instead of invented;
//! * [`job`] retiene al proceso hijo en un Job Object de Windows —techo de
//!   memoria y kill-on-close— y no simula ese límite donde no existe;
//! * [`sandbox`] aplica el confinamiento de Landlock del propio proceso (solo
//!   Linux) con `--sandbox-root`, antes de leer el documento, y falla cerrado
//!   cuando el kernel no puede aplicarlo.
//!
//! Hay dos comportamientos de backend que conviene conocer de antemano. Blitz
//! escribe en stdout: el sink de parseo de `blitz-html` imprime diagnósticos
//! HTML5 con `println!`, así que un documento con errores de parseo escribe
//! líneas `ERROR: ...` en stdout antes de cualquier salida del llamador. La CLI
//! no puede interceptarlo sin cambiar su propio stdout, así que `render-poc`
//! imprime su JSON como última línea y el README lo explica. El [`ipc_server`]
//! persistente sí lo intercepta: [`stdio_channel`] duplica fd 1 antes de
//! arrancar Blitz, mueve stderr a fd 1 y los frames usan solo el descriptor
//! guardado, así que los diagnósticos y los pánicos nunca entran en el
//! protocolo. Y Servo es un motor de navegador: ejecuta scripts y descarga
//! recursos remotos, algo que Blitz nunca hace, así que `outline --engine servo`
//! informa la geometría como no disponible y el README indica la diferencia
//! por motor.

pub mod bench;
pub mod compare;
pub mod fixture;
pub mod geometry;
pub mod ipc_client;
pub mod ipc_server;
pub mod job;
pub mod markers;
pub mod metrics;
pub mod mime;
pub mod protocol;
pub mod reference;
pub mod render;
pub mod resources;
pub mod sandbox;
pub mod server;
pub mod sha256;
pub mod servo;
pub mod stdio_channel;
pub mod variants;

pub use fixture::{Fixture, FixtureKind};
pub use geometry::{HitTest, Outline};
pub use ipc_client::{ClientError, RenderResponse, RendererClient};
pub use ipc_server::ServerConfig;
pub use job::{ChildJob, JobLimits, JobReport, DEFAULT_MEMORY_LIMIT_BYTES};
pub use markers::{Marker, MarkerSizing, MarkedDocument};
pub use render::{BlockedImages, RenderOptions, Raster, Scene, Size};
pub use resources::{ResourceMap, ResourceOrigin};
pub use protocol::{Frame, FrameKind, VERSION};
pub use sandbox::SandboxStatus;
pub use server::Server;
