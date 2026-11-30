# Cocogem 协作预算与运行时控制显式化改造方案

> **状态**：待实施（设计定稿，供开发会话直接按本文档一次性落地）
> **日期**：2026-11-29
> **定位**：面向高自动化、长流程多 Agent 协作场景，消除影响协作行为的隐式硬编码与 env-only 限制，统一为清晰、正交、可实时干预的显式控制体系，并同步修复长会话历史滑出窗口后不可回查的缺陷。
> **与既有文档的关系**：本方案落地并验证通过后，需同步更新 `docs/product.md` 与 `AGENTS.md`（其中第 31 条「固定 2 轮返工」与第 48 条「任务详情页无预算调整入口」规则由本文档的新契约替代）。

---

## 一、背景与设计原则

当前 Cocogem 在协作预算与运行控制上存在四类问题：
1. **大量影响协作流程的硬编码隐式限制**：如评审返工 `maxReworkRounds = 2`、单轮交接 `maxHandoffs = 12`、单轮步骤 `maxSteps = 32`、委派深度 `maxDepth = 4`、并发 `@` 上限 `maxTargets = 4`、瞬态自动重试 `autoRetryLimit = 3`，用户无法感知也无法调整。
2. **运行时限制藏在启动环境变量中**：跨会话并发 Run、首响/卡死/Run/Step 超时、默认历史消息注入预算只能通过环境变量配置，`设置 → 服务 → 执行限制` 仅为只读展示且部分文案已过期。
3. **存在冗余/已失效限制与前后打架**：
   - `agent.Loop` 的 `MaxRounds = 12` / `MaxToolCalls = 60` 仅作用于无 `Executor` 的测试/旧路径，对真实原生 CLI（Claude/Codex/Agy/Pi/OpenCode）完全不生效；
   - `maxSteps = 32`、`maxDepth = 4` 与 `max_handoffs` 高度重叠，容易在放宽交接上限后抢先误杀；
   - `internal/httpapi/system.go` 将 `members` 误报为 `4`（实际会话上限在 `threads.go` 为 `10`，`4` 是 `plan.go` 的 `maxTargets`）；
   - 任务看板（`web/src/lib/tasks.ts`）引导用户「调整预算」，但 `TaskDetail` 已移除编辑界面且会话页无入口，导致后端 `PATCH /api/v1/tasks/{id}/budget`（`AdjustBudget`）成为孤岛。
4. **长会话历史滑出窗口即彻底失忆**：`recentHistory` 裁掉的历史消息及其交付产物会同步从 `readScope` 中消失，成员连 `read_context` 也无法回查。

**本次改造的核心原则**：
- **高自动化友好**：默认值面向长时间、多轮自动推进与多角色接力场景设计，不再用过低默认值频繁打断自动化工作流。
- **宁缺毋滥、维度正交**：彻底删除冗余限制，不暴露对原生 CLI 失效的假参数，不把底层协议/防 OOM 字节截断做成业务开关。
- **单一事实源**：所有限制的运行时拦截、Tool Schema、System Prompt、错误提示和 UI 展示同源，避免文案与拦截逻辑打架。
- **运行中可实时干预**：支持在不重开任务的情况下，按需调高当前任务/Run 的协作额度并立即生效。

---

## 二、显式控制参数全量清单与推荐默认值（共 16 项）

改造后，所有用户可见且生效的协作/运行控制收敛为 **16 个正交参数**，分属两个设置面板：

### 2.1 协作预算（`BudgetPolicy`，7 项）

- **UI 位置**：`设置 → 协作 → 协作预算`（分为「单轮协作」与「长任务推进」两组），外加任务详情页/会话撞限时的按需调额弹窗。
- **生效作用域**：
  - 全局设置作为新建主任务与无任务普通多成员会话的默认值；
  - 有持久 `Task` 时存入根任务 `BudgetAccount`，**运行中的 Run 调额后，单轮交接与返工检查实时读取任务最新 `BudgetAccount.Policy` 立即生效**；
  - 无 `Task` 的普通多成员聊天在 Run 入队时从全局 `Settings.CollaborationBudget` 拍快照（若中途调用 `promote_to_task`，新创建的 `BudgetAccount` 平滑承接全局默认值）。

| 分组 | 字段（JSON） | 中文名 | 推荐默认值（原值） | 校验范围 | `0` / 不限制语义 |
| :--- | :--- | :--- | :---: | :---: | :--- |
| **单轮协作** *(新增)* | `rework_rounds` | 评审打回返工轮数 | **`5` 轮** *(原硬编码 2)* | `1–100` 或 `0` | `0` = 不限制 |
| | `max_handoffs` | 单轮交接次数上限 | **`50` 次** *(原硬编码 12)* | `1–500` 或 `0` | `0` = 不限制 |
| **长任务推进** *(已有)* | `auto_continuations` | 自动续办次数 | **`100` 次** *(原 20)* | `1–10000` 或 `0` | `0` = 不限制 |
| | `parallel_branches` | 单任务并行分支数 | **`8` 个** *(原 4)* | `1–64` | 不支持不限（并发需上限） |
| | `writer_branches` | 并发写代码分支数 | **`4` 个** *(原 2)* | `1–64` 且 `≤ parallel_branches` | 不支持不限（并发需上限） |
| | `fix_rounds` | 跨轮同问题自动修复轮数 | **`8` 轮** *(原 3)* | `1–1000` 或 `0` | `0` = 不限制 |
| | `no_progress_failures` | 连续无进展失败暂停阈值 | **`4` 次** *(原 2)* | `1–1000` 或 `0` | `0` = 不限制 |

