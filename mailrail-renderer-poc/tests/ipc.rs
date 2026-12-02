//! Pruebas de protocolo de extremo a extremo: proceso hijo, frames y Blitz reales.
//!
//! Cada prueba usa el binario compilado, así se ejercitan el aislamiento de
//! stdout, la negociación de versión, los límites y el ciclo de vida persistente
//! exactamente como los ve un llamador.

use std::io::{BufReader, Read, Write};
use std::process::{Child, ChildStdin, ChildStdout, Command, Stdio};
use std::sync::{Arc, Mutex};
use std::thread::JoinHandle;
use std::time::{Duration, Instant};

use mailrail_renderer_poc::protocol::{
    Frame, FrameKind, DEFAULT_MAX_FRAME_BYTES, MAGIC, VERSION,
};
use mailrail_renderer_poc::render::Size;
use mailrail_renderer_poc::sha256;
use mailrail_renderer_poc::{ClientError, RendererClient};
use serde_json::{json, Value};

fn binary() -> &'static str {
    env!("CARGO_BIN_EXE_render-poc")
}

fn crate_root() -> std::path::PathBuf {
    std::path::PathBuf::from(env!("CARGO_MANIFEST_DIR"))
}

struct RawSession {
    child: Child,
    stdin: ChildStdin,
    stdout: BufReader<ChildStdout>,
    stderr: Arc<Mutex<String>>,
    stderr_thread: Option<JoinHandle<()>>,
    sequence: u64,
    max_frame_bytes: usize,
}

struct RawResponse {
    value: Value,
    frames: Vec<Frame>,
}

impl RawSession {
    fn start(extra: &[&str], max_frame_bytes: usize) -> Self {
        let mut command = Command::new(binary());
        command.args([
            "ipc",
            "--stdio",
            "--root",
            crate_root().to_str().expect("crate root is UTF-8"),
            "--idle-timeout-ms",
            "10000",
            "--max-frame-bytes",
            &max_frame_bytes.to_string(),
        ]);
        command.args(extra);
        command
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());
        let mut child = command.spawn().expect("the renderer starts");
        let stdin = child.stdin.take().expect("stdin pipe");
        let stdout = child.stdout.take().expect("stdout pipe");
        let mut stderr_pipe = child.stderr.take().expect("stderr pipe");
        let stderr = Arc::new(Mutex::new(String::new()));
        let sink = Arc::clone(&stderr);
        let stderr_thread = std::thread::spawn(move || {
            let mut buffer = [0_u8; 4096];
            loop {
                match stderr_pipe.read(&mut buffer) {
                    Ok(0) | Err(_) => return,
                    Ok(read) => {
                        if let Ok(mut text) = sink.lock() {
                            text.push_str(&String::from_utf8_lossy(&buffer[..read]));
                        }
                    }
                }
            }
        });
        Self {
            child,
            stdin,
            stdout: BufReader::new(stdout),
            stderr,
            stderr_thread: Some(stderr_thread),
            sequence: 0,
            max_frame_bytes,
        }
    }

    fn send_request(&mut self, id: u64, op: &str, params: Value) {
        let body = serde_json::to_vec(&json!({"op": op, "params": params})).expect("JSON");
        self.sequence += 1;
        let frame = Frame::json(FrameKind::RequestJson, self.sequence, id, body);
        frame
            .write(&mut self.stdin, self.max_frame_bytes)
            .expect("request frame writes");
    }

    fn read_until(&mut self, id: u64) -> RawResponse {
        let mut frames = Vec::new();
        loop {
            let frame = Frame::read(&mut self.stdout, self.max_frame_bytes)
                .expect("frame parses")
                .expect("the server is still connected");
            assert_eq!(frame.version, VERSION, "server version");
            assert_eq!(frame.request_id, id, "frame belongs to the request");
            let is_json = frame.kind == FrameKind::ResponseJson;
            if is_json {
                let value: Value = serde_json::from_slice(&frame.payload)
                    .expect("a JSON response is valid JSON");
                assert_eq!(
                    value.get("id").and_then(Value::as_u64),
                    Some(id),
                    "response carries its request id"
                );
                frames.push(frame);
                return RawResponse { value, frames };
            }
            assert_eq!(frame.kind, FrameKind::ResponseBinary);
            frames.push(frame);
        }
    }

    fn call(&mut self, id: u64, op: &str, params: Value) -> RawResponse {
        self.send_request(id, op, params);
        self.read_until(id)
    }

    fn stderr_text(&mut self) -> String {
        if let Some(thread) = self.stderr_thread.take() {
            let _ = thread.join();
        }
        self.stderr.lock().map(|text| text.clone()).unwrap_or_default()
    }

    fn wait_exit(&mut self, timeout: Duration) -> Option<Duration> {
        let started = Instant::now();
        while started.elapsed() < timeout {
            match self.child.try_wait() {
                Ok(Some(_)) => return Some(started.elapsed()),
                Ok(None) => std::thread::sleep(Duration::from_millis(5)),
                Err(_) => return None,
            }
        }
        None
    }
}

