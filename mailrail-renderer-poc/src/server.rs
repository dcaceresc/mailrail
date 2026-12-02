//! A local HTTP server for the reference browser.
//!
//! Chromium takes a URL, not a string, and it must not touch the internet
//! during a comparison. This server answers on `127.0.0.1` only, from bytes
//! already in memory, and it is the same map Blitz reads: the browser fetches
//! exactly the bytes the renderer was given.
//!
//! Deliberately small: `GET`/`HEAD`, an in-memory route table, no directory
//! listing, no query handling beyond being ignored, and no request body. A path
//! the table does not hold is a `404`, so a fixture cannot reach outside the
//! map — including through `..`.

use std::collections::BTreeMap;
use std::io::{Read, Write};
use std::net::{SocketAddr, TcpListener, TcpStream};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;
use std::time::Duration;

/// One route: bytes and the media type they declare.
#[derive(Debug, Clone)]
pub struct Route {
    pub bytes: Vec<u8>,
    pub media_type: String,
}

/// A running server, stopped when it is dropped.
pub struct Server {
    origin: String,
    stop: Arc<AtomicBool>,
    handle: Option<std::thread::JoinHandle<()>>,
    routes: Arc<BTreeMap<String, Route>>,
}

impl Server {
    /// Start a server on `port` (`0` picks a free port) serving `routes`.
    ///
    /// Route keys are paths (`/document.html`); the same key is what a document
    /// URL and an `<img src>` resolve to.
    pub fn start(
        port: u16,
        routes: impl IntoIterator<Item = (String, Vec<u8>, String)>,
    ) -> Result<Self, String> {
        let routes: Vec<(String, Vec<u8>, String)> = routes.into_iter().collect();
        Self::start_with(port, |_origin| routes)
    }

    /// Start a server whose routes are built from the origin it ended up with.
    ///
    /// A generated document carries the origin token, so the document bytes
    /// depend on the port the server got. Building the routes from the origin
    /// keeps one pass: bind, read the origin, then serve.
    pub fn start_with<F>(port: u16, build: F) -> Result<Self, String>
    where
        F: FnOnce(&str) -> Vec<(String, Vec<u8>, String)>,
    {
        let listener = TcpListener::bind(("127.0.0.1", port)).map_err(|error| {
            format!("server: cannot listen on 127.0.0.1:{port}: {error}")
        })?;
        let address = listener
            .local_addr()
            .map_err(|error| format!("server: cannot read the local address: {error}"))?;
        let origin = format!("http://{}", origin_of(address));

        let mut table = BTreeMap::new();
        for (path, bytes, media_type) in build(&origin) {
            let path = normalize(&path);
            if path.is_empty() {
                return Err("server: a route needs a path".to_string());
            }
            table.insert(path, Route { bytes, media_type });
        }
        if table.is_empty() {
            return Err("server: no routes to serve".to_string());
        }

        listener
            .set_nonblocking(true)
            .map_err(|error| format!("server: cannot poll the listener: {error}"))?;

        let stop = Arc::new(AtomicBool::new(false));
        let routes = Arc::new(table);
        let handle = {
            let stop = Arc::clone(&stop);
            let routes = Arc::clone(&routes);
            std::thread::spawn(move || serve(&listener, &routes, &stop))
        };

        Ok(Self {
            origin,
            stop,
            handle: Some(handle),
            routes,
        })
    }

    /// The base URL Chromium loads documents from.
    pub fn origin(&self) -> &str {
        &self.origin
    }

    /// The routes this server answers, in path order.
    pub fn routes(&self) -> impl Iterator<Item = (&str, &Route)> {
        self.routes
            .iter()
            .map(|(path, route)| (path.as_str(), route))
    }

    /// The URL a document is reachable at.
    pub fn url_for(&self, path: &str) -> String {
        format!("{}{}", self.origin, normalize(path))
    }
}

impl Drop for Server {
    fn drop(&mut self) {
        self.stop.store(true, Ordering::SeqCst);
        // Wake the polling accept loop instead of sleeping through its tick.
        if let Some(address) = self.origin.strip_prefix("http://") {
            let _ = TcpStream::connect_timeout(
                &address.parse::<SocketAddr>().unwrap_or_else(|_| {
                    SocketAddr::from(([127, 0, 0, 1], 1))
                }),
                Duration::from_millis(50),
            );
        }
        if let Some(handle) = self.handle.take() {
            let _ = handle.join();
        }
    }
}

fn origin_of(address: SocketAddr) -> String {
    format!("{}:{}", address.ip(), address.port())
}

fn serve(listener: &TcpListener, routes: &Arc<BTreeMap<String, Route>>, stop: &Arc<AtomicBool>) {
    while !stop.load(Ordering::SeqCst) {
        match listener.accept() {
            Ok((stream, _)) => {
                let routes = Arc::clone(routes);
                // One request per connection keeps the loop simple; a browser
                // opens as many connections as it needs.
                let _ = handle(stream, &routes);
            }
            Err(error) if error.kind() == std::io::ErrorKind::WouldBlock => {
                std::thread::sleep(Duration::from_millis(5));
            }
            Err(_) => break,
        }
    }
}

