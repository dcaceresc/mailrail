//! Cliente Rust del renderizador persistente: arranque bajo demanda, timeout,
//! detección de caída y reinicio en la siguiente llamada.
//!
//! El cliente es pequeño y de un solo llamador a propósito. Posee un proceso
//! hijo, una solicitud en vuelo cada vez, y un lector en segundo plano que
//! demultiplexa frames binarios y JSON por id. Una respuesta que llega después
//! de su timeout la ignora la siguiente llamada, porque cada espera filtra por
//! el id que pidió.
//!
//! El fallback cuando no se puede arrancar el renderizador es del llamador:
//! Mailrail muestra la parte `text/plain` del mensaje, o el HTML sin etiquetas.
//! Este crate no inventa un segundo renderizador; [`RendererClient::is_available`]
//! y las variantes de error son aquello por lo que ramifica el llamador.

use std::collections::VecDeque;
use std::io::{BufReader, Read};
use std::path::{Path, PathBuf};
use std::process::{Child, ChildStdin, Command, Stdio};
use std::sync::mpsc::{self, Receiver, RecvTimeoutError};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

use serde_json::{json, Map, Value};

use crate::job::{ChildJob, JobLimits, JobReport};
use crate::protocol::{Frame, FrameKind, DEFAULT_MAX_FRAME_BYTES};
use crate::render::Size;

const START_TIMEOUT: Duration = Duration::from_secs(15);
const DEFAULT_STDERR_LIMIT: usize = 256 * 1024;

#[derive(Debug, Clone)]
struct Event {
    id: u64,
    json: Option<Value>,
    binary: Option<Vec<u8>>,
    closed: bool,
}

/// Una llamada correcta: el resultado JSON y los frames binarios que lo
/// precedieron.
#[derive(Debug, Clone)]
pub struct CallResponse {
    pub value: Value,
    pub binary: Vec<Vec<u8>>,
}

/// Un raster de `render`: los bytes PNG y la respuesta de metadatos.
#[derive(Debug, Clone)]
pub struct RenderResponse {
    pub png: Vec<u8>,
    pub value: Value,
}

/// Por qué una llamada no produjo resultado.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum ClientError {
    /// El servidor respondió con un error estructurado.
    Api { code: String, message: String },
    /// El servidor no respondió dentro del tiempo pedido.
    Timeout,
    /// El proceso no pudo arrancar o terminó inesperadamente.
    Unavailable(String),
    /// Un frame o un cuerpo JSON no se pudo parsear.
    Protocol(String),
}

impl std::fmt::Display for ClientError {
    fn fmt(&self, formatter: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            ClientError::Api { code, message } => write!(formatter, "{code}: {message}"),
            ClientError::Timeout => write!(formatter, "timeout"),
            ClientError::Unavailable(message) => write!(formatter, "unavailable: {message}"),
            ClientError::Protocol(message) => write!(formatter, "protocol: {message}"),
        }
    }
}

impl std::error::Error for ClientError {}

struct Connection {
    child: Child,
    stdin: ChildStdin,
    receiver: Receiver<Event>,
    stderr: Arc<Mutex<String>>,
    sequence: u64,
    max_frame_bytes: usize,
    binary: VecDeque<Event>,
    /// La respuesta de `initialize` de esta conexión, para que el llamador
    /// pueda leer lo que el servidor declaró (límites, estado del sandbox).
    initialize: Value,
    /// Posee el handle del trabajo mientras viva este hijo: si se cerrara antes,
    /// `kill-on-close` mataría al renderizador. No se lee, se conserva.
    #[allow(dead_code)]
    job: Option<ChildJob>,
}

impl Connection {
    fn send(&mut self, op: &str, params: &Map<String, Value>, id: u64) -> Result<(), ClientError> {
        let body = serde_json::to_vec(&json!({"op": op, "params": params}))
            .map_err(|error| ClientError::Protocol(error.to_string()))?;
        self.sequence += 1;
        let frame = Frame::json(FrameKind::RequestJson, self.sequence, id, body);
        frame
            .write(&mut self.stdin, self.max_frame_bytes)
            .map_err(|error| ClientError::Protocol(error.to_string()))
    }

    fn send_binary(&mut self, payload: Vec<u8>, id: u64) -> Result<(), ClientError> {
        self.sequence += 1;
        let frame = Frame::binary(FrameKind::RequestBinary, self.sequence, id, payload);
        frame
            .write(&mut self.stdin, self.max_frame_bytes)
            .map_err(|error| ClientError::Protocol(error.to_string()))
    }