> **命名与文案防混淆**：UI 明确区分「单轮协作：评审打回返工轮数 (`rework_rounds`)」与「长任务推进：跨轮同问题自动修复轮数 (`fix_rounds`)」，分别说明其作用域（单次 Run 内评审打回 vs 跨 Run 自动重试修复）。

### 2.2 全局运行时限制（`RuntimePolicy`，9 项）

- **UI 位置**：`设置 → 服务 → 执行限制`（由当前只读卡片升级为可编辑表单，支持恢复推荐默认值）。
- **生效作用域**：
  - 持久化至 SQLite 全局 `Settings`（环境变量仅作为数据库未保存该字段时的启动初始默认值，用户通过 UI 保存后以数据库为准）；
  - 超时与卡死策略继续在 Run 入队/接纳时冻结进 `Run.ExecutionPolicy`；
  - `max_parallel_runs`、`transient_retry_limit`、`history_messages`、`history_tokens` 保存后**免重启立即对后续调度与新步骤生效**。

| 分组 | 字段（JSON） | 中文名 | 推荐默认值（原值） | 校验范围 | `0` / 关闭语义 |
| :--- | :--- | :--- | :---: | :---: | :--- |
| **调度与重试** | `max_parallel_runs` | 跨会话并发执行数 | **`6`** *(原 env 4)* | `1–32` *(原上限 16)* | 不支持不限 |
| | `transient_retry_limit` | 瞬态故障自动重试次数 | **`5` 次** *(原硬编码 3)* | `0–20` | `0` = 关闭自动重试 |
| **超时与卡死** | `first_response_timeout_seconds` | 首响超时 | **`600s` (10 分钟)** *(不变)* | `0` 或 `10–86400` | `0` = 关闭检查 |
| | `stall_timeout_seconds` | 卡死判定时间 | **`900s` (15 分钟)** *(不变)* | `0` 或 `30–86400` | `0` = 关闭检查 |
| | `stall_action` | 卡死触发动作 | **`warn`** *(不变)* | `warn` / `stop` | — |
| | `run_timeout_seconds` | 单轮 Run 总超时 | **`0`（不限）** *(不变)* | `0` 或 `60–604800` | `0` = 不限制 |
| | `step_timeout_seconds` | 单步 Step 总超时 | **`0`（不限）** *(不变)* | `0` 或 `30–604800` | `0` = 不限制 |
| **历史注入兜底** *(仅成员未配 `context_size` 时生效)* | `history_messages` | 默认历史消息条数 | **`256` 条** *(原 128)* | `1–2000` *(原上限 1000)* | 不支持不限 |
| | `history_tokens` | 默认历史 token 预算 | **`120000` (120K)** *(原 64000)* | `1024–2000000` | 不支持不限 |

> **配套说明**：
> - `history_tokens` 默认定为 `120000`（对应标准 200K 上下文模型如 Claude 200K / Codex 的 60% 安全线），为系统提示、工具 schema、代码读取与输出留足空间，避免长会话新步骤反复触发 `context_length_exceeded`；更早历史仍可通过 5.5 节的 `list_history` + `read_context` 随时回查，1M 大窗口模型也可在服务设置或成员 `context_size` 中调高。
> - `history_tokens` 仅控制新开/切换步骤时宿主往初始 prompt 内联的历史聊天记录配额，**不限制也不缩小底层 CLI/模型自身的上下文窗口**（如 1M 模型在步骤内读代码、跑工具与 `resume` 续聊仍完整使用原生窗口）。
> - 成员如单独配置了 `context_size`，其历史 token 窗口仍按 `context_size * 3 / 5` 计算并启用 `host_input_limit` 预检。
> - 同步将瞬态重试指数退避上限（`internal/workflow/failure.go`）从 `4s` 放宽至 `15s`（如 `250ms → 500ms → 1s → 2s → 4s → 8s → 15s`），以便在 429 限流/短暂网络抖动时真正等到服务恢复（测试中保留 `e.RetryBackoff` 注入快速执行）。

---

## 三、移除或放宽的 4 项冗余限制（不进 UI）

| 原限制 | 位置 | 改造动作 |
| :--- | :--- | :--- |
| **`maxSteps = 32`** | `internal/workflow/collaboration.go`、`task_intake.go`、`retry_step.go` | **彻底移除业务上限校验**。步骤总数在数学上天然受 `max_handoffs` 与初始成员数封顶。`getTask`、`retryOrigin`、`deliveryChain` 中的遍历防环改为 `visited` map（不再写 `for range maxSteps`）。 |
| **`maxDepth = 4`** | `internal/workflow/collaboration.go` | **彻底移除业务上限校验**。`relay` 本身不增深度，`delegate` 已统一受 `max_handoffs` 约束。 |
| **`maxTargets = 4`** | `internal/workflow/plan.go`、`routing.go` | **移除硬限制 4**，放开单次 `@` 并发成员数至与当前会话成员上限一致（实际并发由分支调度控制，不再直接 400 拒绝）。 |
| **`MaxActiveRuns = 21` / 会话 `10` 人** | `internal/workflow/retry.go`、`httpapi/runs.go`、`httpapi/threads.go`、`httpapi/settings.go`、`web/src/components/forms/ThreadForm.tsx` | 放宽为防误操作安全值：`MaxActiveRuns = 200`（或 `max(200, max_parallel_runs*20)`）、在 `internal/workspace` 抽取统一常量 `MaxThreadMembers = 32` 替换后端全部 4 处 `> 10` 硬编码（`threads.go`、`settings.go`、`runs.go`、`retry.go`），前端 `ThreadForm.tsx` 从 `/api/v1/system` 的 `limits.thread_members` 动态渲染。同时修复 `internal/httpapi/system.go` 误报 `"members": 4` 与 `SettingsDialog.tsx` 过期文案「同一时间处理一轮协作」。 |

