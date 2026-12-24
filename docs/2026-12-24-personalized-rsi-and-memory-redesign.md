# Cocogem 个性化全局 RSI 与长期记忆重构规范（2026-12-24）

- **日期**：2026-12-24
- **基线分支 / Commit**：`origin/main`（`92921ea`，已包含 PR #55 Product & UX Iron Laws）
- **工作分支**：`feat/personalized-rsi-redesign`
- **状态**：第 1+2 期（W1–W5）已合并至 `main`（PR #56），第 3 期（`state.sqlite` 30 天按月冷归档）已在分支 `feat/state-events-cold-archive` 完成实施与验收，`docs/product.md` 与 `.env.example` 已同步更新
- **取代关系**：放弃旧分支 `feat/practical-multi-skill-rsi` 的运维后台 UI（学习与回归 3 个 tab）与模板拼接 `propose.go`；仅移植该分支中干净可复用的两块底层资产：
  1. 内置技能启动解压到 `$COCOGEM_DATA_DIR/skills/` 与官方升级三方不覆盖保护（收进「设置 → 技能 → 高级」）；
  2. 长期记忆 Pull-only 检索语义（低风险未确认条目仅供按需搜索，禁止自动注入 Prompt）。

---

## 一、背景与问题诊断

### 1.1 一句话目标

用户正常干活，系统在后台结合个人习惯和工作方式持续变顺手。习惯默认跨所有项目全局生效，变好留下、没用标出或撤回，只有高风险或体系级大改动才请人拍板。

### 1.2 当前代码的核心症结

对照现有代码核实，当前学习与进化链路存在 6 个结构性问题：

| 问题 | 源码位置 | 实际影响 |
|---|---|---|
| 「技能进化」没有模型参与，只是把用户手填的目标模板追加到文件末尾 | `internal/app/evolutionsvc/propose.go`（`synthesizeBodyEdit`） | 无法根据真实对话和返工提炼可执行规则 |
| 「异步反思」没有模型参与，只是把事件标题拼成草稿 | `internal/app/memorysvc/reflection_worker.go`（`DeterministicExtractor`） | 产出「任务验收未通过：标题」这类无信息量标签 |
| 记忆与反思默认全部关闭 | `internal/storage/sqlite/learning_v2.sql`（`memory_enabled DEFAULT 0`）、`learning_v3.sql`（`reflection_enabled DEFAULT 0`） | 开箱即用状态下系统完全不会学习 |
| 聊天中的显式长期指令未接入学习触发 | 仅验收失败、返工后通过、重复失败三处入队 | 用户在对话里说「以后交付表格都检查 BOM」会被直接遗忘 |
| 所有运行流水与个人记忆挤在单个 `state.sqlite` | `internal/storage/sqlite/store.go`（`writerDB.SetMaxOpenConns(1)`）、`schema.sql`、`learning_v2..v5.sql` | 后台学习与前台流式聊天抢同一个写锁；缺少 FTS5、明细滚存与碎片回收，长期会被 `events` / `message_chunks` 拖垮 |
| 旧 PR-6 UI 把工程后台直接铺在用户面前 | `web/src/features/learning`、`web/src/features/settings` | 暴露代次、哈希、英文系统提示词、绝对路径、回归表和并排四按钮，且把进化锁死在单项目，违背 `AGENTS.md` 中的 Product & UX Iron Laws |

### 1.3 外部参考吸收与裁剪

本方案综合了 `opus 5.5` 设想的 `rsi-redesign.md`（习惯外挂层、三概念极简界面、真模型分析、记忆与习惯分工）以及本地 `clowder-ai` 仓库的实战踩坑记录：

- **吸收的经验**：
  - `F311` / `F312`：禁止在首页或前两层 UI 倾倒机器字段与运维表；放弃临时脚手架直接合主干；每期必须经过真实 CLI 端到端验收。
  - `F321` / `F263`：采用「明厨亮灶」三层法（L1 聊天现场极轻引用、L2 条目自带来源与计数、L3 统一浏览页），所有来源必须能跳回原对话。
  - `F186` / `F263`：Markdown 作真相源、SQLite 索引库独立且可重建；严禁重建索引时刷丢用户状态。
  - `LL-034` / `DF-8`：严禁在主服务进程内嵌 ONNX 推理（改用可选外部 HTTP Embedding，失败 fail-open 降级 FTS5）；中文查询走非对称 RRF（向量权重 1.5x）。
  - `F271` / `F281` / `F282`：后台学习必须独立预算且允许 0 产出（quiet day 合法）；撤销记录精确 `dormant` 屏蔽防复学；杜绝弱模型盲猜和无界全仓扫描超时。
  - `F163` / `LL-051` / `F298`：常驻注入设硬帽，时间久了仅降权不自动删除用户规则，严禁摘要套摘要级联压缩；避免在首版堆砌空转的复杂元数据和实验框架。
