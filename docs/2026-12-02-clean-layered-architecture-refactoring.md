# Cocogem 整洁分层架构重构规范与实施计划（2026-12-02）

- **日期**：2026-12-02
- **基线分支 / Commit**：`main`（`bbb3747`）
- **工作分支**：`refactor/clean-layered-architecture`
- **状态**：已确认设计边界，待按 Phase 0 → Phase 5 逐步实施
- **契约优先级**：本规范作为本次工程大重构的权威设计合同；实施过程中如与历史过渡文档冲突，以本文件与 `AGENTS.md` 当前有效产品行为准则为准。每完成一个阶段须确保 `make test` 与 `make check-contract` 全绿后再提交并推进下一阶段，全部落地后同步更新 `AGENTS.md` 与 `docs/product.md`。

---

## 一、 重构背景与核心症结诊断

当前仓库规模约为 **6.3 万行非测试 Go 代码**与 **3.2 万行非测试前端 TypeScript/TSX 代码**。经历多轮快速迭代后，核心痛点集中在以下五个结构性问题：

1. **巨石包与跨层穿刺耦合**：`internal/workflow`（14.8k 行）直接依赖其余全部 12 个兄弟包，内部存在 21 处临时 `project.New(e.Store)` / `project.New(nil)` 调用；`internal/nativecli`（15.6k 行）在单个 675 行 `Provider.run` 分支中混杂 5 家 CLI 协议与拦截服务；`internal/httpapi` 含 56 处越级直写 SQLite 事务（如 `queueRunInTx` 在持有写锁期间扫盘）。
2. **“四合一结构体”锁死演进**：`cmd/contract/main.go` 将同一个 Go `struct` 同时用作 SQLite JSON 行、内存领域实体、OpenAPI Schema 与前端 `schema.ts` 类型，导致内部调度字段泄漏到公开 API，而已退役字段长期不敢删除。
3. **上下文（Context）与会话（Session）无独立边界**：
   - 上下文逻辑分裂在 `contextplan`、`project/context*.go`、`workflow/context*.go`、`request.go`、`session_delta.go` 和 `store/context.go` 6 处；存在 3 套不一致的 Token/字节预算估算器、2 套不兼容的摘要算法（JSON 序列化 SHA-256 vs 原始字节 SHA-256），甚至存在 `strings.Index(manifest.Brief, "\n[")` 反切渲染文本与匿名 `"work"` 结构体漏 `Questions` 字段的漂移缺陷；
   - 会话升级（`promote_to_task`）依赖在事务中遍历重写 `workspace_executions` 与 `execution_sessions` 表外键；`NativeSessionRoot` / `SessionStorageRoot` 仍拼造虚假磁盘路径充当内存键。
4. **双套沙箱安全漂移与反向依赖**：`nativecli/sandbox_darwin.go` 与 `tools/sandbox_darwin.go` 各自独立拼装 macOS Seatbelt 规则且严格度不一致（`nativecli` 过宽放行 `process*`/`mach-lookup` 且缺少项目内敏感文件正则拦截）；符号链接祖先解析重复实现 3 遍；`workflow` 宿主工具反向依赖 `nativecli` 解析 Shell AST 与暂停超时。
5. **存储串行锁、审批轮询与大量历史孤岛代码**：`store` 全局互斥锁 `s.mu.Lock()` 连只读 `Read` 都串行阻塞；等待人工审批每 150ms 轮询一次 SQLite；存在 25+ 个无前端调用的 HTTP 路由、6 个无 UI 且白耗 Prompt Token 的旧 M3 工具 Schema，以及大量零引用死代码与废弃 CSS。

---

## 二、 从第 1 层入口到第 5 层存储/系统边界：重构前后架构对比

### 2.1 重构前现状（AS-IS）：双向缠绕与跨层穿刺