impl Drop for RawSession {
    fn drop(&mut self) {
        let _ = self.child.kill();
        let _ = self.child.wait();
        if let Some(thread) = self.stderr_thread.take() {
            let _ = thread.join();
        }
    }
}

#[test]
fn parser_diagnostics_never_enter_the_protocol_channel() {
    let mut session = RawSession::start(&[], DEFAULT_MAX_FRAME_BYTES);
    let init = session.call(
        1,
        "initialize",
        json!({"protocol_version": VERSION, "client": "test"}),
    );
    assert!(init.value["ok"].as_bool().unwrap());

    let loaded = session.call(
        2,
        "load_document",
        json!({
            "path": "fixtures/parser-diagnostics.html",
            "viewport": {"width": 320, "height": 240},
        }),
    );
    assert!(loaded.value["ok"].as_bool().unwrap());
    let document_id = loaded.value["result"]["document_id"].as_u64().unwrap();

    let rendered = session.call(
        3,
        "render",
        json!({
            "document_id": document_id,
            "viewport": {"width": 320, "height": 240},
        }),
    );
    assert!(rendered.value["ok"].as_bool().unwrap());

    let binary_frame = rendered
        .frames
        .iter()
        .find(|frame| frame.kind == FrameKind::ResponseBinary)
        .expect("render sends a binary frame");
    assert!(
        binary_frame.payload.starts_with(b"\x89PNG\r\n\x1a\n"),
        "the binary frame is a PNG, not Base64 text"
    );
    assert_eq!(
        rendered.value["result"]["image"]["bytes"].as_u64(),
        Some(binary_frame.payload.len() as u64)
    );

    let shutdown = session.call(4, "shutdown", json!({}));
    assert!(shutdown.value["ok"].as_bool().unwrap());
    assert!(session.wait_exit(Duration::from_secs(5)).is_some());

    let stderr = session.stderr_text();
    assert!(
        stderr.contains("ERROR:"),
        "blitz-html diagnostics must reach stderr, saw: {stderr}"
    );

    // Cada frame JSON se parseó, el binario del render es un PNG y ningún texto
    // de diagnóstico aparece en un frame de control. Esta es la propiedad que
    // "la última línea de stdout" no podía ofrecer.
    for response in [init, loaded, rendered, shutdown] {
        for frame in response.frames {
            if frame.kind == FrameKind::ResponseJson {
                let text = String::from_utf8(frame.payload).expect("JSON is UTF-8");
                assert!(
                    !text.contains("ERROR:"),
                    "a parser diagnostic reached a JSON frame: {text}"
                );
            }
        }
    }
}

