//! Servidor persistente del renderizador: un proceso, muchas solicitudes versionadas.
//!
//! El servidor tiene como máximo un hilo worker. Las lecturas ocurren en otro
//! hilo para que el timeout de inactividad pueda dispararse mientras el proceso
//! espera el siguiente frame, pero todo layout y toda pintura corren en el worker
//! en orden de solicitud. `blitz-paint` guarda los contadores de capas en estáticas
//! globales del proceso, así que pintar en paralelo no es seguro; serializarlo es
//! una regla de corrección, no una decisión de rendimiento.
//!
//! Las solicitudes llevan un `cancel_key` opcional. Cuando otra más nueva con la
//! misma clave entra en cola, la anterior recibe
//! `error.code = "cancelled"` en vez de pintarse. Eso permite al cliente
//! descartar un render obsoleto durante navegación rápida sin esperar por él.
//!

use std::collections::{BTreeMap, HashMap};
use std::fs::File;
use std::io::{BufReader, Write};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::mpsc::{self, Receiver, RecvTimeoutError, Sender};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

use serde_json::{json, Map, Value};

use crate::fixture::{self, Fixture, FixtureKind};
use crate::geometry;
use crate::protocol::{
    Frame, FrameError, FrameKind, DEFAULT_MAX_FRAME_BYTES, VERSION,
};
use crate::render::{
    self, BlockedImages, RenderOptions, Scene, Size, IMAGE_PAYLOAD_MEDIA_TYPES,
    MAX_IMAGE_PAYLOAD_BYTES,
};
use crate::resources::{ResourceMap, DEFAULT_ORIGIN};
use crate::sandbox::{self, SandboxStatus};
use crate::sha256;

/// Cada operación que acepta el servidor, en el orden que documenta el protocolo.
pub const OPERATIONS: [&str; 13] = [
    "initialize",
    "load_document",
    "render",
    "get_layout",
    "get_links",
    "get_images",
    "hit_test",
    "resize",
    "scroll",
    "load_resources",
    "release_document",
    "get_metrics",
    "shutdown",
];

const DEFAULT_WIDTH: u32 = 525;
const DEFAULT_HEIGHT: u32 = 958;
const DEFAULT_IDLE_TIMEOUT_MS: u64 = 300_000;
/// Presupuesto de bytes de imagen en una sola respuesta `get_images`. Acota el
/// trabajo y la memoria de una respuesta que, si no, podría sumar un MiB por
/// cada `<img>` del documento.
pub const MAX_IMAGE_TOTAL_BYTES: usize = 8 << 20;

/// Cómo se configura el servidor antes de leer su primer frame.
#[derive(Debug, Clone)]
pub struct ServerConfig {
    pub max_frame_bytes: usize,
    pub idle_timeout: Duration,
    pub root: PathBuf,
    pub resources: Option<ResourceMap>,
    /// El estado del confinamiento de Landlock: lo que la línea de órdenes
    /// pidió y lo que el kernel aplicó. Sin `--sandbox-root` declara el sondeo
    /// de la ABI; `initialize` lo publica en `features.sandbox`.
    pub sandbox: SandboxStatus,
}

impl Default for ServerConfig {
    fn default() -> Self {
        Self {
            max_frame_bytes: DEFAULT_MAX_FRAME_BYTES,
            idle_timeout: Duration::from_millis(DEFAULT_IDLE_TIMEOUT_MS),
            root: std::env::current_dir().unwrap_or_else(|_| PathBuf::from(".")),
            resources: None,
            sandbox: sandbox::probe_status(),
        }
    }
}

/// Contadores compartidos por lector, worker y escritor.
#[derive(Debug, Default)]
struct SharedMetrics {
    frames_in: AtomicU64,
    bytes_in: AtomicU64,
    frames_out: AtomicU64,
    bytes_out: AtomicU64,
    requests: AtomicU64,
    errors: AtomicU64,
    cancelled: AtomicU64,
}

impl SharedMetrics {
    fn bump(counter: &AtomicU64, by: u64) {
        counter.fetch_add(by, Ordering::Relaxed);
    }
}

type Latest = Arc<Mutex<HashMap<String, u64>>>;

struct Request {
    id: u64,
    op: String,
    params: Map<String, Value>,
    binary: Vec<Vec<u8>>,
    cancel_key: Option<String>,
}

enum Incoming {
    Request(Request),
    BadRequest {
        id: u64,
        code: &'static str,
        message: String,
        fatal: bool,
    },
    FrameError(FrameError),
    Closed,
}

/// Ejecuta el servidor por stdin/stdout hasta `shutdown`, EOF o timeout de inactividad.
///
/// El llamador ya debe haber movido stderr a stdout con
/// [`stdio_channel::take_protocol_stdout`]; el `File` devuelto es el canal
/// privado del protocolo.
pub fn run(config: ServerConfig, output: File) -> Result<(), String> {
    if config.max_frame_bytes == 0 {
        return Err("ipc: max frame size must be greater than zero".to_string());
    }
    let root = std::fs::canonicalize(&config.root).map_err(|error| {
        format!(
            "ipc: cannot resolve document root {}: {error}",
            config.root.display()
        )
    })?;

    let metrics = Arc::new(SharedMetrics::default());
    let latest: Latest = Arc::new(Mutex::new(HashMap::new()));
    let (sender, receiver) = mpsc::channel();
    let reader_metrics = Arc::clone(&metrics);
    let reader_latest = Arc::clone(&latest);
    let reader_max = config.max_frame_bytes;
    let reader = std::thread::Builder::new()
        .name("mailrail-ipc-reader".to_string())
        .spawn(move || {
            read_loop(reader_max, sender, reader_latest, reader_metrics);
        })
        .map_err(|error| format!("ipc: cannot start the reader thread: {error}"))?;

    let writer = Arc::new(Mutex::new(output));
    let state = State {
        root,
        resources: config.resources.unwrap_or_else(ResourceMap::empty),
        documents: BTreeMap::new(),
        next_document: 1,
        active: None,
        initialized: false,
        max_frame_bytes: config.max_frame_bytes,
        idle_timeout: config.idle_timeout,
        started: Instant::now(),
        sequence_out: 0,
        sandbox: config.sandbox,
    };
    let result = worker_loop(state, receiver, writer, metrics.clone(), latest);
    // El lector puede seguir bloqueado en stdin. El proceso termina en cuanto
    // vuelve esta función; un join anularía el timeout de inactividad.
    let _ = reader;
    result
}