```mermaid
flowchart TB
    subgraph ASIS_L1["第 1 层：前端与 HTTP 入口层 (Web UI & httpapi)"]
        W_OLD["web/src (App.tsx 2.4k行 / TaskDetail 1.8k行 — 散落裸 URL 调用)"]
        H_OLD["internal/httpapi (5.7k行 — 含 25+ 死路由 + 56 处越级直写 SQLite 事务)"]
        W_OLD --> H_OLD
    end

    subgraph ASIS_L2["第 2 层：编排与业务大杂烩层 (workflow ↔ project)"]
        WF_OLD["internal/workflow (14.8k行 — import 全部 12 个兄弟包)"]
        PJ_OLD["internal/project (7.8k行 88方法 — 任务/权限/A2A/CSV画图/模型定价混装)"]
        H_OLD --> WF_OLD & PJ_OLD
        WF_OLD -- "21 处临时 project.New(nil) 调用" --> PJ_OLD
        PJ_OLD -. "YieldRun/Consult 反向手工拼装并改写 Run/Step" .-> WF_OLD
    end

    subgraph ASIS_L3["第 3 层：散落的上下文 / 会话 / 技能逻辑 (无独立模块边界)"]
        CP_OLD["contextplan + project/context + workflow/context_tools (四轨分裂 / 3套Token估算 / '\\n['文本反切)"]
        SS_OLD["workflow/session + session_delta (混杂已退役 Grants / 伪造 NativeSessionRoot 路径)"]
        SK_OLD["internal/skills/library (藏于 internal / 写死10个 / all:library 遇 .DS_Store 启动崩溃)"]
        WF_OLD & PJ_OLD --> CP_OLD & SS_OLD & SK_OLD
    end

    subgraph ASIS_L4["第 4 层：CLI 适配 / 工具 / 沙箱执行层 (nativecli + tools + execution)"]
        NC_OLD["internal/nativecli (15.6k行 — 675行 switch 混 5 家 CLI + 独立一套 Seatbelt)"]
        TL_OLD["internal/tools (7.0k行 — OOXML/chromedp/文件/网络 + 另一套 Seatbelt 规则漂移)"]
        EX_OLD["internal/execution (2.6k行 — Git worktree 与 SQLite 租约耦合)"]
        WF_OLD --> NC_OLD & TL_OLD & EX_OLD
        WF_OLD -. "宿主工具反向依赖 nativecli 解析 Shell AST 与暂停超时" .-> NC_OLD
    end

    subgraph ASIS_L5["第 5 层：存储与共享大结构体层 (store + workspace + OS/DB)"]
        ST_OLD["internal/store (204方法单体 Tx — 全局互斥锁连 Read 都串行 / SaveRun 暗改预算)"]
        WS_OLD["internal/workspace (2.7k行 11域倾倒场 — 同一个 struct 兼任 DB行 + 领域 + OpenAPI + TS类型)"]
        DB_OLD[("SQLite state.sqlite (44张表, 含多张空转表) + Git Worktrees + 5 家本机 CLI")]
        H_OLD -. "queueRunInTx 越级直写 DB 并在写锁内扫盘" .-> ST_OLD
        PJ_OLD -. "每 150ms 轮询 SQLite 等待审批" .-> ST_OLD
        WF_OLD & PJ_OLD & EX_OLD --> ST_OLD
        ST_OLD -. "存储层反向 import contextplan" .-> CP_OLD
        H_OLD & WF_OLD & PJ_OLD & NC_OLD & TL_OLD & EX_OLD & ST_OLD --> WS_OLD
        ST_OLD & EX_OLD & NC_OLD --> DB_OLD
    end
```

---

### 2.2 重构后目标架构（TO-BE）：严格五层自顶向下单向穿透

所有包依赖严格遵循 **`L1 → L2 → L3 → L4 → L5` 单向 DAG**，禁止任何底层包反向引用上层业务包，禁止 HTTP 层直接开启数据库写事务：

```mermaid
flowchart TB
    subgraph TOBE_L1["第 1 层：前端模块化视图与薄传输入口层 (Presentation & Transport Entry)"]
        W_NEW["web/src/features/* (按8大业务域拆包) + 统一类型化 web/src/api/client.ts"]
        H_NEW["internal/httpapi + httpapi/dto (仅负责认证 Cookie/CSRF、DTO 转换、路由分发与 SSE 推送；零 SQLite 直写)"]
        W_NEW -- "REST JSON / SSE (OpenAPI 仅由 dto 生成)" --> H_NEW
    end

    subgraph TOBE_L2["第 2 层：应用编排与控制面服务层 (internal/app/* — 显式构造函数注入)"]
        ADM["app/admission (唯一 Run 准入工厂：统一收口发消息/启动/单步Retry/Resume/唤醒/子任务)"]
        ENG["app/engine (纯粹 Run/Step DAG 并发调度器、交接与独立复核收敛、崩溃恢复)"]
        TSK["app/tasksvc (Task 状态机、根预算账本、提问挂起、delegate_task 自动子任务屏障、PR 编排)"]
        PRM["app/permissionsvc (两档全局权限、会话目录授权 + 内存 chan 毫秒级唤醒，零轮询)"]
        USG["app/usagesvc (Token 用量聚合服务 + 独立可维护模型价格目录)"]
        H_NEW --> ADM & ENG & TSK & PRM & USG
        ENG --> ADM & TSK & PRM
    end

    subgraph TOBE_L3["第 3 层：高内聚核心领域引擎层 (Context / Session / Skill)"]
        CTX["internal/context (单一上下文编译器：结构化 Manifest + 历史滑窗 + 统一 Token/Digest + 分页读取)"]
        SES["internal/session (执行会话引擎：稳定 ContinuityScopeID + 精简指纹 + session_delta/v1 + 自愈 Capsule)"]
        SKL["internal/skill (三层技能注册表 + 单次 Run 缓存) ◀── 顶层 skills/embed.go (精确 glob BuiltinFS)"]
        ADM & ENG --> CTX & SES & SKL
    end

    subgraph TOBE_L4["第 4 层：CLI 适配、宿主工具、统一安全沙箱与代码树层 (Adapters, Tools, Sandbox & Worktree)"]
        ADP["internal/adapter/{contract,bridge,probe,claude,codex,agy,pi,opencode} (5 家 CLI 独立子包)"]
        TOL["internal/tool/{registry,fs,exec,web,doc,preview} (自包含 ToolSpec 注册中心，chromedp 隔离)"]
        WKT["internal/worktree + internal/codehost (纯 Git/FS 候选树、惰性分支、快照 QA、2+1 PR 提供者)"]
        SEC["internal/security/{pathscope,shellast,sandbox} (唯一 Seatbelt/bwrap 沙箱 + 递归符号链接解析)"]
        ENG --> ADP & TOL & WKT
        TSK --> WKT
        ADP & TOL & PRM & SKL --> SEC
    end

    subgraph TOBE_L5["第 5 层：纯领域模型与读写分离持久化底座 (Pure Domain & Storage / OS Boundary)"]
        DOM["internal/domain/{id,workspace,conversation,task,execution,permission} (零 IO 纯领域实体与不变式)"]
        SQL["internal/storage/sqlite (Clean Cutover v2 | writerDB 单写 + readerDB WAL 并发读池 | SQL 索引下推 | 零隐式副作用)"]
        SYS[("SQLite WAL (精简核心表)  |  Git Worktrees & IO 交换区  |  本机 5 家 CLI 进程组")]
        ADM & ENG & TSK & PRM & USG --> SQL
        CTX & SES & SKL & ADP & TOL & WKT & SEC & SQL --> DOM
        SQL & WKT & ADP --> SYS
    end
```