- **明确裁剪的内容**：
  - 砍掉 `rsi-redesign.md` 4.6 节的依赖/lockfile 版本指纹实时比对与失败自动归因分叉树（误报高、易制造混乱规则树）。
  - 取消按「日均用量百分比 + 100 万 Token 下限」计算后台预算（避免把订阅制 5 小时窗口悄悄烧干，也不适配 API Key 用户）。
  - 暂缓技能正文与触发描述自动重写、跨模型回放评委和流程级确认卡（第 4 期按真实数据再立项）。

---

## 二、7 项已锁定核心决策总览

| 编号 | 决策主题 | 最终选定方案 | 明确放弃的备选与理由 |
|---|---|---|---|
| Q1 | 存储真相源 | **方案 B**：原生 Markdown 文件作真相源（`$COCOGEM_DATA_DIR/habits/`、`memories/`）+ 独立可重建 `learning.sqlite` 索引库 | 放弃纯双 SQLite（不便编辑器与 Git 维护）及继续堆单库 `state.sqlite`（写锁与爆库风险） |
| Q2 | 检索与混合 RAG | **方案 B**：中文增强 FTS5（`trigram` + 渐进放宽 + 同义词 hints）+ 可选外部 HTTP `/v1/embeddings`（兼容 Ollama / OpenAI，中文向量 1.5x RRF），未配置自动降级纯 FTS5，纯 Go 零 CGO | 放弃主进程内嵌 ONNX（违背 `clowder-ai` `LL-034`，破坏纯 Go 单二进制打包与内存控制）；放弃首版不留向量能力（中文口语跨词召回偏弱） |
| Q3 | 防膨胀与数据生命周期 | **方案 A**：学习层首期自带全套有界治理（状态落 frontmatter、`learning.sqlite` 开启 `auto_vacuum=INCREMENTAL` 与定期 repack、明细 90 天聚合裁剪）；`state.sqlite` 的 **30 天**前严格终态 `events` 按月冷归档单开独立后续 PR（2026-12-24 评审由 90 天收紧至默认 30 天，支持 `COCOGEM_EVENTS_ARCHIVE_DAYS` 配置，`0` 关闭） | 放弃把 `state.sqlite` 执行表大改造混入 RSI 首期（爆炸半径过大）；放弃立即按项目全量拆库（需重写 50+ 存储文件，阻塞 RSI 交付） |
| Q4 | 学习大脑与预算 | **方案 A（2026-12-24 评审修订）**：可指定学习成员 + 确定性预裁剪证据包（15k–30k 字符）+ 有界只读分析（硬步数、60s 超时、允许 0 产出）+ 严格空闲（无活跃 run 且冷却 ≥2 分钟）+ `QuotaWaits` 暂停 + **默认不设每日 Token 硬上限**（`daily_token_limit = 0`），并在「设置 → 学习」主界面直接提供「不限制（默认）/ 限制每日上限」明示开关与数字输入 | 放弃自由翻全仓；放弃隐藏在「省 / 标准 / 积极」文案背后的 10 万 / 30 万 / 80 万默认硬顶（真实 CLI 单次自带上下文就占 ~2.5 万 input tokens，低档位不够用，且隐藏硬顶误导用户）；放弃零后台 LLM（主任务忙时遗漏率高，重演 `F271` 49.3% 蒸发率） |
| Q5 | 触发、防学歪与过时治理 | **方案 A**：明确跨次意愿（「以后 / 每次 / 默认 / 记住」）立刻生效并弹聊天轻提示 `[改为仅本项目] [撤销]`；推断习惯第 1 次静默观察、第 2 次自动生效；事实记忆默认开启且采用 2 次转正；撤销写精确 `dormant` 屏蔽；写时冲突替代旧版；生效后复发 2 次标 `可能没用`；常驻硬帽（通用 ≤10 条、单技能 ≤5 条），60 天未用且未置顶降权为 Pull-only 不自动删；砍掉 4.6 节依赖指纹分叉树 | 放弃每次推断都要人工点击采纳（增加审批税，易积压）；放弃 4.6 节完整依赖指纹与自动分叉（工程重、假降级噪声大） |
| Q6 | 前端交互与设置清洗 | **方案 A**：删除侧栏「学习与回归」运维台；上线侧栏「越用越好」（最近学到的 / 我的习惯 / 记住的信息）+ 聊天 L1 极淡折叠引用标（0 条不显示，可回源可秒撤）；洗净「设置 → 技能」和「设置 → 学习」 | 放弃纯列表无 L1 标注（存在黑盒感）；放弃把全部入口藏进设置弹窗（发现成本高，功能易静默死亡） |
| Q7 | 分支与交付节奏 | **方案 B**：放弃旧 PR-6 运维台与模板 `propose.go`，从 `origin/main` 干净新开分支，将第 1 期后端与第 2 期新界面合为一个完整端到端 PR 一次性交付；合完清理 `cocogem-pr1..6` 旧 worktree，紧接第 3 期冷归档 PR | 放弃把半成品运维台合进 `main`；放弃前后端拆分合入（避免过渡期内界面与后端形态不一致） |

