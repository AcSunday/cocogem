use std::collections::HashMap;
use std::io::Read;
use std::path::PathBuf;
use std::process::{Command, Stdio};
use std::time::{Duration, Instant};

const SHELL_ENV_TIMEOUT: Duration = Duration::from_secs(3);

/// Env vars that are meaningful when passed explicitly to the desktop launcher
/// (for isolated testing, custom data dirs, or proxy overrides) and must win
/// over whatever the user's login shell exports.
fn is_override_key(key: &str) -> bool {
    key.starts_with("COCOGEM_")
        || matches!(
            key,
            "HTTPS_PROXY" | "https_proxy" | "HTTP_PROXY" | "http_proxy" | "ALL_PROXY" | "all_proxy"
        )
}

/// Resolves the user's login-shell environment so GUI launches from Finder,
/// Spotlight, or Dock can still discover CLIs installed via Homebrew, nvm,
/// cargo, go, bun, or ~/.local/bin.
pub fn resolve_shell_env() -> HashMap<String, String> {
    let mut env_map: HashMap<String, String> = std::env::vars().collect();

    if let Some(shell_env) = read_login_shell_env() {
        for (key, value) in shell_env {
            if is_override_key(&key) && env_map.contains_key(&key) {
                continue;
            }
            env_map.insert(key, value);
        }
    }

    let existing_path = env_map.get("PATH").map(String::as_str).unwrap_or("");
    let home = env_map
        .get("HOME")
        .map(PathBuf::from)
        .or_else(|| std::env::var_os("HOME").map(PathBuf::from));
    let merged_path = merge_path_entries(existing_path, home.as_deref());
    if !merged_path.is_empty() {
        env_map.insert("PATH".to_string(), merged_path);
    }

    env_map
}

fn read_login_shell_env() -> Option<HashMap<String, String>> {
    let shell = std::env::var("SHELL")
        .ok()
        .filter(|s| !s.trim().is_empty())
        .unwrap_or_else(|| "/bin/zsh".to_string());

    for args in [
        &["-l", "-i", "-c", "env -0"][..],
        &["-l", "-c", "env -0"][..],
    ] {
        if let Some(output) = run_with_timeout(&shell, args, SHELL_ENV_TIMEOUT) {
            let parsed = parse_nul_env(&output);
            if parsed.contains_key("PATH") {
                return Some(parsed);
            }
        }
    }
    None
}

fn run_with_timeout(program: &str, args: &[&str], timeout: Duration) -> Option<Vec<u8>> {
    let mut child = Command::new(program)
        .args(args)
        .stdin(Stdio::null())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .ok()?;

    let mut stdout = child.stdout.take()?;
    let (tx, rx) = std::sync::mpsc::channel();
    std::thread::spawn(move || {
        let mut buf = Vec::new();
        let _ = stdout.read_to_end(&mut buf);
        let _ = tx.send(buf);
    });

    let deadline = Instant::now() + timeout;
    loop {
        match child.try_wait() {
            Ok(Some(status)) => {
                if !status.success() {
                    return None;
                }
                return rx.recv_timeout(Duration::from_millis(250)).ok();
            }
            Ok(None) => {
                if Instant::now() >= deadline {
                    let _ = child.kill();
                    let _ = child.wait();
                    return None;
                }
                std::thread::sleep(Duration::from_millis(20));
            }
            Err(_) => return None,
        }
    }
}

pub fn parse_nul_env(bytes: &[u8]) -> HashMap<String, String> {
    let mut map = HashMap::new();
    for entry in bytes.split(|&b| b == 0) {
        if entry.is_empty() {
            continue;
        }
        let text = String::from_utf8_lossy(entry);
        if let Some((key, value)) = text.split_once('=') {
            if !key.is_empty()
                && !key.contains(char::is_whitespace)
                && key
                    .bytes()
                    .all(|b| b.is_ascii_alphanumeric() || b == b'_')
            {
                map.insert(key.to_string(), value.to_string());
            }
        }
    }
    map
}

pub fn merge_path_entries(existing: &str, home: Option<&std::path::Path>) -> String {
    let mut entries: Vec<String> = existing
        .split(':')
        .filter(|s| !s.is_empty())
        .map(String::from)
        .collect();

    let mut extras = vec![
        "/opt/homebrew/bin".to_string(),
        "/opt/homebrew/sbin".to_string(),
        "/usr/local/bin".to_string(),
        "/usr/local/go/bin".to_string(),
        "/usr/bin".to_string(),
        "/bin".to_string(),
        "/usr/sbin".to_string(),
        "/sbin".to_string(),
    ];
    if let Some(home) = home {
        for rel in [
            ".local/bin",
            ".cargo/bin",
            "go/bin",
            ".bun/bin",
            ".npm-global/bin",
            ".volta/bin",
        ] {
            extras.push(home.join(rel).to_string_lossy().into_owned());
        }
    }

    for extra in extras {
        if !entries.iter().any(|e| e == &extra) {
            entries.push(extra);
        }
    }
    entries.join(":")
}