---

## 四、明确保留的底层协议与防爆护栏（不暴露到 UI）

以下属于底层协议安全、表单校验或防 OOM/防死循环护栏，**不属于协作预算，本次不暴露为设置项**：
1. **已对真实 CLI 失效的旧参数**：`internal/agent/loop.go` 的 `MaxRounds = 12`、`MaxToolCalls = 60`（真实成员均走 `nativecli`，不走 `agent.Loop`）。
2. **协议级防死循环断路器**：
   - `maxClaudeDeniedCalls = 3`（`internal/nativecli/process.go` / `claude_parse.go`）
   - `publishCount >= 4`（`internal/workflow/step_runtime.go`）
   - A2A 任务未处理消息队列上限 `64`（`internal/project/collaboration.go`）
3. **输入表单与附件配额**：单条消息 `16000` 字、单次 `10` URL / `5` 资料 / `5` 产物引用（`httpapi/runs.go`）；单文件 `8 MiB`、单会话 `100` 份资料（`httpapi/sources.go`）；`handoff_task` `context_refs ≤ 12`、`task ≤ 6000` 字；批量删除任务 `≤ 200`。
4. **帧体积与上下文截断**：MCP 单次返回 `64 KiB`、CLI 单帧 `16 MiB`、`read_context` 单页 `8 KiB`、连续性胶囊 `4500 B`、MCP `write_file` `32 KiB` / `patch_file` `1 MiB`、diff 预览 `256 KiB`、图片预览 `16 MiB`。
5. **底层 I/O 与工具超时**：网络与文件读 `20s`；`preview_page` 默认 `45s`（入参上限 `120s` + 启动 `120s`）；`run_test` / `run_command` 默认 `120s`（模型可显式传 `timeout_seconds` 最高 `600s`）。

---

## 五、核心架构设计与实施细则

### 5.1 数据模型、零值兼容与旧库迁移

1. **`BudgetPolicy` 版本化（解决 Go JSON 零值歧义）**：
   - 在 `internal/workspace/project.go` 的 `BudgetPolicy` 新增：
     ```go
     type BudgetPolicy struct {
         PolicyVersion      int `json:"policy_version,omitempty"` // 2 = 支持 0 表示不限制及新增字段
         ReworkRounds       int `json:"rework_rounds"`
         MaxHandoffs        int `json:"max_handoffs"`
         AutoContinuations  int `json:"auto_continuations"`
         ParallelBranches   int `json:"parallel_branches"`
         WriterBranches     int `json:"writer_branches"`
         FixRounds          int `json:"fix_rounds"`
         NoProgressFailures int `json:"no_progress_failures"`
     }
     ```
   - **严格分离「读层旧数据归一化」与「写层 v2 语义」（避免客户端缺省 `policy_version` 被误覆写）**：
     - **仅在 `store` 读层**（`Tx.Settings()`、`Tx.BudgetAccount()`、`Tx.AllBudgetAccounts()`）调用 `NormalizeBudgetPolicy` 处理 `PolicyVersion < 2` 的历史记录：
       - 若 5 个旧字段全为 0（更老记录），整体回填 `DefaultBudgetPolicy()`（`PolicyVersion = 2`）；
       - 否则保留老记录中已有的 5 个旧字段值，仅对新增字段 `ReworkRounds`、`MaxHandoffs` 回填默认值（`5`、`50`），并将 `PolicyVersion` 置为 `2`，**绝不把老数据的零值误判为「不限制」**。
     - **所有新写入路径**（`UpdateSettings`、`AdjustBudget`、`CreateTaskInTx`）在校验前**强制置 `PolicyVersion = 2`**，绝不对客户端入参执行 v1 零值回填（否则客户端 PATCH 不带 `policy_version` 且显式传 `rework_rounds: 0` 时会被静默改回 `5`）。
     - **清理旧零值兜底代码**：移除 `internal/store/settings.go`（`Settings()`）与 `internal/project/settings.go`（`UpdateSettings()`）中原有的 `if AutoContinuations == 0 { CollaborationBudget = DefaultBudgetPolicy() }`，防止用户将自动续办设为 `0`（不限）保存后被重置。
     - `ValidateBudgetPolicy` 在 `PolicyVersion >= 2` 下允许 `ReworkRounds`、`MaxHandoffs`、`AutoContinuations`、`FixRounds`、`NoProgressFailures` 为 `0`（显式不限）或在 `[1, max]` 内；`ParallelBranches` / `WriterBranches` 必须 `≥ 1` 且 `WriterBranches ≤ ParallelBranches`。
   - **预算扣减逻辑适配「不限制」**：
     - 在 `BudgetAccount` 新增显式布尔方法 `HasContinuationCapacity() bool`（`Policy.AutoContinuations == 0 || RemainingContinuations() > 0`），避免 `AutoContinuations == 0` 时原公式 `0 - UsedContinuations - ReservedRuns` 算出负数而误触发 `ErrBudgetExhausted`。
     - `tx.ReserveTaskRun`（`internal/store/task_runs.go`）、`ReserveRun` / `AdjustBudget`（`internal/project/service.go`）全部改用 `HasContinuationCapacity()`，不限制时不触发 `budget_exhausted`（仍正常递增 `UsedContinuations` 供展示用量）。
     - `PrepareRepairStart`（`internal/project/repair.go`）：`Policy.FixRounds == 0` 时不拦截 `fix_limit`（仍累计 `FixRoundsByIssue`）。
     - `RecordRunProgress`（`internal/project/repair.go`）：`Policy.NoProgressFailures == 0` 时不自动切入 `waiting_reason = "no_progress"`（仍累计 `NoProgressByBranch`）。
     - `AdjustBudget`（`internal/project/service.go`）：用户将任意限制调大或改为 `0`（不限制）时，统一解除对应 `budget` / `fix_limit` / `no_progress` 等待态并恢复就绪。
   - **同步更新 `BudgetPolicyOverride` 与 `BudgetSources`**，纳入 `rework_rounds`、`max_handoffs`。