---

## 三、五层架构落点与数据流

严格遵守 `AGENTS.md` 五层单向依赖律：`L1 httpapi/web -> L2 app/* -> L3 context/session/skill -> L4 adapter/tool/worktree/security -> L5 domain/storage`。

```mermaid
flowchart TB
    subgraph L1["L1 入口与界面层 (web / httpapi / dto / contract)"]
        UI_LEARN["侧栏「越用越好」(最近学到的 / 我的习惯 / 记住的信息)"]
        UI_CHAT["聊天 L1 轻提示与折叠引用标"]
        UI_SET["设置 → 技能 / 学习 (高级区折叠底层项)"]
        API["httpapi (/api/v1/learning/* 与全局技能高级接口)"]
        UI_LEARN --> API
        UI_CHAT --> API
        UI_SET --> API
    end

    subgraph L2["L2 应用编排层 (internal/app/*)"]
        LSVC["learningsvc (信号捕获 / 空闲与 QuotaWaits 调度 / Token 预算 / 裁剪证据包 / 冲突与屏蔽 / 迁移与清理)"]
        ENG["admission & engine (习惯外挂注入 / 事实记忆 Pull 与转正 / L1 引用归因)"]
        API --> LSVC
        ENG --> LSVC
    end

    subgraph L3["L3 上下文与技能层 (internal/context / internal/skill)"]
        SKILL["skill (内置技能解压与三方保护 / 习惯外挂渲染器)"]
        CTX["context (单次检索与注入体积硬上限 / 呈现引用元数据)"]
        LSVC --> SKILL
        ENG --> SKILL
        ENG --> CTX
    end

    subgraph L4["L4 适配器与工具层 (internal/adapter / internal/tool)"]
        CLI["adapter (驱动指定学习成员执行有界只读分析)"]
        TOOLS["tool (read_skill / search_memory / read_memory / report_memory_use)"]
        EMB["HTTP Embedding 客户端 (纯 Go /v1/embeddings, 超时 3s, fail-open)"]
        LSVC --> CLI
        LSVC --> EMB
        ENG --> TOOLS
    end

    subgraph L5["L5 领域与存储层 (internal/domain / internal/storage)"]
        DOM["domain/learning (零 IO 纯模型)"]
        FS["storage/learningfs (Markdown + YAML frontmatter 真相源, 原子写与脱敏)"]
        LDB["storage/learningdb (独立 learning.sqlite: FTS5 / 向量 / 队列 / 90天聚合)"]
        SDB["storage/sqlite (state.sqlite: 运行态 / QuotaWaits / 活跃 run / 老记忆只读导出)"]
        LSVC --> DOM
        LSVC --> FS
        LSVC --> LDB
        LSVC --> SDB
        TOOLS --> LDB
        TOOLS --> FS
        SKILL --> FS
    end
```

### 各层包职责清单