#[test]
fn a_full_session_answers_every_documented_operation() {
    let mut session = RawSession::start(&[], DEFAULT_MAX_FRAME_BYTES);
    let mut raw_frames = 0_usize;
    let mut json_frames = 0_usize;

    let init = session.call(
        1,
        "initialize",
        json!({"protocol_version": VERSION, "client": "test"}),
    );
    assert_eq!(
        init.value["result"]["protocol_version"].as_u64(),
        Some(u64::from(VERSION))
    );
    assert_eq!(
        init.value["result"]["operations"].as_array().unwrap().len(),
        13
    );
    raw_frames += init.frames.len();
    json_frames += 1;

    let loaded = session.call(
        2,
        "load_document",
        json!({
            "path": "fixtures/newsletter.html",
            "viewport": {"width": 525, "height": 958},
        }),
    );
    let document_id = loaded.value["result"]["document_id"].as_u64().unwrap();
    assert_eq!(
        loaded.value["result"]["summary"]["images"]["total"].as_u64(),
        Some(9)
    );
    raw_frames += loaded.frames.len();
    json_frames += 1;

    let rendered = session.call(
        3,
        "render",
        json!({"document_id": document_id, "viewport": {"width": 525, "height": 958}}),
    );
    assert!(rendered.value["result"]["image"]["sha256"].is_string());
    raw_frames += rendered.frames.len();
    json_frames += 1;

    let layout = session.call(
        4,
        "get_layout",
        json!({"document_id": document_id, "viewport": {"width": 525, "height": 958}}),
    );
    assert_eq!(
        layout.value["result"]["outline"]["engine"].as_str(),
        Some("blitz")
    );
    assert!(layout.value["result"]["outline"]["text_runs"]
        .as_array()
        .unwrap()
        .len()
        > 10);
    raw_frames += layout.frames.len();
    json_frames += 1;

    let images = session.call(
        5,
        "get_images",
        json!({"document_id": document_id}),
    );
    assert_eq!(
        images.value["result"]["images"].as_array().unwrap().len(),
        9
    );
    raw_frames += images.frames.len();
    json_frames += 1;

    let links = session.call(
        6,
        "get_links",
        json!({"document_id": document_id}),
    );
    assert!(!links.value["result"]["links"].as_array().unwrap().is_empty());
    raw_frames += links.frames.len();
    json_frames += 1;

    let resized = session.call(
        7,
        "resize",
        json!({"document_id": document_id, "viewport": {"width": 320, "height": 400}}),
    );
    assert_eq!(
        resized.value["result"]["summary"]["viewport"]["width"].as_u64(),
        Some(320)
    );
    raw_frames += resized.frames.len();
    json_frames += 1;

    let scrolled = session.call(
        8,
        "scroll",
        json!({"document_id": document_id, "offset_y": 200.0}),
    );
    assert_eq!(
        scrolled.value["result"]["summary"]["scroll"]["applied"].as_f64(),
        Some(200.0)
    );
    raw_frames += scrolled.frames.len();
    json_frames += 1;

    let after_scroll = session.call(
        9,
        "get_layout",
        json!({"document_id": document_id}),
    );
    let clickable = after_scroll.value["result"]["outline"]["links"]
        .as_array()
        .unwrap()
        .iter()
        .find(|link| {
            link["width"].as_f64().unwrap_or(0.0) > 0.0
                && link["height"].as_f64().unwrap_or(0.0) > 0.0
                && link["in_viewport"].as_bool().unwrap_or(false)
        })
        .expect("a clickable link is visible");
    let x = clickable["x"].as_f64().unwrap() + clickable["width"].as_f64().unwrap() / 2.0;
    let y = clickable["y"].as_f64().unwrap() + clickable["height"].as_f64().unwrap() / 2.0;
    raw_frames += after_scroll.frames.len();
    json_frames += 1;

    let hit = session.call(
        10,
        "hit_test",
        json!({"document_id": document_id, "x": x, "y": y}),
    );
    assert!(hit.value["result"]["hit"]["link"]["href"].is_string());
    raw_frames += hit.frames.len();
    json_frames += 1;

    let released = session.call(
        11,
        "release_document",
        json!({"document_id": document_id}),
    );
    assert!(released.value["result"]["released"].as_bool().unwrap());
    raw_frames += released.frames.len();
    json_frames += 1;

    let metrics = session.call(12, "get_metrics", json!({}));
    // El campo se informa siempre: ausente es un fallo del servidor, no un
    // "false" implícito.
    let available = metrics.value["result"]["rss_available"]
        .as_bool()
        .expect("rss_available is always reported");
    if available {
        assert!(metrics.value["result"]["rss_bytes"].as_u64().unwrap() > 0);
    } else {
        assert!(metrics.value["result"]["rss_bytes"].is_null());
        assert!(
            !cfg!(any(target_os = "linux", windows)),
            "these platforms expose resident memory"
        );
    }
    assert_eq!(
        metrics.value["result"]["documents_loaded"].as_u64(),
        Some(0)
    );
    raw_frames += metrics.frames.len();
    json_frames += 1;

    let shutdown = session.call(13, "shutdown", json!({}));
    assert!(shutdown.value["ok"].as_bool().unwrap());
    raw_frames += shutdown.frames.len();
    json_frames += 1;
    assert!(session.wait_exit(Duration::from_secs(5)).is_some());

    let stderr = session.stderr_text();
    assert!(
        stderr.contains("ERROR:"),
        "newsletter has a parse diagnostic; it must be on stderr"
    );
    // 13 solicitudes, una de las cuales lleva un frame binario extra.
    assert_eq!(json_frames, 13);
    assert_eq!(raw_frames, 14);
}