2. **`RuntimePolicy` 持久化进 `Settings`**：
   - 在 `internal/workspace/types.go` 定义 `RuntimePolicy` 并挂到 `Settings.RuntimePolicy`：
     ```go
     type RuntimePolicy struct {
         PolicyVersion               int    `json:"policy_version,omitempty"` // 1 = 已显式保存
         MaxParallelRuns             int    `json:"max_parallel_runs"`
         TransientRetryLimit         int    `json:"transient_retry_limit"`
         FirstResponseTimeoutSeconds int    `json:"first_response_timeout_seconds"`
         StallTimeoutSeconds         int    `json:"stall_timeout_seconds"`
         StallAction                 string `json:"stall_action"`
         RunTimeoutSeconds           int    `json:"run_timeout_seconds"`
         StepTimeoutSeconds          int    `json:"step_timeout_seconds"`
         HistoryMessages             int    `json:"history_messages"`
         HistoryTokens               int    `json:"history_tokens"`
     }
     ```
   - **与环境变量的优先级及启动默认值注入**：
     - 服务端启动时（`cmd/cocogem-server/main.go`）继续解析 `COCOGEM_*` 环境变量构造启动默认 `RuntimePolicy`（未设 env 时使用本文档第 2.2 节的新默认值）；
     - 将该启动默认 `RuntimePolicy` 显式注入 `project.Service` 与 `httpapi.Server`（因为 `internal/store` 读层拿不到进程环境变量）：
       - `GET /api/v1/settings` 与 `UpdateSettings` 读出 `Settings` 时，若 `RuntimePolicy.PolicyVersion < 1`（用户从未通过 UI 保存过运行时设置），用注入的启动默认 `RuntimePolicy` 补齐，确保前端看到的就是当前 env/启动真实生效值；
       - 一旦用户通过 `PATCH /api/v1/settings` 保存 `runtime_policy`，服务端强制置 `PolicyVersion = 1` 并落盘，此后持久化配置成为唯一事实源，重启后不丢失。
   - **`SettingsPatch` 字段合并**：`internal/project/settings.go` 与 `internal/httpapi/contracts.go`（`SettingsInput`）新增 `RuntimePolicy *w.RuntimePolicy`，遵循既有 field-merge 语义（保存权限/协作/服务互不覆盖），并在 `PATCH /api/v1/settings` 成功后同步调用 `Engine.ApplyRuntimePolicy` 刷新运行中配置。

3. **所有 Run 入队路径的策略快照一致化**：
   - 在 `w.Run` 上新增可选 `CollaborationPolicy *BudgetPolicy`。
   - 同步覆盖全部 4 处 Run 创建路径：
     1. `httpapi/runs.go`（`queueRunInTx` / `startTaskRun`）：通过 `Engine.EffectiveLimits()` 冻结 `ExecutionPolicy`；有任务则取 `BudgetAccount.Policy`，无任务则取全局 `Settings.CollaborationBudget` 拍入 `Run.CollaborationPolicy`。
     2. `workflow/retry.go`（重试步骤/Run）：改用 `e.EffectiveLimits()` 冻结 `ExecutionPolicy`，并保留/补齐 `CollaborationPolicy`。
     3. `project/control.go`（`WakeDue` 唤醒续办）与 `project/delegation.go`（子任务委派）：均挂在持久任务下，进入 `admitRun` 时通过 `e.EffectiveLimits()` 冻结 `ExecutionPolicy`，协作上限实时读任务 `BudgetAccount`。

### 5.2 进行中 Run 的实时生效语义与结构化撞限事件