    fn wait(&mut self, id: u64, timeout: Duration) -> Result<CallResponse, ClientError> {
        let deadline = Instant::now() + timeout;
        let mut binary: Vec<Vec<u8>> = Vec::new();
        // Un frame binario solo puede llegar después de la respuesta JSON si el
        // servidor está roto; este bucle mantiene el filtro por id como autoridad.
        loop {
            if let Some(index) = self
                .binary
                .iter()
                .position(|event| event.id == id)
            {
                if let Some(event) = self.binary.remove(index) {
                    if let Some(bytes) = event.binary {
                        binary.push(bytes);
                    }
                }
            }
            let remaining = deadline.saturating_duration_since(Instant::now());
            if remaining.is_zero() {
                return Err(ClientError::Timeout);
            }
            let event = match self.receiver.recv_timeout(remaining) {
                Ok(event) => event,
                Err(RecvTimeoutError::Timeout) => return Err(ClientError::Timeout),
                Err(RecvTimeoutError::Disconnected) => {
                    return Err(ClientError::Unavailable(self.stderr_tail()))
                }
            };
            if event.closed {
                return Err(ClientError::Unavailable(self.stderr_tail()));
            }
            if event.id != id {
                if event.binary.is_some() {
                    self.binary.push_back(event);
                }
                continue;
            }
            if let Some(bytes) = event.binary {
                binary.push(bytes);
                continue;
            }
            let Some(value) = event.json else {
                continue;
            };
            let ok = value.get("ok").and_then(Value::as_bool).unwrap_or(false);
            if !ok {
                let error = value.get("error").cloned().unwrap_or(Value::Null);
                return Err(ClientError::Api {
                    code: error
                        .get("code")
                        .and_then(Value::as_str)
                        .unwrap_or("unknown_error")
                        .to_string(),
                    message: error
                        .get("message")
                        .and_then(Value::as_str)
                        .unwrap_or("the server refused the request")
                        .to_string(),
                });
            }
            return Ok(CallResponse {
                value: value.get("result").cloned().unwrap_or(Value::Null),
                binary,
            });
        }
    }

    fn stderr_tail(&self) -> String {
        let text = self
            .stderr
            .lock()
            .map(|text| text.clone())
            .unwrap_or_default();
        let mut tail: String = text
            .chars()
            .rev()
            .take(2000)
            .collect::<String>()
            .chars()
            .rev()
            .collect();
        if tail.trim().is_empty() {
            tail = "the renderer exited without a diagnostic".to_string();
        }
        tail
    }
}

impl Drop for Connection {
    fn drop(&mut self) {
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
}

/// Proceso hijo del renderizador con arranque y reinicio bajo demanda.
///
/// Cada arranque crea un Job Object y lo asigna al hijo (véase [`crate::job`]):
/// el proceso no sobrevive al cierre del trabajo y su memoria comprometida
/// tiene techo. El entorno del padre no se hereda: el hijo arranca con un
/// entorno vacío. Ninguna de las dos cosas es un sandbox —el hijo sigue leyendo
/// el sistema de archivos completo— y [`RendererClient::job_report`] declara lo
/// que el sistema operativo confirmó en vez de suponerlo.
pub struct RendererClient {
    binary: PathBuf,
    extra_args: Vec<String>,
    max_frame_bytes: usize,
    idle_timeout_ms: u64,
    root: Option<PathBuf>,
    sandbox_root: Option<PathBuf>,
    map: Option<PathBuf>,
    job_limits: JobLimits,
    job_report: Option<JobReport>,
    connection: Option<Connection>,
    next_id: u64,
}

impl RendererClient {
    /// Cliente para el binario `binary`; ningún proceso arranca hasta la primera
    /// llamada.
    pub fn new(binary: impl Into<PathBuf>) -> Self {
        Self {
            binary: binary.into(),
            extra_args: Vec::new(),
            max_frame_bytes: DEFAULT_MAX_FRAME_BYTES,
            idle_timeout_ms: 300_000,
            root: None,
            sandbox_root: None,
            map: None,
            job_limits: JobLimits::default(),
            job_report: None,
            connection: None,
            next_id: 1,
        }
    }

    pub fn with_idle_timeout_ms(mut self, milliseconds: u64) -> Self {
        self.idle_timeout_ms = milliseconds;
        self
    }

    pub fn with_max_frame_bytes(mut self, bytes: usize) -> Self {
        self.max_frame_bytes = bytes;
        self
    }

    pub fn with_root(mut self, root: impl Into<PathBuf>) -> Self {
        self.root = Some(root.into());
        self
    }