---

### 2.3 核心执行、内存审批唤醒与双层协作（`handoff_task` vs `delegate_task`）时序图

```mermaid
sequenceDiagram
    autonumber
    actor User as "用户 (Web UI)"
    participant API as "L1: httpapi (DTO)"
    participant Adm as "L2: app/admission"
    participant Eng as "L2: app/engine"
    participant Perm as "L2: app/permissionsvc"
    participant Task as "L2: app/tasksvc"
    participant CLI as "L4: adapter/* + security/sandbox"
    participant DB as "L5: storage/sqlite (WAL)"

    User->>API: POST /threads/{id}/runs (消息 / @成员 / plan_only)
    API->>Adm: SubmitThreadRun(ctx, cmd)
    Adm->>DB: 写前预读缓存 Skill 快照 -> 单次写事务写入 Message/Run/Step + ContextManifest
    Adm-->>API: RunDTO (202 Accepted)

    Eng->>DB: Worker 认领 Run 租约 + worktree 准备执行目录
    Eng->>CLI: 启动原生 CLI (注入统一 Seatbelt/bwrap + Scoped MCP Bridge)

    rect rgb(245, 248, 255)
        Note over CLI,Perm: 越界操作审批（内存 chan 即时唤醒，零 SQLite 轮询）
        CLI->>Perm: RequestApproval (暂停工具超时计时器)
        Perm->>DB: 写入 pending 请求 + 推送 SSE 事件
        Perm->>Perm: 挂起等待 waitCh[reqID]
        User->>API: POST /permission-requests/{id}/decisions
        API->>Perm: Decide(reqID, allow_once | conversation | deny)
        Perm->>DB: 原子落库决定与单次 Admission
        Perm-->>CLI: close(waitCh) 毫秒级唤醒并恢复计时执行
    end

    alt 同任务内轻量步骤交接 (handoff_task)
        CLI->>Eng: MCP handoff_task(mode="relay" | "delegate", target_agent_id)
        Eng->>DB: 在【当前 Run & 同一会话/候选树】内追加下游 Step (复核自动配只读 verify_dir)
        Eng->>CLI: 当前 Step 结束，立即接力调度下游成员 Step
    else 拆立独立持久子任务 (delegate_task，允许同轮并发拆多个)
        CLI->>Task: MCP delegate_task(owner_member_id, goal, context_refs) [可多次调用]
        Task->>Adm: 创建独立子 Task (parent_id) + 内部 Thread + 独立候选树 + 共享根预算入队子 Run
        CLI-->>Eng: 父成员本轮调用正常结束返回
        Eng->>Task: 宿主自动触发内部 yieldForSubtasks（父 Run -> yielded, Task -> waiting/subtasks）
        Eng->>Task: 各子 Run 结算触发内部 onChildTaskSettled(childTaskID)
        Task->>Adm: 全部待决子任务收敛后，自动入队父 Task 续跑 Run (continued_from_run_id)
    end
```

---

### 2.4 统一上下文编译器（`internal/context`）与执行会话（`internal/session`）数据流图

```mermaid
flowchart LR
    subgraph L5_Read["L5: storage/sqlite (readerDB)"]
        TState["TaskRevision + 活跃子Task摘要 + Question + CSV Dataset"]
        Hist["Thread 已提交消息历史 (EstimateTokens 滑窗 + 归档目录)"]
        Up["上游 Step Handoff 摘要 + 显式 ContextRefs + Source 元数据"]
    end

    subgraph L3_Ctx["L3: internal/context"]
        Scope["按稳定 ContinuityScopeID 冻结可读范围"]
        Digest["唯一原始字节 SHA-256 ContentDigest + 统一 EstimateTokens"]
        Manifest["结构化 ContextManifest (直接保存 Items 明细，废除 '\\n[' 字符串反切)"]
        Pager["统一分页读取器 (read_context / read_source / list_history)"]
    end

    subgraph L3_Sess["L3: internal/session"]
        FP["精简指纹 (CLI身份 + 模型连接 + Role + SkillHash + PermEpoch + WorkRoot)"]
        Match{"可安全 Resume?"}
        Fresh["Fresh 模式：完整 Compiled Prompt (+ 中断/重试/换根时注入 ContinuityCapsule)"]
        Delta["Resume 模式：session_delta/v1 (对比 AcknowledgedExposedRefs 仅发增量消息与变更项)"]
        Heal["自愈守卫：Resume 报溢出/签名损坏且未产生副作用 -> 自动 Seal 并切 Fresh+Capsule"]
    end

    TState & Hist & Up --> Scope --> Digest --> Manifest
    Manifest --> Pager
    Manifest --> FP --> Match
    Match -- "否 (首次 / 升级切入Worktree / 权限变更 / 独立QA复核)" --> Fresh
    Match -- "是 (指纹一致 & Adapter 支持 ACK)" --> Delta
    Delta -. "异常回退" .-> Heal --> Fresh
```