新增统一辅助方法 `e.effectiveCollaborationPolicy(tx, run)`：
- 若 `run.TaskID != ""` 且 `run.BudgetAccountID != ""`：在当前事务中实时读取 `tx.BudgetAccount(run.BudgetAccountID).Policy`（读层已完成 `NormalizeBudgetPolicy`）。
- 否则：读取 `run.CollaborationPolicy`（若历史旧 Run 为 nil，则回退 `DefaultBudgetPolicy()`）。

以下 5 处全部调用该统一方法，确保**任务运行中途通过弹窗调额后，下一秒的 `handoff_task` / `submit_review_verdict` 立即生效**：
1. `submitHandoff`（`internal/workflow/collaboration.go`）：
   - `rework_rounds > 0 && reviewRoundCount(...) >= rework_rounds` 时拦截（错误消息动态带入实际数字 `rework_rounds`）；`rework_rounds == 0` 不拦截。
   - `max_handoffs > 0 && count >= max_handoffs` 时拦截（错误消息明确说明 `handoff budget exceeded (%d/%d)`，不再输出模糊的 `collaboration task or depth budget exceeded`）；`max_handoffs == 0` 不拦截。
   - **结构化撞限事件**：命中 `rework_rounds` 或 `max_handoffs` 拦截时，除返回工具错误外，同步追加一条 `collaboration_limit_reached` 事件（字段：`limit_kind: "rework_rounds" | "max_handoffs"`、`used`、`limit`、`task_id`、`target_agent_id`），供前端直接渲染撞限提示与调额入口，避免脆弱的报错文本正则匹配。
2. `submitReviewVerdict`（`internal/workflow/verdict.go`）：
   - 仅当 `rework_rounds > 0 && reviewRoundCount(...) >= rework_rounds` 时触发 `reachedLimit = true`，动态拼接 `（已达 %d 轮返工上限，保留分歧按现状交付）` 及动态英文 instruction；`rework_rounds == 0` 不触发上限。
   - 在 `review_verdict_submitted` 事件中同步补带 `rework_rounds_limit` 字段（`0` 表示不限）。
3. `verdictTools`（`internal/workflow/verdict.go`）：动态生成工具描述（`N` 轮 / 无硬性上限）。
4. `buildRequest`（`internal/workflow/request.go`）：动态注入 `submit_review_verdict` 的系统提示规则。
5. `collaborationContext`（`internal/workflow/collaboration.go`）：在注入给模型的 JSON 中新增 `budget` 字段（`rework_rounds_limit`、`handoffs_used`、`handoffs_limit`），让模型提前知道当前额度而非盲目撞墙。

### 5.3 内置 Skill 去硬编码（保护 `SkillSnapshot` 哈希）

- `internal/workflow/run_admission.go` 会对内置 Skill 内容计算快照哈希，因此**禁止**在 Skill 文件中做动态模板渲染。
- 修改以下 3 个文件，将写死的「2 轮」改为原则性表述（同时严格遵守 `AGENTS.md` 第 34 条和 `library_test.go` 的行数与描述长度约束）：
  - `internal/skills/library/task-handoff/SKILL.md`
  - `internal/skills/library/independent-review/SKILL.md`
  - `internal/skills/library/_shared/references/convergence.md`
- 改写方向：「遵守当前运行配置的返工轮数上限（见 `submit_review_verdict` 工具说明与系统提示）；能自己顺手修的不要打回，达到上限后不再发起返工，如实交付现状、双方证据与分歧。」

### 5.4 调度引擎热读取与免重启生效

- **`internal/workflow/engine.go` & `scheduler.go`（并发安全，`go test -race` 零竞争）**：
  - 将 `Engine` 的运行时配置（`Limits`、`History`、`MaxParallelRuns`、`TransientRetryLimit`）封装为带锁（或 `atomic.Pointer`）快照，提供 `Engine.ApplyRuntimePolicy(p w.RuntimePolicy)` 以及并发安全 getter（`EffectiveLimits()`、`RuntimePolicy()`、`historyLimits()`、`maxParallelRuns()`、`transientRetryLimit()`）。
  - **全量消除外部裸读**：将所有直接读取 `Engine.Limits` / `Engine.MaxParallelRuns` / `Engine.History` 字段的调用点（含 `httpapi/runs.go`、`httpapi/system.go`、`workflow/retry.go`、`workflow/run_admission.go`、`workflow/request.go`、`workflow/step.go`、`workflow/context.go`）全部切换为 getter，避免并发热更新触发数据竞争。
  - 服务启动加载 DB `Settings`（已合并启动 env 默认）后调用一次 `ApplyRuntimePolicy`；每次 `PATCH /api/v1/settings` 变更 `RuntimePolicy` 后立即调用 `ApplyRuntimePolicy`。
  - 改造 `worker()` 主循环：
    - 移除启动时固定 `limit := e.maxParallelRuns()` 绑定，改为每轮调度实时读 `e.maxParallelRuns()`；
    - `finished` channel 使用固定上限容量 `32`（匹配 `max_parallel_runs` 最大值 `32`），避免并发数热调大时阻塞退出 goroutine；
    - 为 `Engine` 增加非阻塞 `runtimeWake chan struct{}`（容量 1），`ApplyRuntimePolicy` 时向其发信号并在 `worker()` 的 `select` 中监听，确保**调大跨会话并发数时无需重启即可立刻补发排队 Run**（调小则等在途 Run 完成后自然收敛）。