fn read_loop(
    max_frame_bytes: usize,
    sender: Sender<Incoming>,
    latest: Latest,
    metrics: Arc<SharedMetrics>,
) {
    let stdin = std::io::stdin();
    let mut input = BufReader::new(stdin);
    loop {
        let frame = match Frame::read(&mut input, max_frame_bytes) {
            Ok(Some(frame)) => frame,
            Ok(None) => {
                let _ = sender.send(Incoming::Closed);
                return;
            }
            Err(error) => {
                let _ = sender.send(Incoming::FrameError(error));
                return;
            }
        };
        SharedMetrics::bump(&metrics.frames_in, 1);
        SharedMetrics::bump(&metrics.bytes_in, (frame.payload.len() + 32) as u64);

        if frame.version != VERSION {
            let _ = sender.send(Incoming::FrameError(FrameError::unsupported_version(
                frame.request_id,
                frame.version,
            )));
            return;
        }

        match frame.kind {
            FrameKind::RequestJson => {
                let request_id = frame.request_id;
                let value: Value = match serde_json::from_slice(&frame.payload) {
                    Ok(value) => value,
                    Err(error) => {
                        let _ = sender.send(Incoming::BadRequest {
                            id: frame.request_id,
                            code: "malformed_request",
                            message: format!("request is not valid JSON: {error}"),
                            fatal: false,
                        });
                        continue;
                    }
                };
                let Some(object) = value.as_object() else {
                    let _ = sender.send(Incoming::BadRequest {
                        id: frame.request_id,
                        code: "malformed_request",
                        message: "request must be a JSON object".to_string(),
                        fatal: false,
                    });
                    continue;
                };
                let Some(op) = object.get("op").and_then(Value::as_str) else {
                    let _ = sender.send(Incoming::BadRequest {
                        id: frame.request_id,
                        code: "malformed_request",
                        message: "request needs a string op".to_string(),
                        fatal: false,
                    });
                    continue;
                };
                let op = op.to_string();
                let params = object
                    .get("params")
                    .and_then(Value::as_object)
                    .cloned()
                    .unwrap_or_default();

                // Los payloads binarios de solicitud pertenecen a load_resources y
                // deben seguir a su frame JSON de inmediato, en el orden declarado.
                let expected = if op == "load_resources" {
                    match params.get("resources").and_then(Value::as_array) {
                        Some(entries) => entries.len(),
                        None => 0,
                    }
                } else {
                    0
                };
                let mut binary = Vec::with_capacity(expected);
                let mut desynchronised = false;
                for _ in 0..expected {
                    let payload = match Frame::read(&mut input, max_frame_bytes) {
                        Ok(Some(frame))
                            if frame.kind == FrameKind::RequestBinary
                                && frame.request_id == request_id =>
                        {
                            SharedMetrics::bump(&metrics.frames_in, 1);
                            SharedMetrics::bump(
                                &metrics.bytes_in,
                                (frame.payload.len() + 32) as u64,
                            );
                            if frame.version != VERSION {
                                let _ = sender.send(Incoming::FrameError(
                                    FrameError::unsupported_version(frame.request_id, frame.version),
                                ));
                                return;
                            }
                            frame.payload
                        }
                        Ok(Some(frame)) => {
                            let _ = sender.send(Incoming::BadRequest {
                                id: frame.request_id,
                                code: "malformed_request",
                                message: format!(
                                    "expected a binary request frame for {}, got {}",
                                    frame.request_id,
                                    frame.kind.as_str()
                                ),
                                fatal: true,
                            });
                            desynchronised = true;
                            Vec::new()
                        }
                        Ok(None) => {
                            let _ = sender.send(Incoming::Closed);
                            return;
                        }
                        Err(error) => {
                            let _ = sender.send(Incoming::FrameError(error));
                            return;
                        }
                    };
                    binary.push(payload);
                }
                if desynchronised {
                    return;
                }

                let cancel_key = params
                    .get("cancel_key")
                    .and_then(Value::as_str)
                    .map(str::to_string);
                if let Some(key) = &cancel_key {
                    if let Ok(mut latest) = latest.lock() {
                        latest.insert(key.clone(), request_id);
                    }
                }
                if sender
                    .send(Incoming::Request(Request {
                        id: request_id,
                        op,
                        params,
                        binary,
                        cancel_key,
                    }))
                    .is_err()
                {
                    return;
                }
            }
            FrameKind::RequestBinary => {
                let _ = sender.send(Incoming::BadRequest {
                    id: frame.request_id,
                    code: "malformed_request",
                    message: "a binary request frame must follow its JSON request".to_string(),
                    fatal: true,
                });
                return;
            }
            FrameKind::ResponseJson | FrameKind::ResponseBinary => {
                let _ = sender.send(Incoming::BadRequest {
                    id: frame.request_id,
                    code: "malformed_request",
                    message: format!(
                        "{} is a response kind, not a request",
                        frame.kind.as_str()
                    ),
                    fatal: true,
                });
                return;
            }
        }
    }
}

struct State {
    root: PathBuf,
    resources: ResourceMap,
    sandbox: SandboxStatus,
    documents: BTreeMap<u64, Scene>,
    next_document: u64,
    active: Option<u64>,
    initialized: bool,
    max_frame_bytes: usize,
    idle_timeout: Duration,
    started: Instant,
    sequence_out: u64,
}