---

## 三、 目标目录结构与各子包职责契约

### 3.1 目标仓库目录树

```text
cocogem/
├── skills/                          # [顶层声明式资产] 产品内置共享技能库（移出 internal）
│   ├── embed.go                     # 仅 ~12 行：精确 glob 导出 BuiltinFS，零业务逻辑，防 .DS_Store panic
│   ├── BOOTSTRAP.md                 # 技能引导协议（补齐 delivery-summary.md 索引）
│   ├── _shared/references/          # 跨技能共享方法（lane-selection, claim-grounding, evidence, convergence, delivery-summary）
│   └── <skill-id>/                  # 内置工程与协作技能（解除写死的 10 个数量硬限制）
│       ├── SKILL.md
│       └── references/
├── api/
│   └── openapi.yaml                 # 仅由 internal/httpapi/dto 反射生成
├── cmd/
│   ├── cocogem-server/              # 唯一依赖组装根（Composition Root）
│   ├── contract/                    # OpenAPI 生成器（仅依赖 internal/httpapi/dto）
│   ├── checksecrets/
│   ├── smoke/
│   └── release/
├── internal/
│   ├── domain/                      # [L5 纯领域层] 零 IO / 零 SQL / 零 CLI 品牌 / 零 HTTP 依赖
│   │   ├── id/                      # ID 生成、时间原语、统一原始字节 SHA-256 ContentDigest、EstimateTokens
│   │   ├── workspace/               # Workspace, Agent, WorkspaceMember, Settings, RuntimePolicy, PRDeliveryPolicy
│   │   ├── conversation/            # Thread (含创建即固定的 ContinuityScopeID), Message, Source, Artifact, Delivery
│   │   ├── task/                    # Task, TaskRevision, TaskDependency, BudgetPolicy, BudgetAccount, Question, Wakeup, Completion, TaskPRState
│   │   ├── execution/               # Run, Step, Attempt, ExecutionPolicy, Candidate, StructuredDelivery
│   │   └── permission/              # ExecutionMode, ActionLevel, ConversationGrant, PermissionRequest, Admission
│   ├── security/                    # [L4 安全与隔离基座]
│   │   ├── pathscope/               # 唯一物理路径规范化、递归符号链接祖先解析、宽泛目录拦截与敏感路径策略
│   │   ├── shellast/                # POSIX Shell AST 解析（mvdan.cc/sh/v3）：提取真实读写目标与网络意图
│   │   └── sandbox/                 # 唯一 OS 沙箱生成器与运行时探针（macOS Seatbelt SBPL + Linux bwrap）
│   ├── skill/                       # [L3 技能引擎] 注入 BuiltinFS，合并 Built-in < User < Project，单次 Run 快照缓存
│   ├── context/                     # [L3 统一上下文编译器] Task 状态 + 会话历史滑窗 + Handoff + 结构化 Manifest + 分页读取
│   ├── session/                     # [L3 执行会话引擎] ExecutionSession 生命周期、精简指纹、session_delta/v1、ContinuityCapsule
│   ├── worktree/                    # [L4 代码工作树引擎] 纯 Git/FS 候选树、惰性任务分支、隐藏快照 commit、只读 verify_dir
│   ├── codehost/                    # [L4 远端代码托管抽象] GitHub / GitLab / GenericGit / Custom Hook
│   ├── proc/                        # [L4 进程组身份核验] PID + 启动时间指纹 + 进程组存活探测
│   ├── storage/
│   │   └── sqlite/                  # [L5 持久化实现] Clean Cutover v2、writerDB 单写 + readerDB WAL 读池、按域 Repo
│   ├── tool/                        # [L4 宿主工具体系] 自包含 ToolSpec（Name + Schema + Action + ReadOnlySafe + Handler）
│   │   ├── registry/
│   │   ├── fs/                      # list_files, read_file, search_content, write_file, patch_file, view_image, publish_file
│   │   ├── exec/                    # run_command, run_test, git_inspect, toolchains
│   │   ├── web/                     # SSRF-safe fetch_url, web_search, external_publish
│   │   ├── doc/                     # OOXML/PDF/HTML/CSV 提取 + analyze_csv 统计与 SVG 图表 + 内部 dataset_manifests 落库
│   │   └── preview/                 # chromedp 无头浏览器单源隔离渲染 preview_page
│   ├── adapter/                     # [L4 原生 CLI 适配器层]
│   │   ├── contract/                # Adapter 接口、Capabilities、ConnectionInfo、统一流事件与错误分类模型
│   │   ├── bridge/                  # 本地回环 MCP JSON-RPC、Gate 审批拦截桥、MITM Egress 代理、可暂停超时控制
│   │   ├── probe/                   # CLI 安装探测与隔离能力实测缓存
│   │   ├── claude/
│   │   ├── codex/
│   │   ├── agy/
│   │   ├── pi/
│   │   └── opencode/
│   ├── app/                         # [L2 应用编排服务层]
│   │   ├── admission/               # 唯一 Run 准入与创建工厂
│   │   ├── engine/                  # Run/Step DAG 并发调度器、Step 执行、复核收敛、崩溃恢复
│   │   ├── tasksvc/                 # Task 状态机、根预算账本、提问挂起、delegate_task 自动子任务屏障、PR 编排
│   │   ├── permissionsvc/           # 全局权限策略、授权账本 + 内存 chan 即时唤醒
│   │   └── usagesvc/                # SQL 索引下推的 Token/费用统计服务与独立模型定价目录
│   ├── httpapi/                     # [L1 薄 HTTP/SSE 传输层]
│   │   └── dto/                     # 公开 Wire Request/Response 结构体（供 cmd/contract 唯一反射）
│   └── testutil/                    # 仅测试使用的合成 Runner（收口原 agent.Loop）与假上游服务
└── web/src/
    ├── api/                         # 统一类型化 API 客户端 + schema.ts
    ├── features/                    # workspace/, conversation/, tasks/, permissions/, members/, settings/, studio/, usage/
    ├── components/ui/               # 通用纯展示原子组件
    ├── lib/
    └── styles/
```

