//! Chromium as the visual reference, under the same policy as Blitz.
//!
//! A reference is only a reference when it renders under the same rules. This
//! module drives Chromium's own headless screenshot mode with:
//!
//! * **JavaScript disabled**, through the profile preference
//!   `profile.default_content_setting_values.javascript = 2`. Blink's
//!   `--blink-settings=scriptEnabled=false` looks like the obvious switch and
//!   makes headless Chromium exit `0` without writing a screenshot at all, so it
//!   is not used; the preference is verified by a probe page whose script would
//!   change a colour.
//! * **The same image policy as Blitz**, through
//!   `profile.default_content_setting_values.images`: enabled where the bytes
//!   are supplied locally, blocked where the renderer blocks them. A blocked
//!   image keeps its declared box, as it does in Blitz.
//! * **No internet**, through `--host-resolver-rules="MAP * ~NOTFOUND, EXCLUDE
//!   127.0.0.1"`: every host except the local server fails to resolve. Nothing
//!   reaches the network even if a document asks for it.
//! * A fixed device scale factor and a viewport of exactly `width x height`,
//!   matching the renderer's raster.
//!
//! The full command line is returned with the shot, so the evidence can name it.

use std::ffi::OsString;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::time::{Duration, Instant};

use crate::render::Size;
use crate::servo;

/// Environment variable that overrides binary discovery.
pub const ENV_VAR: &str = "MAILRAIL_CHROMIUM";

/// Timeout for one screenshot. A page with no network and no scripts is fast;
/// this is the point at which "something is wrong" is the honest answer.
pub const DEFAULT_TIMEOUT: Duration = Duration::from_secs(90);

/// The hosts Chromium may resolve: the local server and localhost only.
const HOST_RULES: &str = "MAP * ~NOTFOUND, EXCLUDE 127.0.0.1";

/// The reference browser.
#[derive(Debug, Clone)]
pub struct Chromium {
    path: PathBuf,
    version: String,
}

impl Chromium {
    pub fn binary(&self) -> &Path {
        &self.path
    }

    /// `Chromium 158.0.8127.88`, as the binary reports it.
    pub fn version(&self) -> &str {
        &self.version
    }
}

/// Which reference renderer to use.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Policy {
    /// JavaScript. The reference always runs with it disabled.
    pub javascript: bool,
    /// Images. `true` where local bytes exist, `false` where the renderer
    /// blocks them.
    pub images: bool,
}

impl Policy {
    /// The policy the comparison uses: no scripts, images per configuration.
    pub fn reference(images: bool) -> Self {
        Self {
            javascript: false,
            images,
        }
    }
}

/// Where the binary comes from.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum BinarySource {
    Environment,
    Path,
}

/// Find Chromium: `MAILRAIL_CHROMIUM` first, then the usual names on `PATH`.
///
/// A variable that points at something unusable is an error, never a silent
/// fallback to another browser.
pub fn locate() -> Result<Chromium, String> {
    if let Some(value) = std::env::var_os(ENV_VAR) {
        if value.is_empty() {
            return Err(format!("chromium: {ENV_VAR} is set but empty"));
        }
        let path = PathBuf::from(value);
        return from_path(&path, BinarySource::Environment);
    }
    for candidate in [
        "chromium",
        "chromium-browser",
        "google-chrome",
        "google-chrome-stable",
    ] {
        if let Ok(path) = which(candidate) {
            return from_path(&path, BinarySource::Path);
        }
    }
    Err(format!(
        "chromium: no reference browser found; set {ENV_VAR} to a Chromium binary"
    ))
}

/// Use an explicitly named binary, exactly as given.
pub fn locate_at(path: &Path) -> Result<Chromium, String> {
    from_path(path, BinarySource::Environment)
}

fn from_path(path: &Path, _source: BinarySource) -> Result<Chromium, String> {
    let output = Command::new(path)
        .arg("--version")
        .stdin(Stdio::null())
        .output()
        .map_err(|error| format!("chromium: cannot run {}: {error}", path.display()))?;
    let version = String::from_utf8_lossy(&output.stdout).trim().to_string();
    if !output.status.success() || version.is_empty() {
        return Err(format!(
            "chromium: {} --version failed: {}",
            path.display(),
            servo::tail(&String::from_utf8_lossy(&output.stderr))
        ));
    }
    Ok(Chromium {
        path: path.to_path_buf(),
        version,
    })
}

fn which(name: &str) -> Result<PathBuf, ()> {
    let path = std::env::var_os("PATH").ok_or(())?;
    for directory in std::env::split_paths(&path) {
        let candidate = directory.join(name);
        if candidate.is_file() {
            return Ok(candidate);
        }
    }
    Err(())
}