    /// Pide al hijo el confinamiento de Landlock con `--sandbox-root`: el
    /// kernel deniega todo acceso al sistema de archivos fuera de la raíz
    /// antes de que el proceso lea el documento. Sin esto no hay confinamiento.
    pub fn with_sandbox_root(mut self, root: impl Into<PathBuf>) -> Self {
        self.sandbox_root = Some(root.into());
        self
    }

    /// Mapa de recursos en disco para las pruebas del confinamiento: una
    /// clave del documento que resuelve a un archivo fuera de la raíz del
    /// sandbox tiene que ser el kernel quien la deniegue.
    pub fn with_map(mut self, map: impl Into<PathBuf>) -> Self {
        self.map = Some(map.into());
        self
    }

    /// Límites que se piden al sistema operativo para cada hijo. Por defecto,
    /// [`JobLimits::default`]: techo de memoria y kill-on-close.
    pub fn with_job_limits(mut self, limits: JobLimits) -> Self {
        self.job_limits = limits;
        self
    }

    /// Lo que el sistema operativo confirmó del último arranque, o `None` si
    /// todavía no se arrancó ningún hijo. Cuando el mecanismo no está
    /// disponible, `unavailable` dice por qué en vez de callarlo.
    pub fn job_report(&self) -> Option<JobReport> {
        self.job_report.clone()
    }

    /// Argumentos extra colocados antes de `--stdio`; los usan las pruebas.
    pub fn with_extra_args(mut self, args: Vec<String>) -> Self {
        self.extra_args = args;
        self
    }

    /// Si se puede arrancar e inicializar un renderizador ahora mismo.
    pub fn is_available(&mut self) -> bool {
        self.call("get_metrics", json!({}), Duration::from_secs(5))
            .is_ok()
    }

    /// Stderr capturado del hijo actual, solo para diagnóstico.
    pub fn stderr(&self) -> String {
        self.connection
            .as_ref()
            .map(Connection::stderr_tail)
            .unwrap_or_default()
    }

    /// La respuesta de `initialize` del hijo en marcha, o nulo si no hay uno.
    pub fn last_initialize(&self) -> Value {
        self.connection
            .as_ref()
            .map(|connection| connection.initialize.clone())
            .unwrap_or(Value::Null)
    }

    /// Id del proceso hijo cuando hay uno en ejecución.
    pub fn child_id(&self) -> Option<u32> {
        self.connection.as_ref().map(|connection| connection.child.id())
    }

    /// Pide la salida del hijo, como haría un llamador al cerrar la aplicación.
    /// La siguiente llamada arranca un proceso nuevo.
    pub fn shutdown(&mut self) -> Result<(), ClientError> {
        if self.connection.is_some() {
            let _ = self.call("shutdown", json!({}), Duration::from_secs(5));
        }
        self.connection = None;
        Ok(())
    }

    /// Mata el hijo actual sin un cierre de protocolo. La siguiente llamada debe
    /// reiniciarlo; este es el camino de caída que ejercitan las pruebas.
    pub fn terminate(&mut self) {
        self.connection = None;
    }

    /// Una solicitud. Arranca el hijo e inicializa el protocolo bajo demanda.
    pub fn call(
        &mut self,
        op: &str,
        params: Value,
        timeout: Duration,
    ) -> Result<CallResponse, ClientError> {
        let params = match params {
            Value::Object(object) => object,
            Value::Null => Map::new(),
            other => {
                return Err(ClientError::Protocol(format!(
                    "params must be an object, got {other}"
                )))
            }
        };
        self.ensure_started()?;
        let id = self.next_id;
        self.next_id += 1;
        let connection = self
            .connection
            .as_mut()
            .ok_or_else(|| ClientError::Unavailable("no renderer process".to_string()))?;
        connection.send(op, &params, id)?;
        match connection.wait(id, timeout) {
            Ok(response) => Ok(response),
            Err(ClientError::Unavailable(_)) => {
                self.connection = None;
                Err(ClientError::Unavailable(
                    "the renderer exited; the next call restarts it".to_string(),
                ))
            }
            Err(error) => Err(error),
        }
    }

    /// Carga un documento desde disco y devuelve su id.
    pub fn load_document(
        &mut self,
        path: &Path,
        viewport: Size,
        offset_y: f64,
    ) -> Result<u64, ClientError> {
        let response = self.call(
            "load_document",
            json!({
                "path": path.display().to_string(),
                "viewport": {"width": viewport.width, "height": viewport.height},
                "offset_y": offset_y,
            }),
            START_TIMEOUT,
        )?;
        response
            .value
            .get("document_id")
            .and_then(Value::as_u64)
            .ok_or_else(|| ClientError::Protocol("load_document returned no id".to_string()))
    }

