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
//! `--hold <renderer> <pid-file>` actúa de cliente: arranca `<renderer>` con
//! [`RendererClient`], le pide un `sleep_forever`, escribe el pid del hijo en
//! `<pid-file>` y se queda vivo hasta que lo matan.

use std::io::{BufReader, BufWriter, Write};
use std::process::ExitCode;
use std::time::Duration;

use mailrail_renderer_poc::protocol::{Frame, FrameKind, DEFAULT_MAX_FRAME_BYTES, VERSION};
use mailrail_renderer_poc::RendererClient;
use serde_json::{json, Value};

fn main() -> ExitCode {
    let args: Vec<String> = std::env::args().skip(1).collect();
    // El cliente añade sus propios argumentos (`ipc --stdio ...`) y este doble
    // los ignora: solo `--hold` cambia de modo.
    match args.first().map(String::as_str) {
        None => probe(),
        Some("--hold") if args.len() == 3 => hold(&args[1], &args[2]),
        Some("--hold") => {
            eprintln!("usage: isolation-probe --hold <binary> <pid-file>");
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
                "result": {"pid": std::process::id(), "sleeping": true},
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

/// Arranca un hijo con el cliente real y se queda vivo hasta que lo matan.
fn hold(binary: &str, pid_file: &str) -> ExitCode {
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
    if let Err(error) = std::fs::write(pid_file, pid.to_string()) {
        eprintln!("isolation-probe: cannot write {pid_file}: {error}");
        return ExitCode::FAILURE;
    }
    // El cliente no cierra nada: lo matan. Si nadie lo mata, se retira a los
    // 30 s y el Drop del cliente cierra el trabajo.
    for _ in 0..300 {
        std::thread::sleep(Duration::from_millis(100));
    }
    ExitCode::SUCCESS
}
