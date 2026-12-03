//! D.10 §5.3 — el confinamiento del renderizador con Landlock (`--sandbox-root`).
//!
//! Cada prueba arranca el binario `render-poc` de verdad —un proceso hijo con
//! pid propio, al que el cliente del protocolo habla por su tubería— y observa
//! lo que el kernel hace, no una comparación de rutas de la aplicación. La
//! excepción es la CLI de `outline`, que también se ejecuta como proceso
//! separado para fijar el mensaje y el código de salida exactos.
//!
//! Ninguna prueba llama al módulo `sandbox` en su propio proceso:
//! `restrict_self` afectaría al proceso entero de pruebas y a los demás tests.

use std::io::Write;
use std::net::TcpListener;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::time::Duration;

use mailrail_renderer_poc::{ClientError, RendererClient};
use serde_json::{json, Value};

const VIEWPORT_WIDTH: u32 = 420;
const VIEWPORT_HEIGHT: u32 = 300;

fn binary() -> &'static str {
    env!("CARGO_BIN_EXE_render-poc")
}

/// Un directorio temporal del sistema que la prueba elimina al soltarse. El
/// estado de las pruebas nunca vive en el árbol de trabajo.
struct Scratch {
    path: PathBuf,
}

impl Scratch {
    fn new(name: &str) -> Self {
        let path = std::env::temp_dir().join(format!(
            "mailrail-renderer-poc-sandbox-{}-{name}",
            std::process::id()
        ));
        std::fs::create_dir_all(&path).expect("scratch directory is creatable");
        Self { path }
    }

    fn path(&self) -> &Path {
        &self.path
    }

    /// La raíz del documento: lo que la política de la aplicación (`--root`)
    /// permitiría. Está fuera del sandbox de las pruebas, que es la forma de
    /// ver al kernel decir no donde la aplicación dice sí.
    fn sandbox(&self) -> PathBuf {
        self.path.join("doc")
    }
}

impl Drop for Scratch {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.path);
    }
}

fn document(root: &Path, name: &str, body: &str) -> PathBuf {
    let path = root.join(name);
    std::fs::write(
        &path,
        format!("<!doctype html><html><body>{body}</body></html>"),
    )
    .expect("the scratch document is written");
    path
}

fn inside_document(sandbox: &Path) -> PathBuf {
    document(
        sandbox,
        "inside.html",
        r#"<p style="font-size:20px">mailrail-d10-sandbox-inside</p>"#,
    )
}

fn outside_document(scratch: &Scratch) -> PathBuf {
    document(
        scratch.path(),
        "outside.html",
        r#"<p style="font-size:20px">mailrail-d10-sandbox-outside</p>"#,
    )
}

fn sandboxed_client(scratch: &Scratch) -> RendererClient {
    RendererClient::new(binary())
        .with_root(scratch.path().to_path_buf())
        .with_sandbox_root(scratch.sandbox())
}

fn text_runs(layout: &Value) -> Vec<String> {
    layout["outline"]["text_runs"]
        .as_array()
        .expect("the outline carries text runs")
        .iter()
        .filter_map(|run| run.get("text").and_then(Value::as_str).map(String::from))
        .collect()
}

fn layout(client: &mut RendererClient, document: u64) -> Value {
    client
        .call(
            "get_layout",
            json!({"document_id": document}),
            Duration::from_secs(30),
        )
        .expect("the layout arrives")
        .value
}

/// El documento dentro de la raíz se renderiza: el confinamiento deja leer y
/// ejecutar lo que hay debajo, y el motor sigue teniendo lo que necesita para
/// maquetar (el texto sale con métricas de fuentes de verdad).
#[test]
fn the_sandboxed_renderer_renders_a_document_inside_the_root() {
    let scratch = Scratch::new("inside");
    let sandbox = scratch.sandbox();
    std::fs::create_dir_all(&sandbox).expect("the sandbox root is created");
    let document = inside_document(&sandbox);

    let mut client = sandboxed_client(&scratch);
    let id = client
        .load_document(&document, viewport(), 0.0)
        .expect("the document inside the sandbox renders");
    let text = text_runs(&layout(&mut client, id)).join(" ");
    assert!(
        text.contains("mailrail-d10-sandbox-inside"),
        "the sandboxed child renders the document inside the root: {text}"
    );
    let pid = client.child_id().expect("a renderer process is running");
    assert_ne!(
        pid,
        std::process::id(),
        "the read happened in the spawned renderer, not in the test process"
    );
    client.shutdown().expect("the sandboxed session closes");
}