    /// Renderiza un documento; el PNG va en el frame binario, nunca en base64.
    pub fn render(
        &mut self,
        document_id: u64,
        viewport: Size,
        offset_y: f64,
    ) -> Result<RenderResponse, ClientError> {
        let response = self.call(
            "render",
            json!({
                "document_id": document_id,
                "viewport": {"width": viewport.width, "height": viewport.height},
                "offset_y": offset_y,
                "cancel_key": "render",
            }),
            Duration::from_secs(30),
        )?;
        let png = response
            .binary
            .first()
            .cloned()
            .ok_or_else(|| ClientError::Protocol("render returned no binary frame".to_string()))?;
        Ok(RenderResponse {
            png,
            value: response.value,
        })
    }

    /// Envía bytes de imagen u hoja de estilo como frames binarios de solicitud
    /// antes de procesar la solicitud. No interviene Base64.
    pub fn load_resources(
        &mut self,
        resources: &[(String, String, Vec<u8>)],
    ) -> Result<Value, ClientError> {
        self.ensure_started()?;
        let id = self.next_id;
        self.next_id += 1;
        let connection = self
            .connection
            .as_mut()
            .ok_or_else(|| ClientError::Unavailable("no renderer process".to_string()))?;
        let entries: Vec<Value> = resources
            .iter()
            .map(|(url, media_type, bytes)| {
                json!({"url": url, "media_type": media_type, "bytes": bytes.len()})
            })
            .collect();
        let params = json!({"resources": entries});
        let params = params.as_object().cloned().unwrap_or_default();
        connection.send("load_resources", &params, id)?;
        for (_, _, bytes) in resources {
            connection.send_binary(bytes.clone(), id)?;
        }
        match connection.wait(id, START_TIMEOUT) {
            Ok(response) => Ok(response.value),
            Err(ClientError::Unavailable(_)) => {
                self.connection = None;
                Err(ClientError::Unavailable(
                    "the renderer exited; the next call restarts it".to_string(),
                ))
            }
            Err(error) => Err(error),
        }
    }

    /// El comando exacto con el que arranca el renderizador.
    ///
    /// El entorno del padre no viaja: `env_clear` deja al hijo con un entorno
    /// vacío y no se le pasa ninguna variable, porque en el camino de `ipc` no
    /// lee ninguna. Un token en el entorno de Mailrail, por tanto, no está al
    /// alcance del proceso que maqueta el documento.
    fn child_command(&self) -> Command {
        let mut command = Command::new(&self.binary);
        command.args(&self.extra_args);
        command.args(["ipc", "--stdio"]);
        command
            .arg("--idle-timeout-ms")
            .arg(self.idle_timeout_ms.to_string())
            .arg("--max-frame-bytes")
            .arg(self.max_frame_bytes.to_string());
        if let Some(root) = &self.root {
            command.arg("--root").arg(root);
        }
        if let Some(sandbox_root) = &self.sandbox_root {
            command.arg("--sandbox-root").arg(sandbox_root);
        }
        if let Some(map) = &self.map {
            command.arg("--map").arg(map);
        }
        command.env_clear();
        command
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::piped());
        command
    }

