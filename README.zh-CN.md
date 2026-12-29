<div align="center">

# Cocogem

**把问题交给一个团队。**

让 Claude Code、Codex、Antigravity、Pi 和 OpenCode 在同一个工作空间里讨论、研究、开发与复核。

[![CI](https://github.com/AcSunday/cocogem/actions/workflows/ci.yml/badge.svg)](https://github.com/AcSunday/cocogem/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/Go-1.26.11+-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![Node.js](https://img.shields.io/badge/Node.js-22.12+-339933?logo=node.js&logoColor=white)](https://nodejs.org/)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![PRs Welcome](https://img.shields.io/badge/PRs-welcome-brightgreen.svg)](CONTRIBUTING.md)

[English](README.md) | **简体中文**

[官网](https://acsunday.github.io/cocogem/) · [快速开始](#快速开始) · [功能](#能做什么) · [产品文档](docs/product.md) · [参与贡献](CONTRIBUTING.md)

</div>

## 为什么做 Cocogem？

你已经有几个常用的 AI CLI，却还要在终端之间搬运上下文、转述意见、催下一位成员复核。任务越复杂，这些协调工作越容易淹没问题本身。

Cocogem 把它们放进同一个本地工作空间：你描述目标，成员分工、交接并检查彼此的结果，最后留下可回看的对话、来源和交付物。成员可以使用不同的 CLI 和模型，复用你已有的 API Key、服务地址、供应商及模型设置，无需额外的 Cocogem 模型密钥或重新登录。

## 看看界面

![Cocogem 协作会话](docs/screenshots/zh/conversation-dark.png)

![Cocogem 像素猫猫研发室](docs/screenshots/zh/studio-dark.png)

<details>
<summary>浅色模式与移动端</summary>

![浅色模式](docs/screenshots/zh/conversation-light.png)

<img src="docs/screenshots/zh/conversation-mobile.png" alt="移动端会话" width="320" />

</details>

界面示例使用合成资料，展示产品交互；不代表真实模型的研究或交付质量。

## 快速开始

准备 Go 1.26.11+（1.26 系列）、Node.js 22.12+（建议 24 LTS）和 npm，以及至少一个已能正常使用的本机 CLI。

```sh
git clone https://github.com/AcSunday/cocogem.git
cd cocogem
make setup
make dev
```

打开 [http://127.0.0.1:5173](http://127.0.0.1:5173)：

1. 首次使用时选择界面语言，设置并确认 12–128 个字符的本地访问密码。
2. 输入目标，或先点总览的场景示例填入草稿。按 Enter 或点击发送后才会提交。首次发送会在同一事务中创建「未命名项目」、会话和可编辑的默认成员档案；复用已配置的 CLI，不要求先完成成员或项目向导。
3. 研究不需要工程目录；工程工作就地选择目录。权限全局统一为两档：首次初始化默认「沙箱自主」（`workspace_autonomous`），另可选「完全访问」（`full_access`）；输入框与「洞察 → 设置 → 执行权限」同步，输入框另有单轮「仅规划」开关在不改变全局权限的前提下锁定本轮只读。
4. 用 `@` 指定成员，或用自然语言描述如何协作。持久任务、目标修订、预算和验收记录可跨会话、跨重启继续。

Enter 发送，Shift+Enter 换行；支持中文输入法确认和成员补全。本地访问密码只用于解锁网页，与 CLI 的模型凭据独立。

### 构建后运行

```sh
make build
./dist/cocogem-server
```

打开 [http://127.0.0.1:8741](http://127.0.0.1:8741)。运行时保留 `dist/cocogem-server` 与同目录的 `dist/web/`；无需 Node.js，仍需本机 CLI。

可用 `COCOGEM_DATA_DIR` 指定数据目录，用 `--allow-root /absolute/project` 限制可绑定的工程范围。代理、搜索、超时与备份配置见[产品文档](docs/product.md#配置与启动)。

### macOS 桌面应用

基于 Tauri v2 的轻量 macOS 桌面端（支持 **macOS 14+** / Apple Silicon），内嵌 `cocogem-server` 作为本地 sidecar，保留原生融合标题栏、标准编辑快捷键、Finder 启动时自动继承 login shell `PATH`，并通过 GitHub Releases 免费托管基于 Minisign 验签的自动更新（`latest.json`）。

- **下载安装**：直接下载最新 [Cocogem-macOS-arm64.dmg](https://github.com/AcSunday/cocogem/releases/latest/download/Cocogem-macOS-arm64.dmg)（或前往 [GitHub Releases](https://github.com/AcSunday/cocogem/releases/latest)），将 `Cocogem.app` 拖入「应用程序」。
- **首次打开（免费 ad-hoc 签名）**：未使用付费 Apple 公证，首次打开执行一次 `xattr -dr com.apple.quarantine /Applications/Cocogem.app`，或在「系统设置 → 隐私与安全性」点击「仍要打开」。
- **本地构建**：执行 `make desktop-setup && make desktop-build`（需 Rust stable）。仍依赖本机已安装并登录的 Agent CLI。

## 能做什么

| 能力 | 使用方式 |
| --- | --- |
| 任务清单与通知 | 先看「需要你决定」，再看待验收成果和后台进度。每个目标汇总子任务、优先级、复核人数和问题短评。任务或会话结束后，从通知打开对应结果 |
| 动态协作 | 用 `@` 或自然语言发起协作；单一动态内核将显式 `@` 直接派发给目标成员，未点名则交由协调者处理：可直接回答、通过 `handoff_task`（并行委派 `delegate` 或点对点接力 `relay`）组织本轮协作，或通过 `delegate_task` 拆出独立持久子任务并由宿主在全部子任务结算后自动唤醒汇总 |
| 研究与数据分析 | 检索并阅读一手资料，对捕获的 CSV 执行确定性 `analyze_csv` 统计与 SVG 图表生成，经独立质疑核查并收敛为带引用的研究报告 |
| 工程开发与 PR 交付 | 工作空间可选多个仓库的父目录。成员定位项目，分别在独立工作树开发、测试和提 PR，按合并顺序联测新旧版本。部分失败保留已确认结果，巡检保留在用目录和不确定成果。 |
| 自动验收 | 按仓库和目标分支分别授权提 PR、验收和合并。仅低风险、可回退、通过独立复核并满足分支保护的 GitHub PR 可自动合并。在「洞察 → 设置 → 协作」单独授权已复核的内部报告。默认关闭。 |
| 任务成效 | 「洞察 → 用量 Tokens」按主任务统计人工介入、自主完成、验收、合并、耗时、返工、复查遗漏及模型用量。未复查不等于无遗漏。 |
| 共享技能 | 16 款内置技能按需加载。成员可查工作方法指南、核验原文与改动、评估效果、从纠正中改进，用简短的话说明需要决定的事。 |
| 可复用的成员 | 全局成员可加入多个空间，配置职责、模型、执行选项及 10 款全局互斥的内置像素猫猫形象（布偶、暹罗、缅因、橘猫、狸花、奶牛、三花、英短蓝猫、银渐层、玄猫）；空间关系只管理加入与启用 |
| 像素猫猫研发室 | 从顶部导航进入「研发室」，实时联动成员猫猫形象、A2A 接力流向、门禁原地审批、交付宝石展柜与底栏快捷派活。窗景随主题切换，成员状态卡浮在场景上方 |
| 全局权限 | 「沙箱自主」（`workspace_autonomous`）或「完全访问」（`full_access`）两档模式，外加单轮「仅规划」开关；额外操作可仅允许本次、在本会话按动作层级与物理目录子树持续允许或拒绝 |
| 来源与交付物 | 查看捕获来源、确切报告版本和人工反馈，下载 Markdown 报告及实际交付文件 |
| 长任务与恢复 | 实时输出、独立任务并行、停止、失败成员步骤重试、持久等待/唤醒和检查点恢复，保留已经完成的步骤与历史 |
| 协作预算 | 全局配置未来根任务的 7 项默认值（`2/80/150/8/4/8/4`：评审返工、单轮交接、自动续办、并行分支、写分支、修复轮次、无进展失败）；每根独立累计，子任务与重试共享所属账本，并在任务详情或撞限弹窗实时调整 |
| 洞察与设置 | 在用量页顶部按项目、成员和 CLI 筛选，执行明细每次显示 10 条。设置首页的各分类分别打开独立详情。点击成员头像可直接编辑档案或指定默认协调者。在「学习」中可关闭自动学习，已有记忆和明确的记忆请求仍然有效 |
| 日常工作空间 | 可复制或重新编辑自己的提问。点击叠放的成员头像可切换视角，完成的协作可展开查看过程。支持会话搜索、重命名、回收站与浅色、深色及跟随系统的外观 |

沙箱自主（`workspace_autonomous`）的命令执行使用 macOS Seatbelt 或经探针实测的 Linux `bwrap` 边界；未验证或受限主机明确失败关闭（如 `linux_bwrap_userns_unavailable`）。未升级单人会话在 OS 沙箱内直写绑定目录，纯本地任务写入隔离候选 worktree，关联远程仓库项目从 `origin/<base_branch>` 派生干净 worktree 并按需建立惰性任务分支；重启恢复可能重新排队进程已停止但结果未提交的步骤。具体权限、安装版本、测试路径与剩余限制见[产品文档](docs/product.md#工具与执行边界)和[历史验收记录](docs/archive/2026-11-08-permissions-and-ui-acceptance.md)。

![任务清单按决策、验收与进度分组的合成示例](docs/screenshots/zh/tasks.png)

### CLI 接入

| CLI | 本机命令 | Web 接入方式 |
| --- | --- | --- |
| Claude Code | `claude` | 双向 stream-json 审批、受限 MCP，原生工具按次落实执行边界 |
| Codex | `codex` | 已验证的 macOS 版本使用 app-server 与项目/任务窄权限配置；原生协议无法表达按次外部范围，项目外操作由范围受限的宿主工具承接 |
| Antigravity | `agy` | stream-json、PreToolUse/PostToolUse hooks、受限 MCP 与按次沙箱原生执行 |
| Pi | `pi` | RPC、私有工具扩展和受限 MCP，在原生效果发生前审批 |
| OpenCode | `opencode` | 独立 v2 服务与私有执行前插件，实时正文、受限 MCP 和模型思考变体 |

接入是否可用取决于安装版本的协议、隔离能力及实际模型连接；「已安装」不等于「连接已验证」。在「洞察 → 设置 → 服务」查看诊断和验证连接。

## 如何工作

```text
你的任务
   ↓
Web 工作空间 · 成员与路由 · 共享技能
   ↓
Go 服务 · 计划与权限 · 受限 MCP · 来源与检查点
   ↓
Claude Code / Codex / Antigravity / Pi / OpenCode
   ↓
共享对话 · 独立复核 · 版本化交付物
```

服务使用 Go 标准库 HTTP 和 SQLite，前端使用 React、TypeScript 和 Vite。数据保存在本机，模型服务会收到执行任务所需的内容，搜索服务会收到查询；完整边界见 [SECURITY.md](SECURITY.md)。当前面向本地单用户，服务只允许监听回环地址。

## 参与开发

欢迎通过 [Issues](https://github.com/AcSunday/cocogem/issues) 反馈问题，或提交聚焦的 Pull Request。开始前请阅读[贡献指南](CONTRIBUTING.md)和[产品文档](docs/product.md)。

GitHub Actions 在 push 和 Pull Request 时只执行 `make test`。其他验证命令保留为本地入口。

```sh
make test             # Go、原生 CLI fixture、前端单元测试、Lint 与类型检查
make check-contract   # 重新生成契约并检查相对 HEAD 的差异
make e2e              # 构建、正式服务 smoke 与浏览器测试
make verify-redesign  # 使用真实 CLI 验证首问、任务、全局权限和预算
make security         # 凭证检查与依赖漏洞扫描
```

首次运行浏览器测试，在 `web/` 下执行 `npx playwright install chromium`；也可用 `PLAYWRIGHT_CHANNEL=chrome make e2e` 使用已有 Chrome。

`make test` 和 `make e2e` 默认使用临时进程与合成资料，不需要模型凭据。`make probe-cli` 和 `make probe-isolation` 可检查已安装 CLI 与本地假模型的协议及隔离行为。`make verify-redesign` 使用隔离数据目录，但会调用已配置的真实 CLI，可能产生供应商用量；结果只适用于该次连接和测试旅程。该命令默认使用已安装的 Chrome，可通过 `PLAYWRIGHT_CHANNEL` 选择其他浏览器 channel。`make check-contract` 也会因生成文件存在预期的未提交改动而失败。

## 致谢与许可

感谢 [Clowder AI](https://github.com/zts212653/clowder-ai) 对多 Agent 协作、共享技能及项目介绍方式的启发，以及 [Cat Cafe Tutorials](https://github.com/zts212653/cat-cafe-tutorials) 的 CLI 入门示例。

交付核验和科研复核借鉴了 [pstack](https://github.com/cursor/plugins/tree/main/pstack) 让成员在实际成果上验证效果、主动检查反例的工作方法。

采用 [MIT License](LICENSE)。第三方依赖许可见 [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt)。