### 3.2 各层硬性边界禁令

1. **`skills/`**：`embed.go` 必须使用精确通配符 `//go:embed BOOTSTRAP.md _shared/references/*.md */SKILL.md */references/*.md` 导出 `BuiltinFS`，严禁使用 `all:` 通配避免 `.DS_Store` 混入，严禁在此包放业务逻辑或 `init()` panic 单例。
2. **`internal/domain/*`**：严禁 import `os`、`os/exec`、`net/http`、`database/sql`、`image/*`（头像 PNG/JPEG 解码移至 `httpapi` 边界，路径校验移至 `security/pathscope`）。
3. **`internal/storage/sqlite`**：严禁在 `SaveRun` 等存储方法内暗藏修改 `Task` 状态或 `BudgetAccount` 的副作用；严禁反向 import `context` 等业务包。
4. **`internal/httpapi`**：严禁直接开启多表 `store.Write` 业务编排事务，所有状态变更一律调用 `internal/app/*` 服务方法；`cmd/contract` 只反射 `internal/httpapi/dto`。
5. **`internal/adapter/*` 与 `internal/tool/*`**：严禁再维护第二套 Seatbelt 规则或第二套符号链接解析函数，必须统一调用 `internal/security/{sandbox,pathscope,shellast}`。

---

## 四、 已敲定的专项裁剪、单轨化与清理清单（精确到文件与路由）

### 4.1 M3 遗留对象、MCP 工具与 HTTP 路由三类精细化处置

#### 第一类：【整套下线】（纯后端空转孤岛）
- **移除的 MCP 工具**：`save_claim`、`save_memory`、`send_task_message`（见原 `internal/workflow/project_tools.go`）。
- **移除的 SQLite 表**：`claims`、`memory_records`、`collaboration_messages`、`delivery_receipts`、`project_records`、`grants`（旧空间级授权表）及任务所有权移交相关的 `task_action_receipts` 分支。
- **移除的后端文件/逻辑**：
  - `internal/project/research.go`（及测试）
  - `internal/project/collaboration.go`、`consultation_context.go`、`consultation_response.go`（含 `Consult`、`ValidateConsultationResponse` 及测试）
  - `internal/workflow/transfer.go` 及 `internal/project/control.go` 中的 `BeginTaskTransfer`/`CompleteTaskTransfer`（及测试）
  - `internal/workflow/revocation.go` 与 `internal/project/revocation.go`（旧空间级 `Grant` 撤销空转链路及测试）
  - `internal/project/authorization.go` 中读写废弃 `w.Grant` 的兼容逻辑（保留基于全局 `Settings.ExecutionMode` + `ConversationGrant` 的真实权限边界）
  - `PrepareContextInTx` 与 `session_delta.go` 中对 `claims`、`memories`、`project_records`、`grants` 的全部空查分支。

#### 第二类：【卸工具留底座】（转为内部私有机制）
- **从 MCP 工具定义中移除**：`yield_run`、`save_dataset`。
- **保留为内部私有底座**：
  - 保留 `wakeups` 与 `wake_events` 表及内部 `yieldRun` / `wakeTask` / `wakeDue` 实现，仅供 **`ask_question` 提问挂起与回答唤醒** 以及 **`delegate_task` 多子任务完成汇聚唤醒** 调用；
  - 保留 `dataset_manifests` 表及内部 `saveDatasetForSource` 实现，收口至 `tool/doc` + `storage/sqlite` 内部，供 CSV 原件导入与 `analyze_csv` 统计图表继续使用。

#### 第三类：【保留持久子任务并消除选词歧义】
- **完整保留**：`delegate_task`、`read_task`、`ask_question`、`analyze_csv` 四个任务级 MCP 工具，以及 `tasks.parent_id`、`task_dependencies`、`budget_accounts`、前端任务看板/详情页的子任务统计与展示。
- **在工具 Schema 与 `skills/{task-orchestration,task-handoff,_shared/references/lane-selection.md}` 中固化选型边界**：
  - **`handoff_task`（默认首选，90% 场景）**：同一任务目标内的步骤接力或专项协查（编码 → QA/Reviewer 独立复核 `mode="relay"`，或局部核查回传 `mode="delegate"`），共享当前会话与同一份代码候选树（复核步自动使用只读 `verify_dir`）。**严禁**用 `delegate_task` 做代码审查、QA 测试或简单问答接力。
  - **`delegate_task`（重型拆解）**：仅在当前会话已升级为持久 `Task`，且子目标需**独立代码候选 Worktree、独立多轮迭代周期并在任务看板作为独立子任务追踪**时使用；父任务调用后无需调任何挂起工具，本轮返回后由宿主自动挂起并在所有派生子任务收敛后自动唤醒汇总。