- **`internal/workflow/step.go` & `failure.go`**：
  - 瞬态自动重试次数从硬编码 `autoRetryLimit` 改为读取 `e.transientRetryLimit()`（`0` 则不自动重试）；事件 `retry_scheduled` 中的 `max_attempts` 动态记录为 `limit + 1`。
  - 指数退避上限由 `4s` 放宽为 `15s`（`250ms` 起步翻倍，上限 `15s`）。
- **`internal/httpapi/system.go`**：
  - `/api/v1/system` 的 `limits` 返回与真实运行时配置同步（`parallel_runs`、`queued_runs`、`thread_members`、`run_seconds`、`step_seconds`、`first_response_seconds`、`stall_seconds`、`transient_retries`、`history_messages`、`history_tokens`），不再返回写死的 `members: 4` / `handoffs: 12` / `steps: 32` / `handoff_depth: 4`。

### 5.5 修复「滑出历史窗口后无法回查」缺陷（轻量归档范围 + 懒哈希）

> **性能关键约束**：`store.Tx.MessageDigest` 会逐条查询 `message_chunks` 流式计算整条正文 SHA-256，而 `buildReadScope` 在 `prepareStepAttempt` 的 SQLite 写锁（`e.Store.Write`）内执行，且 `artifactScopeIndex` 会把 `scope.artifacts` 全量渲染进 prompt。因此**严禁**把长会话全量更早历史直接塞进 `scope.messages` / `scope.artifacts` 做写锁内全量正文哈希。

1. **解耦内联窗口、热读取范围与轻量冻结归档范围（`internal/workflow/context_tools.go` & `step_prepare.go`）**：
   - `recentHistory(history, run.ID, limits.Messages, limits.Tokens)` 继续负责选择**默认内联进 prompt 的历史消息**（默认 `256` 条 / `120,000` tokens），同时返回被裁剪掉的更早历史统计（`omittedRounds`、`omittedMessages`）。
   - `readScope` 分为两层：
     - **热集合（`scope.messages` / `scope.artifacts`）**：维持原有逻辑（本轮上游依赖 + 显式引用 + 内联 `recentHistory` 及其对应交付产物），保持 `buildReadScope` 写锁耗时 O(内联窗口) 且 `artifactScopeIndex` 不被几百个旧产物刷屏；
     - **轻量冻结归档集合（`scope.archiveMessages` / `scope.archiveArtifacts`）**：仅基于 `MessagesMetadata` / `Runs` / `ArtifactsMetadata` 内存过滤构建（**零 `message_chunks` 正文读取**），记录允许回查的更早历史消息元数据（`id`、`run_id`、`content_bytes`、`format`）及对应成功 Run 的正式交付产物版本（`Delivery.ArtifactRefs`）。
   - **保留原有安全隔离**：归档集合同样严格排除当前 Run（`message.RunID == run.ID`）、未提交消息（`Status != "completed"`）、当前成员重试祖先 `retryAncestors`、各历史 Run 的推广指令步（`TaskPromotionStepID`）以及非本线程数据。
   - **懒哈希与 `InputPlanDigest`**：
     - `read_context` 命中 `scope.archiveMessages` / `scope.archiveArtifacts` 时，按需计算并缓存该单条不可变历史项的精确 digest 用于游标校验与曝光记录（`recordAttemptExposure`）；
     - `InputPlanDigest` 除热集合精确 digest 外，仅混入归档集合的轻量边界摘要（有序 `id:content_bytes` 与 `artifact_id@version` 列表），既保持计划摘要确定性，又完全避免长会话下在 SQLite 写锁内扫表算全量 SHA-256。
2. **新增轻量检索工具 `list_history` 与权限/白名单注册**：
   - **工具注册与权限**：
     - 在 `internal/workspace/actions.go` 的 `ActionForTool` 中将 `"list_history"` 归入 `"read"` 类别（否则有 `GrantSnapshot` 时会被当未知工具拒绝）；
     - 在 `internal/workflow/step_runtime.go` 的 `promote_to_task` 后允许工具白名单中同步加入 `"list_history"`；
     - 仅当本线程存在更早的已提交历史（`len(scope.archiveMessages) > 0` 或 `len(scope.history) > 0`）时在 `collaborationTools` 暴露 `list_history`，全新单轮会话不浪费 schema token。
   - **工具契约（`internal/workflow/collaboration.go` & `context_tools.go`）**：
     - 入参：`cursor`（可选分页游标）、`limit`（默认 `20`，上限 `50`）、`query`（可选关键词子串过滤）；
     - 实现：仅在当前冻结 `readScope` 的历史消息范围内检索，仅对命中的当前页（最多 `50` 条）读取截断 preview（约 200 字，O(page)），返回紧凑元数据列表（`message_id`、`run_id`、`role`、`agent_name`、`created_at`、`preview`、`artifact_refs`），单次返回严守 `64 KiB` 上限；
     - 模型拿到 `message_id` 或 `artifact_id@version` 后，直接调用既有的 `read_context` 分页精读全文。
3. **Prompt 明确告知（`internal/workflow/request.go`）**：
   - 当 `omittedMessages > 0` 时，在 Shared History 顶部附加一行提示：`Earlier committed conversation history (%d messages across %d rounds) was omitted from inline context to stay within the inline history budget. Use list_history to browse or search older messages/artifacts, then read_context to inspect exact items.`