#[test]
fn unknown_operations_and_versions_get_structured_errors() {
    let mut session = RawSession::start(&[], DEFAULT_MAX_FRAME_BYTES);
    let wrong = session.call(1, "initialize", json!({"protocol_version": 999}));
    assert_eq!(wrong.value["ok"].as_bool(), Some(false));
    assert_eq!(
        wrong.value["error"]["code"].as_str(),
        Some("unsupported_version")
    );

    let init = session.call(2, "initialize", json!({"protocol_version": VERSION}));
    assert!(init.value["ok"].as_bool().unwrap());

    let unknown = session.call(3, "make_coffee", json!({}));
    assert_eq!(unknown.value["error"]["code"].as_str(), Some("unknown_operation"));

    let missing = session.call(4, "render", json!({}));
    assert_eq!(missing.value["error"]["code"].as_str(), Some("no_document"));

    let _ = session.call(5, "shutdown", json!({}));
}

#[test]
fn a_frame_above_the_configured_limit_is_rejected() {
    let max = 128;
    let mut session = RawSession::start(&[], max);
    let id = 7_u64;
    let declared = 4096_u32;
    let frame_length = 28 + declared;
    let mut header = [0_u8; 32];
    header[0..4].copy_from_slice(&frame_length.to_be_bytes());
    header[4..8].copy_from_slice(&MAGIC);
    header[8] = VERSION;
    header[9] = FrameKind::RequestJson as u8;
    header[20..28].copy_from_slice(&id.to_be_bytes());
    header[28..32].copy_from_slice(&declared.to_be_bytes());
    session.stdin.write_all(&header).expect("header writes");
    session.stdin.flush().expect("header flushes");

    let response = session.read_until(id);
    assert_eq!(response.value["error"]["code"].as_str(), Some("frame_too_large"));
    let response_frame = &response.frames[0];
    assert_eq!(response_frame.request_id, id);
    assert!(session.wait_exit(Duration::from_secs(5)).is_some());
}

#[test]
fn the_client_times_out_and_restarts_a_dead_process() {
    let mut client = RendererClient::new(binary()).with_root(crate_root());
    let started = Instant::now();
    let error = client
        .call("get_metrics", json!({}), Duration::from_millis(0))
        .unwrap_err();
    assert_eq!(error, ClientError::Timeout);
    println!("zero timeout returned after {:?}", started.elapsed());
    assert!(
        started.elapsed() < Duration::from_secs(2),
        "a zero timeout returns immediately"
    );

    let metrics = client
        .call("get_metrics", json!({}), Duration::from_secs(10))
        .expect("the process still answers");
    if metrics.value["rss_available"].as_bool() == Some(true) {
        assert!(metrics.value["rss_bytes"].as_u64().unwrap() > 0);
    } else {
        assert!(metrics.value["rss_bytes"].is_null());
    }
    let first_pid = client.child_id().expect("a child is running");

    client.terminate();
    assert!(client.child_id().is_none());
    let restarted = client
        .call("get_metrics", json!({}), Duration::from_secs(10))
        .expect("the next call restarts the renderer");
    let second_pid = client.child_id().expect("a new child is running");
    assert_ne!(first_pid, second_pid);
    let available = restarted.value["rss_available"]
        .as_bool()
        .expect("rss_available is always reported");
    if available {
        assert!(restarted.value["rss_bytes"].as_u64().unwrap() > 0);
    } else {
        assert!(restarted.value["rss_bytes"].is_null());
        assert!(!cfg!(any(target_os = "linux", windows)));
    }
    assert!(client.is_available());
}

fn binary_frames(response: &RawResponse) -> Vec<&Frame> {
    response
        .frames
        .iter()
        .filter(|frame| frame.kind == FrameKind::ResponseBinary)
        .collect()
}

fn load_image_fixture(session: &mut RawSession, id: u64, path: &str) -> u64 {
    let loaded = session.call(
        id,
        "load_document",
        json!({"path": path, "viewport": {"width": 525, "height": 958}}),
    );
    assert!(
        loaded.value["ok"].as_bool().unwrap(),
        "load_document: {}",
        loaded.value
    );
    loaded.value["result"]["document_id"]
        .as_u64()
        .expect("a document id")
}