#### 同步下线的 26 个无前端调用的冗余 HTTP 路由（`internal/httpapi/server.go` & `cmd/contract`）
1. `POST /api/v1/workspaces/{id}/agents`（UI 统一走全局 `POST /api/v1/agents` + `PUT .../members/{agentID}`）
2. `GET /api/v1/threads/{id}/sources`
3. `POST /api/v1/tasks/{id}/revisions`
4. `GET /api/v1/tasks/{id}/revisions`
5. `POST /api/v1/tasks/{id}/dependencies`
6. `GET /api/v1/tasks/{id}/dependencies`
7. `GET /api/v1/tasks/{id}/inbox`（保留 `POST /api/v1/tasks/{id}/inbox`）
8. `GET /api/v1/tasks/{id}/messages`
9. `POST /api/v1/tasks/{id}/messages`
10. `GET /api/v1/collaboration-messages/{id}`
11. `POST /api/v1/tasks/{id}/delegations`
12. `POST /api/v1/tasks/{id}/handoffs`
13. `GET /api/v1/tasks/{id}/wakeups`
14. `POST /api/v1/wake-events`
15. `GET /api/v1/tasks/{id}/claims`
16. `POST /api/v1/tasks/{id}/claims`
17. `GET /api/v1/tasks/{id}/datasets`
18. `POST /api/v1/tasks/{id}/datasets`
19. `GET /api/v1/workspaces/{id}/memories`
20. `POST /api/v1/workspaces/{id}/memories`
21. `GET /api/v1/executions/{id}`（UI 统一走 `GET /api/v1/threads/{id}/candidates`）
22. `GET /api/v1/effects/{id}`
23. `GET /api/v1/workspaces/{id}/records`
24. `POST /api/v1/workspaces/{id}/records`
25. `GET /api/v1/runs/{id}/context`
26. `GET /api/v1/artifacts/{id}/versions/{version}`（保留 `PATCH` 反馈与 `GET .../export`、`GET .../files/{sourceID}`）

---

### 4.2 SQLite Clean Cutover 与 Retry 彻底单轨化规范

1. **SQLite Clean Cutover**：
   - 允许做一次干净的 Schema 基线重置：将 `schema_baseline` 更新为 `"clean-architecture-v2"`，启动时对旧基线库自动重建新表结构，不做旧表迁移垫片（`auth.json` 密码文件不受影响）。
   - 清理所有旧 JSON 兼容冗余字段：`Workspace.ProjectRevision`、`Workspace.BudgetOverride`、`Workspace.ExecutionMode`、`Agent.Tools`、`WorkspaceMember.Tools`、`w.BudgetPolicyOverride`、`httpapi.ExecutionPolicyInput`、`httpapi.FeedbackInput`。
2. **Retry 接口彻底单轨化**：
   - 直接删除无 `step_id` 的 `Engine.Retry()`（`internal/workflow/retry.go`）、HTTP 空 Body 分支（`internal/httpapi/runs.go`）及前端 `web/src/components/TaskDetail.tsx` 中的空 Body 兜底调用；
   - `POST /api/v1/runs/{id}/retry` 将请求体 `step_id` 与请求头 `Idempotency-Key` 均设为必填；
   - 对于排队期取消或启动前失败的 Run，统一通过指定其未执行的根 `step_id` 走同一条单步重试链路。

---

### 4.3 全仓零引用死代码清理清单（Category A）

- **Go 死代码**：
  - `internal/nativecli/host_exec.go:22-210`：删除整套无引用的 `hostExecutionBroker`（仅保留 `wireHostEgressApproval` 迁入 `adapter/bridge`）；
  - `internal/execution`：`diffTrees`、`SnapshotDigest`、`(*Manager).EnsureSafe`、`(*Manager).TaskDirectory`；
  - `internal/workflow`：`(*Engine).ReleaseThreadExecutions`、`nativeRiskReason`、`StepToolAllowed`、`ErrSessionSealed`、`(*stepRuntime).setAttempt`、恒定桩函数 `RequiredArtifact` / `toolRoleAllowed` / `effectiveInput`；
  - `internal/project`：`(*Service).DeliveryCandidates`、`SourceContextRef`、`(*Service).CancelRunPermissionRequests`、`(*Service).RevokeThreadGrants`、`IsExpired`；
  - `internal/store`：`(*Tx).ActiveConversationGrant`、`isUniqueConstraint`、`(*Tx).MigrationApplied`、`(*Tx).MarkMigration`；
  - `internal/workspace`：`StandardRoleTools`、`LegacyToolHistory`、`(ToolPermissionRequest).Pending`、`ValidTaskStatus`、`ValidEffectStatus`、`ValidateAgent` 未使用的 `tools` 参数；
  - `internal/httpapi`：`(*Server).deliveryTaskWorkspace`、`validateMemberTools`；`cmd/cocogem-server/main.go` 的 `limitSeconds` 与 `httpapi.Config.Limits`；`cmd/contract/main.go` 的 `/file-execution` 死分支；`internal/nativecli/plugin.go` 的 `pluginJSON`；`internal/tools/preview_page.go` 的 `previewMaxScreenshot`；`internal/testutil/routing.go` 旧路由桩。
