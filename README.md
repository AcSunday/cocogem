<div align="center">

# Cocogem

**Give your task a team.**

Let Claude Code, Codex, Antigravity, Pi, and OpenCode discuss, research, develop, and review in one workspace.

[![CI](https://github.com/AcSunday/cocogem/actions/workflows/ci.yml/badge.svg)](https://github.com/AcSunday/cocogem/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/Go-1.26.11+-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Node.js](https://img.shields.io/badge/Node.js-22.12+-339933?logo=node.js&logoColor=white)](https://nodejs.org/)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![PRs Welcome](https://img.shields.io/badge/PRs-welcome-brightgreen.svg)](CONTRIBUTING.md)

**English** | [简体中文](README.zh-CN.md)

[Website](https://acsunday.github.io/cocogem/) · [Quick Start](#quick-start) · [Features](#what-it-does) · [Product Guide](docs/product.md) · [Contributing](CONTRIBUTING.md)

</div>

## Why Cocogem?

You already have a few AI CLIs you rely on, but you still move context between terminals, relay opinions, and ask the next agent to review the work. The more complex the task, the more time goes into coordination.

Cocogem brings them into one local workspace. Describe your goal; members divide the work, hand off tasks, and check each other's results. Conversations, sources, and deliverables stay available for review. Each member can use a different CLI and model, reusing your existing API keys, endpoints, providers, and model settings without an extra Cocogem model key or a new login.

## See It in Action

![Cocogem collaboration workspace](docs/screenshots/en/conversation-dark.png)

![Cocogem Pixel Cat R&D Studio](docs/screenshots/en/studio-dark.png)

<details>
<summary>Light mode and mobile</summary>

![Light mode](docs/screenshots/en/conversation-light.png)

<img src="docs/screenshots/en/conversation-mobile.png" alt="Mobile conversation" width="320" />

</details>

These screenshots use synthetic data to demonstrate the interface. They do not establish the quality of real model research or deliverables.

## Quick Start

You need Go 1.26.11+ within the 1.26 series, Node.js 22.12+ (24 LTS recommended), npm, and at least one working local agent CLI.

```sh
git clone https://github.com/AcSunday/cocogem.git
cd cocogem
make setup
make dev
```

Open [http://127.0.0.1:5173](http://127.0.0.1:5173):

1. On first use, choose a language, then set and confirm a local password of 12–128 characters.
2. Describe your goal or pick a starter in Overview to fill the draft. Press Enter or click Send when ready. The first submission creates an unnamed project, a conversation and editable default member profiles from your configured CLIs.
3. Research needs no project directory. Select a local directory for engineering work. Permission is global with two tiers: new installations default to sandboxed (`workspace_autonomous`) mode alongside `full_access`; the Composer and Insights → Settings → Execution permissions stay synchronized, and a per-turn **Plan only** toggle keeps a turn read-only without changing global permissions.
4. Use `@` or natural language to address members, or let the coordinator choose. Durable tasks, goal revisions, budgets and completion records continue across sessions and restarts.

Enter sends; Shift+Enter inserts a newline. Member completion and IME confirmation are supported. The local access password unlocks the web interface independently of the CLI's model credentials.

### Run a Build

```sh
make build
./dist/cocogem-server
```

Open [http://127.0.0.1:8741](http://127.0.0.1:8741). Keep `dist/cocogem-server` alongside `dist/web/`. Node.js is not required at runtime; the local agent CLIs are still required.

Use `COCOGEM_DATA_DIR` to choose the data directory and `--allow-root /absolute/project` to restrict workspace directories. Proxy, search, timeout, and backup settings are covered in the [product guide (Chinese)](docs/product.md#配置与启动).

### macOS Desktop App

A lightweight Tauri v2 desktop app (`macOS 14+`, Apple Silicon) wraps `cocogem-server` as a local sidecar with native menu bar controls, Finder-safe login shell `PATH` discovery, overlay titlebar integration, and free Minisign-verified auto-updates hosted on GitHub Releases (`latest.json`).

- **Download:** grab the latest [Cocogem-macOS-arm64.dmg](https://github.com/AcSunday/cocogem/releases/latest/download/Cocogem-macOS-arm64.dmg) (or browse [GitHub Releases](https://github.com/AcSunday/cocogem/releases/latest)) and drag `Cocogem.app` into `/Applications`.
- **First launch (free ad-hoc signing):** because no paid Apple notarization is used, clear quarantine once with `xattr -dr com.apple.quarantine /Applications/Cocogem.app` (or approve via **System Settings → Privacy & Security → Open Anyway**).
- **Build locally:** run `make desktop-setup && make desktop-build` (requires Rust stable). Local agent CLIs are still required.

## What It Does

| Capability | How it works |
| --- | --- |
| Tasks and notifications | Decisions come first, followed by results ready for review and work in progress. Each goal shows priority, progress across subtasks, reviews and concise issue notes. Notifications link to the corresponding task or conversation. |
| Dynamic collaboration | Use `@` or natural language; a single dynamic kernel routes explicit `@` recipients directly or hands unaddressed turns to the coordinator, which answers directly, organizes intra-run `handoff_task` collaboration (`delegate` or peer-to-peer `relay`), or spawns durable child tasks with `delegate_task` and automatic convergence wakeup |
| Research and analysis | Search and read sources, run deterministic `analyze_csv` statistics and SVG charts on captured CSVs, challenge findings via independent critique, and converge to cited research reports |
| Engineering and PR delivery | Choose a folder containing several services. Members find the affected repositories, work and test in separate worktrees, then check each rollout stage. Confirmed merges survive partial failures. Cleanup preserves active work and uncertain files. |
| Automatic acceptance | Grant PR creation, acceptance and merging separately for a repository and branch. Only independently verified, reversible low-risk GitHub PRs satisfying branch protection can merge automatically. Enable verified internal reports separately in Insights → Settings → Collaboration. All grants start off. |
| Task outcomes | In Insights → Token usage, compare human intervention, autonomous completion, acceptance, merges, time, rework, reported misses and model usage per goal. Unchecked results remain unknown. |
| Shared skills | 16 built-in skills load on demand. Members can consult a method guide, verify sources and changes, evaluate outcomes, learn from corrections and explain decisions in plain language. |
| Reusable members | Share global profiles across workspaces with roles, models, execution options, and 10 unique built-in pixel cat personas (Ragdoll, Siamese, Maine Coon, Orange Tabby, Dragon Li, Tuxedo, Calico, British Blue, Silver Shaded, Black Cat); workspace membership manages links and enablement |
| Pixel Cat R&D Studio | Open Studio in the top navigation for a workspace-level live pixel workshop synced with every member's cat persona, A2A relay flow, inline gatekeeper approvals, deliverable gem shelf, and quick command dispatch. The windows follow your theme and the floating crew card keeps the room in place |
| Global permissions | Choose sandboxed (`workspace_autonomous`) or full-access (`full_access`) mode plus per-turn `Plan only`; extra operations offer once, conversation-wide (by action tier and directory subtree) or deny |
| Sources and deliverables | Inspect captured sources, exact report versions, and human feedback; download Markdown reports and delivered files |
| Long tasks and recovery | Stream output, run independent tasks in parallel, stop tasks, retry failed member steps, wait and wake durably, and resume from checkpoints while retaining completed steps and history |
| Collaboration budget | Configure future root defaults (`2/80/150/8/4/8/4` for rework rounds, max handoffs, auto-continuations, parallel branches, writer branches, fix rounds, and no-progress failures) globally; each root keeps a separate ledger shared by its children and retries, adjustable live on the task |
| Insights and settings | Filter by project, member, and CLI at the top of the usage report. Review recent attempts ten at a time. Each settings category opens its own page. Select a member to edit their profile or choose the default coordinator. Turn off automatic learning under Learning to keep existing memories and handle only explicit requests for new ones |
| Everyday workspace tools | Copy or re-edit your prompts, choose a perspective from the stacked avatars, expand completed runs, search, rename and restore conversations, and choose light, dark or system appearance |

Sandboxed (`workspace_autonomous`) command execution uses macOS Seatbelt or a probed Linux `bwrap` boundary, failing closed on unsupported or unverified hosts (`linux_bwrap_userns_unavailable`). Unpromoted single-member chats write directly to the bound directory inside the OS sandbox, pure-local tasks write to isolated candidate worktrees, and remote-connected Git projects use clean detached worktrees from `origin/<base_branch>` with lazy task branches; restart recovery can requeue a step whose process stopped without a committed result. See the [product guide (Chinese)](docs/product.md#工具与执行边界) and [historical acceptance record](docs/archive/2026-11-08-permissions-and-ui-acceptance.md) for tested versions, paths and remaining limits.

![Task list with sample decisions, reviews and progress](docs/screenshots/en/tasks.png)

### Supported CLIs

| CLI | Command | Web integration |
| --- | --- | --- |
| Claude Code | `claude` | Bidirectional stream-json approvals, scoped MCP and native tools with per-operation execution boundaries |
| Codex | `codex` | On verified macOS versions, app-server with a restricted project/task permission profile; outside operations use scoped host tools because native approvals cannot express a one-call outside scope |
| Antigravity | `agy` | stream-json with PreToolUse/PostToolUse hooks, scoped MCP and per-call sandboxed native execution |
| Pi | `pi` | RPC with a private tool extension, scoped MCP and execution-before-effect approvals |
| OpenCode | `opencode` | Private v2 server with an execution-before-effect plugin; live text deltas, scoped MCP and model thinking variants |

Availability depends on the installed CLI's protocol, isolation capabilities, and actual model connection. An installed CLI does not imply a verified connection. Open Insights → Settings → Service for diagnostics and connection verification.

## How It Works

```text
Your task
   ↓
Web workspace · Members and routing · Shared skills
   ↓
Go service · Plans and permissions · Scoped MCP · Sources and checkpoints
   ↓
Claude Code / Codex / Antigravity / Pi / OpenCode
   ↓
Shared conversations · Independent review · Versioned deliverables
```

The backend uses Go's standard library HTTP server and SQLite; the frontend uses React, TypeScript, and Vite. Data is stored locally. Model services receive the content needed for a task, and search services receive queries. See [SECURITY.md](SECURITY.md) for the full boundaries. Cocogem currently serves a single local user and only listens on loopback addresses.

## Contributing

Report problems through [Issues](https://github.com/AcSunday/cocogem/issues), or send a focused pull request. Read the [contribution guide](CONTRIBUTING.md) and [product guide (Chinese)](docs/product.md) before you start.

GitHub Actions runs only `make test` on pushes and pull requests. Other local validation commands are listed below.

```sh
make test             # Go, native CLI fixtures, frontend unit tests, lint, and type checks
make check-contract   # Regenerate contracts and check for changes against HEAD
make e2e              # Build, production service smoke, and browser tests
make verify-redesign  # Real CLI: first question, task, global permissions and budget
make security         # Credential checks and dependency vulnerability scans
```

Before your first browser test, run `npx playwright install chromium` in `web/`, or use an installed Chrome with `PLAYWRIGHT_CHANNEL=chrome make e2e`.

By default, `make test` and `make e2e` use temporary processes and synthetic data without model credentials. `make probe-cli` and `make probe-isolation` check installed CLIs against a local fake model for protocol and isolation behavior. `make verify-redesign` uses an isolated data directory but calls a real configured CLI and may incur provider usage; its result applies only to that connection and journey. It uses installed Chrome by default; `PLAYWRIGHT_CHANNEL` can select another browser channel. `make check-contract` also fails when the generated files contain intended uncommitted changes against HEAD.

## Acknowledgments and License

Thanks to [Clowder AI](https://github.com/zts212653/clowder-ai) for inspiration on multi-agent collaboration, shared skills, and project presentation, and to [Cat Cafe Tutorials](https://github.com/zts212653/cat-cafe-tutorials) for the introductory CLI examples.

The delivery and research skills draw on [pstack](https://github.com/cursor/plugins/tree/main/pstack) for testing real outcomes and looking for counterexamples.

Licensed under the [MIT License](LICENSE). Dependency licenses are listed in [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt).