fn worker_loop(
    mut state: State,
    receiver: Receiver<Incoming>,
    writer: Arc<Mutex<File>>,
    metrics: Arc<SharedMetrics>,
    latest: Latest,
) -> Result<(), String> {
    loop {
        let incoming = if state.idle_timeout.is_zero() {
            match receiver.recv() {
                Ok(incoming) => incoming,
                Err(_) => break,
            }
        } else {
            match receiver.recv_timeout(state.idle_timeout) {
                Ok(incoming) => incoming,
                Err(RecvTimeoutError::Timeout) => break,
                Err(RecvTimeoutError::Disconnected) => break,
            }
        };

        match incoming {
            Incoming::Closed => break,
            Incoming::FrameError(error) => {
                send_error(
                    &mut state,
                    &writer,
                    &metrics,
                    error.request_id,
                    error.code,
                    &error.message,
                )?;
                break;
            }
            Incoming::BadRequest {
                id,
                code,
                message,
                fatal,
            } => {
                send_error(&mut state, &writer, &metrics, id, code, &message)?;
                if fatal {
                    break;
                }
            }
            Incoming::Request(request) => {
                SharedMetrics::bump(&metrics.requests, 1);
                if let Some(key) = &request.cancel_key {
                    let superseded = latest
                        .lock()
                        .map(|latest| {
                            latest
                                .get(key)
                                .is_some_and(|newest| *newest != request.id)
                        })
                        .unwrap_or(false);
                    if superseded {
                        SharedMetrics::bump(&metrics.cancelled, 1);
                        send_error(
                            &mut state,
                            &writer,
                            &metrics,
                            request.id,
                            "cancelled",
                            "a newer request with the same cancel_key was queued",
                        )?;
                        continue;
                    }
                }

                let id = request.id;
                match dispatch(&mut state, request) {
                    Ok(Action::Respond(value)) => {
                        send_json(&mut state, &writer, &metrics, id, true, Some(&value), None)?;
                    }
                    Ok(Action::Binary { frames, result }) => {
                        send_binary_response(
                            &mut state,
                            &writer,
                            &metrics,
                            id,
                            frames,
                            &result,
                        )?;
                    }
                    Ok(Action::Shutdown(value)) => {
                        send_json(&mut state, &writer, &metrics, id, true, Some(&value), None)?;
                        break;
                    }
                    Err(error) => {
                        SharedMetrics::bump(&metrics.errors, 1);
                        send_error(
                            &mut state,
                            &writer,
                            &metrics,
                            id,
                            error.code,
                            &error.message,
                        )?;
                    }
                }
            }
        }
    }
    Ok(())
}

enum Action {
    Respond(Value),
    Binary { frames: Vec<Vec<u8>>, result: Value },
    Shutdown(Value),
}
#[derive(Debug)]
struct ApiError {
    code: &'static str,
    message: String,
}

impl ApiError {
    fn new(code: &'static str, message: impl Into<String>) -> Self {
        Self {
            code,
            message: message.into(),
        }
    }
}

fn dispatch(state: &mut State, request: Request) -> Result<Action, ApiError> {
    if !state.initialized && request.op != "initialize" && request.op != "shutdown" {
        return Err(ApiError::new(
            "not_initialized",
            "send initialize before other operations",
        ));
    }
    match request.op.as_str() {
        "initialize" => initialize(state, &request.params),
        "load_document" => load_document(state, &request.params),
        "render" => render(state, &request.params),
        "get_layout" => get_layout(state, &request.params),
        "get_links" => get_links(state, &request.params),
        "get_images" => get_images(state, &request.params),
        "hit_test" => hit_test(state, &request.params),
        "resize" => resize(state, &request.params),
        "scroll" => scroll(state, &request.params),
        "load_resources" => load_resources(state, &request),
        "release_document" => release_document(state, &request.params),
        "get_metrics" => get_metrics(state),
        "shutdown" => Ok(Action::Shutdown(json!({"shutdown": true}))),
        other => Err(ApiError::new(
            "unknown_operation",
            format!("unknown operation {other:?}; know: {}", OPERATIONS.join(", ")),
        )),
    }
}

fn initialize(state: &mut State, params: &Map<String, Value>) -> Result<Action, ApiError> {
    let version = params
        .get("protocol_version")
        .and_then(Value::as_u64)
        .ok_or_else(|| {
            ApiError::new(
                "malformed_request",
                "initialize needs an integer protocol_version",
            )
        })?;
    if version != u64::from(VERSION) {
        return Err(ApiError::new(
            "unsupported_version",
            format!("client speaks {version}, server speaks {VERSION}"),
        ));
    }
    state.initialized = true;
    Ok(Action::Respond(json!({
        "protocol_version": VERSION,
        "server": "mailrail-renderer-poc",
        "pid": std::process::id(),
        "operations": OPERATIONS,
        "limits": {
            "max_frame_bytes": state.max_frame_bytes,
            "max_request_bytes": state.max_frame_bytes,
            "max_response_bytes": state.max_frame_bytes,
            "default_idle_timeout_ms": DEFAULT_IDLE_TIMEOUT_MS,
            "configured_idle_timeout_ms": state.idle_timeout.as_millis() as u64,
        },
        "binary": {
            "encoding": "raw frames",
            "not_base64": true,
            "kinds": ["request-binary", "response-binary"],
        },
        "painting": "serialised on one worker thread",
        "features": {
            "document_reuse": true,
            "cancel_key": true,
            "idle_timeout": true,
            "binary_frames": true,
            "image_bytes": ["none", "viewport", "all"],
            "max_image_bytes": MAX_IMAGE_PAYLOAD_BYTES,
            "max_image_total_bytes": MAX_IMAGE_TOTAL_BYTES,
            // El confinamiento del proceso: lo que el kernel aplicó y la ABI
            // que lo hizo, para que el cliente pase --sandbox-root solo cuando
            // el renderizador lo declara y pueda distinguir «no pedido» de
            // «no disponible».
            "sandbox": state.sandbox,
        },
    })))
}

fn load_document(state: &mut State, params: &Map<String, Value>) -> Result<Action, ApiError> {
    let viewport = optional_viewport(params)?.unwrap_or(Size::new(DEFAULT_WIDTH, DEFAULT_HEIGHT));
    let offset_y = optional_offset(params)?;
    let policy = match params.get("blocked_images").and_then(Value::as_str) {
        None | Some("none") => BlockedImages::None,
        Some("markers") => BlockedImages::Markers,
        Some(other) => {
            return Err(ApiError::new(
                "invalid_params",
                format!("blocked_images must be none or markers, got {other:?}"),
            ))
        }
    };
    let fixture = fixture_from_params(&state.root, params)?;
    let resources = state.resources.clone();
    let map = (!resources.is_empty()).then_some(&resources);

    let scene = render::build_with_resources(
        &fixture,
        RenderOptions::new(viewport)
            .with_offset_y(offset_y)
            .with_blocked_images(policy),
        map,
        DEFAULT_ORIGIN,
    )
    .map_err(|message| ApiError::new("render_failed", message))?;

    let document_id = state.next_document;
    state.next_document += 1;
    state.documents.insert(document_id, scene);
    state.active = Some(document_id);

    let scene = state.documents.get(&document_id).expect("just inserted");
    Ok(Action::Respond(json!({
        "document_id": document_id,
        "fixture": fixture.path.display().to_string(),
        "fixture_kind": match fixture.kind {
            FixtureKind::Html => "html",
            FixtureKind::Eml => "eml",
        },
        "plain_text": fixture.plain_text,
        "summary": summary(scene),
        "documents_loaded": state.documents.len(),
    })))
}