- **L5 `internal/domain/learning`**（纯领域模型，零 OS/HTTP/SQL IO）：定义 `Habit`、`MemoryEntry`、`LearningSignal`、`LearningSettings`、`LearningStatus`、`RecallAttribution`、`EmbeddingConfig`、`DormantRule`。
- **L5 `internal/storage/learningfs`**：拥有 `$COCOGEM_DATA_DIR/habits/` 与 `$COCOGEM_DATA_DIR/memories/` 磁盘读写；负责临时文件写完后原子 `rename`、YAML frontmatter 编解码、单文件坏格式隔离告警、`HABITS.md` / `MEMORY.md`（≤200 行）索引维护、以及落盘前的轻量密钥/Token 脱敏守卫。
- **L5 `internal/storage/learningdb`**：拥有独立 `$COCOGEM_DATA_DIR/learning.sqlite`（开启 `WAL`、`busy_timeout=5000`、`auto_vacuum=INCREMENTAL`）；负责文件校验元数据、中文 FTS5 虚表、向量存储与 `embedding_meta`、学习任务队列、90 天滚存明细与聚合回收、以及删库后从 Markdown 一键重建。
- **L5 `internal/storage/sqlite`**：`state.sqlite` 保持专注运行态；仅提供只读查询（`QuotaWaits`、活跃 run 检查、运行轨迹片段摘要）和老记忆表一次性幂等导出。
- **L4 `internal/adapter` & `internal/tool`**：复用现有 CLI 驱动执行有界只读学习分析；新增纯 Go 外部 HTTP `/v1/embeddings` 客户端（超时 3s、批大小 64、fail-open 降级）；扩展 `read_skill`、`search_memory`、`read_memory`、`report_memory_use` 对接外挂习惯与混合检索。
- **L3 `internal/skill` & `internal/context`**：`internal/skill` 保留内置技能解压与三方升级保护，并新增习惯外挂渲染器（绝不修改官方 `SKILL.md`）；`internal/context` 强制单次检索与 Prompt 注入体积硬上限，记录本轮实际呈现的习惯与记忆引用元数据供 L1 展示。
- **L2 `internal/app/learningsvc`、`admission`、`engine`**：统一编排信号入队、空闲调度、`QuotaWaits` 暂停、纯 Token 预算账本、预裁剪证据包、有界只读分析、写时冲突与 `dormant` 屏蔽、老记忆迁移、删除项目级联清理、以及 90 天统计聚合与碎片回收。
- **L1 `internal/httpapi`、`internal/httpapi/dto`、`cmd/contract`、`web/src/features/*`**：新增 `/api/v1/learning/*` 与全局技能高级接口并同步 OpenAPI / 前端类型；前端下线旧运维台，上线「越用越好」、聊天 L1 轻提示与折叠引用标，并洗净设置页。

---

## 四、详细设计规范

### 4.1 Markdown 真相源目录布局与 Frontmatter 契约

`$COCOGEM_DATA_DIR` 目录布局如下：

```text
$COCOGEM_DATA_DIR/
├── state.sqlite                    # 运行库（对话 / 任务 / 用量 / 权限；30 天前终态 events 归档至 archives/）
├── archives/runs-YYYY-MM.sqlite    # 30 天前严格终态 run 过程事件按月只读冷库（第 3 期）
├── learning.sqlite                 # 可重建索引库（FTS5 / 向量 / 任务队列 / 90 天滚存明细）
├── skills/                         # 从二进制解压的内置技能全局层 + 用户自定义全局技能
├── habits/
│   ├── HABITS.md                   # 全局活跃习惯短索引（<= 200 行）
│   ├── global/<id>.md              # 全局通用习惯（跨项目系统提示注入）
│   ├── skills/<skill-id>/<id>.md   # 全局单技能习惯（read_skill 时附后注入）
│   └── projects/<ws-id>/<id>.md    # 仅本项目生效的例外习惯
└── memories/
    ├── MEMORY.md                   # 全局活跃事实记忆短索引（<= 200 行）
    ├── global/topics/<id>.md       # 跨项目事实记忆
    └── projects/<ws-id>/
        ├── MEMORY.md               # 本项目活跃记忆短索引（<= 200 行）
        └── topics/<id>.md          # 本项目事实记忆
```

**核心不变量**：所有影响用户行为的状态必须写入 Markdown YAML frontmatter。`learning.sqlite` 只保存可重建派生物、队列与短期明细。

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | string | 稳定唯一 ID（ULID / UUID） |
| `type` | enum | `habit` / `fact` |
| `scope` | enum | `global` / `skill` / `project` |
| `workspace_id` | string | 项目作用域必填；全局为空 |
| `skill_id` | string | 单技能习惯必填；其余为空 |
| `status` | enum | `observing` / `active` / `pull_only` / `needs_review` / `retired` / `dormant` |
| `activation` | enum | `always_on` / `scoped` / `query` |
| `pinned` | bool | 置顶后免于 60 天未用自动降权与常驻硬帽淘汰 |
| `origin` | enum | `explicit_chat` / `inferred` / `manual` / `migrated` |
| `source_thread_id` | string | 来源会话 ID（用于回源跳转） |
| `source_message_id` | string | 来源消息 ID（用于精确定位原话） |
| `created_at` | RFC3339 | 创建时间 |
| `updated_at` | RFC3339 | 最后更新时间 |
| `last_verified_at` | RFC3339 | 最近一次被使用或用户确认有效的时间 |
| `presented_count` | int | 累计被注入或出示给成员的次数 |
| `applied_count` | int | 累计被成员明确采用或经任务验证的次数 |
| `recurrence_count` | int | 生效后同类纠正再次出现的次数 |
| `superseded_by` | string | 被哪条新条目替代（旧条目标记 `retired` 留档可恢复） |
| `dormant_key` | string | 规范化去重键，撤销/删除后用于精确屏蔽防复学 |
| `dormant_reason` | string | 可选轻拒因（`not_needed` / `wrong` / `one_off` / `other`） |
| `hints` | `[]string` | 写入时生成的 3–5 个同义词或触发场景短语 |