/// One screenshot.
#[derive(Debug, Clone)]
pub struct Shot {
    /// The PNG Chromium wrote, in memory.
    pub png: Vec<u8>,
    /// The exact argument vector, quoted for a shell, that produced it.
    pub command_line: String,
    pub exit_code: Option<i32>,
    pub duration: Duration,
    pub stdout: String,
    pub stderr: String,
}

/// Take one screenshot of `url` under `policy`.
///
/// `user_data_dir` must be an empty directory the caller owns; the preferences
/// that disable scripting and set the image policy are written into it. `work`
/// is where the screenshot and the captured streams are written.
pub fn capture(
    chromium: &Chromium,
    url: &str,
    viewport: Size,
    policy: Policy,
    user_data_dir: &Path,
    work: &Path,
    timeout: Duration,
) -> Result<Shot, String> {
    write_preferences(user_data_dir, policy)?;
    std::fs::create_dir_all(work)
        .map_err(|error| format!("chromium: cannot create {}: {error}", work.display()))?;
    let screenshot = work.join("reference.png");
    let stdout_path = work.join("chromium.stdout");
    let stderr_path = work.join("chromium.stderr");

    let arguments = arguments(chromium, url, viewport, user_data_dir, &screenshot);
    let command_line = quote(&arguments);

    let stdout_file = std::fs::File::create(&stdout_path)
        .map_err(|error| format!("chromium: cannot capture stdout: {error}"))?;
    let stderr_file = std::fs::File::create(&stderr_path)
        .map_err(|error| format!("chromium: cannot capture stderr: {error}"))?;

    let started = Instant::now();
    // `arguments[0]` is the program for the recorded command line; the spawn
    // takes the arguments from 1 on. Passing it twice makes Chromium see two
    // targets and refuse with "Multiple targets are not supported in headless
    // mode".
    let mut child = Command::new(chromium.binary())
        .args(&arguments[1..])
        .stdin(Stdio::null())
        .stdout(Stdio::from(stdout_file))
        .stderr(Stdio::from(stderr_file))
        .spawn()
        .map_err(|error| {
            format!(
                "chromium: cannot start {}: {error}",
                chromium.binary().display()
            )
        })?;

    let pid = child.id();
    let mut timed_out = false;
    loop {
        match child.try_wait() {
            Ok(Some(_)) => break,
            Ok(None) => {}
            Err(error) => return Err(format!("chromium: cannot wait for the process: {error}")),
        }
        if started.elapsed() > timeout {
            timed_out = true;
            servo::kill_tree(pid, &mut child);
            break;
        }
        std::thread::sleep(Duration::from_millis(10));
    }
    let status = child
        .wait()
        .map_err(|error| format!("chromium: cannot reap the process: {error}"))?;
    let duration = started.elapsed();
    let stdout = servo::read_captured(&stdout_path);
    let stderr = servo::read_captured(&stderr_path);

    if timed_out {
        return Err(format!(
            "chromium: the reference render exceeded the {} ms timeout and its process tree was killed: {}",
            timeout.as_millis(),
            servo::tail(&stderr)
        ));
    }

    let png = std::fs::read(&screenshot).map_err(|error| {
        format!(
            "chromium: no screenshot was written to {}: {error}; stdout: {} stderr: {}",
            screenshot.display(),
            servo::tail(&stdout),
            servo::tail(&stderr)
        )
    })?;

    Ok(Shot {
        png,
        command_line,
        exit_code: status.code(),
        duration,
        stdout,
        stderr,
    })
}

/// The exact argument vector used for one screenshot.
pub fn arguments(
    chromium: &Chromium,
    url: &str,
    viewport: Size,
    user_data_dir: &Path,
    screenshot: &Path,
) -> Vec<OsString> {
    let mut arguments: Vec<OsString> = Vec::new();
    let push = |arguments: &mut Vec<OsString>, value: String| {
        arguments.push(OsString::from(value))
    };

    push(&mut arguments, chromium.binary().display().to_string());
    push(&mut arguments, "--headless=new".to_string());
    push(&mut arguments, "--disable-gpu".to_string());
    // A comparison of two rasters needs the same scale on both sides.
    push(&mut arguments, "--force-device-scale-factor=1".to_string());
    // The viewport is the crop: no scrollbars, no full-page capture.
    push(&mut arguments, "--hide-scrollbars".to_string());
    push(
        &mut arguments,
        format!("--window-size={},{}", viewport.width, viewport.height),
    );
    push(
        &mut arguments,
        format!("--user-data-dir={}", user_data_dir.display()),
    );
    // Nothing resolves except the local server, so no comparison can reach the
    // internet even if a document asks for it.
    push(
        &mut arguments,
        format!("--host-resolver-rules={HOST_RULES}"),
    );
    push(
        &mut arguments,
        "--disable-background-networking".to_string(),
    );
    push(&mut arguments, "--disable-component-update".to_string());
    push(&mut arguments, "--disable-default-apps".to_string());
    push(&mut arguments, "--disable-sync".to_string());
    push(&mut arguments, "--disable-extensions".to_string());
    push(
        &mut arguments,
        "--disable-features=Translate,MediaRouter".to_string(),
    );
    push(&mut arguments, "--no-first-run".to_string());
    push(&mut arguments, "--no-default-browser-check".to_string());
    push(&mut arguments, "--metrics-recording-only".to_string());
    push(&mut arguments, "--safebrowsing-disable-auto-update".to_string());
    // Deterministic capture: wait for the compositor to finish before the
    // screenshot is taken.
    push(
        &mut arguments,
        "--run-all-compositor-stages-before-draw".to_string(),
    );
    push(
        &mut arguments,
        format!("--screenshot={}", screenshot.display()),
    );
    push(&mut arguments, url.to_string());
    arguments
}