fn render(state: &mut State, params: &Map<String, Value>) -> Result<Action, ApiError> {
    let document_id = resolve_document(state, params)?;
    let scene = state
        .documents
        .get_mut(&document_id)
        .ok_or_else(|| ApiError::new("document_not_found", "the document was released"))?;
    let viewport = optional_viewport(params)?.unwrap_or(scene.viewport);
    let offset_y = optional_offset(params)?;
    scene
        .relayout(viewport, offset_y)
        .map_err(|message| ApiError::new("render_failed", message))?;

    let raster = render::rasterise(scene);
    let png = render::encode_png(&raster)
        .map_err(|message| ApiError::new("render_failed", message))?;
    let sha = sha256::hex(&png);
    let result = json!({
        "document_id": document_id,
        "image": {
            "encoding": "binary-frame",
            "media_type": "image/png",
            "bytes": png.len(),
            "sha256": sha,
            "width": raster.width,
            "height": raster.height,
        },
        "summary": summary(scene),
    });
    Ok(Action::Binary { frames: vec![png], result })
}

fn get_layout(state: &mut State, params: &Map<String, Value>) -> Result<Action, ApiError> {
    let document_id = resolve_document(state, params)?;
    let viewport = optional_viewport(params)?;
    let offset_y = optional_offset(params)?;
    let scene = state
        .documents
        .get_mut(&document_id)
        .ok_or_else(|| ApiError::new("document_not_found", "the document was released"))?;
    scene
        .relayout(viewport.unwrap_or(scene.viewport), offset_y)
        .map_err(|message| ApiError::new("render_failed", message))?;
    let outline = geometry::outline(scene, scene.fixture());
    let value = serde_json::to_value(&outline)
        .map_err(|error| ApiError::new("render_failed", error.to_string()))?;
    Ok(Action::Respond(json!({
        "document_id": document_id,
        "outline": value,
    })))
}

fn get_links(state: &mut State, params: &Map<String, Value>) -> Result<Action, ApiError> {
    let document_id = resolve_document(state, params)?;
    let scene = state
        .documents
        .get(&document_id)
        .ok_or_else(|| ApiError::new("document_not_found", "the document was released"))?;
    let outline = geometry::outline(scene, scene.fixture());
    Ok(Action::Respond(json!({
        "document_id": document_id,
        "viewport": outline.viewport,
        "scroll": outline.scroll,
        "links": outline.links,
    })))
}

fn get_images(state: &mut State, params: &Map<String, Value>) -> Result<Action, ApiError> {
    let document_id = resolve_document(state, params)?;
    let selection = ImageSelection::from_params(params)?;
    let scene = state
        .documents
        .get(&document_id)
        .ok_or_else(|| ApiError::new("document_not_found", "the document was released"))?;
    let outline = geometry::outline(scene, scene.fixture());

    let mut images = Vec::with_capacity(outline.images.len());
    let mut frames: Vec<Vec<u8>> = Vec::new();
    let mut sent_bytes = 0_usize;
    let mut skipped: BTreeMap<&'static str, usize> = BTreeMap::new();
    for image in &outline.images {
        let mut value = serde_json::to_value(image)
            .map_err(|error| ApiError::new("render_failed", error.to_string()))?;
        let object = value.as_object_mut().ok_or_else(|| {
            ApiError::new("render_failed", "an image did not serialise as an object")
        })?;
        match selection.decide(image, sent_bytes) {
            ImageBytes::Send {
                bytes,
                media_type,
                width,
                height,
            } => {
                object.insert(
                    "data".to_string(),
                    json!({
                        "encoding": "binary-frame",
                        "frame": frames.len(),
                        "media_type": media_type,
                        "bytes": bytes.len(),
                        "sha256": sha256::hex(&bytes),
                        "width": width,
                        "height": height,
                    }),
                );
                object.insert("data_reason".to_string(), Value::Null);
                sent_bytes += bytes.len();
                frames.push(bytes);
            }
            ImageBytes::Skip(reason) => {
                object.insert("data".to_string(), Value::Null);
                object.insert("data_reason".to_string(), json!(reason));
                *skipped.entry(reason).or_insert(0) += 1;
            }
        }
        images.push(value);
    }

    let result = json!({
        "document_id": document_id,
        "viewport": outline.viewport,
        "images": images,
        "image_bytes": {
            "scope": selection.scope.as_str(),
            "max_image_bytes": selection.max_image_bytes,
            "max_total_bytes": selection.max_total_bytes,
            "sent": frames.len(),
            "bytes": sent_bytes,
            "skipped": skipped,
        },
        "blocked_images": outline.blocked_images,
        "network": outline.network,
    });
    Ok(Action::Binary { frames, result })
}

/// Qué imágenes pueden transportar bytes y con qué límites.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum ImageBytesScope {
    /// Ninguna: la respuesta JSON de siempre. Es el valor por defecto.
    None,
    /// Solo las disponibles dentro del viewport.
    Viewport,
    /// Todas las que tengan píxeles.
    All,
}

impl ImageBytesScope {
    fn as_str(self) -> &'static str {
        match self {
            ImageBytesScope::None => "none",
            ImageBytesScope::Viewport => "viewport",
            ImageBytesScope::All => "all",
        }
    }
}

#[derive(Debug, Clone, Copy)]
struct ImageSelection {
    scope: ImageBytesScope,
    max_image_bytes: usize,
    max_total_bytes: usize,
}

/// Lo que se hace con los bytes de una imagen.
enum ImageBytes {
    Send {
        bytes: Vec<u8>,
        media_type: String,
        width: Option<u32>,
        height: Option<u32>,
    },
    Skip(&'static str),
}

impl ImageSelection {
    /// La selección se nombra en la solicitud, nunca se adivina. Sin el campo no
    /// hay bytes, así que un cliente anterior a esta rebanada recibe exactamente
    /// la misma respuesta JSON que antes.
    fn from_params(params: &Map<String, Value>) -> Result<Self, ApiError> {
        let scope = match params.get("include_bytes") {
            None => ImageBytesScope::None,
            Some(value) => match value.as_str() {
                Some("none") => ImageBytesScope::None,
                Some("viewport") => ImageBytesScope::Viewport,
                Some("all") => ImageBytesScope::All,
                _ => {
                    return Err(ApiError::new(
                        "invalid_params",
                        "include_bytes must be none, viewport or all",
                    ))
                }
            },
        };
        let max_image_bytes = match params.get("max_image_bytes") {
            None => MAX_IMAGE_PAYLOAD_BYTES,
            Some(value) => {
                let requested = value.as_u64().filter(|value| *value > 0).ok_or_else(|| {
                    ApiError::new(
                        "invalid_params",
                        "max_image_bytes must be a positive integer",
                    )
                })?;
                // Un cliente puede pedir menos, nunca más que el límite del
                // servidor: el techo no se negocia.
                requested.min(MAX_IMAGE_PAYLOAD_BYTES as u64) as usize
            }
        };
        Ok(Self {
            scope,
            max_image_bytes,
            max_total_bytes: MAX_IMAGE_TOTAL_BYTES,
        })
    }