### 4.2 `learning.sqlite` 表结构与混合 RAG 检索引擎

1. **核心表结构**：
   - `file_index(path PRIMARY KEY, mtime_ns, size, sha256, entry_id, entry_type, scope, workspace_id, status, parse_error, indexed_at)`：启动与变更时做增量对账；单文件损坏仅写入 `parse_error` 并跳过。
   - `entries_fts`（SQLite FTS5 虚表）：索引标题、正文、同义词 `hints`；启用 `trigram` 分词支持中文子串匹配，配合渐进放宽查询（精确短语 → 词组 AND → 关键字 OR）。
   - `entry_vectors(entry_id PRIMARY KEY, content_sha256, model_id, dim, vector BLOB, updated_at)`：保存归一化 float32 向量；纯 Go 在内存中做余弦相似度计算，数万条规模下仅需数毫秒，零 CGO。
   - `embedding_meta(key PRIMARY KEY, value)`：锚定 `model_id`、`dim`、`endpoint_digest`；任一项变更自动标记旧向量失效并在空闲时后台重算。
   - `learning_jobs(id, dedupe_key UNIQUE, trigger_type, workspace_id, thread_id, message_id, status, attempts, tokens_used, last_error, created_at, updated_at, finished_at)`：异步学习分析队列。
   - `learning_usage_daily(day PRIMARY KEY, input_tokens, output_tokens, runs_count)`：每日纯 Token 预算账本。
   - `usage_events(id, entry_id, run_id, step_id, event_type, created_at)`：记录 `presented` / `applied` / `ignored` 原始明细，仅保留 90 天。
2. **外部 HTTP Embedding 与混合 RRF**：
   - 兼容标准 OpenAI / Ollama `/v1/embeddings` 接口；默认关闭，用户可在「设置 → 学习 → 高级」按需配置地址、模型与可选 Key。
   - 单次请求超时 3s，批大小 64；未配置、服务不可达或超时均自动 fail-open 降级为纯 FTS5，绝不阻塞主对话。
   - 开启向量时使用非对称 RRF 融合（`k = 60`）：包含 CJK 字符的查询设 `vector_weight = 1.5`、`fts_weight = 1.0`；纯拉丁/标识符查询设 `vector_weight = 1.0`、`fts_weight = 1.0`。
3. **有界清理与空间回收**：
   - 启动时与每日空闲窗口执行一次维护：把超过 90 天的 `usage_events` 聚合回对应 Markdown frontmatter 的 `presented_count` / `applied_count` 后删除明细；清理超过 90 天的终态 `learning_jobs`；向量删除占比过高时执行重排（repack）并调用 `PRAGMA incremental_vacuum`。
   - 单次检索响应硬预算：最多 5 条（或 2000 Token）摘要返回，超长正文须经 `read_memory` 分段读取，严防类似 `clowder-ai` `F263` 的 31 万字符上下文溢出。

### 4.3 学习大脑执行链路、触发与纯 Token 预算

```mermaid
flowchart LR
    S["4 类信号<br/>显式指令 / 隐式纠正 / 返工通过 / 重复失败"] --> F["确定性粗筛与去重<br/>检查 dormant_key"]
    F --> Q["learning_jobs 入队"]
    Q --> G["空闲与额度闸门<br/>无活跃 run 且冷却 >= 2 分钟<br/>QuotaWaits 未等待<br/>未超过已设每日 Token 上限（默认不限）"]
    G --> P["确定性裁剪证据包<br/>(<= 30k 字符: 对话片段 + 改动摘要 + 相关旧条目)"]
    P --> M["指定学习成员只读分析<br/>(硬轮次上限 / 60s 超时 / 结构化 JSON / 允许 0 产出)"]
    M --> W["写时冲突检查 + 密钥脱敏<br/>原子写入 Markdown 并更新 learning.sqlite"]
```

- **显式长期意愿粗筛**：含「以后 / 每次 / 默认 / 记住 / 不要再 / always / from now on / remember」等跨次表达的消息，优先判定为显式习惯候选；模型仍须二次核验是否是一次性临时指令（如「这次先……」「改这一个文件」），避免误写永久习惯。
- **学习成员选择**：在「设置 → 学习」中可显式指定某只成员负责后台学习；未指定时默认优先挑选非主力/轻量已配置成员，单成员部署时复用该成员。
- **每日 Token 上限策略**（仅计量后台学习的 `input_tokens + output_tokens`，不计缓存读取；同时兼容 API Key 与订阅制；旧 `learning-settings.json` 的 `custom_daily_token_limit` 保持向后兼容读取）：