- **前端死组件、未用导出与 64 个死 CSS 选择器**：
  - 删除无引用的 `web/src/components/ProjectSettings.tsx` 及 `ProjectSettings.test.tsx`；
  - 清理 `web/src/api/client.ts` 中未使用的类型重导出与冗余辅助函数、`web/src/lib/presentation.ts` 中的 `workflows`/`methodLabel`/旧角色枚举、`web/src/components/CatSprite.tsx` 未用导出、`web/src/lib/cats.ts` 旧程序化配色字段、`PermissionSettings.tsx` 未用导出；
  - 清理 7 个 `.module.css` 中的 64 个死选择器：
    - `controls.module.css`：`.tool-name`, `.check-note`
    - `conversation.module.css`：`.composer-capsules`, `.method-chip`, `.method-chip-clear`, `.capsule-wrap`
    - `member-editor.module.css`：`.cat-picker-head`
    - `panels.module.css`：`.history-actions`
    - `project.module.css`：`.project-heading`, `.project-list`, `.project-row`, `.project-empty`, `.project-actions`, `.project-settings-panel`, `.settings-card-head`, `.mode-options`, `.mode-option`, `.settings-card-actions`, `.grant-list`, `.grant-row`, `.grant-main`, `.grant-title`, `.grant-status`, `.revocation_uncertain`, `.todo-item`, `.todo-actions`, `.todo-filter`, `.task-workspace-heading`, `.task-board-toolbar`, `.task-member-avatar`, `.task-detail-layout`, `.task-detail-main`, `.task-detail-sidebar`, `.task-goal`, `.task-detail-subheading`, `.task-activity`, `.task-columns-list`
    - `settings.module.css`：`.settings-fieldsets`, `.workspace-permissions`, `.mode-readout`
    - `studio.module.css`：`.studio-review-chair-front`, `.studio-ambient-layer`, `.studio-relay-svg`, `.studio-relay-orb`, `.studio-gem-slot`, `.studio-cat-actor`, `.studio-cat-sprite-wrap`, `.pose-walk`, `.pose-work`, `.pose-board`, `.pose-nap`, `.pose-play`, `.studio-walk-dust`, `.studio-prop-code`, `.studio-code-chip`, `.studio-prop-loupe`, `.studio-prop-zzz`, `.studio-emote-burst`, `.studio-crew-top`, `.studio-gate-callout`, `.studio-gate-context`, `.studio-gate-btn`, `.studio-screen`, `.studio-board-note`
- **历史设计稿归档**：将 `docs/context-engineering.md`、`docs/redesign.md`、`docs/2026-11-08-permissions-and-ui-redesign.md`、`docs/2026-11-08-permissions-and-ui-acceptance.md`、`docs/design-reviews/2026-11-03-redesign-discussion.md` 移入 `docs/archive/`。

---

## 五、 核心功能零退化承诺与四道“防误伤”工程护栏

本次重构必须确保**全部 12 条在用产品主流程 100% 语义等价、零功能缩水**（Bootstrap 首问、5 默认成员与 Studio、`@` 确定性路由与 `plan_only`、`handoff_task` 与独立 `verify_dir` QA 复核、`promote_to_task` 原地升级、`delegate_task` 持久子任务、`ask_question` 提问唤醒、三轨代码执行与双轨 PR 交付、正交文件 IO 与 `analyze_csv`、5 家本地 CLI 原生目录复用与 `session_delta/v1`、两档全局权限与会话子树授权、热生效运行限制与 Token 费用报表）。

实施时必须严格落实以下 **4 道防回归护栏**：

1. **护栏 1（Step Retry 兼容未启动 `skipped` 根步骤）**：
   现有 `settlePending` 在排队期取消或启动前失败时会将未执行的根步骤置为 `status="skipped"`。单轨化 `RetryStep` 后，后端选步校验与前端（会话重试提示 + `TaskDetail.tsx` 继续执行）必须同时允许重试**“所属 Run 处于 `failed` 或 `canceled` 终态、且无未完成上游依赖（如 `len(DependsOn) == 0`）的 `skipped` 步骤”**，严禁因状态为 `skipped` 导致无法重试。
2. **护栏 2（`delegate_task` 宿主自动挂起允许同轮并发拆多个子任务）**：
   不同于 `ask_question` 调一次就锁死同轮后续工具调用，运行时必须用 `delegatedTaskIDs []string` 收集本步创建的全部持久子任务（允许协调者在同一轮连续调用多次 `delegate_task` 拆出多个并行子任务），**仅在当前 CLI 调用正常结束返回后**才将父 Run 结算为 `yielded`（`WaitingReason = "subtasks"`），并在所有关联子任务全部到达终态/待审态时触发内部唤醒续跑。
3. **护栏 3（`promote_to_task` 升级时的候选 Worktree 目录切换保护）**：
   `Thread` 创建即生成不可变的 `ContinuityScopeID`（先建无会话 `Task` 时由 `Task` 生成并在首次建 `Thread` 时继承），免除改写表外键；同时 `internal/session` 的连续性指纹**必须保留实际工作根 `WorkRoot`**——当普通聊天（`WorkRoot = Workspace.Root`）通过 `promote_to_task` 升级并派生隔离候选 Worktree（`WorkRoot = CandidateRoot`）时，指纹自然变化并开启注入 `ContinuityCapsule` 的新原生会话，确保 CLI 工作目录切入候选树，绝不误写主目录。
4. **护栏 4（SQLite WAL 读写分离的“事务内写后即读”一致性）**：
   任何写事务闭包（`WriteTx`）内部的读取查询必须走同一个写连接本身，严禁在未提交写事务内跨连接查询 `readerDB`；`readerDB` 仅服务独立只读操作，且双池统一配置 `_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)`。