    fn decide(&self, image: &geometry::ImageBox, sent_bytes: usize) -> ImageBytes {
        if self.scope == ImageBytesScope::None {
            return ImageBytes::Skip("not-requested");
        }
        if !image.available {
            return ImageBytes::Skip("no-pixels");
        }
        if self.scope == ImageBytesScope::Viewport && !image.in_viewport {
            return ImageBytes::Skip("outside-viewport");
        }
        let Some(payload) = image.payload.as_ref() else {
            return ImageBytes::Skip("no-payload");
        };
        let Some(media_type) = image.media_type.as_ref() else {
            return ImageBytes::Skip("no-media-type");
        };
        let media_type = media_type.trim().to_ascii_lowercase();
        if !IMAGE_PAYLOAD_MEDIA_TYPES.contains(&media_type.as_str()) {
            return ImageBytes::Skip("unsupported-media-type");
        }
        if payload.len() > self.max_image_bytes || sent_bytes + payload.len() > self.max_total_bytes
        {
            return ImageBytes::Skip("over-budget");
        }
        let (width, height) = match png_dimensions(payload.as_slice()) {
            Some((width, height)) => (Some(width), Some(height)),
            None => (None, None),
        };
        ImageBytes::Send {
            bytes: payload.as_ref().clone(),
            media_type,
            width,
            height,
        }
    }
}

/// Dimensiones de la cabecera PNG, o `None` cuando los bytes no son un PNG con
/// IHDR. El servidor las informa para que el cliente pueda contrastarlas con su
/// propia lectura; no decodifica la imagen.
fn png_dimensions(bytes: &[u8]) -> Option<(u32, u32)> {
    const SIGNATURE: [u8; 8] = [0x89, b'P', b'N', b'G', 0x0d, 0x0a, 0x1a, 0x0a];
    if bytes.len() < 24 || bytes[0..8] != SIGNATURE || &bytes[12..16] != b"IHDR" {
        return None;
    }
    let width = u32::from_be_bytes(bytes[16..20].try_into().ok()?);
    let height = u32::from_be_bytes(bytes[20..24].try_into().ok()?);
    (width > 0 && height > 0).then_some((width, height))
}

fn hit_test(state: &mut State, params: &Map<String, Value>) -> Result<Action, ApiError> {
    let document_id = resolve_document(state, params)?;
    let x = number(params, "x")?;
    let y = number(params, "y")?;
    let scene = state
        .documents
        .get(&document_id)
        .ok_or_else(|| ApiError::new("document_not_found", "the document was released"))?;
    let outline = geometry::outline(scene, scene.fixture());
    let hit = geometry::hit_test(&outline, x, y);
    Ok(Action::Respond(json!({
        "document_id": document_id,
        "hit": hit,
    })))
}

fn resize(state: &mut State, params: &Map<String, Value>) -> Result<Action, ApiError> {
    let document_id = resolve_document(state, params)?;
    let viewport = optional_viewport(params)?
        .ok_or_else(|| ApiError::new("invalid_params", "resize needs width and height"))?;
    let offset_y = optional_offset(params)?;
    let scene = state
        .documents
        .get_mut(&document_id)
        .ok_or_else(|| ApiError::new("document_not_found", "the document was released"))?;
    scene
        .relayout(viewport, offset_y)
        .map_err(|message| ApiError::new("render_failed", message))?;
    Ok(Action::Respond(json!({
        "document_id": document_id,
        "summary": summary(scene),
    })))
}

fn scroll(state: &mut State, params: &Map<String, Value>) -> Result<Action, ApiError> {
    let document_id = resolve_document(state, params)?;
    let offset_y = optional_offset(params)?;
    let viewport = optional_viewport(params)?;
    let scene = state
        .documents
        .get_mut(&document_id)
        .ok_or_else(|| ApiError::new("document_not_found", "the document was released"))?;
    scene
        .relayout(viewport.unwrap_or(scene.viewport), offset_y)
        .map_err(|message| ApiError::new("render_failed", message))?;
    Ok(Action::Respond(json!({
        "document_id": document_id,
        "summary": summary(scene),
    })))
}

fn load_resources(state: &mut State, request: &Request) -> Result<Action, ApiError> {
    let entries = request
        .params
        .get("resources")
        .and_then(Value::as_array)
        .ok_or_else(|| {
            ApiError::new(
                "invalid_params",
                "load_resources needs a resources array",
            )
        })?;
    if entries.len() != request.binary.len() {
        return Err(ApiError::new(
            "malformed_request",
            format!(
                "declared {} resources but received {} binary frames",
                entries.len(),
                request.binary.len()
            ),
        ));
    }
    let mut loaded = 0_usize;
    for (entry, bytes) in entries.iter().zip(request.binary.iter()) {
        let object = entry.as_object().ok_or_else(|| {
            ApiError::new("invalid_params", "each resource must be an object")
        })?;
        let url = object.get("url").and_then(Value::as_str).ok_or_else(|| {
            ApiError::new("invalid_params", "each resource needs a string url")
        })?;
        let media_type = object
            .get("media_type")
            .and_then(Value::as_str)
            .unwrap_or("application/octet-stream");
        let declared = object.get("bytes").and_then(Value::as_u64);
        if let Some(declared) = declared {
            if declared as usize != bytes.len() {
                return Err(ApiError::new(
                    "invalid_params",
                    format!(
                        "resource {url:?} declared {declared} bytes, frame carried {}",
                        bytes.len()
                    ),
                ));
            }
        }
        state
            .resources
            .insert_bytes(url, bytes.clone(), media_type.to_string())
            .map_err(|message| ApiError::new("invalid_params", message))?;
        loaded += 1;
    }
    Ok(Action::Respond(json!({
        "loaded": loaded,
        "inline_resources": state.resources.inline_len(),
        "applies_to": "documents loaded after this request",
    })))
}

fn release_document(state: &mut State, params: &Map<String, Value>) -> Result<Action, ApiError> {
    let document_id = resolve_document(state, params)?;
    let released = state.documents.remove(&document_id).is_some();
    if state.active == Some(document_id) {
        state.active = None;
    }
    Ok(Action::Respond(json!({
        "document_id": document_id,
        "released": released,
        "documents_loaded": state.documents.len(),
    })))
}

fn get_metrics(state: &State) -> Result<Action, ApiError> {
    let rss = process_rss_bytes();
    Ok(Action::Respond(json!({
        "rss_bytes": rss,
        // Una sola lectura decide ambos campos: si el sistema no expone la
        // memoria, se declara la ausencia en vez de inventar una cifra.
        "rss_available": rss.is_some(),
        "pid": std::process::id(),
        "protocol_version": VERSION,
        "documents_loaded": state.documents.len(),
        "active_document": state.active,
        "uptime_ms": state.started.elapsed().as_millis() as u64,
        "max_frame_bytes": state.max_frame_bytes,
        "idle_timeout_ms": state.idle_timeout.as_millis() as u64,
        "painting": "serialised",
    })))
}

fn resolve_document(state: &State, params: &Map<String, Value>) -> Result<u64, ApiError> {
    match params.get("document_id").and_then(Value::as_u64) {
        Some(id) => Ok(id),
        None => state
            .active
            .ok_or_else(|| ApiError::new("no_document", "load_document first")),
    }
}

fn optional_viewport(params: &Map<String, Value>) -> Result<Option<Size>, ApiError> {
    let viewport = match params.get("viewport") {
        Some(value) => value.as_object().ok_or_else(|| {
            ApiError::new("invalid_params", "viewport must be an object")
        })?,
        None => {
            let width = params.get("width").and_then(Value::as_u64);
            let height = params.get("height").and_then(Value::as_u64);
            match (width, height) {
                (Some(width), Some(height)) => {
                    return Ok(Some(size_from_u64(width, height)?));
                }
                (None, None) => return Ok(None),
                _ => {
                    return Err(ApiError::new(
                        "invalid_params",
                        "width and height must be given together",
                    ))
                }
            }
        }
    };
    let width = viewport.get("width").and_then(Value::as_u64).ok_or_else(|| {
        ApiError::new("invalid_params", "viewport needs an integer width")
    })?;
    let height = viewport.get("height").and_then(Value::as_u64).ok_or_else(|| {
        ApiError::new("invalid_params", "viewport needs an integer height")
    })?;
    Ok(Some(size_from_u64(width, height)?))
}

fn size_from_u64(width: u64, height: u64) -> Result<Size, ApiError> {
    if width == 0 || height == 0 {
        return Err(ApiError::new(
            "invalid_params",
            "viewport must have a visible size",
        ));
    }
    let width = u32::try_from(width).map_err(|_| {
        ApiError::new("invalid_params", format!("width {width} does not fit in u32"))
    })?;
    let height = u32::try_from(height).map_err(|_| {
        ApiError::new("invalid_params", format!("height {height} does not fit in u32"))
    })?;
    Ok(Size::new(width, height))
}

fn optional_offset(params: &Map<String, Value>) -> Result<f64, ApiError> {
    match params.get("offset_y").or_else(|| params.get("y_scroll")) {
        None => Ok(0.0),
        Some(value) => value.as_f64().filter(|value| value.is_finite() && *value >= 0.0).ok_or_else(
            || {
                ApiError::new(
                    "invalid_params",
                    "offset_y must be a finite, non-negative number",
                )
            },
        ),
    }
}

fn number(params: &Map<String, Value>, name: &str) -> Result<f64, ApiError> {
    params
        .get(name)
        .and_then(Value::as_f64)
        .filter(|value| value.is_finite())
        .ok_or_else(|| ApiError::new("invalid_params", format!("{name} must be a finite number")))
}

fn fixture_from_params(root: &Path, params: &Map<String, Value>) -> Result<Fixture, ApiError> {
    let path = params.get("path").and_then(Value::as_str);
    let html = params.get("html").and_then(Value::as_str);
    match (path, html) {
        (Some(_), Some(_)) => Err(ApiError::new(
            "invalid_params",
            "load_document takes either path or html, not both",
        )),
        (Some(path), None) => {
            let candidate = if Path::new(path).is_absolute() {
                PathBuf::from(path)
            } else {
                root.join(path)
            };
            let canonical = std::fs::canonicalize(&candidate).map_err(|error| {
                ApiError::new(
                    "document_not_found",
                    format!("cannot read {}: {error}", candidate.display()),
                )
            })?;
            if !canonical.starts_with(root) {
                return Err(ApiError::new(
                    "forbidden_path",
                    format!(
                        "{} is outside the configured document root {}",
                        canonical.display(),
                        root.display()
                    ),
                ));
            }
            fixture::load(&canonical).map_err(|message| ApiError::new("document_not_found", message))
        }
        (None, Some(html)) => Ok(Fixture {
            path: root.join("inline.html"),
            kind: FixtureKind::Html,
            html: html.to_string(),
            resources: BTreeMap::new(),
            plain_text: false,
        }),
        (None, None) => Err(ApiError::new(
            "invalid_params",
            "load_document needs a path or html document",
        )),
    }
}

fn summary(scene: &Scene) -> Value {
    let images = scene.images.values();
    let total = scene.images.len();
    let available = images.clone().filter(|image| image.available).count();
    json!({
        "viewport": {"width": scene.viewport.width, "height": scene.viewport.height},
        "scroll": {
            "requested": scene.requested_offset_y,
            "applied": scene.scroll_y,
        },
        "document": {
            "width": scene.document_size.width,
            "height": scene.document_size.height,
        },
        "images": {
            "total": total,
            "available": available,
            "blocked": total - available,
            "markers": scene.markers.len(),
        },
    })
}

fn send_error(
    state: &mut State,
    writer: &Arc<Mutex<File>>,
    metrics: &Arc<SharedMetrics>,
    request_id: u64,
    code: &str,
    message: &str,
) -> Result<(), String> {
    let error = json!({"code": code, "message": message, "retryable": false});
    send_json(state, writer, metrics, request_id, false, None, Some(&error))
}

fn send_json(
    state: &mut State,
    writer: &Arc<Mutex<File>>,
    metrics: &Arc<SharedMetrics>,
    request_id: u64,
    ok: bool,
    result: Option<&Value>,
    error: Option<&Value>,
) -> Result<(), String> {
    let mut body = Map::new();
    body.insert("id".to_string(), json!(request_id));
    body.insert("ok".to_string(), json!(ok));
    if let Some(result) = result {
        body.insert("result".to_string(), result.clone());
    }
    if let Some(error) = error {
        body.insert("error".to_string(), error.clone());
    }
    let mut payload = serde_json::to_vec(&Value::Object(body))
        .map_err(|error| format!("ipc: cannot serialise a response: {error}"))?;
    if payload.len() > state.max_frame_bytes {
        let error = json!({
            "code": "response_too_large",
            "message": format!(
                "response is {} bytes, limit is {}",
                payload.len(),
                state.max_frame_bytes
            ),
            "retryable": false,
        });
        let fallback = json!({"id": request_id, "ok": false, "error": error});
        payload = serde_json::to_vec(&fallback)
            .map_err(|error| format!("ipc: cannot serialise an error: {error}"))?;
    }
    state.sequence_out += 1;
    let frame = Frame::json(
        FrameKind::ResponseJson,
        state.sequence_out,
        request_id,
        payload,
    );
    write_frame(state.max_frame_bytes, writer, metrics, frame)
}

fn send_binary_response(
    state: &mut State,
    writer: &Arc<Mutex<File>>,
    metrics: &Arc<SharedMetrics>,
    request_id: u64,
    frames: Vec<Vec<u8>>,
    result: &Value,
) -> Result<(), String> {
    let mut body = Map::new();
    body.insert("id".to_string(), json!(request_id));
    body.insert("ok".to_string(), json!(true));
    body.insert("result".to_string(), result.clone());
    if let Some(oversized) = frames.iter().find(|frame| frame.len() > state.max_frame_bytes) {
        let error = json!({
            "code": "response_too_large",
            "message": format!(
                "binary response is {} bytes, limit is {}",
                oversized.len(),
                state.max_frame_bytes
            ),
            "retryable": false,
        });
        return send_json(state, writer, metrics, request_id, false, None, Some(&error));
    }
    let payload = serde_json::to_vec(&Value::Object(body))
        .map_err(|error| format!("ipc: cannot serialise a response: {error}"))?;

    let mut output = writer
        .lock()
        .map_err(|_| "ipc: output channel poisoned".to_string())?;
    for binary in frames {
        state.sequence_out += 1;
        let binary_frame = Frame::binary(
            FrameKind::ResponseBinary,
            state.sequence_out,
            request_id,
            binary,
        );
        write_frame_unlocked(state.max_frame_bytes, &mut *output, metrics, binary_frame)?;
    }
    state.sequence_out += 1;
    let json_frame = Frame::json(
        FrameKind::ResponseJson,
        state.sequence_out,
        request_id,
        payload,
    );
    write_frame_unlocked(state.max_frame_bytes, &mut *output, metrics, json_frame)
}

fn write_frame(
    max_frame_bytes: usize,
    writer: &Arc<Mutex<File>>,
    metrics: &Arc<SharedMetrics>,
    frame: Frame,
) -> Result<(), String> {
    let mut output = writer
        .lock()
        .map_err(|_| "ipc: output channel poisoned".to_string())?;
    write_frame_unlocked(max_frame_bytes, &mut *output, metrics, frame)
}

fn write_frame_unlocked(
    max_frame_bytes: usize,
    output: &mut File,
    metrics: &Arc<SharedMetrics>,
    frame: Frame,
) -> Result<(), String> {
    let bytes = frame.payload.len() as u64 + 32;
    frame
        .write(output, max_frame_bytes)
        .map_err(|error| format!("ipc: cannot write a response: {error}"))?;
    SharedMetrics::bump(&metrics.frames_out, 1);
    SharedMetrics::bump(&metrics.bytes_out, bytes);
    output
        .flush()
        .map_err(|error| format!("ipc: cannot flush a response: {error}"))
}

/// Tamaño residente en bytes del propio proceso, o `None` donde el sistema no
/// lo expone. Nunca es una estimación.
pub fn process_rss_bytes() -> Option<u64> {
    #[cfg(target_os = "linux")]
    {
        let status = std::fs::read_to_string("/proc/self/status").ok()?;
        for line in status.lines() {
            if let Some(rest) = line.strip_prefix("VmRSS:") {
                let kilobytes = rest
                    .split_whitespace()
                    .next()
                    .and_then(|value| value.parse::<u64>().ok())?;
                return Some(kilobytes * 1024);
            }
        }
        None
    }
    #[cfg(windows)]
    {
        windows_rss_bytes()
    }
    #[cfg(not(any(target_os = "linux", windows)))]
    {
        None
    }
}

#[cfg(windows)]
#[repr(C)]
struct ProcessMemoryCounters {
    cb: u32,
    page_fault_count: u32,
    peak_working_set_size: usize,
    working_set_size: usize,
    quota_peak_paged_pool_usage: usize,
    quota_paged_pool_usage: usize,
    quota_peak_non_paged_pool_usage: usize,
    quota_non_paged_pool_usage: usize,
    pagefile_usage: usize,
    peak_pagefile_usage: usize,
}

/// Windows expone la memoria residente como conjunto de trabajo del proceso.
#[cfg(windows)]
fn windows_rss_bytes() -> Option<u64> {
    #[link(name = "kernel32")]
    extern "system" {
        fn GetCurrentProcess() -> isize;
        fn K32GetProcessMemoryInfo(
            process: isize,
            counters: *mut ProcessMemoryCounters,
            size: u32,
        ) -> i32;
    }
    // SAFETY: se pasa un búfer propio del tamaño declarado y el pseudo-handle
    // del proceso actual, que la llamada no libera.
    unsafe {
        let mut counters = std::mem::zeroed::<ProcessMemoryCounters>();
        counters.cb = std::mem::size_of::<ProcessMemoryCounters>() as u32;
        let ok = K32GetProcessMemoryInfo(GetCurrentProcess(), &mut counters, counters.cb);
        if ok == 0 {
            return None;
        }
        Some(counters.working_set_size as u64)
    }
}

/// Frames por operación, expuesto para que la CLI imprima el comando exacto que
/// espera.
pub fn default_config() -> ServerConfig {
    ServerConfig::default()
}

#[cfg(test)]
mod tests {
    use super::*;