#[test]
fn the_client_streams_resource_bytes_as_binary_frames() {
    let mut client = RendererClient::new(binary()).with_root(crate_root());
    let png = std::fs::read(
        crate_root().join("fixtures/resources/newsletter/img/list-item.png"),
    )
    .expect("the fixture image reads");
    let loaded = client
        .load_resources(&[(
            "/img/list-item.png".to_string(),
            "image/png".to_string(),
            png.clone(),
        )])
        .expect("binary resources load");
    assert_eq!(loaded["loaded"].as_u64(), Some(1));

    let value = client
        .call(
            "load_document",
            json!({
                "html": "<!doctype html><html><body><img src=\"http://127.0.0.1:8787/img/list-item.png\" width=\"50\" height=\"50\"></body></html>",
                "viewport": {"width": 200, "height": 200},
            }),
            Duration::from_secs(15),
        )
        .expect("the document loads");
    let document_id = value.value["document_id"].as_u64().unwrap();
    let images = client
        .call(
            "get_images",
            json!({"document_id": document_id}),
            Duration::from_secs(15),
        )
        .expect("images read back");
    let image = &images.value["images"][0];
    assert_eq!(
        image["available"].as_bool(),
        Some(true),
        "images response: {}",
        images.value
    );
    assert_eq!(image["bytes"].as_u64(), Some(png.len() as u64));
}

#[test]
fn get_images_carries_no_binary_frame_unless_the_request_asks_for_them() {
    // La forma JSON de siempre sigue siendo válida: un cliente que no nombra una
    // selección recibe cajas y ningún byte.
    let mut session = RawSession::start(&[], DEFAULT_MAX_FRAME_BYTES);
    let init = session.call(1, "initialize", json!({"protocol_version": VERSION}));
    assert!(init.value["ok"].as_bool().unwrap());
    let document_id = load_image_fixture(&mut session, 2, "fixtures/cid-image.eml");

    let images = session.call(3, "get_images", json!({"document_id": document_id}));
    assert!(binary_frames(&images).is_empty());
    let result = &images.value["result"];
    let list = result["images"].as_array().expect("an images array");
    assert!(!list.is_empty(), "the fixture carries an <img>");
    for image in list {
        // Los campos de siempre no cambian.
        assert!(image["available"].is_boolean());
        assert!(image["in_viewport"].is_boolean());
        assert!(image["x"].is_number() && image["width"].is_number());
        assert!(image["data"].is_null(), "bytes arrived without being asked for");
        assert_eq!(image["data_reason"].as_str(), Some("not-requested"));
    }
    assert_eq!(result["image_bytes"]["scope"].as_str(), Some("none"));
    assert_eq!(result["image_bytes"]["sent"].as_u64(), Some(0));
}

#[test]
fn get_images_streams_the_png_bytes_of_each_selected_image() {
    let mut session = RawSession::start(&[], DEFAULT_MAX_FRAME_BYTES);
    let init = session.call(1, "initialize", json!({"protocol_version": VERSION}));
    assert!(init.value["ok"].as_bool().unwrap());
    let document_id = load_image_fixture(&mut session, 2, "fixtures/cid-image.eml");

    let images = session.call(
        3,
        "get_images",
        json!({"document_id": document_id, "include_bytes": "all"}),
    );
    let frames = binary_frames(&images);
    assert!(
        !frames.is_empty(),
        "the fixture's embedded PNG did not travel: {}",
        images.value
    );
    let mut carrying = 0_usize;
    for image in images.value["result"]["images"].as_array().unwrap() {
        let data = &image["data"];
        if data.is_null() {
            assert!(
                image["data_reason"].as_str().is_some(),
                "an image without bytes did not say why: {image}"
            );
            continue;
        }
        carrying += 1;
        assert_eq!(data["encoding"].as_str(), Some("binary-frame"));
        assert_eq!(data["media_type"].as_str(), Some("image/png"));
        let index = data["frame"].as_u64().expect("a frame index") as usize;
        let frame = frames
            .get(index)
            .unwrap_or_else(|| panic!("frame {index} does not exist"));
        assert!(frame.payload.starts_with(b"\x89PNG\r\n\x1a\n"));
        assert_eq!(data["bytes"].as_u64(), Some(frame.payload.len() as u64));
        let expected = sha256::hex(&frame.payload);
        assert_eq!(data["sha256"].as_str(), Some(expected.as_str()));
        let width = u32::from_be_bytes(frame.payload[16..20].try_into().unwrap());
        let height = u32::from_be_bytes(frame.payload[20..24].try_into().unwrap());
        assert_eq!(data["width"].as_u64(), Some(u64::from(width)));
        assert_eq!(data["height"].as_u64(), Some(u64::from(height)));
    }
    assert_eq!(
        carrying,
        frames.len(),
        "{carrying} images declared bytes but {} frames arrived",
        frames.len()
    );
    assert!(carrying >= 1);
    assert_eq!(
        images.value["result"]["image_bytes"]["sent"].as_u64(),
        Some(carrying as u64)
    );
}

