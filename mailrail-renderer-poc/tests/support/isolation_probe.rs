//! Doble de prueba del protocolo. No forma parte del producto: no es un
//! renderizador.
//!
//! `tests/security.rs` lo arranca con el `RendererClient` real para medir dos
//! hechos que solo se pueden observar desde dentro del proceso hijo o después de
//! matar al cliente:
//!
//! * qué variables de entorno ve el hijo (`probe_environment`);
//! * si un hijo que dejó de leer su entrada sobrevive a la muerte del cliente
//!   (`--hold` arranca un hijo así y lo deja atascado en `sleep_forever`).
//!
//! Sin argumentos habla el protocolo por stdin/stdout. Con
//! `--hold <renderer> <identity-file>` actúa de cliente: arranca `<renderer>` con
//! [`RendererClient`], le pide un `sleep_forever`, escribe la identidad del hijo
//! —pid y hora de creación— en `<identity-file>` y se queda vivo hasta que lo
//! matan. Con `--env-client <sentinel> <binary>` actúa también de cliente, para
//! que la centinela viva en el entorno de este proceso y no en el del test: nadie
//! muta el entorno de un proceso que otros tests comparten, y la centinela sigue
//! estando en el padre inmediato del renderizador.

use std::io::{BufReader, BufWriter, Write};
use std::process::ExitCode;
use std::time::Duration;

use mailrail_renderer_poc::protocol::{Frame, FrameKind, DEFAULT_MAX_FRAME_BYTES, VERSION};
use mailrail_renderer_poc::RendererClient;
use serde_json::{json, Value};

fn main() -> ExitCode {
    let args: Vec<String> = std::env::args().skip(1).collect();
    // El cliente añade sus propios argumentos (`ipc --stdio ...`) y este doble
    // los ignora: solo `--hold` y `--env-client` cambian de modo.
    match args.first().map(String::as_str) {
        None => probe(),
        Some("--hold") if args.len() == 3 => hold(&args[1], &args[2]),
        Some("--hold") => {
            eprintln!("usage: isolation-probe --hold <binary> <identity-file>");
            ExitCode::from(2)
        }
        Some("--env-client") if args.len() == 3 => env_client(&args[1], &args[2]),
        Some("--env-client") => {
            eprintln!("usage: isolation-probe --env-client <sentinel-name> <binary>");
            ExitCode::from(2)
        }
        Some(_) => probe(),
    }
}

/// Habla el protocolo mínimo que el cliente necesita y responde con su propia
/// vista del proceso.
fn probe() -> ExitCode {
    let stdin = std::io::stdin();
    let mut reader = BufReader::new(stdin.lock());
    let mut writer = BufWriter::new(std::io::stdout());
    let mut sequence = 0_u64;
    loop {
        let frame = match Frame::read(&mut reader, DEFAULT_MAX_FRAME_BYTES) {
            Ok(Some(frame)) => frame,
            Ok(None) => return ExitCode::SUCCESS,
            Err(error) => {
                eprintln!("isolation-probe: {error}");
                return ExitCode::FAILURE;
            }
        };
        if frame.kind != FrameKind::RequestJson {
            continue;
        }
        let request: Value = serde_json::from_slice(&frame.payload).unwrap_or(Value::Null);
        let op = request.get("op").and_then(Value::as_str).unwrap_or_default();
        let body = match op {
            "initialize" => json!({"ok": true, "result": {"protocol_version": VERSION}}),
            "probe_environment" => json!({
                "ok": true,
                "result": {"pid": std::process::id(), "variables": visible_variables()},
            }),
            "sleep_forever" => json!({
                "ok": true,
                "result": {
                    "pid": std::process::id(),
                    "created": created_at(),
                    "sleeping": true,
                },
            }),
            other => json!({
                "ok": false,
                "error": {"code": "unknown_operation", "message": format!("no {other}")},
            }),
        };
        sequence += 1;
        let response = Frame::json(
            FrameKind::ResponseJson,
            sequence,
            frame.request_id,
            serde_json::to_vec(&body).unwrap_or_default(),
        );
        if let Err(error) = response.write(&mut writer, DEFAULT_MAX_FRAME_BYTES) {
            eprintln!("isolation-probe: {error}");
            return ExitCode::FAILURE;
        }
        if writer.flush().is_err() {
            return ExitCode::FAILURE;
        }
        if op == "sleep_forever" {
            // Deja de leer la entrada: cuando el cliente muera, el extremo de
            // escritura de la tubería se cerrará y este proceso no lo notará.
            // Se retira solo a los 60 s para no dejar basura si la prueba falla.
            for _ in 0..600 {
                std::thread::sleep(Duration::from_millis(100));
            }
            return ExitCode::SUCCESS;
        }
    }
}

