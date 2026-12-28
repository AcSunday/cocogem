# 网页部署与源码运行

[English](web-deployment.md) | **简体中文**

如果使用 macOS 14+（Apple Silicon），推荐直接下载最新 [Cocogem-macOS-arm64.dmg](https://github.com/AcSunday/cocogem/releases/latest/download/Cocogem-macOS-arm64.dmg)（无需安装 Go 或 Node.js）。如需在 Linux 运行、本地自部署网页版或参与源码开发，可按以下流程操作。

## 环境要求

- **Go**：1.26.11+（1.26 系列）
- **Node.js**：22.12+（推荐 24 LTS）与 npm（仅构建阶段需要；构建后的单二进制服务运行时无需 Node.js）
- **本机 Agent CLI**：至少一个已安装并能正常工作的 CLI（`claude`、`codex`、`agy`、`pi`、`opencode`）

## 开发模式启动

```sh
git clone https://github.com/AcSunday/cocogem.git
cd cocogem
make setup
make dev
```

打开 [http://127.0.0.1:5173](http://127.0.0.1:5173)（前端热更新，自动代理到本地 Go 服务）。

## 构建与单二进制运行

```sh
make build
./dist/cocogem-server
```

打开 [http://127.0.0.1:8741](http://127.0.0.1:8741)。部署时保留 `dist/cocogem-server` 与同目录的 `dist/web/`；运行时无需 Node.js，但仍依赖本机 Agent CLI。

## 常用参数与数据目录

| 参数 / 环境变量 | 默认值与用途 |
| --- | --- |
| `--listen` | 默认 `127.0.0.1:8741`，仅允许绑定回环地址 |
| `--fallback-port` | 可选；首选端口被占用时自动回退至空闲回环端口 |
| `--web-dir` | 优先使用可执行文件同目录的 `web/`，否则回退至 `web/dist` |
| `--allow-root` | 可重复传入，例如 `--allow-root /absolute/project`，限制可绑定的工程目录范围 |
| `COCOGEM_DATA_DIR` | 默认 macOS 为 `~/Library/Application Support/cocogem`，Linux 为 `~/.config/cocogem` |

> **注意**：macOS 桌面端与网页版共用默认数据目录，**请勿同时对同一数据目录运行两个实例**，以免发生 SQLite 锁竞争或端口冲突。

完整的代理、搜索、超时、并发限制与备份恢复说明见[产品文档 → 配置与启动](product.md#配置与启动)，安全与访问边界见[安全边界](../SECURITY.md)。

## 本地校验命令

```sh
make test            # Go、原生 CLI fixture、前端单元测试、Lint 与类型检查
make check-contract  # 重新生成契约并检查相对 HEAD 的差异
make e2e             # 构建、正式服务 smoke 与 Playwright 浏览器测试
make security        # 凭证检查与依赖漏洞扫描
```

完整开发与提交流程见[参与贡献](../CONTRIBUTING.md)。