/// Reads the macOS OS-configured HTTP/HTTPS/SOCKS proxy via `scutil --proxy`
/// (matching `cmd/cocogem-server/system_proxy.go`) so the desktop updater
/// honors system proxies without consulting PAC scripts or credentials.
pub fn detect_macos_system_proxy() -> Option<String> {
    if !cfg!(target_os = "macos") {
        return None;
    }
    let output = run_with_timeout("/usr/sbin/scutil", &["--proxy"], Duration::from_secs(3))?;
    let text = String::from_utf8_lossy(&output);
    parse_scutil_proxy(&text)
}

pub fn parse_scutil_proxy(output: &str) -> Option<String> {
    let mut values: HashMap<&str, &str> = HashMap::new();
    for line in output.lines() {
        if let Some((key, value)) = line.trim().split_once(" : ") {
            values.insert(key.trim(), value.trim());
        }
    }
    for (enable, host_key, port_key, scheme) in [
        ("HTTPSEnable", "HTTPSProxy", "HTTPSPort", "http"),
        ("HTTPEnable", "HTTPProxy", "HTTPPort", "http"),
        ("SOCKSEnable", "SOCKSProxy", "SOCKSPort", "socks5"),
    ] {
        if values.get(enable).copied() != Some("1") {
            continue;
        }
        let host = values.get(host_key).copied().unwrap_or("");
        let port = values.get(port_key).copied().unwrap_or("");
        if host.is_empty() || port.is_empty() {
            continue;
        }
        let Ok(num) = port.parse::<u16>() else {
            continue;
        };
        if num == 0 {
            continue;
        }
        let formatted_host = if host.contains(':') && !host.starts_with('[') {
            format!("[{host}]")
        } else {
            host.to_string()
        };
        return Some(format!("{scheme}://{formatted_host}:{num}"));
    }
    None
}

/// Resolves Cocogem's data directory consistently with `cmd/cocogem-server`.
pub fn resolve_data_dir() -> Option<PathBuf> {
    if let Ok(explicit) = std::env::var("COCOGEM_DATA_DIR") {
        if !explicit.trim().is_empty() {
            return Some(PathBuf::from(explicit));
        }
    }
    let home = std::env::var_os("HOME").map(PathBuf::from)?;
    if cfg!(target_os = "macos") {
        Some(home.join("Library/Application Support/cocogem"))
    } else {
        Some(home.join(".config/cocogem"))
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::path::Path;

    #[test]
    fn parses_nul_env_and_skips_noise() {
        let raw = b"PATH=/opt/homebrew/bin:/usr/bin\0oh my prompt\0HOME=/Users/test\0BAD KEY=1\0EMPTY=\0";
        let map = parse_nul_env(raw);
        assert_eq!(map.get("PATH").map(String::as_str), Some("/opt/homebrew/bin:/usr/bin"));
        assert_eq!(map.get("HOME").map(String::as_str), Some("/Users/test"));
        assert_eq!(map.get("EMPTY").map(String::as_str), Some(""));
        assert!(!map.contains_key("BAD KEY"));
    }

    #[test]
    fn merges_path_without_duplicates() {
        let merged = merge_path_entries("/opt/homebrew/bin:/usr/bin", Some(Path::new("/Users/dev")));
        let parts: Vec<&str> = merged.split(':').collect();
        assert_eq!(parts[0], "/opt/homebrew/bin");
        assert_eq!(parts.iter().filter(|&&p| p == "/opt/homebrew/bin").count(), 1);
        assert!(parts.contains(&"/usr/local/bin"));
        assert!(parts.contains(&"/usr/local/go/bin"));
        assert!(parts.contains(&"/Users/dev/.cargo/bin"));
    }

    #[test]
    fn parses_scutil_proxy_priority() {
        let sample = r#"<dictionary> {
  HTTPEnable : 1
  HTTPPort : 18080
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 1
  HTTPSPort : 18443
  HTTPSProxy : proxy.example
  SOCKSEnable : 1
  SOCKSPort : 11080
  SOCKSProxy : 127.0.0.1
}"#;
        assert_eq!(
            parse_scutil_proxy(sample).as_deref(),
            Some("http://proxy.example:18443")
        );
        let ipv6 = "HTTPEnable : 1\nHTTPPort : 7890\nHTTPProxy : ::1\n";
        assert_eq!(
            parse_scutil_proxy(ipv6).as_deref(),
            Some("http://[::1]:7890")
        );
        let disabled = "HTTPEnable : 0\nHTTPPort : 7890\nHTTPProxy : 127.0.0.1\n";
        assert_eq!(parse_scutil_proxy(disabled), None);
    }
}