| 模式 | `daily_token_limit` | 行为说明 |
|---|---:|---|
| 不限制（默认） | `0` | 不设每日硬上限，仅靠空闲冷却（≥2 分钟）与 `QuotaWaits` 额度紧张自动暂停 |
| 限制每日上限 | `1` – `1,000,000,000` | 用户在「设置 → 学习」主界面直接填写上限（切换开启时预填 `2,000,000`）；满额后当日暂停并提示「今日额度已满，明日继续学习」，次日自动恢复 |

当任一学习成员或其对应 provider 处于 `QuotaWaits` 等待态时，调度器立即暂停学习任务并在 UI 顶部提示「额度紧张，已暂停学习」。

### 4.4 习惯与事实记忆分工、防学歪与过时治理

| 维度 | 习惯（`habit`） | 事实记忆（`fact`） |
|---|---|---|
| 记什么 | 做法与偏好（如「先给 3 行结论」「交付 CSV 检查 UTF-8 BOM」） | 客观信息与环境坑（如「项目用 pnpm」「某接口返回 GBK」） |
| 作用域默认 | 默认全局（所有项目）；带具体路径/仓库命令的自动归为本项目 | 默认本项目；纯通用技术事实可归为全局 |
| 注入方式 | 外挂层注入：通用习惯进系统提示，单技能习惯在 `read_skill` 时附后；**绝不改写官方 `SKILL.md`** | `active` 条目按需少量出示（≤3 条 / ≤600 Token），其余通过 `search_memory` 按需拉取 |
| 生效门槛 | 明确跨次意愿立刻生效；推断类第 1 次记为 `observing`，第 2 次同类问题出现才升为 `active` | 自动提取先存为 `pull_only`（只供按需搜索，不自动注入），被成员主动查到并采用 2 次后自动升为 `active` |

**防学歪与熵减护栏**：
1. **常驻硬帽**：全局通用习惯自动注入上限 10 条，单技能习惯附着上限 5 条；超出时保留置顶项与近期最常用项，其余自动降权为 `pull_only`。
2. **自然降权不自动删**：连续 60 天未被使用/验证且未置顶的 `active` 条目自动降权为 `pull_only`，保留在磁盘中可随时检索或恢复，绝不静默删除。
3. **写时冲突替代**：写入新条目时先在 `learning.sqlite` 查相似旧条目；若确认新纠正与旧习惯相反，将新条目设为 `active`、旧条目设为 `retired` 并填写 `superseded_by`，在「最近学到的」中清楚标明「已替换旧习惯」，支持一键恢复旧版。
4. **复发告警**：生效后同类纠正再出现 2 次，将条目标记为 `needs_review`（界面显示 `可能没用：之后又被纠正 2 次`），提示用户决定修改、删除或交给下一轮重写。
5. **撤销精确屏蔽**：用户点击「撤销」或「删除」时，自动记录 `dormant_key`（并允许跳过或轻选原因）；后续相同信号命中该键时直接跳过，防止系统反复学回同一条错误规则。
6. **明确排除过度设计**：本期不做依赖版本/lockfile 指纹实时比对和自动条件分叉树，避免大量假降级与错误归因。

### 4.5 界面交互规范（严格对齐 Product & UX Iron Laws）

1. **删除旧入口**：移除侧栏「学习与回归」整页及其「待审核反思 / 回归测试 / 技能进化」3 个 tab，移除「设置」中冗余的反思开关、每日数量上限和跳转按钮。
2. **新增侧栏「越用越好」页**（普通人只需理解 3 个概念：习惯、最近学到的、撤销）：

```text
越用越好                                        学习中
────────────────────────────────────────────────────────────
[ 我的习惯 ]  [ 记住的信息 ]

最近学到的
  • 交付 CSV 时先检查 UTF-8 BOM（文件交付 · 所有项目）   撤销
    来自 12/20 的对话 · 已带上 6 次，采用 4 次，未再被纠正
  • 已替换旧习惯：汇报改用「先给 3 行结论再展开」        恢复旧版

我的习惯                                    [ 告诉它一个习惯 ]
  通用（跨项目自动生效）
    • 先给 3 行结论再展开                 所有项目 ▾  置顶  编辑  删除
  文件交付
    • 交付 CSV 前检查 UTF-8 BOM           所有项目 ▾  置顶  编辑  删除
      可能没用：之后又被纠正 2 次
```

   - 「记住的信息」为同页轻量切换视图，统一展示和搜索事实记忆，支持编辑、删除与手动添加，不再单开第二个页面。
   - 额度等待暂停时顶部改为一行柔和提示：`额度紧张，已暂停学习`。顶部不暴露繁杂的 Token 账单数字。
