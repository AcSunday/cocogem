use std::collections::VecDeque;
use std::io::{BufRead, BufReader};
use std::path::PathBuf;
use std::process::{Child, ChildStdin, Command, Stdio};
use std::sync::{mpsc, Arc, Mutex};
use std::time::{Duration, Instant};

use tauri::{AppHandle, Manager};
use url::Url;

use crate::env;

const READY_PREFIX: &str = "COCOGEM_READY ";
const DEFAULT_LISTEN: &str = "127.0.0.1:8741";
const STARTUP_TIMEOUT: Duration = Duration::from_secs(20);
const SHUTDOWN_TIMEOUT: Duration = Duration::from_secs(8);
const STDERR_RING_LIMIT: usize = 40;

pub struct RunningServer {
    child: Child,
    stdin: Option<ChildStdin>,
    pub origin: Url,
}

#[derive(Default)]
pub struct ServerManager {
    inner: Mutex<Option<RunningServer>>,
}

impl ServerManager {
    pub fn origin(&self) -> Option<Url> {
        self.inner
            .lock()
            .ok()
            .and_then(|guard| guard.as_ref().map(|s| s.origin.clone()))
    }

    pub fn start(&self, app: &AppHandle) -> Result<Url, String> {
        if let Some(existing) = self.origin() {
            return Ok(existing);
        }

        let server_bin = resolve_server_binary()?;
        let web_dir = resolve_web_dir(app)?;
        let preferred_listen = std::env::var("COCOGEM_DESKTOP_LISTEN")
            .ok()
            .filter(|s| !s.trim().is_empty())
            .unwrap_or_else(|| DEFAULT_LISTEN.to_string());

        let shell_env = env::resolve_shell_env();
        let mut cmd = Command::new(&server_bin);
        cmd.args([
            "--listen",
            &preferred_listen,
            "--fallback-port",
            "--exit-on-stdin-eof",
            "--web-dir",
        ])
        .arg(&web_dir)
        .env_clear()
        .envs(shell_env)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());

        let mut child = cmd
            .spawn()
            .map_err(|err| format!("Failed to start {}: {err}", server_bin.display()))?;

        let stdin = child.stdin.take();
        let stdout = child
            .stdout
            .take()
            .ok_or_else(|| "Failed to capture server stdout".to_string())?;
        let stderr = child.stderr.take();

        let stderr_lines: Arc<Mutex<VecDeque<String>>> = Arc::new(Mutex::new(VecDeque::new()));
        if let Some(stderr) = stderr {
            let ring = Arc::clone(&stderr_lines);
            std::thread::spawn(move || {
                let reader = BufReader::new(stderr);
                for line in reader.lines().map_while(Result::ok) {
                    if let Ok(mut buf) = ring.lock() {
                        if buf.len() >= STDERR_RING_LIMIT {
                            buf.pop_front();
                        }
                        buf.push_back(line);
                    }
                }
            });
        }

        let (ready_tx, ready_rx) = mpsc::channel::<Result<Url, String>>();
        std::thread::spawn(move || {
            let reader = BufReader::new(stdout);
            let mut sent = false;
            for line in reader.lines().map_while(Result::ok) {
                if !sent {
                    if let Some(url) = parse_ready_line(&line) {
                        let _ = ready_tx.send(Ok(url));
                        sent = true;
                    }
                }
            }
            if !sent {
                let _ = ready_tx.send(Err("cocogem-server exited before reporting ready".into()));
            }
        });

        let deadline = Instant::now() + STARTUP_TIMEOUT;
        let origin = loop {
            match ready_rx.recv_timeout(Duration::from_millis(100)) {
                Ok(Ok(url)) => break url,
                Ok(Err(msg)) => {
                    let _ = child.kill();
                    let _ = child.wait();
                    let details = format_stderr(&stderr_lines);
                    return Err(if details.is_empty() {
                        msg
                    } else {
                        format!("{msg}\n{details}")
                    });
                }
                Err(mpsc::RecvTimeoutError::Disconnected) => {
                    let _ = child.kill();
                    let _ = child.wait();
                    let details = format_stderr(&stderr_lines);
                    return Err(format!("cocogem-server closed stdout unexpectedly\n{details}"));
                }
                Err(mpsc::RecvTimeoutError::Timeout) => {
                    if let Ok(Some(status)) = child.try_wait() {
                        let details = format_stderr(&stderr_lines);
                        return Err(format!(
                            "cocogem-server exited early ({status})\n{details}"
                        ));
                    }
                    if Instant::now() >= deadline {
                        let _ = child.kill();
                        let _ = child.wait();
                        let details = format_stderr(&stderr_lines);
                        return Err(format!(
                            "Timed out waiting for cocogem-server after {}s\n{details}",
                            STARTUP_TIMEOUT.as_secs()
                        ));
                    }
                }
            }
        };

