# Web Deployment & Running from Source

**English** | [简体中文](web-deployment.zh-CN.md)

If you use macOS 14+ (Apple Silicon), you can directly download the latest [Cocogem-macOS-arm64.dmg](https://github.com/AcSunday/cocogem/releases/latest/download/Cocogem-macOS-arm64.dmg) without installing Go or Node.js. Follow this guide to run on Linux, self-host the local web server, or build and develop from source.

## Prerequisites

- **Go**: 1.26.11+ within the 1.26 series
- **Node.js**: 22.12+ (24 LTS recommended) and npm (build time only; the standalone built server does not require Node.js at runtime)
- **Local Agent CLI**: at least one installed, working local CLI (`claude`, `codex`, `agy`, `pi`, or `opencode`)

## Development Mode

```sh
git clone https://github.com/AcSunday/cocogem.git
cd cocogem
make setup
make dev
```

Open [http://127.0.0.1:5173](http://127.0.0.1:5173) (hot-reloading frontend proxying the local Go backend).

## Build & Run Standalone Server

```sh
make build
./dist/cocogem-server
```

Open [http://127.0.0.1:8741](http://127.0.0.1:8741). Keep `dist/cocogem-server` alongside `dist/web/`. Node.js is not required at runtime; local agent CLIs are still required.

## Common Flags & Data Directory

| Flag / Environment Variable | Default & Purpose |
| --- | --- |
| `--listen` | Defaults to `127.0.0.1:8741`; loopback addresses only |
| `--fallback-port` | Optional; falls back to an ephemeral loopback port if the preferred port is in use |
| `--web-dir` | Prefers `web/` next to the binary, falling back to `web/dist` |
| `--allow-root` | Repeatable, e.g. `--allow-root /absolute/project`, to restrict bindable project directories |
| `COCOGEM_DATA_DIR` | Defaults to `~/Library/Application Support/cocogem` on macOS and `~/.config/cocogem` on Linux |

> **Note**: The macOS desktop app and standalone web server share the same default data directory. **Do not run both instances against the same data directory at the same time** to avoid SQLite lock contention or port conflicts.

For full proxy, search, timeout, concurrency, and backup/restore settings, see the [Product Guide (Chinese)](product.md#配置与启动) and [Security](../SECURITY.md).

## Local Verification Commands

```sh
make test            # Go, CLI fixtures, web unit tests, lint & typecheck
make check-contract  # Regenerate API contracts and diff against HEAD
make e2e             # Production build, smoke & Playwright browser tests
make security        # Secret checks & vulnerability scans
```

See [Contributing](../CONTRIBUTING.md) for the full development and contribution workflow.