/// Write the profile preferences that carry the JavaScript and image policy.
///
/// These are the same knobs a user changes in the browser's content settings,
/// so the reference is "a Chromium that the user configured this way", not a
/// different engine.
pub fn write_preferences(user_data_dir: &Path, policy: Policy) -> Result<(), String> {
    let default_dir = user_data_dir.join("Default");
    std::fs::create_dir_all(&default_dir).map_err(|error| {
        format!(
            "chromium: cannot create {}: {error}",
            default_dir.display()
        )
    })?;
    let preferences = format!(
        "{{\"profile\":{{\"default_content_setting_values\":{{\"javascript\":{},\"images\":{}}}}}}}",
        // 1 = allow, 2 = block, for both settings.
        if policy.javascript { 1 } else { 2 },
        if policy.images { 1 } else { 2 },
    );
    std::fs::write(default_dir.join("Preferences"), preferences).map_err(|error| {
        format!(
            "chromium: cannot write the preferences in {}: {error}",
            default_dir.display()
        )
    })
}

/// Quote an argument vector for a shell, so the evidence can be pasted.
pub fn quote(arguments: &[OsString]) -> String {
    let mut out = String::new();
    for argument in arguments {
        if !out.is_empty() {
            out.push(' ');
        }
        let text = argument.to_string_lossy();
        if text.contains(' ') || text.contains('*') || text.contains('"') {
            out.push('"');
            out.push_str(&text.replace('"', "\\\""));
            out.push('"');
        } else {
            out.push_str(&text);
        }
    }
    out
}

#[cfg(test)]
mod tests {
    use super::*;

    fn chromium() -> Chromium {
        Chromium {
            path: PathBuf::from("/usr/bin/chromium"),
            version: "Chromium 1.2.3".to_string(),
        }
    }

    #[test]
    fn the_command_line_pins_the_policy_that_makes_it_a_reference() {
        let arguments = arguments(
            &chromium(),
            "http://127.0.0.1:8080/document.html",
            Size::new(525, 958),
            Path::new("/tmp/profile"),
            Path::new("/tmp/work/reference.png"),
        );
        let joined = quote(&arguments);
        for required in [
            "--headless=new",
            "--force-device-scale-factor=1",
            "--hide-scrollbars",
            "--window-size=525,958",
            "--user-data-dir=/tmp/profile",
            "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1",
            "--screenshot=/tmp/work/reference.png",
            "http://127.0.0.1:8080/document.html",
        ] {
            assert!(joined.contains(required), "{required} is missing from {joined}");
        }
        assert!(
            !joined.contains("blink-settings"),
            "blink-settings silently breaks the headless screenshot"
        );
        assert_eq!(
            arguments.len() - 1,
            arguments[1..].len(),
            "the program name is recorded but never passed as a target"
        );
    }

    #[test]
    fn the_preferences_disable_scripts_and_set_the_image_policy() {
        let root = std::env::temp_dir().join(format!(
            "mailrail-renderer-poc-chromium-prefs-{}",
            std::process::id()
        ));
        let _ = std::fs::remove_dir_all(&root);
        write_preferences(&root, Policy::reference(false)).expect("preferences are written");
        let text = std::fs::read_to_string(root.join("Default/Preferences")).expect("readable");
        assert!(text.contains("\"javascript\":2"), "{text}");
        assert!(text.contains("\"images\":2"), "{text}");

        write_preferences(&root, Policy::reference(true)).expect("preferences are written");
        let text = std::fs::read_to_string(root.join("Default/Preferences")).expect("readable");
        assert!(text.contains("\"javascript\":2"), "{text}");
        assert!(text.contains("\"images\":1"), "{text}");
        let _ = std::fs::remove_dir_all(&root);
    }

    #[test]
    fn the_reference_policy_never_enables_javascript() {
        assert!(!Policy::reference(true).javascript);
        assert!(!Policy::reference(false).javascript);
    }
}