3. **聊天 L1 明厨亮灶**：
   - 当用户的一句明确指示触发立刻记住时，在该条回复下方显示一行轻回执：`已记住习惯：交付 CSV 先检查 UTF-8 BOM  [改为仅本项目]  [撤销]`。
   - 当本轮回复确实使用了习惯或记忆时，在回复底部显示极淡折叠标：`参考了 2 条习惯 ▾`；未用到时完全不显示。展开后可看人话摘要、一键跳回原对话或一键撤销。
   - 明确区分 `已带上（presented）` 与 `已采用（applied）`；历史未知记录不伪造为 0。
4. **洗净「设置 → 技能」**：
   - 默认视图只显示：中文名 + 一句话人话用途 + 开关 + 柔和标记（如 `含 2 条个人习惯`）。
   - 移除 `4f337329` 类哈希、英文系统 prompt 和顶部绝对路径文本。
   - 把磁盘手改、自定义全局技能增删改、官方新版三方更新提醒与 diff/应用/忽略/恢复备份、以及「打开本地目录」按钮全部收进折叠的「高级」区。
5. **洗净「设置 → 学习」**：
   - 默认视图仅保留两项：「每日 Token 上限（不限制（默认）/ 限制每日上限，选后者时内联展开数字输入框，明确写出仅统计后台学习的输入 + 输出 Token、满额暂停次日恢复）」与「负责学习的成员」。
   - 把外部 HTTP Embedding 配置（地址、模型、可选 Key）、「测试连接」与「重建本地索引」按钮收进折叠的「高级」区。

> [!NOTE]
> **2026-12-24 评审修订**：取消原方案中隐藏在「省 10 万 / 标准 30 万 / 积极 80 万」三档文案背后的默认 Token 硬顶（真实 CLI 单次调用自带上下文就可能占 ~2.5 万 input tokens，且旧文案未诚实说明 Token 硬顶）。改为默认 `daily_token_limit = 0`（不限制，仅靠空闲冷却与 `QuotaWaits` 额度紧张自动暂停），并在「设置 → 学习」主界面直接提供「不限制（默认）/ 限制每日上限」明示切换。

---

## 五、6 条不可妥协的工程边界条件与防雷清单

每条边界均须配齐对应的行为测试与负向测试：

1. **老数据无损幂等迁移**：首次启动时将 `state.sqlite` 中已有的有效/待审非遗忘记忆幂等导出到 `$COCOGEM_DATA_DIR/memories/` 并建入 `learning.sqlite`（标记 `origin: migrated`），原表只读保留不删除，确保可安全回退。重复启动不得产生重复文件。
2. **单文件损坏隔离**：若用户手工编辑某个 `.md` 破坏了 YAML frontmatter，只对该单条记录 `parse_error` 告警并跳过，严禁阻塞服务启动或连坐其他正常条目；UI 可在高级诊断中提示具体损坏文件名。
3. **跨库级联与敏感信息防泄漏**：删除项目时应用层同步清理 `habits/projects/<ws-id>/`、`memories/projects/<ws-id>/` 及 `learning.sqlite` 对应索引记录；所有写入 Markdown 和向量化的内容先经过轻量密钥脱敏守卫（拦截常见 API Key、私钥块、Bearer Token）；项目级习惯与记忆严格按 `workspace_id` 隔离，绝不跨项目泄漏。
4. **单次检索与注入体积硬上限**：`search_memory` 单次返回上限 5 条且 ≤2000 Token；通用习惯常驻注入 ≤10 条、单技能习惯 ≤5 条；证据包输入 ≤30k 字符。超出必须有界截断或降权，禁止撑爆上下文。
5. **统计诚实性**：底层与 UI 严格区分 `presented`（已带上）、`applied`（明确采用）与 `unknown`（历史缺失无记录），不得把未知数据填 0，也不得把「已出示」冒充「已采用」。
6. **索引重建零丢失不变量**：删除 `$COCOGEM_DATA_DIR/learning.sqlite` 并重启服务后，所有习惯、记忆、置顶状态、退役链、`dormant` 屏蔽、来源回链及已聚合计数必须 100% 从 Markdown 无损还原。

---

## 六、多期迭代规划与验收门禁