    fn latest_with(entries: &[(&str, u64)]) -> Latest {
        Arc::new(Mutex::new(
            entries
                .iter()
                .map(|(key, id)| (key.to_string(), *id))
                .collect::<HashMap<_, _>>(),
        ))
    }

    fn superseded(latest: &Latest, key: &str, id: u64) -> bool {
        latest
            .lock()
            .map(|latest| latest.get(key).is_some_and(|newest| *newest != id))
            .unwrap_or(false)
    }

    #[test]
    fn a_newer_cancel_key_supersedes_an_older_queued_request() {
        let latest = latest_with(&[("viewer", 9)]);
        assert!(superseded(&latest, "viewer", 3));
        assert!(!superseded(&latest, "viewer", 9));
        assert!(!superseded(&latest, "other", 3));
    }

    #[test]
    fn the_operation_list_matches_the_dispatcher() {
        for op in OPERATIONS {
            assert!(
                matches!(
                    op,
                    "initialize"
                        | "load_document"
                        | "render"
                        | "get_layout"
                        | "get_links"
                        | "get_images"
                        | "hit_test"
                        | "resize"
                        | "scroll"
                        | "load_resources"
                        | "release_document"
                        | "get_metrics"
                        | "shutdown"
                ),
                "operation {op} has no dispatcher arm"
            );
        }
    }