#[test]
fn get_images_refuses_bytes_above_the_requested_cap() {
    let mut session = RawSession::start(&[], DEFAULT_MAX_FRAME_BYTES);
    let init = session.call(1, "initialize", json!({"protocol_version": VERSION}));
    assert!(init.value["ok"].as_bool().unwrap());
    let document_id = load_image_fixture(&mut session, 2, "fixtures/cid-image.eml");

    let images = session.call(
        3,
        "get_images",
        json!({
            "document_id": document_id,
            "include_bytes": "all",
            "max_image_bytes": 8
        }),
    );
    assert!(binary_frames(&images).is_empty());
    for image in images.value["result"]["images"].as_array().unwrap() {
        assert!(image["data"].is_null());
        if image["available"].as_bool().unwrap() {
            assert_eq!(image["data_reason"].as_str(), Some("over-budget"));
        }
    }
    assert_eq!(
        images.value["result"]["image_bytes"]["max_image_bytes"].as_u64(),
        Some(8)
    );
}

#[test]
fn get_images_viewport_scope_never_sends_an_image_from_outside_the_viewport() {
    // La propiedad se comprueba sin depender de dónde caiga la imagen: el
    // conjunto del viewport es un subconjunto del completo, y lo que el segundo
    // envía y el primero no está marcado como fuera del viewport.
    let mut session = RawSession::start(&[], DEFAULT_MAX_FRAME_BYTES);
    let init = session.call(1, "initialize", json!({"protocol_version": VERSION}));
    assert!(init.value["ok"].as_bool().unwrap());
    let document_id = load_image_fixture(&mut session, 2, "fixtures/cid-image.eml");

    let all = session.call(
        3,
        "get_images",
        json!({"document_id": document_id, "include_bytes": "all"}),
    );
    let visible = session.call(
        4,
        "get_images",
        json!({"document_id": document_id, "include_bytes": "viewport"}),
    );
    let all_images = all.value["result"]["images"].as_array().unwrap();
    let visible_images = visible.value["result"]["images"].as_array().unwrap();
    assert_eq!(all_images.len(), visible_images.len());
    let mut outside = 0_usize;
    for (complete, in_viewport) in all_images.iter().zip(visible_images.iter()) {
        if in_viewport["data"].is_null() {
            if complete["data"].is_null() {
                continue;
            }
            assert!(!in_viewport["in_viewport"].as_bool().unwrap());
            assert_eq!(in_viewport["data_reason"].as_str(), Some("outside-viewport"));
            outside += 1;
            continue;
        }
        assert!(in_viewport["in_viewport"].as_bool().unwrap());
    }
    println!(
        "viewport scope kept {} of {} images with bytes, {outside} reported outside the viewport",
        binary_frames(&visible).len(),
        binary_frames(&all).len()
    );
}

#[test]
fn get_images_rejects_an_unknown_selection() {
    let mut session = RawSession::start(&[], DEFAULT_MAX_FRAME_BYTES);
    let init = session.call(1, "initialize", json!({"protocol_version": VERSION}));
    assert!(init.value["ok"].as_bool().unwrap());
    let document_id = load_image_fixture(&mut session, 2, "fixtures/cid-image.eml");

    let refused = session.call(
        3,
        "get_images",
        json!({"document_id": document_id, "include_bytes": "everything"}),
    );
    assert_eq!(refused.value["ok"].as_bool(), Some(false));
    assert_eq!(refused.value["error"]["code"].as_str(), Some("invalid_params"));
    assert!(binary_frames(&refused).is_empty());
}