---

## 六、 分阶段执行路线图（Phase 0 → Phase 5）

执行会话请严格按以下顺序逐阶段实施、验证并按 Conventional Commits 规范分段提交：

### Phase 0：减负止血、M3 三类裁剪、单轨 Step Retry 与技能消歧
- 清除 4.3 节全部 Category A 死代码、废弃组件 `ProjectSettings.tsx` 与 64 个死 CSS 类；
- 完成 4.1 节 M3 三类处置：下线空转工具/表与 26 个无 UI 路由，私有化 `YieldRun`/`WakeTask` 与 `SaveDatasetForSource`，为 `delegate_task` 实现多子任务自动挂起汇聚屏障，更新工具描述与内置编排技能中的 `handoff_task` vs `delegate_task` 规范；
- 完成 4.2 节 Retry 单轨化（落实护栏 1 兼容 `skipped` 根步骤）；
- 归档旧设计稿至 `docs/archive/`，修正 `README.md` 与 `docs/product.md` 漂移，运行 `make contract`。
- **门禁**：`make test` && `make check-contract` 全绿。

### Phase 1：`skills/` 顶层外置 + `internal/security` 统一安全与沙箱底座
- 将 `internal/skills/library/*` 迁至顶层 `skills/`，新增精确 glob 的 `skills/embed.go`，补齐 `BOOTSTRAP.md` 中的 `delivery-summary.md`；
- 构建注入式 `internal/skill`（解除写死 10 个限制 + 单次 Run 准入缓存）；
- 构建 `internal/security/{pathscope,shellast,sandbox}`，统一递归符号链接解析、敏感路径策略、POSIX Shell AST 解析及 macOS Seatbelt / Linux `bwrap` 沙箱，消除双套 Seatbelt 安全漂移与 `workflow -> nativecli` 反向依赖。
- **门禁**：`make test` && `make probe-isolation`（本机支持项）全绿。

### Phase 2：`internal/domain/*` 拆包、`storage/sqlite` WAL 读写分离与 `httpapi/dto` 解耦
- 推进 `schema_baseline = "clean-architecture-v2"`（Clean Cutover），移除废弃表与废弃 JSON 兼容字段；
- 将 `internal/workspace` 拆分为零外部依赖的 `internal/domain/{id,workspace,conversation,task,execution,permission}`；
- 构建 `internal/storage/sqlite`：落地 `writerDB` + `readerDB` WAL 并发读池（落实护栏 4）、移除 `SaveRun` 隐式修改任务/预算副作用、将 `UsageReport`/`TaskBoard`/单任务查询下推至 SQL 索引列；
- 构建 `internal/httpapi/dto`，`cmd/contract` 改为仅反射 `dto` 包。
- **门禁**：`make test` && `make check-contract` && `make build` && `go run ./cmd/smoke` 全绿。

### Phase 3：独立 `internal/context` 与 `internal/session` 核心引擎重构
- 引入创建即固定的 `ContinuityScopeID`，移除 `promote_to_task` 中的跨表外键重写逻辑；
- 构建 `internal/context`：统一 `EstimateTokens` 与原始字节 SHA-256 `ContentDigest`，合并 `ContextManifest`（保留结构化 `Items` 明细，彻底废除 `"\n["` 文本切分 hack）、会话滑窗、`Handoff` 与分页读取器；
- 构建 `internal/session`：管理精简会话指纹（含 `WorkRoot`，落实护栏 3）、`session_delta/v1`、溢出自动封存切换与 `ContinuityCapsule`，彻底删除 `NativeSessionRoot` / `SessionStorageRoot` 伪路径字段。
- **门禁**：`make test` 全绿（重点覆盖多轮续接、溢出封存、任务升级、重试连续性单测）。

### Phase 4：拆解 `adapter/*`、`tool/*` 与构建 `app/*` 服务编排层 + 薄 `httpapi`
- 构建 `internal/tool/{registry,fs,exec,web,doc,preview}`：实现自包含 `ToolSpec` 注册中心，修复幻影 Schema 与 `view_image` 补丁，`analyze_csv` 迁入 `tool/doc`；
- 构建 `internal/adapter/{contract,bridge,probe,claude,codex,agy,pi,opencode}`：消除 675 行 `Provider.run` 大分支，将合成测试用 `agent.Loop` 收口至 `internal/testutil`；
- 构建 `internal/app/{admission,engine,tasksvc,permissionsvc,usagesvc}` 与 `internal/worktree`：`admission` 统一收口全部 6 条 `Run` 创建路径，`permissionsvc` 用内存 `chan` 广播替代 150ms SQLite 轮询，`httpapi` 清零直接数据库事务。
- **门禁**：`make test` && `make check-contract` 全绿。

### Phase 5：前端 `web/src/features/*` 模块化重构与全链路验收
- 将前端业务组件中散落的裸 `api(...)` 路径调用全部收口至类型化的 `web/src/api/`；
- 按 `web/src/features/{workspace,conversation,tasks,permissions,members,settings,studio,usage}` 拆解 `App.tsx`、`SettingsDialog.tsx`、`TaskDetail.tsx`、`TaskBoardPage.tsx`、`MembersForm.tsx` 等巨型组件；
- **最终总门禁**：`make test`、`make check-contract`、`make security`、`make build`、`make e2e` 全部通过。