    #[test]
    fn the_scope_names_the_selection_and_defaults_to_no_bytes() {
        let empty = Map::new();
        let selection = ImageSelection::from_params(&empty).expect("no params is valid");
        assert_eq!(selection.scope, ImageBytesScope::None);
        assert_eq!(selection.max_image_bytes, MAX_IMAGE_PAYLOAD_BYTES);

        let mut viewport = Map::new();
        viewport.insert("include_bytes".to_string(), json!("viewport"));
        assert_eq!(
            ImageSelection::from_params(&viewport).unwrap().scope,
            ImageBytesScope::Viewport
        );

        let mut unknown = Map::new();
        unknown.insert("include_bytes".to_string(), json!("everything"));
        let error = ImageSelection::from_params(&unknown).unwrap_err();
        assert_eq!(error.code, "invalid_params");
    }

    #[test]
    fn a_client_can_lower_the_image_cap_but_not_raise_it() {
        let mut params = Map::new();
        params.insert("include_bytes".to_string(), json!("all"));
        params.insert("max_image_bytes".to_string(), json!(64));
        assert_eq!(
            ImageSelection::from_params(&params).unwrap().max_image_bytes,
            64
        );

        params.insert("max_image_bytes".to_string(), json!(u64::MAX));
        assert_eq!(
            ImageSelection::from_params(&params).unwrap().max_image_bytes,
            MAX_IMAGE_PAYLOAD_BYTES
        );

        params.insert("max_image_bytes".to_string(), json!(0));
        assert_eq!(
            ImageSelection::from_params(&params).unwrap_err().code,
            "invalid_params"
        );
    }