### 5.6 前端 UI 与交互闭环

1. **`设置 → 协作 → 协作预算`**（`web/src/components/PermissionSettings.tsx`、`useGlobalSettings.ts`、`SettingsDialog.tsx`）：
   - 将协作预算拆为两个清晰分组：「单轮协作」（`rework_rounds`、`max_handoffs`）和「长任务推进」（原有 5 项）。
   - 对 5 个支持「不限制」的字段，在输入框旁提供「不限制」勾选/开关（勾选时值为 `0` 并禁用数字输入；取消勾选时恢复为推荐默认值）。
   - 「恢复推荐默认值」按钮重置为本文档第 2.1 节的新默认值。
2. **`设置 → 服务 → 执行限制`与多窗口冲突保护**（`web/src/components/SettingsDialog.tsx`、`web/src/lib/presentation.ts`、`web/src/app/useGlobalSettings.ts`、`web/src/components/forms/ThreadForm.tsx`）：
   - 将原只读「执行限制」卡片升级为可编辑表单（9 个 `RuntimePolicy` 字段，按「调度与重试」「超时与卡死」「历史消息兜底」分组；超时与重试支持「关闭/不限制」切换；超时 UI 以分钟/秒友好展示并转换为秒提交；支持「恢复推荐默认值」）。
   - 在 `useGlobalSettings.ts` 的 `sameFieldChanged` 中补入 `runtime_policy` 比对，确保双标签页并发保存时不会静默覆盖彼此修改。
   - 移除过期文案「同一时间处理一轮协作，其余按顺序排队」以及错误的「每个会话最多 4 位成员」；`ThreadForm.tsx` 的成员上限提示改为读取 `/api/v1/system` 的 `limits.thread_members`。
3. **统一预算等待分类器 + 单任务按需调额弹窗**（`web/src/lib/tasks.ts`、`web/src/components/TaskDetail.tsx`、`web/src/components/RunSegment.tsx`）：
   - **修复分类器遗漏（`web/src/lib/tasks.ts`）**：将 `taskPhase()` 中 `waiting_reason` 为 `"budget"`、`"fix_limit"`、`"no_progress"` 三者统一归入 `"waiting_budget"`，并在 `taskFocusMeta()` 中按具体原因展示差异化说明（续办额度耗尽 / 同问题自动修复达上限 / 连续无进展已暂停），保持看板与任务详情页单一分类器一致。
   - **平时保持简洁**：不在任务详情页平铺大型编辑表单，仅在元信息栏展示一行紧凑预算摘要（如 `续办 12/100 · 返工上限 5 · 交接上限 50`）与次级按钮「调整预算」。
   - **弹窗编辑（`TaskBudgetDialog`）**：复用 `PATCH /api/v1/tasks/{id}/budget` + `If-Match: budget.revision`，展示当前已用量 + 7 项额度编辑（含「不限制」开关）+ 快捷增量按钮（如 `+20 续办` / `+3 返工` / `+20 交接` / `当前项不限制`）。
   - **撞限闭环**：
     - 当 `focus.phase === "waiting_budget"`（`budget` / `fix_limit` / `no_progress`）时，任务详情页主操作直接打开「调整预算并继续」弹窗，保存成功后立即刷新任务并自动恢复调度；
     - 在会话页（`RunSegment.tsx`）中监听结构化事件 `review_verdict_submitted`（`rework_limit: true`）与 `collaboration_limit_reached`（`rework_rounds` / `max_handoffs`），清晰展示命中了哪项显式限制与当前额度，并提供直达按钮（有任务直接弹出 `TaskBudgetDialog`，无任务直达全局「设置 → 协作」）；任务处于 `waiting_budget` 时会话页同样可直接呼出 `TaskBudgetDialog`。
4. **国际化**：所有新增/修改文案同步补齐中英文（`t("...", "...")`）。

---

## 六、契约、文档与测试同步清单

> **重要提醒**：工作区当前存在未提交改动 `web/src/components/TaskBoardPage.tsx` 和 `web/src/components/TaskBoardPage.test.tsx`，实施时请先检查 `git diff` 并妥善保留，不要覆盖。

### 6.1 契约与文档同步
- 更新 OpenAPI 规范（`api/openapi.yaml`）与前端类型生成（`web/src/api/schema.ts`、`web/src/api/client.ts`）。
- 全部实现并验证通过后，更新：
  - `AGENTS.md`（更新第 31 条返工规则、第 48 条任务详情按需调额弹窗规则）
  - `docs/product.md`（同步最新默认预算、运行时配置项与 `list_history` 能力）
  - `.env.example`（更新环境变量默认值注释，说明 UI 保存优先于 env 默认值）