fn handle(mut stream: TcpStream, routes: &BTreeMap<String, Route>) -> std::io::Result<()> {
    let _ = stream.set_read_timeout(Some(Duration::from_secs(5)));
    let mut request = Vec::new();
    let mut buffer = [0_u8; 1024];
    while request.len() < 8192 {
        let read = stream.read(&mut buffer)?;
        if read == 0 {
            break;
        }
        request.extend_from_slice(&buffer[..read]);
        if request.windows(4).any(|window| window == b"\r\n\r\n") {
            break;
        }
    }
    let head = String::from_utf8_lossy(&request);
    let mut parts = head.lines().next().unwrap_or_default().split_whitespace();
    let method = parts.next().unwrap_or_default().to_string();
    let target = parts.next().unwrap_or_default().to_string();

    // A path, with any query string dropped: no route depends on one.
    let path = target.split(['?', '#']).next().unwrap_or("/");
    let path = normalize(path);

    let head_only = method == "HEAD";
    if method != "GET" && !head_only {
        return respond(&mut stream, 405, "text/plain", b"method not allowed", false);
    }

    match routes.get(&path) {
        Some(route) => respond(
            &mut stream,
            200,
            &route.media_type,
            &route.bytes,
            head_only,
        ),
        None => respond(&mut stream, 404, "text/plain", b"not found", head_only),
    }
}

fn respond(
    stream: &mut TcpStream,
    status: u16,
    media_type: &str,
    body: &[u8],
    head_only: bool,
) -> std::io::Result<()> {
    let reason = match status {
        200 => "OK",
        404 => "Not Found",
        405 => "Method Not Allowed",
        _ => "Error",
    };
    let header = format!(
        "HTTP/1.1 {status} {reason}\r\nContent-Type: {media_type}\r\nContent-Length: {}\r\nCache-Control: no-store\r\nConnection: close\r\n\r\n",
        body.len()
    );
    stream.write_all(header.as_bytes())?;
    if !head_only {
        stream.write_all(body)?;
    }
    stream.flush()
}

/// A route path: leading slash, no traversal, no empty segments.
fn normalize(path: &str) -> String {
    let path = path.trim();
    if path.is_empty() || path == "/" {
        return "/".to_string();
    }
    let mut out = String::from("/");
    for segment in path.split('/') {
        if segment.is_empty() || segment == "." || segment == ".." {
            continue;
        }
        if !out.ends_with('/') {
            out.push('/');
        }
        out.push_str(segment);
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    fn body(origin: &str, path: &str) -> String {
        // A tiny HTTP client: enough for the server above, and no dependency.
        let address = origin.trim_start_matches("http://");
        let mut stream = TcpStream::connect(address).expect("server accepts");
        stream
            .set_read_timeout(Some(Duration::from_secs(5)))
            .expect("timeout is settable");
        stream
            .write_all(format!("GET {path} HTTP/1.1\r\nHost: {address}\r\n\r\n").as_bytes())
            .expect("request is written");
        let mut response = String::new();
        stream.read_to_string(&mut response).expect("response is read");
        response
    }

    #[test]
    fn serves_the_routes_it_was_given_and_404s_the_rest() {
        let server = Server::start(
            0,
            [
                (
                    "/document.html".to_string(),
                    b"<html>hi</html>".to_vec(),
                    "text/html".to_string(),
                ),
                ("/img/a.png".to_string(), b"PNG".to_vec(), "image/png".to_string()),
            ],
        )
        .expect("server starts");

        assert!(server.origin().starts_with("http://127.0.0.1:"));
        assert_eq!(server.routes().count(), 2);

        let ok = body(server.origin(), "/document.html");
        assert!(ok.starts_with("HTTP/1.1 200 OK"), "{ok}");
        assert!(ok.contains("Content-Type: text/html"), "{ok}");
        assert!(ok.ends_with("<html>hi</html>"), "{ok}");

        let image = body(server.origin(), "/img/a.png?cache=1");
        assert!(image.starts_with("HTTP/1.1 200 OK"), "{image}");
        assert!(image.ends_with("PNG"), "{image}");

        let missing = body(server.origin(), "/nope.png");
        assert!(missing.starts_with("HTTP/1.1 404 Not Found"), "{missing}");
    }

    #[test]
    fn refuses_to_escape_the_route_table() {
        let server = Server::start(
            0,
            [("/document.html".to_string(), b"hi".to_vec(), "text/html".to_string())],
        )
        .expect("server starts");

        for path in ["/../etc/passwd", "/img/../../document.html", "/./../document.html"] {
            let response = body(server.origin(), path);
            assert!(
                response.starts_with("HTTP/1.1 200 OK") || response.starts_with("HTTP/1.1 404"),
                "{path}: {response}"
            );
            // A traversal attempt may normalise onto a route that exists, but it
            // must never answer with bytes that are not in the table.
            if response.starts_with("HTTP/1.1 200 OK") {
                assert!(response.ends_with("hi"), "{path}: {response}");
            }
        }
    }

    #[test]
    fn a_port_that_is_taken_is_an_error_not_a_silent_fallback() {
        let first = Server::start(
            0,
            [("/a.html".to_string(), b"a".to_vec(), "text/html".to_string())],
        )
        .expect("server starts");
        let port: u16 = first
            .origin()
            .rsplit(':')
            .next()
            .and_then(|value| value.parse().ok())
            .expect("origin has a port");
        let error = match Server::start(
            port,
            [("/b.html".to_string(), b"b".to_vec(), "text/html".to_string())],
        ) {
            Ok(_) => panic!("the port is already in use"),
            Err(error) => error,
        };
        assert!(error.contains("cannot listen"), "{error}");
    }
}