    fn image_box(available: bool, in_viewport: bool, payload: Option<Vec<u8>>) -> geometry::ImageBox {
        geometry::ImageBox {
            src: "cid:logo".to_string(),
            x: 0.0,
            y: 0.0,
            width: 40.0,
            height: 20.0,
            available,
            bytes: payload.as_ref().map(Vec::len),
            media_type: payload.as_ref().map(|_| "image/png".to_string()),
            blocked_reason: None,
            in_viewport,
            payload: payload.map(std::sync::Arc::new),
        }
    }

    #[test]
    fn the_viewport_scope_leaves_off_screen_and_blocked_images_out() {
        let png = {
            let mut bytes = vec![0x89, b'P', b'N', b'G', 0x0d, 0x0a, 0x1a, 0x0a];
            bytes.extend_from_slice(&[0, 0, 0, 13]);
            bytes.extend_from_slice(b"IHDR");
            bytes.extend_from_slice(&[0, 0, 0, 7, 0, 0, 0, 5, 8, 2, 0, 0, 0]);
            bytes
        };
        let mut params = Map::new();
        params.insert("include_bytes".to_string(), json!("viewport"));
        let selection = ImageSelection::from_params(&params).unwrap();

        match selection.decide(&image_box(true, true, Some(png.clone())), 0) {
            ImageBytes::Send {
                bytes,
                media_type,
                width,
                height,
            } => {
                assert_eq!(bytes, png);
                assert_eq!(media_type, "image/png");
                assert_eq!((width, height), (Some(7), Some(5)));
            }
            ImageBytes::Skip(reason) => panic!("the image was skipped: {reason}"),
        }
        match selection.decide(&image_box(true, false, Some(png.clone())), 0) {
            ImageBytes::Skip(reason) => assert_eq!(reason, "outside-viewport"),
            ImageBytes::Send { .. } => panic!("an off-screen image carried bytes"),
        }
        match selection.decide(&image_box(false, true, None), 0) {
            ImageBytes::Skip(reason) => assert_eq!(reason, "no-pixels"),
            ImageBytes::Send { .. } => panic!("an unavailable image carried bytes"),
        }

        let mut all = Map::new();
        all.insert("include_bytes".to_string(), json!("all"));
        let selection = ImageSelection::from_params(&all).unwrap();
        assert!(matches!(
            selection.decide(&image_box(true, false, Some(png)), 0),
            ImageBytes::Send { .. }
        ));
    }

    #[test]
    fn an_image_over_the_cap_is_skipped_instead_of_truncated() {
        let mut params = Map::new();
        params.insert("include_bytes".to_string(), json!("all"));
        params.insert("max_image_bytes".to_string(), json!(8));
        let selection = ImageSelection::from_params(&params).unwrap();
        match selection.decide(&image_box(true, true, Some(vec![7; 9])), 0) {
            ImageBytes::Skip(reason) => assert_eq!(reason, "over-budget"),
            ImageBytes::Send { .. } => panic!("an oversized image was sent"),
        }
    }

    #[test]
    fn png_dimensions_come_from_the_header_and_nowhere_else() {
        let png = {
            let mut bytes = vec![0x89, b'P', b'N', b'G', 0x0d, 0x0a, 0x1a, 0x0a];
            bytes.extend_from_slice(&[0, 0, 0, 13]);
            bytes.extend_from_slice(b"IHDR");
            bytes.extend_from_slice(&[0, 0, 1, 44, 0, 0, 0, 54, 8, 2, 0, 0, 0]);
            bytes
        };
        assert_eq!(png_dimensions(&png), Some((300, 54)));
        assert_eq!(png_dimensions(b"not a png at all, not even close"), None);
        let mut broken = png.clone();
        broken[12] = b'X';
        assert_eq!(png_dimensions(&broken), None);
    }

    #[test]
    fn rss_is_a_process_measurement_where_the_system_exposes_it() {
        #[cfg(any(target_os = "linux", windows))]
        {
            let rss = process_rss_bytes().expect("this platform exposes resident memory");
            assert!(rss > 0, "a running process has resident memory");
        }
        #[cfg(not(any(target_os = "linux", windows)))]
        {
            assert_eq!(process_rss_bytes(), None);
        }
    }
}
