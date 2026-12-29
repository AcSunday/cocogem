export const TRANSLATIONS = {
  zh: {
    'meta.home.title': 'Cocogem — 把问题交给一个团队',
    'meta.home.desc': '让 Claude Code、Codex、Antigravity、Pi 和 OpenCode 在同一个本地工作空间里讨论、研究、开发与复核。',
    'meta.docs.title': '文档 — Cocogem',
    'meta.docs.desc': 'Cocogem 使用说明、产品参考、安全边界与贡献指南。',

    'nav.features': '核心能力',
    'nav.studio': '猫猫研发室',
    'nav.clis': 'CLI 接入',
    'nav.architecture': '架构',
    'nav.quickstart': '下载安装',
    'nav.docs': '文档',

    'a11y.lang': '切换语言',
    'a11y.theme': '切换深浅色主题',
    'a11y.menu': '打开导航菜单',
    'a11y.docsMenu': '打开文档目录',

    'hero.pill': '开源 · 本地优先 · 多 Agent 协作工作空间',
    'hero.title.line1': '把问题交给',
    'hero.title.accent': '一个团队',
    'hero.subtitle': '让 Claude Code、Codex、Antigravity、Pi 和 OpenCode 在同一个本地工作空间里分工、接力、复核与交付。直接复用你已有的 CLI 与模型凭据，无需额外密钥或重新登录。',
    'hero.cta.download': '下载 macOS 版 (.dmg)',
    'hero.cta.start': '安装指南',
    'hero.cta.docs': '阅读文档',
    'hero.cta.github': '查看 GitHub',

    'showcase.tab.dark': '深色工作台',
    'showcase.tab.light': '浅色工作台',
    'showcase.tab.tasks': '任务清单',
    'showcase.tab.studio': '像素猫猫研发室',
    'showcase.tab.mobile': '移动端视图',
    'showcase.caption': '界面截图使用合成资料演示交互流程，不代表真实模型的研究或交付质量。',

    'stats.clis.label': '本机 Agent CLI',
    'stats.cats.label': '内置像素猫猫形象',
    'stats.skills.label': '内置共享技能',
    'stats.license.label': '本地优先开源许可',

    'why.eyebrow': '为什么做 Cocogem',
    'why.title': '别再亲自当终端之间的“搬运工”',
    'why.subtitle': '你可能已经在用好几个顺手的 AI CLI，但复杂任务往往把时间耗在复制上下文、转述意见和人工催复核上。',
    'why.c1.title': '零额外登录，直接复用',
    'why.c1.desc': '每个成员可绑定不同的本机 CLI 与模型，直接沿用你已有的 API Key、服务地址、供应商与模型配置，本地访问密码独立保护网页入口。',
    'why.c2.title': '角色分工与独立复核',
    'why.c2.desc': '用 @ 或自然语言发起任务，协调者按需派发、交接或拆出持久子任务；复核与 QA 不能由作者本人承担，杜绝自审自过。',
    'why.c3.title': '过程、来源与产物留痕',
    'why.c3.desc': '对话、捕获来源、版本化报告和交付文件统一沉淀在本地工作空间，支持跨会话、跨重启断点恢复与人工验收。',

    'features.eyebrow': '核心能力',
    'features.title': '从讨论到交付的完整协作闭环',
    'features.subtitle': '点击标签切换查看五大核心子系统。',
    'features.tab.collab': '动态协作与收敛',
    'features.tab.sandbox': '仓库与交付',
    'features.tab.memory': '越用越好 · 记忆',
    'features.tab.research': '研究与交付',
    'features.tab.skills': '技能与预算',

    'feat.collab.title': '打开任务清单，先看需要你决定的事',
    'feat.collab.desc': '一个目标占一行，汇总子任务与待决定事项。在洞察中查看人工介入、自主完成、耗时与返工。',
    'feat.collab.li1': '需要你决定的事排在待验收成果前，组内按优先级排序',
    'feat.collab.li2': 'QA 只为有证据的问题留下短评，修复与复测更新原记录',
    'feat.collab.li3': '直接打开 PR 编号或报告版本，任务与会话完成后从通知返回',
    'feat.collab.f1.tag': 'ROUTE',
    'feat.collab.f1.text': '说出目标，或用 @ 指定成员',
    'feat.collab.f2.tag': 'HANDOFF',
    'feat.collab.f2.text': '成员并行处理，子任务结果回到主任务',
    'feat.collab.f3.tag': 'VERDICT',
    'feat.collab.f3.text': '非作者独立复核，阻塞项必须附带位置与可复现证据',
    'feat.collab.f4.tag': 'RECHECK',
    'feat.collab.f4.text': '复测聚焦原问题和新回归',

    'feat.sandbox.title': '父目录下的多个服务，各自交付',
    'feat.sandbox.desc': '工作空间可以是研究资料与多个项目的父目录。需要改代码时，成员先定位文件所属仓库，再在独立工作树中修改。',
    'feat.sandbox.li1': '每个仓库独立开发、复核和提 PR。定期巡检遗留工作树，保留仍在使用或归属不明的内容',
    'feat.sandbox.li2': '按仓库和目标分支分别授权提 PR、验收与合并，默认关闭',
    'feat.sandbox.li3': '低风险 GitHub PR 通过独立复核和分支保护检查后可自动合并。跨仓库还须按顺序联测新旧版本',
    'feat.sandbox.f1.tag': 'LOCATE',
    'feat.sandbox.f1.text': '先只读定位，调研不建工作树',
    'feat.sandbox.f2.tag': 'ISOLATE',
    'feat.sandbox.f2.text': '同仓共享候选，多仓拆为独立子任务',
    'feat.sandbox.f3.tag': 'VERIFY',
    'feat.sandbox.f3.text': '改动后重新核验证据和远端版本',
    'feat.sandbox.f4.tag': 'OS WALL',
    'feat.sandbox.f4.text': 'macOS Seatbelt / Linux bwrap。共享原生沙箱限制本机端口',

    'feat.memory.title': '个性化全局习惯与长期记忆',
    'feat.memory.desc': '记忆保存在本地 Markdown 文件中，检索索引可重建。在「洞察 → 设置 → 学习」关闭自动学习后，你仍可明确要求记住新内容。',
    'feat.memory.li1': '习惯与事实落在本地 Markdown YAML frontmatter（写入前自动密钥脱敏），独立 learning.sqlite 纯 Go 零 CGO 提供 FTS5 trigram 混合检索',
    'feat.memory.li2': '个人习惯作为技能外挂层按需注入，绝不改写官方 SKILL.md；支持可选外部 /v1/embeddings 向量增强并 fail-open 降级',
    'feat.memory.li3': '在「洞察 → 越用越好」查看来源对话和使用次数，随时停用或重新启用一条记忆',
    'feat.memory.f1.tag': 'TRUTH',
    'feat.memory.f1.text': 'habits/ 与 memories/ Markdown 真相源，原子写入且脱敏',
    'feat.memory.f2.tag': 'INDEX',
    'feat.memory.f2.text': '零 CGO SQLite FTS5 中文 trigram + 可选 RRF 向量混合检索',
    'feat.memory.f3.tag': 'OVERLAY',
    'feat.memory.f3.text': '习惯外挂注入，不污染官方内置技能正文',
    'feat.memory.f4.tag': 'HONEST',
    'feat.memory.f4.text': '聊天 L1 轻回执与可回源撤销，默认不设硬性学习预算上限',

    'feat.research.title': '研究分析、来源留痕与版本化交付',
    'feat.research.desc': '比较论文、复现实验、整理报告时，可从任务清单打开对应版本，回看结论、来源和局限。',
    'feat.research.li1': '捕获一手来源并对 CSV 执行确定性 analyze_csv 统计与 SVG 图表生成',
    'feat.research.li2': '独立质疑角色核查原始依据与论证漏洞，区分已验证事实与未决分歧',
    'feat.research.li3': '可单独开启内部研究报告的自动验收，需独立成员核对原文与该版报告',
    'feat.research.f1.tag': 'SOURCE',
    'feat.research.f1.text': '抓取网页与文件来源并持久化，随时回查引用出处',
    'feat.research.f2.tag': 'CSV',
    'feat.research.f2.text': '确定性统计计算与 SVG 图表生成，减少模型口算误差',
    'feat.research.f3.tag': 'CRITIC',
    'feat.research.f3.text': '独立成员质疑论证缺口与反例，输出带证据结论',
    'feat.research.f4.tag': 'ARCHIVE',
    'feat.research.f4.text': '保留报告版本、验收记录与可下载文件',

    'feat.skills.title': '共享技能包、协作预算与持久恢复',
    'feat.skills.desc': '16 款内置技能按需加载。简单工作直接做，复杂目标可先查工作方法指南。',
    'feat.skills.li1': '核对原文与交付版本，从返工和复查中改进，用简短的话说明需要你做的决定',
    'feat.skills.li2': '在「洞察 → 设置 → 协作」调整返工、交接、并行分支等 7 项默认预算。运行中的任务可在任务详情里单独调额',
    'feat.skills.li3': '遇到 CLI 额度等待或进程重启时保留已完成步骤，支持自动恢复与 30 天运行事件冷归档瘦身',
    'feat.skills.f1.tag': 'SKILLS',
    'feat.skills.f1.text': '16 款内置技能及只读项目和用户技能',
    'feat.skills.f2.tag': 'BUDGET',
    'feat.skills.f2.text': '每根任务独立账本，子任务与重试共享，撞限弹窗可调',
    'feat.skills.f3.tag': 'RESUME',
    'feat.skills.f3.text': '检查点持久化、失败单步重试与额度等待无损续跑',
    'feat.skills.f4.tag': 'ARCHIVE',
    'feat.skills.f4.text': '空闲时定期冷归档历史运行事件，保持本地库轻量快速',

    'studio.eyebrow': '像素猫猫研发室',
    'studio.title': '看得见的猫猫团队与工位协作',
    'studio.subtitle': '10 款像素猫猫形象与成员实时联动。窗外随主题切换昼夜，打开成员状态卡时，工位保持原位。',
    'studio.pill1': '10 款互斥像素猫猫形象',
    'studio.pill2': 'A2A 接力流向实时可见',
    'studio.pill3': '门禁权限原地审批',
    'studio.pill4': '交付宝石展柜与快捷派活',
    'studio.extraLabel': '更多内置像素猫猫形象（可自由创建或替换成员）',

    'cat.ragdoll.name': '煤球',
    'cat.ragdoll.role': '负责深度调研、架构设计与高难度方案规划，理清约束、证据与取舍；局部明确的小改动不必介入。',
    'cat.maine.name': '缅因猫',
    'cat.maine.role': '负责白盒审查、白盒测试与独立质疑：紧盯 diff、逻辑边界与并发安全，核查研究论据与反例。',
    'cat.orange.name': '橘猫',
    'cat.orange.role': '默认协调者：负责任务拆解、按需编排成员与控制协作车道，并在交付时汇总证据与未决分歧。',
    'cat.tuxedo.name': '奶牛猫',
    'cat.tuxedo.role': '专职软件工程开发：按规划编写与修改代码、排查修复缺陷、补充自动化测试并完成本地构建自测。',
    'cat.calico.name': '三花猫',
    'cat.calico.role': '负责黑盒功能测试、端到端测试与视觉证据验收，从真实用户入口核验主流程与 UI 细节。',
    'cat.siamese.name': '暹罗猫',
    'cat.siamese.tag': '重点色',
    'cat.tabby.name': '狸花猫',
    'cat.tabby.tag': '经典虎斑',
    'cat.british.name': '英短蓝猫',
    'cat.british.tag': '圆脸蓝灰',
    'cat.silver.name': '银渐层',
    'cat.silver.tag': '银白翡翠眼',
    'cat.black.name': '玄猫',
    'cat.black.tag': '金瞳黑猫',

    'clis.eyebrow': '本机 CLI 接入',
    'clis.title': '兼容 5 款主流本地 Agent CLI',
    'clis.subtitle': '全部通过受限 MCP 与原生执行前边界接入，直接复用你电脑上已经登录或配置好的环境。',
    'cli.claude.desc': '双向 stream-json 审批、受限 MCP，原生工具按次落实执行边界。',
    'cli.codex.desc': '在已验证的 macOS 版本使用 app-server 与窄权限配置；项目外操作由受限宿主工具承接。',
    'cli.agy.desc': 'stream-json、PreToolUse/PostToolUse hooks、受限 MCP 与按次沙箱原生执行。',
    'cli.pi.desc': 'RPC 协议、私有工具扩展和受限 MCP，在原生效果发生前完成审批。',
    'cli.opencode.desc': '独立 v2 服务与私有执行前插件，支持实时正文、受限 MCP 与模型思考变体。',
    'clis.footnote': '在「洞察 → 设置 → 服务」查看本机 CLI。点击名称可查看版本和协议诊断，也可在「验证连接」中测试指定模型。',

    'arch.eyebrow': '架构与安全边界',
    'arch.title': '轻量本地架构，清晰的权限边界',
    'arch.subtitle': '后端采用 Go 标准库 HTTP 与 SQLite，前端采用 React + TypeScript + Vite，无需外部云托管服务。',
    'arch.l1.title': '你的目标与问题',
    'arch.l1.desc': '通过 @ 点名或自然语言描述需求，附带本地目录或参考文件',
    'arch.l2.title': 'Web 工作空间 · 成员路由 · 猫猫研发室',
    'arch.l2.desc': '会话、按决策和进度分组的任务清单、通知与「越用越好」',
    'arch.l3.title': 'Go 服务 · 协作内核 · 权限与受限 MCP',
    'arch.l3.desc': 'SQLite 状态库、Markdown 记忆真相源、检查点恢复与执行前审批',
    'arch.l4.title': '5 款本机 Agent CLI',
    'arch.l4.desc': 'Claude Code · Codex · Antigravity · Pi · OpenCode',
    'arch.l5.title': '共享对话 · 独立复核 · 版本化交付物',
    'arch.l5.desc': '可追溯的报告、各仓库 PR 和逐项验收结果',
    'arch.t1.title': '仅监听回环地址',
    'arch.t1.desc': '默认只绑定 127.0.0.1，面向本地单用户，不对外网暴露服务。',
    'arch.t2.title': '数据保存在本机',
    'arch.t2.desc': '状态、附件、记忆与日志均存于 COCOGEM_DATA_DIR；仅模型/搜索请求发往对应服务。',
    'arch.t3.title': '独立 Web 访问密码',
    'arch.t3.desc': '首次使用设置 12–128 位本地密码，与各 CLI 自身凭据完全独立。',
    'arch.t4.title': 'OS 沙箱失败关闭',
    'arch.t4.desc': 'macOS Seatbelt / Linux bwrap 异常或未验证时直接拦截，不静默降级放行。',

    'qs.eyebrow': '下载与安装',
    'qs.title': '几分钟内下载并上手',
    'qs.subtitle': '直接下载最新版 macOS 桌面应用开箱即用；如需网页部署或源码运行，请参阅在线文档。',
    'qs.desktop.download': '下载最新版 DMG（Apple Silicon）',
    'qs.desktop.releases': '查看 GitHub 最新 Release',
    'qs.desktop.note': '直链 GitHub Releases 最新版本，支持 macOS 14+（Apple Silicon）并内置 Minisign 验签自动更新；无需 Go 或 Node.js，仅需本机已安装至少一个 Agent CLI。',
    'qs.desktop.cmdLabel': '首次打开（免费 ad-hoc 签名解除隔离，仅需一次）',
    'qs.copy': '复制',
    'qs.copied': '已复制',
    'qs.prereq': '运行要求：macOS 14+（Apple Silicon），以及至少一个已安装并登录的本机 Agent CLI（Claude Code / Codex / Antigravity / Pi / OpenCode）。',
    'qs.s1.title': '设置本地访问密码',
    'qs.s1.desc': '首次打开时选择界面语言，设置并确认 12–128 个字符的密码，用于解锁本地工作空间。',
    'qs.s2.title': '直接描述你的目标',
    'qs.s2.desc': '直接输入或点选场景填入草稿。确认发送第一条消息后，自动创建「未命名项目」与会话，并复用已配置的 CLI。',
    'qs.s3.title': '选择资料或项目目录',
    'qs.s3.desc': '研究可不选目录。开发可选择多个项目的父目录，改代码前再定位仓库。',
    'qs.s4.title': '先看需要你决定的事',
    'qs.s4.desc': '从任务清单回答问题、查看复核进度。完成后，点通知打开报告或 PR。',
    'qs.webDeployNote': '需要网页部署、Linux 运行或从源码构建？查看：',
    'qs.webDeployLink': '文档 → 网页部署',
    'qs.moreDocsLink': '产品文档',

    'footer.docs': '在线文档',
    'footer.webDeploy': '网页部署',
    'footer.security': '安全边界',
    'footer.contributing': '参与贡献',
    'footer.issues': '反馈问题',
    'footer.license': 'MIT 许可',

    'docs.nav.docs': '文档目录',
    'docs.nav.overview': '项目概览',
    'docs.nav.webDeploy': '网页部署',
    'docs.nav.product': '产品文档（中文）',
    'docs.nav.security': '安全边界',
    'docs.nav.contributing': '参与贡献',
    'docs.search.placeholder': '筛选本页小节…',
    'docs.source': '在 GitHub 查看原文',
    'docs.toc': '本页目录',
    'docs.toggleSidebar': '文档菜单',
    'docs.loading': '正在加载文档…',
    'docs.error': '加载文档失败，请刷新重试或前往 GitHub 查看原文。',
    'docs.productNotice': '完整产品参考文档（docs/product.md）目前以简体中文维护。',
  },

  en: {
    'meta.home.title': 'Cocogem — Give your task a team',
    'meta.home.desc': 'Let Claude Code, Codex, Antigravity, Pi, and OpenCode discuss, research, develop, and review in one local workspace.',
    'meta.docs.title': 'Docs — Cocogem',
    'meta.docs.desc': 'Documentation, product reference, security boundaries, and contributing guide for Cocogem.',

    'nav.features': 'Features',
    'nav.studio': 'Cat Studio',
    'nav.clis': 'CLIs',
    'nav.architecture': 'Architecture',
    'nav.quickstart': 'Download',
    'nav.docs': 'Docs',

    'a11y.lang': 'Switch language',
    'a11y.theme': 'Toggle color theme',
    'a11y.menu': 'Open navigation menu',
    'a11y.docsMenu': 'Toggle documentation sidebar',

    'hero.pill': 'Open Source · Local-First · Multi-Agent Workspace',
    'hero.title.line1': 'Give your task',
    'hero.title.accent': 'a team.',
    'hero.subtitle': 'Let Claude Code, Codex, Antigravity, Pi, and OpenCode divide work, hand off tasks, review each other, and deliver in one local workspace. Reuse your existing CLI credentials with no extra Cocogem key or login.',
    'hero.cta.download': 'Download for macOS (.dmg)',
    'hero.cta.start': 'Install Guide',
    'hero.cta.docs': 'Read Docs',
    'hero.cta.github': 'View on GitHub',

    'showcase.tab.dark': 'Workspace Dark',
    'showcase.tab.light': 'Workspace Light',
    'showcase.tab.tasks': 'Task list',
    'showcase.tab.studio': 'Pixel Cat Studio',
    'showcase.tab.mobile': 'Mobile View',
    'showcase.caption': 'These screenshots use synthetic data to demonstrate the interface. They do not establish real model research or deliverable quality.',

    'stats.clis.label': 'Local Agent CLIs',
    'stats.cats.label': 'Pixel Cat Personas',
    'stats.skills.label': 'Built-in Shared Skills',
    'stats.license.label': 'Local-First MIT License',

    'why.eyebrow': 'Why Cocogem',
    'why.title': 'Stop being the router between terminals',
    'why.subtitle': 'You already rely on several great AI CLIs, yet complex work still burns time copying context, relaying opinions, and chasing reviews.',
    'why.c1.title': 'Reuse existing CLIs & keys',
    'why.c1.desc': 'Bind each member to a different local CLI and model, reusing your existing API keys, endpoints, providers, and settings behind an independent local web password.',
    'why.c2.title': 'Role split & independent review',
    'why.c2.desc': 'Address members with @ or natural language, or let the coordinator delegate durable child tasks. Reviewers and QA can never be the author.',
    'why.c3.title': 'Durable history & deliverables',
    'why.c3.desc': 'Conversations, captured sources, versioned reports, and delivered files stay local for inspection, restart recovery, and explicit human acceptance.',

    'features.eyebrow': 'Capabilities',
    'features.title': 'From discussion to verified delivery',
    'features.subtitle': 'Select a tab to explore the five core subsystems.',
    'features.tab.collab': 'Dynamic Collaboration',
    'features.tab.sandbox': 'Repositories & delivery',
    'features.tab.memory': 'Memory & Habits',
    'features.tab.research': 'Research & Reports',
    'features.tab.skills': 'Skills & Budgets',

    'feat.collab.title': 'See what needs your decision first',
    'feat.collab.desc': 'One row per goal brings together subtasks and decisions. Insights shows human intervention, autonomous completion, delivery time and rework.',
    'feat.collab.li1': 'Decisions come first, then work ready for review. Priority orders each group.',
    'feat.collab.li2': 'QA records a short note for a verified issue and updates it through fixes and retests.',
    'feat.collab.li3': 'Open a PR number or a report version directly. Notifications link back to finished tasks and conversations.',
    'feat.collab.f1.tag': 'ROUTE',
    'feat.collab.f1.text': 'Describe the goal or use @ to pick a member',
    'feat.collab.f2.tag': 'HANDOFF',
    'feat.collab.f2.text': 'Members work in parallel and return results to the parent task',
    'feat.collab.f3.tag': 'VERDICT',
    'feat.collab.f3.text': 'Non-author review backed by exact locations and evidence',
    'feat.collab.f4.tag': 'RECHECK',
    'feat.collab.f4.text': 'Retests focus on earlier issues and new regressions',

    'feat.sandbox.title': 'Separate delivery for services in one folder',
    'feat.sandbox.desc': 'A workspace can hold research files and several projects. When an edit is needed, members locate the repository that owns the file and use an isolated worktree.',
    'feat.sandbox.li1': 'Each repository gets its own worktree, review and PR. Regular cleanup preserves active or uncertain work.',
    'feat.sandbox.li2': 'Authorize PR creation, acceptance and merging separately for each repository and branch. All are off by default.',
    'feat.sandbox.li3': 'Low-risk GitHub PRs can merge after independent review and protected branch checks. Multi-repository rollouts also require integration checks at each stage.',
    'feat.sandbox.f1.tag': 'LOCATE',
    'feat.sandbox.f1.text': 'Discover read-only. Research needs no worktree.',
    'feat.sandbox.f2.tag': 'ISOLATE',
    'feat.sandbox.f2.text': 'Share a candidate within a repo, split work across repos',
    'feat.sandbox.f3.tag': 'VERIFY',
    'feat.sandbox.f3.text': 'Recheck evidence and remote versions after changes',
    'feat.sandbox.f4.tag': 'OS WALL',
    'feat.sandbox.f4.text': 'macOS Seatbelt / Linux bwrap. The shared native sandbox restricts local ports.',

    'feat.memory.title': 'Personalized habits & long-term memory',
    'feat.memory.desc': 'Memories live in local Markdown files with a rebuildable search index. Turn off automatic learning in Insights → Settings → Learning to keep only explicit requests for new memories.',
    'feat.memory.li1': 'Truth lives in local Markdown frontmatter (secret-redacted before write); learning.sqlite powers FTS5 trigram search and rebuilds losslessly',
    'feat.memory.li2': 'Personal habits inject as non-destructive overlays without modifying official SKILL.md files; optional /v1/embeddings hybrid search fails open',
    'feat.memory.li3': 'Open Insights → Learning to see sources and usage counts, or to disable and re-enable a memory',
    'feat.memory.f1.tag': 'TRUTH',
    'feat.memory.f1.text': 'Atomic, secret-redacted Markdown files under habits/ & memories/',
    'feat.memory.f2.tag': 'INDEX',
    'feat.memory.f2.text': 'Zero-CGO SQLite FTS5 trigram + optional hybrid vector RRF',
    'feat.memory.f3.tag': 'OVERLAY',
    'feat.memory.f3.text': 'Habits layer on top of skills without mutating official bundles',
    'feat.memory.f4.tag': 'HONEST',
    'feat.memory.f4.text': 'Light L1 citations & undo; unlimited learning budget by default',

    'feat.research.title': 'Research, data analysis & versioned deliverables',
    'feat.research.desc': 'Compare papers, repeat experiments and open a versioned report from the task list to inspect findings, sources and limitations.',
    'feat.research.li1': 'Capture primary sources and run deterministic analyze_csv statistics and SVG chart generation',
    'feat.research.li2': 'Independent critic challenges claims against source evidence and preserves open disagreements',
    'feat.research.li3': 'Opt in to automatic acceptance for internal reports after an independent member checks the sources and that version.',
    'feat.research.f1.tag': 'SOURCE',
    'feat.research.f1.text': 'Captured web and file sources preserved for citation audits',
    'feat.research.f2.tag': 'CSV',
    'feat.research.f2.text': 'Deterministic stats and SVG charts for captured tabular data',
    'feat.research.f3.tag': 'CRITIC',
    'feat.research.f3.text': 'Independent critique surfaces gaps and counter-evidence',
    'feat.research.f4.tag': 'ARCHIVE',
    'feat.research.f4.text': 'Keep report versions, acceptance receipts and downloadable files',

    'feat.skills.title': 'Shared skills, live budgets & durable recovery',
    'feat.skills.desc': 'Load 16 built-in skills on demand. For complex tasks, the method guide helps members choose what to do next.',
    'feat.skills.li1': 'Members check sources and versions, learn from rework and explain decisions in plain language.',
    'feat.skills.li2': 'Set seven default limits for rework, handoffs, parallel branches and more in Insights → Settings → Collaboration. Adjust a running task in its details.',
    'feat.skills.li3': 'Checkpoints, quota-wait replacement, failed-step retries, and 30-day idle cold archiving keep long runs resilient and lean',
    'feat.skills.f1.tag': 'SKILLS',
    'feat.skills.f1.text': '16 built-in skills plus read-only project and user skills',
    'feat.skills.f2.tag': 'BUDGET',
    'feat.skills.f2.text': 'Per-root ledger shared by child tasks and adjustable live',
    'feat.skills.f3.tag': 'RESUME',
    'feat.skills.f3.text': 'Checkpoint recovery, step retry, and quota-wait continuity',
    'feat.skills.f4.tag': 'ARCHIVE',
    'feat.skills.f4.text': 'Idle monthly cold archiving keeps local SQLite fast and compact',

    'studio.eyebrow': 'Pixel Cat R&D Studio',
    'studio.title': 'Watch your AI squad collaborate live',
    'studio.subtitle': 'Meet the team through 10 distinct pixel cats. The view outside follows your theme, and the floating crew card keeps the room in place.',
    'studio.pill1': '10 unique pixel cat personas',
    'studio.pill2': 'Live A2A relay flow',
    'studio.pill3': 'Inline gatekeeper approvals',
    'studio.pill4': 'Deliverable gem shelf & quick dispatch',
    'studio.extraLabel': '5 more built-in pixel cat personas for custom members',

    'cat.ragdoll.name': 'Meiqiu',
    'cat.ragdoll.role': 'Deep research, architecture design, and hard planning — clarifies constraints, evidence, and tradeoffs without jumping into trivial edits.',
    'cat.maine.name': 'Maine Coon',
    'cat.maine.role': 'White-box review, testing, and independent critique — inspects diffs, edge cases, concurrency safety, and source evidence.',
    'cat.orange.name': 'Orange Tabby',
    'cat.orange.role': 'Default coordinator — decomposes goals, picks collaboration lanes, tracks progress, and synthesizes evidence and open disagreements.',
    'cat.tuxedo.name': 'Tuxedo',
    'cat.tuxedo.role': 'Dedicated software engineering — writes and refactors code, fixes bugs, adds automated tests, and runs local builds.',
    'cat.calico.name': 'Calico',
    'cat.calico.role': 'Black-box QA, end-to-end testing, and visual verification — validates user journeys, edge states, and UI screenshots.',
    'cat.siamese.name': 'Siamese',
    'cat.siamese.tag': 'Seal-point',
    'cat.tabby.name': 'Dragon Li',
    'cat.tabby.tag': 'Wild tabby',
    'cat.british.name': 'British Blue',
    'cat.british.tag': 'Plush blue',
    'cat.silver.name': 'Silver Shaded',
    'cat.silver.tag': 'Emerald eye',
    'cat.black.name': 'Black Cat',
    'cat.black.tag': 'Golden eye',

    'clis.eyebrow': 'Local CLI Integrations',
    'clis.title': 'Works with 5 local agent CLIs',
    'clis.subtitle': 'Integrated through scoped MCP and pre-execution approval boundaries while reusing your existing local setup.',
    'cli.claude.desc': 'Bidirectional stream-json approvals, scoped MCP, and per-operation execution boundaries for native tools.',
    'cli.codex.desc': 'On verified macOS versions, app-server with narrow project/task permissions; outside ops route through scoped host tools.',
    'cli.agy.desc': 'stream-json with PreToolUse/PostToolUse hooks, scoped MCP, and per-call sandboxed native execution.',
    'cli.pi.desc': 'RPC protocol with a private tool extension and scoped MCP enforcing approvals before native effects.',
    'cli.opencode.desc': 'Private v2 server with a pre-execution plugin, live text deltas, scoped MCP, and model thinking variants.',
    'clis.footnote': 'Open Insights → Settings → Service. Select a local CLI to see its version and protocol details, or use Verify connection to test a specific model.',

    'arch.eyebrow': 'Architecture & Security',
    'arch.title': 'Lightweight local stack, clear boundaries',
    'arch.subtitle': 'Go standard library HTTP + SQLite on the backend; React, TypeScript, and Vite on the frontend. No hosted control plane required.',
    'arch.l1.title': 'Your Goal or Task',
    'arch.l1.desc': 'Describe work with @ mentions or natural language, plus optional directories or files',
    'arch.l2.title': 'Web Workspace · Routing · Cat Studio',
    'arch.l2.desc': 'Conversations, tasks grouped by decision and progress, notifications and learning',
    'arch.l3.title': 'Go Service · Kernel · Permissions & Scoped MCP',
    'arch.l3.desc': 'SQLite state, Markdown memory truth store, checkpoint recovery, and pre-effect approvals',
    'arch.l4.title': '5 Local Agent CLIs',
    'arch.l4.desc': 'Claude Code · Codex · Antigravity · Pi · OpenCode',
    'arch.l5.title': 'Shared Threads · Independent Review · Deliverables',
    'arch.l5.desc': 'Traceable reports, per-repository PRs and acceptance receipts',
    'arch.t1.title': 'Loopback-only server',
    'arch.t1.desc': 'Listens strictly on 127.0.0.1 for a single local user without exposing ports externally.',
    'arch.t2.title': 'Local-first storage',
    'arch.t2.desc': 'State, memories, and artifacts stay under COCOGEM_DATA_DIR; only prompts/queries reach model and search providers.',
    'arch.t3.title': 'Separate Web password',
    'arch.t3.desc': '12–128 char local password unlocks the UI independently of your CLI credentials.',
    'arch.t4.title': 'Fail-closed OS sandbox',
    'arch.t4.desc': 'Unverified or broken macOS Seatbelt / Linux bwrap setups block execution instead of silently widening access.',

    'qs.eyebrow': 'Download & Install',
    'qs.title': 'Download and start in minutes',
    'qs.subtitle': 'Download the latest macOS desktop app to start right away; see Docs for web deployment and source builds.',
    'qs.desktop.download': 'Download Latest DMG (Apple Silicon)',
    'qs.desktop.releases': 'View Latest GitHub Release',
    'qs.desktop.note': 'Points directly to the latest GitHub Release for macOS 14+ (Apple Silicon) with Minisign-verified auto-updates; no Go or Node.js required — only at least one installed local agent CLI.',
    'qs.desktop.cmdLabel': 'First launch (free ad-hoc signing quarantine fix, run once)',
    'qs.copy': 'Copy',
    'qs.copied': 'Copied',
    'qs.prereq': 'Requirements: macOS 14+ (Apple Silicon) and at least one installed, signed-in local agent CLI (Claude Code, Codex, Antigravity, Pi, or OpenCode).',
    'qs.s1.title': 'Set a local password',
    'qs.s1.desc': 'On your first visit, choose a language and confirm a password of 12–128 characters to unlock your local workspace.',
    'qs.s2.title': 'Describe your goal',
    'qs.s2.desc': 'Type a prompt or choose a starter to fill your draft. Sending the first message creates an unnamed project and thread using your configured CLIs.',
    'qs.s3.title': 'Choose a folder for files or projects',
    'qs.s3.desc': 'Research can start without a folder. For development, choose a parent folder and let the team locate each repository before editing.',
    'qs.s4.title': 'Check what needs your decision',
    'qs.s4.desc': 'Answer questions and follow reviews in Tasks. Open the finished report or PR from a notification.',
    'qs.webDeployNote': 'Need web deployment, Linux, or source builds? See: ',
    'qs.webDeployLink': 'Docs → Web Deployment',
    'qs.moreDocsLink': 'Product Guide',

    'footer.docs': 'Docs',
    'footer.webDeploy': 'Web Deployment',
    'footer.security': 'Security',
    'footer.contributing': 'Contributing',
    'footer.issues': 'Issues',
    'footer.license': 'MIT License',

    'docs.nav.docs': 'Documentation',
    'docs.nav.overview': 'Overview',
    'docs.nav.webDeploy': 'Web Deployment',
    'docs.nav.product': 'Product Guide (Chinese)',
    'docs.nav.security': 'Security',
    'docs.nav.contributing': 'Contributing',
    'docs.search.placeholder': 'Filter headings…',
    'docs.source': 'View source on GitHub',
    'docs.toc': 'On this page',
    'docs.toggleSidebar': 'Docs menu',
    'docs.loading': 'Loading documentation…',
    'docs.error': 'Failed to load document. Refresh to retry or view the source on GitHub.',
    'docs.productNotice': 'The full Product Reference (docs/product.md) is currently maintained in Simplified Chinese.',
  },
};