    fn ensure_started(&mut self) -> Result<(), ClientError> {
        if let Some(connection) = &mut self.connection {
            match connection.child.try_wait() {
                Ok(None) => return Ok(()),
                Ok(Some(_)) | Err(_) => {
                    self.connection = None;
                }
            }
        }
        let mut command = self.child_command();
        // El trabajo se crea antes de arrancar para asignarlo en cuanto el
        // proceso exista: entre `spawn` y `assign` el hijo corre sin techo.
        let job = match ChildJob::create(self.job_limits) {
            Ok(job) => Some(job),
            Err(error) => {
                self.job_report = Some(JobReport::unenforceable(format!(
                    "the system did not create the job object: {error}"
                )));
                None
            }
        };
        let mut child = command.spawn().map_err(|error| {
            ClientError::Unavailable(format!(
                "cannot start {}: {error}",
                self.binary.display()
            ))
        })?;
        let job = match job {
            Some(job) => match job.assign(child.id()) {
                Ok(()) => {
                    self.job_report = Some(job.report());
                    Some(job)
                }
                Err(error) => {
                    self.job_report = Some(JobReport::unenforceable(format!(
                        "the child did not join the job object: {error}"
                    )));
                    None
                }
            },
            None => None,
        };
        let stdin = child
            .stdin
            .take()
            .ok_or_else(|| ClientError::Unavailable("no stdin pipe".to_string()))?;
        let stdout = child
            .stdout
            .take()
            .ok_or_else(|| ClientError::Unavailable("no stdout pipe".to_string()))?;
        let stderr_pipe = child
            .stderr
            .take()
            .ok_or_else(|| ClientError::Unavailable("no stderr pipe".to_string()))?;

        let (sender, receiver) = mpsc::channel();
        std::thread::Builder::new()
            .name("mailrail-ipc-client-reader".to_string())
            .spawn(move || read_responses(stdout, sender))
            .map_err(|error| ClientError::Unavailable(format!("reader thread: {error}")))?;

        let stderr = Arc::new(Mutex::new(String::new()));
        let sink = Arc::clone(&stderr);
        std::thread::Builder::new()
            .name("mailrail-ipc-client-stderr".to_string())
            .spawn(move || collect_stderr(stderr_pipe, sink))
            .map_err(|error| ClientError::Unavailable(format!("stderr thread: {error}")))?;

        let mut connection = Connection {
            child,
            stdin,
            receiver,
            stderr,
            sequence: 0,
            max_frame_bytes: self.max_frame_bytes,
            binary: VecDeque::new(),
            initialize: Value::Null,
            job,
        };
        let init_id = 0;
        connection
            .send(
                "initialize",
                &json!({"protocol_version": crate::protocol::VERSION, "client": "mailrail-renderer-poc"})
                    .as_object()
                    .cloned()
                    .unwrap_or_default(),
                init_id,
            )
            .map_err(|error| {
                ClientError::Protocol(format!("cannot send initialize: {error}"))
            })?;
        let response = connection.wait(init_id, START_TIMEOUT)?;
        if response.value.get("protocol_version").and_then(Value::as_u64)
            != Some(u64::from(crate::protocol::VERSION))
        {
            return Err(ClientError::Protocol(
                "initialize returned another protocol version".to_string(),
            ));
        }
        connection.initialize = response.value;
        self.connection = Some(connection);
        Ok(())
    }
}

fn read_responses(stdout: std::process::ChildStdout, sender: mpsc::Sender<Event>) {
    let mut reader = BufReader::new(stdout);
    loop {
        match Frame::read(&mut reader, DEFAULT_MAX_FRAME_BYTES) {
            Ok(Some(frame)) => match frame.kind {
                FrameKind::ResponseJson => match serde_json::from_slice(&frame.payload) {
                    Ok(value) => {
                        if sender
                            .send(Event {
                                id: frame.request_id,
                                json: Some(value),
                                binary: None,
                                closed: false,
                            })
                            .is_err()
                        {
                            return;
                        }
                    }
                    Err(error) => {
                        let _ = sender.send(Event {
                            id: frame.request_id,
                            json: Some(json!({
                                "ok": false,
                                "error": {"code": "malformed_response", "message": error.to_string()}
                            })),
                            binary: None,
                            closed: false,
                        });
                        return;
                    }
                },
                FrameKind::ResponseBinary => {
                    if sender
                        .send(Event {
                            id: frame.request_id,
                            json: None,
                            binary: Some(frame.payload),
                            closed: false,
                        })
                        .is_err()
                    {
                        return;
                    }
                }
                _ => {}
            },
            Ok(None) => {
                let _ = sender.send(Event {
                    id: 0,
                    json: None,
                    binary: None,
                    closed: true,
                });
                return;
            }
            Err(error) => {
                let _ = sender.send(Event {
                    id: error.request_id,
                    json: Some(json!({
                        "ok": false,
                        "error": {"code": error.code, "message": error.message}
                    })),
                    binary: None,
                    closed: false,
                });
                return;
            }
        }
    }
}

fn collect_stderr(mut pipe: std::process::ChildStderr, sink: Arc<Mutex<String>>) {
    let mut buffer = [0_u8; 4096];
    loop {
        match pipe.read(&mut buffer) {
            Ok(0) => return,
            Ok(read) => {
                if let Ok(mut text) = sink.lock() {
                    text.push_str(&String::from_utf8_lossy(&buffer[..read]));
                    if text.len() > DEFAULT_STDERR_LIMIT {
                        let drain: usize = text.len() - DEFAULT_STDERR_LIMIT;
                        text.drain(..drain);
                    }
                }
            }
            Err(error) if error.kind() == std::io::ErrorKind::Interrupted => continue,
            Err(_) => return,
        }
    }
}