### 6.2 必补与必更的测试矩阵
1. **后端单元测试 & 集成测试（含 `go test -race`）**：
   - `internal/workspace`：`BudgetPolicy` v1→v2 零值迁移兼容（老数据不静默变无限）、v2 `0 = 不限制` 校验、`HasContinuationCapacity` 无限与有限行为、`RuntimePolicy` 校验、`ActionForTool("list_history") == "read"`；
   - `internal/store` & `internal/project`：
     - `Tx.Settings()` / `Tx.BudgetAccount()` / `Tx.AllBudgetAccounts()` 读取 v1 老记录均自动补齐新字段默认且保留旧值；
     - 客户端 PATCH 不传 `policy_version` 但显式传 `0`（不限制）时保持 `0` 不被覆写；
     - `Settings` 字段合并保存 `RuntimePolicy` + `CollaborationBudget`、未保存前 `GET /api/v1/settings` 正确反映启动 env 默认值；
     - `AdjustBudget` / `ReserveTaskRun` 支持 `AutoContinuations == 0` 无限续办，并能解除 `budget` / `fix_limit` / `no_progress` 等待态；
   - `internal/workflow`：
     - `rework_rounds` 为 `0`（不限）与自定义 `N` 轮的拦截/放行、Prompt/Tool 描述动态注入、结构化事件 `collaboration_limit_reached` 与 `review_verdict_submitted.rework_rounds_limit`、**运行中实时读取 `BudgetAccount` 放行验证**；
     - `max_handoffs` 自定义与不限制验证，确认不再受旧 `maxSteps = 32` / `maxDepth = 4` 误杀，且环路/长链遍历安全；
     - 无任务普通多成员会话使用全局快照并在 `promote_to_task` 后平滑衔接；
     - `maxTargets` 放开到 `> 4` 正常并行调度；
     - `worker()` 运行中动态调整 `max_parallel_runs` 免重启生效（通过 `runtimeWake` 立即补发，且 `-race` 无竞争）；
     - `transient_retry_limit` 为 `0` 关闭与自定义次数生效；
     - 滑出内联历史窗口的更早消息与产物位于冻结归档范围，可通过 `list_history` + `read_context` 检索与懒哈希精读，`buildReadScope` 不触发归档正文全表扫描，且同轮未完成兄弟步、历史推广步与 `retryAncestors` 仍严格隔离；
   - `internal/skills`：`library_test.go` 验证 10 个内置 Skill 数量、描述 ≤ 240 字符、正文 ≤ 90 行及快照哈希行为完好；
   - `internal/httpapi`：更新旧测试中硬编码断言旧默认预算/旧 4 人上限/旧 10 人成员上限/旧 `system.limits` 字段的用例。
2. **前端测试（Vitest）**：
   - `PermissionSettings.test.tsx` / `SettingsDialog.test.tsx` / `useGlobalSettings.test.ts`：7 项协作预算（含不限制开关、恢复默认）与 9 项服务运行限制表单保存、错误校验、字段合并与 `sameFieldChanged` 并发冲突检测；
   - `tasks.test.ts`：`waiting_reason` 为 `budget` / `fix_limit` / `no_progress` 均归类为 `waiting_budget` 且文案区分清晰；
   - `TaskDetail.test.tsx`：更新原有“移除预算编辑器”断言为新契约——平时仅显示紧凑摘要与按钮（无平铺任务设置表单），`waiting_budget` 或点击按钮打开 `TaskBudgetDialog` 并正确调用 `PATCH /api/v1/tasks/{id}/budget` + `If-Match`；
   - `RunSegment.test.tsx`：消费 `review_verdict_submitted`（`rework_limit`）与 `collaboration_limit_reached` 事件展示明确限制提示与调额直达入口。

---

## 七、建议实施顺序

1. **Step 1（领域模型与持久化）**：`workspace`（`BudgetPolicy` v2 + `HasContinuationCapacity` + `RuntimePolicy` + `MaxThreadMembers` + `ActionForTool("list_history")`）、`store`（读层 v1→v2 归一化、删旧 `AutoContinuations == 0` 兜底、`ReserveTaskRun` 适配无限）、`project`（注入启动 `DefaultRuntimePolicy`、`UpdateSettings` 写层强制 `PolicyVersion`、`AdjustBudget`、`repair.go` 不限语义）。
2. **Step 2（工作流内核与动态注入）**：移除 `maxSteps`/`maxDepth`/`maxTargets` 硬限制、统一 `MaxThreadMembers`/放宽 `MaxActiveRuns`、`effectiveCollaborationPolicy` 实时读取、`verdict.go`/`collaboration.go`/`request.go` 单一事实源注入与结构化撞限事件、更新 3 个内置 Skill 文件。
3. **Step 3（调度热配置与历史回查）**：`Engine.ApplyRuntimePolicy` + 并发安全 getter 全量替换 + `scheduler.go` 动态并发与 `runtimeWake` + `failure.go` 动态瞬态重试与退避；解耦 `recentHistory` 与轻量冻结归档 `readScope` + 懒哈希 `read_context` + 实现 `list_history` 工具。
4. **Step 4（HTTP API & OpenAPI）**：`cmd/cocogem-server/main.go` 环境变量初始值注入、`httpapi/settings.go` 热同步引擎、`httpapi/system.go` 修正指标、同步 OpenAPI 与 TS 类型。
5. **Step 5（前端 UI）**：升级 `设置 → 协作`、`设置 → 服务`、`useGlobalSettings` 冲突检测、`ThreadForm` 动态成员上限、`tasks.ts` 统一 `waiting_budget`、`TaskDetail` 紧凑摘要 + `TaskBudgetDialog`、`RunSegment` 撞限提示与中英文 i18n。
6. **Step 6（全量验收与文档同步）**：跑通 `go test -race ./...` 与前端 `npm test` / typecheck / build，最后更新 `AGENTS.md`、`docs/product.md`、`.env.example`。