### 6.1 第 1 期 + 第 2 期（本分支 `feat/personalized-rsi-redesign`，合为 1 个完整端到端 PR）

按可验证的工作包顺序推进：

1. **W1（存储与检索底座）**：移植干净的全局技能解压与三方升级保护到 `internal/skill`；落地 `internal/domain/learning`、`internal/storage/learningfs`、`internal/storage/learningdb`（Markdown 真相源 + 中文 FTS5 + 90 天聚合裁剪 + repack/vacuum）与纯 Go 可选 HTTP `/v1/embeddings` 混合 RRF 客户端。
2. **W2（真模型大脑、注入与迁移）**：落地 `internal/app/learningsvc`（4 类信号粗筛、空闲与 `QuotaWaits` 暂停、纯 Token 预算账本、裁剪证据包、有界只读 CLI 分析、冲突替代与 `dormant` 屏蔽、老记忆幂等迁移、删除项目级联清理）；接入习惯外挂注入、事实记忆默认开启（Pull-only / 2 次采用转正）及 L1 引用归因。
3. **W3（API 与契约）**：新增 `/api/v1/learning/*` 与全局技能高级管理接口；更新 `internal/httpapi/dto`、`cmd/contract`、OpenAPI 与前端生成类型，确保 `make check-contract` 零 diff。
4. **W4（界面换血与设置洗净）**：删除旧「学习与回归」运维台；实现侧栏「越用越好」、聊天 L1 轻回执与折叠引用标；洗净「设置 → 技能」和「设置 → 学习」并将底层维护收进「高级」。
5. **W5（硬验收与收尾）**：
   - `make check-contract` 退出 0 且无 diff；
   - `make test` 全绿（`gofmt -l`、`go vet ./...`、Go `-race -shuffle=on ./...`、Web lint / style check / typecheck / vitest）；
   - Playwright E2E 全绿（覆盖桌面端与移动端视口，横向溢出为 0）；
   - 真实 CLI 端到端闭环实测：对话教习惯 → 聊天轻提示 → 下一轮真用上且可见 L1 折叠标 → 撤销后同信号不复学 → 删除 `learning.sqlite` 重启无损重建 → `QuotaWaits` 暂停 → 纯 Token 预算耗尽停学 → 外部 Embedding 不可达时自动降级 FTS5；
   - 桌面端与移动端全部新页面截图人工检视（无工程黑话、无哈希/英文/长路径泄漏到默认层）。
   - **合并后清理**：删除旧 worktree `cocogem-pr1..5` 与 `cocogem-pr6-rsi`。

### 6.2 第 3 期（独立 PR：`state.sqlite` 防爆库专项，已在 `feat/state-events-cold-archive` 实现）

- 将 **30 天**前严格终态（`succeeded` / `failed` / `canceled`）run 的细粒度工具过程流 `events` 按月归档到只读冷库 `$COCOGEM_DATA_DIR/archives/runs-YYYY-MM.sqlite`（`journal_mode=DELETE`、`synchronous=FULL`、`auto_vacuum=INCREMENTAL`），保留天数可通过 `COCOGEM_EVENTS_ARCHIVE_DAYS` 配置（默认 `30`，设为 `0` 关闭）；绝不归档 `interrupted` / `yielded` / `queued` / `running` / `canceling`。
- 新建 `state.sqlite` 默认启用 `PRAGMA auto_vacuum = INCREMENTAL`；历史 `auto_vacuum=0` 老库在空闲无活跃 Run 维护窗口自动升级并执行 `VACUUM`；日常归档后执行 `PRAGMA incremental_vacuum` 回收磁盘空间。
- 全部 5 条 `events` 读取路径（`EventPage`、`Events`、`EventsByType`、`Cursor`、`SkillReadEvents`）透明回落只读冷库，冷库缺失或损坏时 fail-open 不影响正文读取；永久删除会话/项目时级联清除对应冷库记录并移除空月库。
- 严格遵守 `TTL=0` 不变量：绝不删除任何用户对话正文 `messages`、`message_chunks`、`artifacts`、`sources` 与用量汇总 `attempts`（不升级 `state.sqlite` `learning_version`，保持 `"4"`）。

### 6.3 第 4 期（远期观察 2–4 周后按需立项）

仅在真实日常使用证明「习惯外挂层」确实覆盖不了某些深层问题时才启动：

- 模型重写内置技能正文与触发描述（权限与工具清单仍保持锁定）；
- 基于真实历史任务自动沉淀回放集，引入独立评委模型做对比验证；
- 按版本灰度观测、自动转正或一键退回；
- 流程级 / 新建或删除技能等大改动，使用单张极简人话确认卡请用户拍板。