export function getCurrentLang() {
  const attr = document.documentElement.getAttribute('data-lang');
  return attr === 'en' ? 'en' : 'zh';
}

export function getCurrentTheme() {
  const attr = document.documentElement.getAttribute('data-theme');
  return attr === 'light' ? 'light' : 'dark';
}

export function t(key, lang = getCurrentLang()) {
  return TRANSLATIONS[lang]?.[key] ?? TRANSLATIONS.zh[key] ?? key;
}

export function applyTranslations(lang) {
  const safeLang = lang === 'en' ? 'en' : 'zh';
  document.documentElement.setAttribute('data-lang', safeLang);
  document.documentElement.setAttribute('lang', safeLang === 'zh' ? 'zh-CN' : 'en');
  try {
    localStorage.setItem('cocogem-site-lang', safeLang);
  } catch {
    // Ignore storage failures in restricted browsing modes.
  }

  for (const el of document.querySelectorAll('[data-i18n]')) {
    const key = el.getAttribute('data-i18n');
    if (key) el.textContent = t(key, safeLang);
  }
  for (const el of document.querySelectorAll('[data-i18n-html]')) {
    const key = el.getAttribute('data-i18n-html');
    if (key) el.innerHTML = t(key, safeLang);
  }
  for (const el of document.querySelectorAll('[data-i18n-aria-label]')) {
    const key = el.getAttribute('data-i18n-aria-label');
    if (key) el.setAttribute('aria-label', t(key, safeLang));
  }
  for (const el of document.querySelectorAll('[data-i18n-placeholder]')) {
    const key = el.getAttribute('data-i18n-placeholder');
    if (key) el.setAttribute('placeholder', t(key, safeLang));
  }
  for (const el of document.querySelectorAll('[data-i18n-screenshot]')) {
    const file = el.getAttribute('data-i18n-screenshot');
    if (file) el.setAttribute('src', `assets/screenshots/${safeLang}/${file}`);
  }

  const page = document.body?.getAttribute('data-page') || 'home';
  document.title = t(`meta.${page}.title`, safeLang);
  const desc = document.querySelector('meta[name="description"]');
  if (desc) desc.setAttribute('content', t(`meta.${page}.desc`, safeLang));

  const langBtn = document.getElementById('lang-toggle');
  if (langBtn) {
    langBtn.textContent = safeLang === 'zh' ? 'EN' : '中文';
  }
}

export function setTheme(theme, { persist = true } = {}) {
  const safeTheme = theme === 'light' ? 'light' : 'dark';
  document.documentElement.setAttribute('data-theme', safeTheme);
  if (persist) {
    try {
      localStorage.setItem('cocogem-site-theme-v2', safeTheme);
    } catch {
      // Ignore storage failures.
    }
  }
  const icon = document.getElementById('theme-icon');
  if (icon) {
    icon.innerHTML =
      safeTheme === 'dark'
        ? '<circle cx="12" cy="12" r="4"></circle><path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M6.34 17.66l-1.41 1.41M19.07 4.93l-1.41 1.41"></path>'
        : '<path d="M21 12.79A9 9 0 1 1 11.21 3 7 7 0 0 0 21 12.79z"></path>';
  }
}