/// Nombres de las variables que este proceso ve, ordenados.
fn visible_variables() -> Vec<String> {
    let mut names: Vec<String> = std::env::vars_os()
        .filter_map(|(name, _)| name.to_str().map(str::to_string))
        // Windows publica `=C:=C:\...` para el directorio actual del proceso:
        // no es una variable con nombre y no la hereda nadie.
        .filter(|name| !name.is_empty() && !name.starts_with('='))
        .collect();
    names.sort();
    names
}

/// Cuándo dice el sistema que este proceso nació, en ticks de 100 ns desde 1601.
///
/// El cliente lo escribe junto al pid. Es lo que permite al test comprobar que
/// el pid que abre sigue siendo este proceso y no otro que heredó el número.
#[cfg(windows)]
fn created_at() -> u64 {
    use std::ffi::c_void;

    type Handle = *mut c_void;

    #[repr(C)]
    #[derive(Default)]
    struct FileTime {
        low: u32,
        high: u32,
    }

    extern "system" {
        fn GetCurrentProcess() -> Handle;
        fn GetProcessTimes(
            process: Handle,
            creation: *mut FileTime,
            exit: *mut FileTime,
            kernel: *mut FileTime,
            user: *mut FileTime,
        ) -> i32;
    }

    let mut creation = FileTime::default();
    let mut exit = FileTime::default();
    let mut kernel = FileTime::default();
    let mut user = FileTime::default();
    // SAFETY: `GetCurrentProcess` devuelve un pseudohandle constante y los cuatro
    // punteros apuntan a estructuras propias y válidas.
    let status = unsafe {
        GetProcessTimes(
            GetCurrentProcess(),
            &mut creation,
            &mut exit,
            &mut kernel,
            &mut user,
        )
    };
    if status == 0 {
        return 0;
    }
    (u64::from(creation.high) << 32) | u64::from(creation.low)
}

#[cfg(not(windows))]
fn created_at() -> u64 {
    0
}

/// Cliente con una centinela en su propio entorno: cuenta lo que ve el hijo que
/// arranca.
///
/// El test no escribe ninguna variable en su propio entorno, que comparte con
/// los demás tests: se la pasa a este proceso con `Command::env`, así que la
/// centinela existe solo aquí —el padre inmediato del renderizador— y la
/// medición no depende de mutar el entorno de un proceso multihilo.
fn env_client(sentinel: &str, binary: &str) -> ExitCode {
    let Some(value) = std::env::var_os(sentinel) else {
        eprintln!("isolation-probe: the sentinel {sentinel} is missing from this client's environment");
        return ExitCode::FAILURE;
    };
    let client_variables = visible_variables().len();
    let mut client = RendererClient::new(binary);
    let answer = match client.call("probe_environment", json!({}), Duration::from_secs(30)) {
        Ok(answer) => answer,
        Err(error) => {
            eprintln!("isolation-probe: the child did not answer the probe: {error}");
            return ExitCode::FAILURE;
        }
    };
    let report = json!({
        "sentinel_present": value.to_string_lossy(),
        "client_pid": std::process::id(),
        "client_variables": client_variables,
        "child_pid": answer.value["pid"].clone(),
        "child_id": client.child_id(),
        "child_variables": answer.value["variables"].clone(),
    });
    println!("{}", serde_json::to_string(&report).unwrap_or_default());
    ExitCode::SUCCESS
}

/// Arranca un hijo con el cliente real y se queda vivo hasta que lo matan.
fn hold(binary: &str, identity_file: &str) -> ExitCode {
    let mut client = RendererClient::new(binary);
    let answer = match client.call("sleep_forever", json!({}), Duration::from_secs(30)) {
        Ok(answer) => answer,
        Err(error) => {
            eprintln!("isolation-probe: the child did not get stuck: {error}");
            return ExitCode::FAILURE;
        }
    };
    let Some(pid) = answer.value["pid"].as_u64() else {
        eprintln!("isolation-probe: the child reported no pid");
        return ExitCode::FAILURE;
    };
    let created = answer.value["created"].as_u64().unwrap_or_default();
    // El pid no basta: el test comprueba contra la creación que el proceso que
    // abre es este hijo y no otro que hubiera heredado el número.
    if let Err(error) = std::fs::write(identity_file, format!("{pid} {created}")) {
        eprintln!("isolation-probe: cannot write {identity_file}: {error}");
        return ExitCode::FAILURE;
    }
    // El cliente no cierra nada: lo matan. Si nadie lo mata, se retira a los
    // 30 s y el Drop del cliente cierra el trabajo.
    for _ in 0..300 {
        std::thread::sleep(Duration::from_millis(100));
    }
    ExitCode::SUCCESS
}