/// El kernel dice no donde la aplicación (`--root`) dice sí: el documento está
/// dentro del `--root` pero fuera del sandbox, y el rechazo lleva el error del
/// kernel, no el `forbidden_path` de la aplicación.
#[test]
fn the_kernel_refuses_a_document_outside_the_sandbox_root() {
    let scratch = Scratch::new("outside-document");
    let sandbox = scratch.sandbox();
    std::fs::create_dir_all(&sandbox).expect("the sandbox root is created");
    let document = outside_document(&scratch);

    let mut client = sandboxed_client(&scratch);
    let error = client
        .load_document(&document, viewport(), 0.0)
        .expect_err("the kernel refuses a document outside the sandbox");
    let (code, message) = match &error {
        ClientError::Api { code, message } => (code, message),
        other => panic!("the refusal is a protocol error, not a dead session: {other:?}"),
    };
    assert_eq!(code, "document_not_found", "observed error: {error}");
    assert!(
        message.contains("Permission denied (os error 13)"),
        "the refusal carries the kernel error, not the application's: {message}"
    );
    assert!(
        message.contains(document.to_string_lossy().as_ref()),
        "the refusal names the refused path: {message}"
    );
}

/// El documento pide una imagen que el mapa resuelve fuera de la raíz: el
/// camino de aplicación no se interponía (el mapa no conoce raíces), así que
/// la denegación tiene que venir del kernel y quedar registrada con su error.
#[test]
fn the_kernel_refuses_the_file_outside_the_root_that_the_document_asks_for() {
    let scratch = Scratch::new("outside-resource");
    let sandbox = scratch.sandbox();
    std::fs::create_dir_all(&sandbox).expect("the sandbox root is created");
    let outside = scratch.path().join("outside");
    std::fs::create_dir_all(&outside).expect("the outside directory is created");
    std::fs::write(outside.join("secret.png"), b"\x89PNG\r\n\x1a\n").expect("the secret is written");
    // El mapa vive dentro de la raíz (la aplicación lo lee) y su entrada
    // escapa del sandbox con `..`, que el mapa resuelve sin consultarlo.
    std::fs::write(
        sandbox.join("map.tsv"),
        format!("/secret.png\t../outside/secret.png\n"),
    )
    .expect("the map is written");
    let document = document(&sandbox, "with-image.html", r#"<img src="/secret.png"><p>x</p>"#);

    let mut client = sandboxed_client(&scratch).with_map(sandbox.join("map.tsv"));
    let id = client
        .load_document(&document, viewport(), 0.0)
        .expect("the document loads: only the resource read has to fail");
    let value = layout(&mut client, id);
    let failures = value["outline"]["network"]["failures"]
        .as_array()
        .expect("the outline carries the network failures");
    let refusal = failures
        .iter()
        .find(|failure| {
            failure["url"].as_str().is_some_and(|url| url.contains("/secret.png"))
        })
        .unwrap_or_else(|| panic!("the kernel refusal is recorded: {value}"));
    assert!(
        refusal["reason"]
            .as_str()
            .is_some_and(|reason| reason.contains("Permission denied (os error 13)")),
        "the refusal carries the kernel error: {refusal}"
    );
    let images = value["outline"]["images"]
        .as_array()
        .expect("the outline carries the image boxes");
    assert!(
        images.iter().all(|image| image["available"] == Value::Bool(false)),
        "no bytes of the outside file were delivered: {images:?}"
    );
    assert_eq!(
        value["outline"]["network"]["bytes_delivered"],
        json!(0),
        "nothing left the sandbox"
    );
}

/// Sin la bandera no hay confinamiento: hoy el hijo lee lo que el `--root` le
/// deja, y el cambio es opt-in y reversible.
#[test]
fn without_the_flag_the_renderer_still_reads_what_the_root_allows() {
    let scratch = Scratch::new("without-flag");
    let sandbox = scratch.sandbox();
    std::fs::create_dir_all(&sandbox).expect("the sandbox root is created");
    let document = outside_document(&scratch);

    let mut client = RendererClient::new(binary()).with_root(scratch.path().to_path_buf());
    let id = client
        .load_document(&document, viewport(), 0.0)
        .expect("without --sandbox-root today's behaviour holds");
    let text = text_runs(&layout(&mut client, id)).join(" ");
    assert!(
        text.contains("mailrail-d10-sandbox-outside"),
        "the unsandboxed child reads the same file: {text}"
    );
}

/// «Más lo que el proceso necesita para arrancar»: el mismo documento maqueta
/// exactamente igual confinado que sin confinar. Si a las reglas le faltara
/// una fuente, una biblioteca cargada en caliente o la caché de fontconfig,
/// las tiradas cambiarían o desaparecerían.
#[test]
fn the_sandboxed_renderer_lays_out_the_same_text_as_the_unsandboxed_one() {
    let scratch = Scratch::new("same-layout");
    let sandbox = scratch.sandbox();
    std::fs::create_dir_all(&sandbox).expect("the sandbox root is created");
    let source = Path::new(env!("CARGO_MANIFEST_DIR"))
        .join("fixtures/password-reset.html");
    let document = sandbox.join("password-reset.html");
    std::fs::copy(&source, &document).expect("the fixture copy inside the sandbox");

    let mut sandboxed = sandboxed_client(&scratch);
    let sandboxed_layout = {
        let id = sandboxed
            .load_document(&document, viewport(), 0.0)
            .expect("the sandboxed child renders the copied fixture");
        layout(&mut sandboxed, id)
    };
    let mut plain = RendererClient::new(binary()).with_root(scratch.path().to_path_buf());
    let plain_layout = {
        let id = plain
            .load_document(&document, viewport(), 0.0)
            .expect("the unsandboxed child renders the same fixture");
        layout(&mut plain, id)
    };
    assert_eq!(
        sandboxed_layout["outline"]["text_runs"], plain_layout["outline"]["text_runs"],
        "the sandbox did not take any font or library away"
    );
    let runs = text_runs(&sandboxed_layout);
    assert!(
        !runs.is_empty(),
        "the control has to have text, or the comparison proves nothing"
    );
}

/// El estado del confinamiento se declara en `initialize`: el cliente distingue
/// «confinado de verdad» de «no pedido» leyendo la respuesta, no suponiéndolo.
#[test]
fn initialize_declares_the_sandbox_status() {
    let scratch = Scratch::new("declare");
    let sandbox = scratch.sandbox();
    std::fs::create_dir_all(&sandbox).expect("the sandbox root is created");
    let mut client = sandboxed_client(&scratch);
    client
        .call(
            "initialize",
            json!({"protocol_version": 1, "client": "mailrail-sandbox-test"}),
            Duration::from_secs(30),
        )
        .expect("the declaration arrives");
    let mut unsandboxed = RendererClient::new(binary()).with_root(scratch.path().to_path_buf());
    unsandboxed
        .call(
            "initialize",
            json!({"protocol_version": 1, "client": "mailrail-sandbox-test"}),
            Duration::from_secs(30),
        )
        .expect("the declaration arrives");

    let sandboxed = client.last_initialize();
    let unsandboxed = unsandboxed.last_initialize();
    assert_eq!(sandboxed["features"]["sandbox"]["active"], json!(true));
    assert_eq!(sandboxed["features"]["sandbox"]["supported"], json!(true));
    assert_eq!(sandboxed["features"]["sandbox"]["mechanism"], json!("landlock"));
    assert!(
        sandboxed["features"]["sandbox"]["abi"].as_u64().is_some(),
        "the declaration names the kernel ABI: {sandboxed}"
    );
    assert_eq!(
        sandboxed["features"]["sandbox"]["root"],
        json!(sandbox.display().to_string()),
        "the declaration names the canonical root: {sandboxed}"
    );
    assert_eq!(
        sandboxed["features"]["sandbox"]["network_active"],
        json!(true),
        "the declaration covers the network half: {sandboxed}"
    );
    assert_eq!(
        sandboxed["features"]["sandbox"]["network_mechanism"],
        json!("seccomp"),
        "the declaration names the network mechanism: {sandboxed}"
    );
    assert_eq!(unsandboxed["features"]["sandbox"]["active"], json!(false));
    assert_eq!(unsandboxed["features"]["sandbox"]["requested"], json!(false));
    assert_eq!(
        unsandboxed["features"]["sandbox"]["network_active"],
        json!(false)
    );
    assert_eq!(
        unsandboxed["features"]["sandbox"]["network_requested"],
        json!(false)
    );
}

/// Falla cerrado: una raíz que no existe termina el proceso con el código 3 y
/// un mensaje claro, en vez de seguir sin confinamiento fingiendo que hay
/// sandbox. El código 3 es distinto del 1 de ejecución y del 2 de uso.
#[test]
fn the_sandbox_fails_closed_when_the_root_cannot_be_opened() {
    let scratch = Scratch::new("fail-closed");
    // La raíz del sandbox no existe y no se crea: el proceso tiene que morir
    // antes de leer nada, así que el documento ni siquiera hace falta.
    let sandbox = scratch.sandbox();
    let document = inside_document(scratch.path());

    let output = Command::new(binary())
        .args(["outline", "--sandbox-root"])
        .arg(&sandbox)
        .arg(&document)
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .output()
        .expect("the renderer is runnable");
    assert_eq!(output.status.code(), Some(3), "{:?}", output.stderr);
    let stderr = String::from_utf8_lossy(&output.stderr);
    assert!(
        stderr.contains("sandbox: cannot resolve the sandbox root"),
        "the refusal says the sandbox could not be applied: {stderr}"
    );
    assert!(
        !stderr.contains("mailrail-d10"),
        "nothing about the document leaks before the sandbox fails: {stderr}"
    );
}

/// La CLI de `outline` aplica el mismo confinamiento antes de leer el
/// documento: dentro se renderiza, fuera el kernel lo deniega con el código 1
/// y el error del kernel en stderr.
#[test]
fn the_cli_applies_the_sandbox_before_reading_the_document() {
    let scratch = Scratch::new("cli");
    let sandbox = scratch.sandbox();
    std::fs::create_dir_all(&sandbox).expect("the sandbox root is created");
    let inside = inside_document(&sandbox);
    let outside = outside_document(&scratch);

    let ok = Command::new(binary())
        .args(["outline", "--sandbox-root"])
        .arg(&sandbox)
        .arg(&inside)
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .output()
        .expect("the renderer is runnable");
    assert_eq!(ok.status.code(), Some(0), "{:?}", ok.stderr);
    let stdout = String::from_utf8_lossy(&ok.stdout);
    assert!(
        stdout.contains("mailrail-d10-sandbox-inside"),
        "the CLI renders the document inside the sandbox: {stdout}"
    );

    let refused = Command::new(binary())
        .args(["outline", "--sandbox-root"])
        .arg(&sandbox)
        .arg(&outside)
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .output()
        .expect("the renderer is runnable");
    assert_eq!(refused.status.code(), Some(1), "{:?}", refused.stderr);
    let stderr = String::from_utf8_lossy(&refused.stderr);
    assert!(
        stderr.contains("Permission denied (os error 13)"),
        "the kernel refusal is the observable error: {stderr}"
    );
}

fn viewport() -> mailrail_renderer_poc::Size {
    mailrail_renderer_poc::Size::new(VIEWPORT_WIDTH, VIEWPORT_HEIGHT)
}

/// Un listener del propio test: el destino del intento de conexión. El proceso
/// de pruebas no está confinado, así que su listener vive siempre.
fn local_listener() -> (TcpListener, u16) {
    let listener = TcpListener::bind("127.0.0.1:0").expect("the test listener binds");
    let port = listener
        .local_addr()
        .expect("the listener has an address")
        .port();
    (listener, port)
}

/// El listener no recibió ninguna conexión: en modo no bloqueante, un `accept`
/// responde `WouldBlock` cuando nadie llamó.
fn listener_received_nothing(listener: &TcpListener) {
    listener.set_nonblocking(true).expect("the listener goes quiet");
    match listener.accept() {
        Ok(_) => panic!("the listener received a connection"),
        Err(error) => assert_eq!(
            error.kind(),
            std::io::ErrorKind::WouldBlock,
            "unexpected listener error: {error}"
        ),
    }
}

/// La mitad de red del sandbox (seccomp, §5.3.1): el hijo con `--sandbox-root`
/// no puede crear el socket —el kernel responde EAFNOSUPPORT al `socket`— y el
/// intento no llega nunca al listener. La prueba lanza el binario de verdad:
/// un hijo con pid propio que intenta una conexión TCP real, no una llamada a
/// una librería del proceso de pruebas (que no estaría confinado).
#[test]
fn the_sandboxed_probe_cannot_create_a_socket() {
    let scratch = Scratch::new("socket-refused");
    std::fs::create_dir_all(scratch.sandbox()).expect("the sandbox root is created");
    let (listener, port) = local_listener();

    let output = Command::new(binary())
        .args(["socket-probe", "--sandbox-root"])
        .arg(scratch.sandbox())
        .arg("127.0.0.1")
        .arg(port.to_string())
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .output()
        .expect("the renderer is runnable");

    assert_eq!(output.status.code(), Some(0), "{:?}", output.stderr);
    let report: Value = serde_json::from_slice(&output.stdout)
        .unwrap_or_else(|error| panic!("the probe prints one JSON object: {error}"));
    assert_eq!(report["connected"], json!(false), "{report}");
    let error = report["error"].as_str().expect("the report carries the error");
    assert!(
        error.contains("os error 97"),
        "the refusal is EAFNOSUPPORT, not a crash: {error}"
    );
    listener_received_nothing(&listener);
}

/// Fallo deliberado: sin el filtro, el mismo intento conecta de verdad. Sin
/// `--sandbox-root` el comportamiento es el de siempre y el listener recibe la
/// conexión; es la demostración de lo que el filtro se lleva por delante y de
/// que el cambio sigue siendo opt-in y reversible.
#[test]
fn without_the_flag_the_probe_connects_to_the_listener() {
    let scratch = Scratch::new("socket-allowed");
    std::fs::create_dir_all(scratch.sandbox()).expect("the sandbox root is created");
    let (listener, port) = local_listener();

    let output = Command::new(binary())
        .args(["socket-probe"])
        .arg("127.0.0.1")
        .arg(port.to_string())
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped())
        .output()
        .expect("the renderer is runnable");

    assert_eq!(output.status.code(), Some(0), "{:?}", output.stderr);
    let report: Value = serde_json::from_slice(&output.stdout)
        .unwrap_or_else(|error| panic!("the probe prints one JSON object: {error}"));
    assert_eq!(report["connected"], json!(true), "{report}");
    assert!(
        report["peer"]
            .as_str()
            .is_some_and(|peer| peer.contains(&port.to_string())),
        "the report names the peer it reached: {report}"
    );
    listener
        .accept()
        .expect("the unsandboxed process really connected");
}