        let mut guard = self
            .inner
            .lock()
            .map_err(|_| "Server manager mutex poisoned".to_string())?;
        *guard = Some(RunningServer {
            child,
            stdin,
            origin: origin.clone(),
        });
        Ok(origin)
    }

    /// Gracefully stops `cocogem-server` (closes stdin EOF guard, sends SIGTERM,
    /// waits for SQLite flush/close, then force kills if still alive).
    pub fn shutdown(&self) {
        let server = self.inner.lock().ok().and_then(|mut guard| guard.take());
        let Some(mut server) = server else {
            return;
        };
        drop(server.stdin.take());
        #[cfg(unix)]
        {
            let pid = server.child.id().to_string();
            let _ = Command::new("/bin/kill")
                .args(["-TERM", &pid])
                .stdin(Stdio::null())
                .stdout(Stdio::null())
                .stderr(Stdio::null())
                .status();
        }
        let deadline = Instant::now() + SHUTDOWN_TIMEOUT;
        while Instant::now() < deadline {
            match server.child.try_wait() {
                Ok(Some(_)) => return,
                Ok(None) => std::thread::sleep(Duration::from_millis(50)),
                Err(_) => break,
            }
        }
        let _ = server.child.kill();
        let _ = server.child.wait();
    }
}

fn format_stderr(ring: &Arc<Mutex<VecDeque<String>>>) -> String {
    ring.lock()
        .map(|buf| buf.iter().cloned().collect::<Vec<_>>().join("\n"))
        .unwrap_or_default()
}

fn resolve_server_binary() -> Result<PathBuf, String> {
    let exe = std::env::current_exe()
        .map_err(|err| format!("Failed to locate desktop executable: {err}"))?;
    let exe_dir = exe
        .parent()
        .ok_or_else(|| "Desktop executable has no parent directory".to_string())?;

    let bundled = exe_dir.join("cocogem-server");
    if bundled.is_file() {
        return Ok(bundled);
    }

    let arch = if cfg!(target_arch = "aarch64") {
        "aarch64"
    } else {
        "x86_64"
    };
    let os = if cfg!(target_os = "macos") {
        "apple-darwin"
    } else {
        "unknown-linux-gnu"
    };
    let triple_name = format!("cocogem-server-{arch}-{os}");

    let next_to_exe = exe_dir.join(&triple_name);
    if next_to_exe.is_file() {
        return Ok(next_to_exe);
    }

    let manifest_candidate = PathBuf::from(env!("CARGO_MANIFEST_DIR"))
        .join("binaries")
        .join(&triple_name);
    if manifest_candidate.is_file() {
        return Ok(manifest_candidate);
    }

    Err(format!(
        "Could not find cocogem-server sidecar next to {} or at {}",
        exe.display(),
        manifest_candidate.display()
    ))
}

fn resolve_web_dir(app: &AppHandle) -> Result<PathBuf, String> {
    if let Ok(resource_dir) = app.path().resource_dir() {
        let bundled = resource_dir.join("web");
        if bundled.join("index.html").is_file() {
            return Ok(bundled);
        }
    }
    if let Ok(exe) = std::env::current_exe() {
        if let Some(exe_dir) = exe.parent() {
            let relative = exe_dir.join("..").join("Resources").join("web");
            let candidate = std::fs::canonicalize(&relative).unwrap_or(relative);
            if candidate.join("index.html").is_file() {
                return Ok(candidate);
            }
        }
    }
    let dev_candidate = PathBuf::from(env!("CARGO_MANIFEST_DIR"))
        .join("resources")
        .join("web");
    if dev_candidate.join("index.html").is_file() {
        return Ok(dev_candidate);
    }
    let workspace_candidate = PathBuf::from(env!("CARGO_MANIFEST_DIR"))
        .join("..")
        .join("..")
        .join("web")
        .join("dist");
    if workspace_candidate.join("index.html").is_file() {
        return Ok(workspace_candidate);
    }
    Err("Could not locate built frontend assets (web/index.html)".into())
}

pub fn parse_ready_line(line: &str) -> Option<Url> {
    let raw = line.trim().strip_prefix(READY_PREFIX)?.trim();
    let parsed = Url::parse(raw).ok()?;
    if parsed.scheme() != "http" {
        return None;
    }
    match parsed.host_str()? {
        "127.0.0.1" | "::1" | "[::1]" => parsed.port().map(|_| parsed),
        _ => None,
    }
}

pub fn is_same_origin(target: &Url, allowed: &Url) -> bool {
    target.scheme() == allowed.scheme()
        && target.host_str() == allowed.host_str()
        && target.port_or_known_default() == allowed.port_or_known_default()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_valid_loopback_ready_lines() {
        let url = parse_ready_line("COCOGEM_READY http://127.0.0.1:8741/").unwrap();
        assert_eq!(url.as_str(), "http://127.0.0.1:8741/");
        assert!(parse_ready_line("Cocogem: http://127.0.0.1:8741/").is_none());
        assert!(parse_ready_line("COCOGEM_READY http://0.0.0.0:8741/").is_none());
        assert!(parse_ready_line("COCOGEM_READY https://127.0.0.1:8741/").is_none());
        assert!(parse_ready_line("COCOGEM_READY http://example.com:8741/").is_none());
    }

    #[test]
    fn checks_exact_loopback_origin() {
        let base = Url::parse("http://127.0.0.1:8741/").unwrap();
        assert!(is_same_origin(
            &Url::parse("http://127.0.0.1:8741/api/v1/system").unwrap(),
            &base
        ));
        assert!(!is_same_origin(
            &Url::parse("http://127.0.0.1:9999/").unwrap(),
            &base
        ));
        assert!(!is_same_origin(
            &Url::parse("https://github.com/AcSunday/cocogem").unwrap(),
            &base
        ));
    }
}