#[test]
fn idle_timeout_exits_without_a_shutdown_request() {
    // El último --idle-timeout-ms gana; 250 ms reemplaza el valor por defecto
    // que también pasa el helper.
    let mut session = RawSession::start(&["--idle-timeout-ms", "250"], DEFAULT_MAX_FRAME_BYTES);
    let init = session.call(1, "initialize", json!({"protocol_version": VERSION}));
    assert!(init.value["ok"].as_bool().unwrap());
    let started = Instant::now();
    let observed = session.wait_exit(Duration::from_secs(5));
    let elapsed = observed.expect("the server exits on idle");
    assert_eq!(session.child.try_wait().unwrap().is_some(), true);
    println!("idle exit after {elapsed:?} (started at {:?})", started);
    assert!(
        elapsed >= Duration::from_millis(200) && elapsed < Duration::from_secs(4),
        "idle exit took {elapsed:?} (started at {:?})",
        started
    );
}

#[test]
fn a_superseded_render_is_cancelled_while_the_worker_is_busy() {
    let mut session = RawSession::start(&[], DEFAULT_MAX_FRAME_BYTES);
    let init = session.call(1, "initialize", json!({"protocol_version": VERSION}));
    assert!(init.value["ok"].as_bool().unwrap());
    let loaded = session.call(
        2,
        "load_document",
        json!({
            "path": "fixtures/newsletter.html",
            "viewport": {"width": 525, "height": 958},
        }),
    );
    let document_id = loaded.value["result"]["document_id"].as_u64().unwrap();

    // El primer render mantiene ocupado al único worker el tiempo suficiente
    // para que el lector encole dos solicitudes nuevas con el mismo cancel_key.
    // La clave hace determinista la supersesión; no hay más suposición de tiempo
    // que "un pintado de 1800x1800 tarda más que escribir dos frames".
    session.send_request(
        3,
        "render",
        json!({
            "document_id": document_id,
            "viewport": {"width": 1800, "height": 1800},
        }),
    );
    session.send_request(
        4,
        "render",
        json!({
            "document_id": document_id,
            "viewport": {"width": 320, "height": 240},
            "cancel_key": "viewer",
        }),
    );
    session.send_request(
        5,
        "render",
        json!({
            "document_id": document_id,
            "viewport": {"width": 400, "height": 300},
            "cancel_key": "viewer",
        }),
    );

    let blocker = session.read_until(3);
    assert!(blocker.value["ok"].as_bool().unwrap());
    let cancelled_at = Instant::now();
    let cancelled = session.read_until(4);
    let cancellation_latency = cancelled_at.elapsed();
    assert_eq!(cancelled.value["error"]["code"].as_str(), Some("cancelled"));
    let winner = session.read_until(5);
    assert!(winner.value["ok"].as_bool().unwrap());
    assert_eq!(
        winner.value["result"]["summary"]["viewport"]["width"].as_u64(),
        Some(400)
    );
    println!("cancelled request answered after {cancellation_latency:?}");
    assert!(
        cancellation_latency < Duration::from_secs(2),
        "the cancelled request was answered after {cancellation_latency:?}"
    );
    let _ = session.call(6, "shutdown", json!({}));
}

#[test]
fn release_frees_the_document_and_a_reload_still_renders() {
    let mut client = RendererClient::new(binary()).with_root(crate_root());
    let viewport = Size::new(320, 400);
    let first = client
        .load_document(&crate_root().join("fixtures/newsletter.html"), viewport, 0.0)
        .expect("first load");
    let second = client
        .load_document(
            &crate_root().join("fixtures/complex-tables.html"),
            viewport,
            0.0,
        )
        .expect("second load");
    assert_ne!(first, second);

    client
        .call(
            "release_document",
            json!({"document_id": first}),
            Duration::from_secs(10),
        )
        .expect("release");
    let metrics = client
        .call("get_metrics", json!({}), Duration::from_secs(10))
        .expect("metrics");
    assert_eq!(metrics.value["documents_loaded"].as_u64(), Some(1));

    let rendered = client.render(second, viewport, 0.0).expect("render");
    assert!(rendered.png.starts_with(b"\x89PNG"));

    let error = client
        .call(
            "get_images",
            json!({"document_id": first}),
            Duration::from_secs(10),
        )
        .unwrap_err();
    assert!(matches!(error, ClientError::Api { code, .. } if code == "document_not_found"));

    let reloaded = client
        .load_document(&crate_root().join("fixtures/newsletter.html"), viewport, 0.0)
        .expect("reload after release");
    let again = client.render(reloaded, viewport, 0.0).expect("render again");
    assert!(again.png.starts_with(b"\x89PNG"));
}