/// Un documento que pide una imagen `http://` dentro del sandbox: el rechazo
/// se informa (la política de la aplicación bloquea el remoto) y el listener
/// no recibe ninguna conexión. Son dos capas, y la de abajo (seccomp) no se
/// llega a ejercitar porque la de arriba ya lo deniega sinsyscall: la prueba
/// fija que la respuesta al documento es el informe de la política y que nada
/// sale del proceso.
#[test]
fn the_sandboxed_renderer_makes_no_connection_for_a_http_image() {
    let scratch = Scratch::new("http-image");
    let sandbox = scratch.sandbox();
    std::fs::create_dir_all(&sandbox).expect("the sandbox root is created");
    let (listener, port) = local_listener();
    let document = document(
        &sandbox,
        "http-image.html",
        &format!(
            r#"<img src="http://127.0.0.1:{port}/image.png"><p>x</p>"#
        ),
    );

    let mut client = sandboxed_client(&scratch);
    let id = client
        .load_document(&document, viewport(), 0.0)
        .expect("the document loads: only the resource must be refused");
    let value = layout(&mut client, id);

    let images = value["outline"]["images"]
        .as_array()
        .expect("the outline carries the image boxes");
    let refused = images
        .iter()
        .find(|image| {
            image["src"]
                .as_str()
                .is_some_and(|src| src.contains("/image.png"))
        })
        .unwrap_or_else(|| panic!("the http image is reported: {value}"));
    assert_eq!(refused["available"], json!(false), "{refused}");
    assert_eq!(refused["blocked_reason"], json!("remote-blocked"), "{refused}");
    assert_eq!(
        value["outline"]["network"]["bytes_delivered"],
        json!(0),
        "nothing left the process"
    );
    listener_received_nothing(&listener);
}
