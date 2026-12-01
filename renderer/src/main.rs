use std::io::{self, BufRead, Write};

use mailrail_renderer::{render, Request};

fn main() {
    let stdin = io::stdin();
    let mut line = String::new();
    if stdin.lock().read_line(&mut line).is_err() || line.trim().is_empty() {
        fail("renderer: expected one request line on stdin");
    }
    let request: Request = match serde_json::from_str(line.trim_end()) {
        Ok(request) => request,
        Err(error) => fail(&format!("renderer: request is not valid: {error}")),
    };
    let result = match render(&request) {
        Ok(result) => result,
        Err(error) => fail(&error),
    };
    let answer = match serde_json::to_string(&result) {
        Ok(answer) => answer,
        Err(error) => fail(&format!("renderer: cannot encode result: {error}")),
    };
    let stdout = io::stdout();
    let mut out = stdout.lock();
    if writeln!(out, "{answer}").and_then(|_| out.flush()).is_err() {
        std::process::exit(1);
    }
}

fn fail(message: &str) -> ! {
    eprintln!("{message}");
    std::process::exit(1);
}
