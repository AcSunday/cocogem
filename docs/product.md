# Cocogem 产品文档

本文是当前产品行为、实现边界和验收标准的统一说明。功能以仓库代码为依据；自动化、安装版 CLI 协议检查与真实供应商验证分别判断，不把历史测试记录视为当前环境的保证。快速上手见 [README](../README.md)。

[项目协作内核重构设计](archive/redesign.md) 是已归档的历史目标架构 RFC。本文只记录当前代码已经实现的行为；领域模型、合成模型故障注入、真实 CLI/OS 探测和真实供应商任务评测分别判断，不把 RFC 目标或 fixture 通过当成实机验收。

2026-11-08 的全局权限与界面迁移历史方案见[增量合同](archive/2026-11-08-permissions-and-ui-redesign.md)，阶段实测记录见[历史验收记录](archive/2026-11-08-permissions-and-ui-acceptance.md)（已归档）。

## 定位与范围

Cocogem 是面向本地单用户的多 Agent 协作项目空间。它调用本机已可用的 Claude Code、Codex、Antigravity、Pi 或 OpenCode，让成员围绕持久目标讨论、研究、分析数据或执行受控开发，并保存任务版本、消息、来源、运行记录、验收记录和交付物。

产品以项目、任务和成果为中心：默认展示问题、成员回复及最终成果，执行过程按需展开。用户选择成员与任务目标；平台负责身份、权限交集、有限计划、来源引用、根任务预算及状态恢复，不按 CLI 品牌推定成员能力。

当前不提供多人账户、公网托管、任意扩展或跨项目自动共享。网页是唯一产品界面，但不接管用户已有的原生 CLI 交互会话。内置资料提取不提供登录网页抓取、OCR 或音视频解析：支持 UTF-8 与带 BOM 的 UTF-16 文本/源码、CSV/TSV、HTML、受限单页文本 PDF，以及 DOCX/XLSX/PPTX 原生解析；旧版 `.doc`、RTF、ODT 在本机存在 `textutil` 或 `pandoc` 时转换，否则明确拒绝，旧版 `.xls/.ppt` 明确报告未支持。已获授权的成员可尝试调用本机程序处理其他格式，实际能力取决于安装、权限和任务，不能将其当作内置解析或已验证能力。加密文档、图片文字和复杂版式不会因提取失败而被假装成已读。跨 adapter×OS 的通用原生 shell 隔离、自动集成/部署和定时 Schedule 尚未形成已验证执行闭环；显式 `full_access` 的本机原生命令不等同于已隔离或可完整审计，不按已有持久唤醒能力宣称自动 Schedule 已交付。

## 核心对象

| 对象 | 含义 |
| --- | --- |
| 工作空间 Workspace | 项目边界，包含会话、成员关联、共享技能及可选本地资料/工程目录；权限与协作预算默认值由全局统一配置 |
| 任务 Task / 任务版本 TaskRevision | 跨 Run 的工作身份，以及不可变的目标、范围、验收和允许动作版本；可先保存，首次执行时绑定主会话 |
| 成员 Agent | 可复用的全局档案，含稳定 ID、名称、handle、职责、能力、CLI、模型和执行选项；旧工具数组仅作历史兼容 |
| 空间成员 WorkspaceMember | 将全局成员加入空间，管理启用状态；不提供独立工具权限 |
| 会话 Thread | 保存参与者、协调者和有序历史，名册最多 32 人；显式 @ 或未点名交协调者确定性派发；内部任务线程默认不进侧栏 |
| 协作 Run | 一次用户提交或自动续办，冻结成员配置、技能版本、授权和执行策略；关联任务时另冻结目标版本 |
| 步骤 Step / 尝试 Attempt | 步骤保存职责与依赖；每次执行尝试保存 CLI、连接、进程、会话、上下文及恢复信息 |
| 执行 WorkspaceExecution / 会话 ExecutionSession | 候选目录、基线和租约，以及一次性执行会话的指纹、披露范围和撤销版本 |
| 操作审批 / 会话授权 / 预算 BudgetAccount | 执行前的单次或同会话共享授权及撤销版本；每个根任务与其 owned descendants 共用各自的累计预算账本 |
| 验收 CompletionRecord / 副作用 EffectRecord | 绑定任务版本和证据的逐项验收，以及受管理效果的实际/不确定结果 |
| 等待 Wakeup / 补充 Inbox / 问题 Question | 持久等待条件与代际、执行边界补充和绑定具体任务版本的问题 |
| 消息 Message | 用户输入与成员输出；长正文独立持久化，页面按需分页 |
| 来源 Source / 数据 DatasetManifest | 已捕获的原件、网页、文件、原生观察、diff、测试或分析证据及其数据集版本 |
| 产物 Artifact / 交付 Delivery | 不可覆盖的产物版本，以及成功 Run 明确交付的消息和版本引用；包含研究图表等类型 |

全局成员可用于多个空间，移除空间关系或删除空间不删除全局档案。成员使用稳定 ID，不因同名合并；历史消息、产物、任务版本和 Run 快照不随配置编辑重写。成员管理为每个档案提供图标删除入口并在删除前确认；删除会移除全局档案及所有空间关系，清理默认协调者、流程指派和相关会话名单，但历史消息、Run 快照与已完成任务记录保持可读。Run 执行成功只说明交付成立；Task 仍需当前必需验收全部满足才能完成，报告反馈不自动等同于任务验收。

## 首次使用与日常操作

1. 首次打开网页时，选择界面语言，设置并确认本地访问密码。之后输入密码即可解锁。登录页随明暗主题显示晨光或星夜。密码输错时，提示显示在输入框下方，重新输入时清除。
2. 直接输入目标。尚无工作空间时，首页读取并初始化 5 位默认成员。首次发送会创建默认「未命名项目」及会话，无需先完成成员或项目向导。已有全局成员会复用，不从旧 Run 回填任务或验收。选择附件只把文件保留在输入区草稿中，不创建会话或上传原件；首次发送时才创建会话、上传所选资料并提交执行。
3. 一个可用 CLI 时沿用该 CLI 的 provider、endpoint、模型与凭据并建立默认成员；检测到多个 CLI 时仍给出可直接使用的默认协调者和其他默认档案，成员配置保持可选。没有可用 CLI 时保留输入草稿并显示安装/连接诊断。
4. 研究目标不需要工程目录；第一次工程任务就地选择目录。首次初始化默认 `workspace_autonomous`；之后新空间沿用当前全局权限。Composer 与「洞察 → 设置 → 执行权限」同步切换两档模式，目录绑定不覆盖任务本身的只读要求。Composer 另有单轮「仅规划」开关：本轮只读证据、不改代码、不改变全局权限或授权版本。
5. 简单问答保留为普通会话；需要交付、开发验证或持续推进的目标可在原会话升级为持久 Task。也可先在任务清单保存目标，再开始执行并生成主会话。总览展示当前工作空间与协作摘要。任务页支持列表和轨道视图，可按标题、目标、项目、负责人和状态查找任务。任务板由一次读事务批量组装待批授权、未决问题、活跃/待处理子任务数与未应用候选摘要，不按任务逐条查询；进行中的子任务使父任务保持进行中，不抢跑进入待验收。阅读流式回复、来源、执行过程及最终交付物；可停止协作、补充问题或记录人工验收。

成员创建与编辑不依赖当前是否存在空间，新档案不会自动加入空间。在「洞察 → 设置 → 团队成员」中点开档案可指定默认协调者。「洞察 → 设置 → 协作」管理未来根任务预算和交付策略。默认协调者只从当前空间已启用成员中生效，不扩大成员名单和授权。已有会话和运行中的快照不被全局默认值改写。

成员模型为空或 `default` 时沿用本机 CLI 配置。`context_size` 是宿主输入的估算 token 预算，0 表示沿用 CLI 默认，显式值至少 1024 tokens；它只用于宿主限制，不改变 CLI 自身的上下文窗口。已有配置数值保留，但单位按估算 token 重新解释。`thinking_level` 为空沿用 CLI 配置，显式值按适配器校验：

| CLI | 可显式选择的 thinking 级别 |
| --- | --- |
| Claude | low、medium、high、xhigh、max |
| Codex | low、medium、high、xhigh、ultra、max |
| Antigravity | low、medium、high、xhigh、max |
| Pi | low、medium、high、xhigh、max |
| OpenCode | 从当前模型的原生 variants 动态读取；留空沿用本机或 `provider/model#variant` 配置 |

头像支持本地 PNG/JPEG 上传：最多 512 KiB、单边不超过 2048 像素，检查 MIME、尺寸和完整解码。拒绝远程 URL、SVG 和非法图像；旧内置图案可继续显示与清空，新档案只使用上传图像或默认头像。头像不进入模型提示。

目录可通过浏览器逐层选择，也可输入绝对路径或 `~/` 路径；保存前校验并记录真实绝对路径。取消选择不改原绑定。`--allow-root` 可重复指定，限制可浏览和绑定的范围；未指定时由已解锁的本机用户选择目录。敏感目录、符号链接逃逸和不可读路径被拒绝；活跃协作期间不能更改绑定。

### 项目首页与会话界面

桌面端与移动端统一采用 Prism Observatory 顶部导航栏，提供五个视图标签：`总览`、`会话`、`任务`、`研发室`、`洞察`（含 `用量`、`越用越好` 与页内 `设置`）。右上角提供全局通知铃铛（点击展开右侧通知抽屉）、命令面板（`⌘K` / `Ctrl+K`）与主题切换；后端 SQLite 持久化全局通知记录与会话未读状态。

`总览`展示弧形猫猫阵列、工作空间选择器、输入框、三个场景入口和一组项目摘要。点击「架构 + 复核」「仅规划」或「前端交互」只会填入草稿并聚焦输入框。「仅规划」同时开启本轮只读。切换示例时可以替换未经修改的示例，手写内容保留在下方。按 Enter 或点击发送后才提交。工作空间与输入区最大宽度为 740px，摘要区域最大宽度为 860px。选择器支持切换、内联新建与编辑工作空间。摘要分别展示高风险门禁、待验收交付和当前项目推进情况，点击可进入对应会话或任务。在总览或研发室抚摸猫猫只在右上角显示 3.6 秒红心提示，不写入通知中心。

总览头像下方显示成员名称与实际执行器。其他视图的执行器角标 C、X、A、O、π 分别代表 Claude Code、Codex、Antigravity、OpenCode 和 Pi。回复和接力步骤按各自的执行快照显示，授权请求优先使用请求记录的执行器。

`会话`侧栏按工作空间分组，当前空间优先。每组默认展示最近 5 条，可展开、收起和搜索，组标题提供工作空间菜单和新建会话入口。在工作空间菜单中选择「管理成员」，可调整该空间的成员名单。未读会话显示翡翠色圆点，运行时显示旋转圆环。会话菜单支持切换已读状态、重命名和移入回收站。视口宽度不超过 859px 时侧栏默认收起，从会话顶栏展开，选择或新建会话后自动收起。会话顶栏按本会话名册叠放至多 3 个头像。超过 3 人时，头像后显示成员总数，点击人数可打开会话设置查看完整名单。点击头像切换到该成员的视角，再点一次恢复上帝视角。「上帝视角」菜单也可切换到公开视角或其他成员的视角。普通会话的「转为任务」入口位于会话顶栏，本轮执行结束后可用。已关联任务时，点击「查看关联任务」进入详情，也可以用旁边的箭头展开摘要、查看下一步操作，或在预算用尽时调整预算。直接访问链接、刷新和浏览器前进后退均按当前页面高亮顶部标签。

自己发出的消息靠右显示，气泡下方可以复制原文或重新编辑。重新编辑会把原文放到当前草稿前，历史消息保留。不会自动重发、重传历史附件或启动协作。长会话先显示最近的几轮，点击「显示更早的对话」逐批查看，读完当前页后可以继续加载历史消息。重试仍归在原来的一轮里。

成功交付后，协作过程默认收成「协作已完成」胶囊。点击可查看成员接力、运行轨迹与配置快照。最终回复和交付物保持可见。失败、等待确认和缺少交付记录的旧轮次保留原有状态提示。成员总用时从首次实际唤醒算起，运行中按秒更新，使用 s、m、h、d、w 表示秒、分、小时、天、周。已有工具或思考记录时显示在过程胶囊里，完成后移到回复时间旁。各工具耗时单独保留。缺少起止记录时不猜测总用时。

研发室的工作空间与会话选择栏、指令输入框和状态卡随主题切换。浅色主题显示白天窗景，深色主题保留夜景。走动时四爪交替迈步，扑毛线时抬起的前爪只在空中出现。橘猫走动时保留工位上的橙色花纹，三花猫转身时脸部的橙色和深色斑块始终对应同一只眼睛。右上角成员按钮打开悬浮状态卡，场景尺寸保持不变。选择成员可查看状态和可用操作。按 Escape、点卡片外部或关闭按钮可收起卡片。

`任务`默认以列表展示任务，支持切换全部项目或当前项目。搜索可匹配标题和目标，并按项目、负责人及状态筛选。长列表与轨道按批显示，搜索覆盖全部记录。「全选当前」只选已显示的任务。筛选和视图选择保存在浏览器会话内。普通子任务收在父任务下，需要处理的子任务可单独出现，搜索也可找到子任务。已验收和已取消的任务可直接在列表查看。支持多选后永久删除，删除前必须确认；删除会一并移除选中任务及其子任务、关联会话、执行记录和成果。仍处于活动状态、存在未核实副作用、与其他任务共享会话，或被删除范围外任务有效依赖时拒绝删除并给出原因。运行成功仅进入待验收，不能通过拖动、手动勾选或最后消息时间伪造完成。

「轨道」按待办、进行中、等待处理、待验收、已验收分列，有已取消任务时增加取消列。窄屏可横向浏览。在列表和轨道中，可通过「选择」、长按任务半秒或聚焦标题后按 Shift+空格进入多选。滑动会取消长按。多选时顶栏显示选中数量和批量操作。执行停止在详情头部、属性及运行记录统一显示「已停止」；任务被取消仍显示「已取消」。

「新建任务」在任务页内展开。可在标题旁选择工作空间，再指定负责人和优先级。标题与目标独立保存。「创建并打开」只保存待办并进入详情，「创建并开工」会立即开始执行。首次开始在同一事务创建主会话、绑定任务、冻结权限与上下文并提交 Run。重复创建使用稳定 request_id 去重；重复开始返回该任务既有执行，失败或结果不确定时也不会通过再次开始自动重放。成员步骤重试保留已完成工作并核对旧进程状态；服务重启后的自动恢复另有下述限制。任务详情的标题卡提供返回与当前可用操作，手机沿用该布局。目标可展开查看完整要求和修订历史。未回答的问题直接展示，状态、负责人和关联会话等信息收在可展开的任务属性中。协作预算账本列出 7 项预算和用量。「调整预算」打开独立弹窗，保存后作用于根任务及正在运行的协作。「去验收」打开独立人工验收弹窗。执行过程和来源在关联会话查看，成果文件仍提供实际版本下载。永久删除会移除任务树及其关联会话，无法恢复。可拆分子任务，各自拥有内部会话并共享根任务预算；内部会话默认不进入普通会话列表。

普通问答不再无条件建立 Task。首轮沿用当前模型调用，由协调者或该轮实际收件成员通过受控 `promote_to_task` 提交标题、目标和当前用户输入的确切未引用指令。模型判断语义，代码核对消息来源、活动会话、成员与权限，并在事务中去重、绑定 Task/TaskRevision、预算和上下文：若本轮需要其他成员协作，协调者可在同一次调用中紧接着调用 `handoff_task` 直接派发后续步骤（自动吸收未启动的立项续接步，不再额外重复拉起协调者 CLI）；若由单成员自行执行，则在原会话的新执行步骤继续。简单解释、一次检索、假设和否定请求保持问答；消息长度、工具调用次数和成员提及本身都不触发任务。意图不明时继续讨论；无活跃执行的普通会话提供「转为任务」入口。任务建立前使用只读问答工具，不提前开放原生命令，也不因全局沙箱自主模式误触发额外审批。升级不扩张任务目标和语义只读范围，旧成员工具数组不再作为新执行的隐藏权限。

升级保留原会话身份和所有历史，之前的普通问答 Run 不回填任务身份。围绕既有任务继续执行时沿用当前目标版本；已接受的会话目标补充形成新修订，单纯追问不覆盖目标。已验收任务的关联会话收到新的推进消息时自动推进目标修订并重新激活，而不是返回冲突；同一任务有未决问题或待批授权时，列表、会话顶栏胶囊和详情页一致显示「需要你」。人工验收可选择确切交付产物版本或属于当前任务成功 Run 的最终 Delivery 回复；未交付草稿、失败/中断回复、其他任务和升级前普通问答不能作为候选。弹窗冻结目标修订、评估版本、条件和候选；目标变更后要求重新核对，保存中不能关闭重投。宿主校验 Task 归属和确切 Delivery 并计算正文摘要，人工判断明确标为 human_confirmed。旧 Task、成员 ID、不可变目标/完成记录、正文与累计预算保持原样，旧来源证据仍可读。

权限由全局统一保存，输入框底部模式选择与「洞察 → 设置 → 执行权限」同步，切换空间不改变选择；编辑工作空间和空间成员模态框不再提供权限或预算。点击执行权限旁的「授权记录」可查看、撤销当前会话的持续授权。「洞察 → 设置 → 协作」管理全局预算默认值。设置采用字段合并和版本校验，保存预算不会覆盖权限；权限收紧阻止新准入并核实受影响执行，无法确认停止时报告未核实状态，历史快照和预算不重置。

侧栏提供空间切换、新建会话、标题搜索和会话菜单；菜单支持重命名及工作空间操作。删除会话无需二次确认，会立即移入回收站。各成员的工具执行活动位于其回复旁，执行时展开、结束时折叠，按需查看真实工具、目标、耗时、退出码和有界输出；同一调用的授权等待与最终结果不会重复计数。工具记录保留等待状态。授权申请统一显示在输入框上方，折叠执行过程不影响处理。手机点「处理」打开底部弹层。有多条申请时，点序号旁的箭头按请求 ID 切换，切换本身不会批准操作。稍后处理、下拉、点击遮罩或按 Escape 都保留待处理请求与草稿。协作摘要优先显示待授权或运行中的成员，只有明确的上游关系才显示接力连线。右侧协作面板保留来源与产物，移除「过程」页签。

输入区 Enter 发送、Shift+Enter 换行；输入法确认不会误发送，`@` 支持键盘补全成员，不存在 `/` 协作模式菜单或模式标签。运行中显示「补充说明会在当前步骤完成后应用…」。常态桌面 placeholder 为「一起构建什么？（Enter 发送 · Shift + Enter 换行）」，900px 及以下只显示「一起构建什么？」。右上角透明提示图标在悬停、聚焦或触屏点击时说明 `@` 与协调者默认派发方式，浮层避免视口裁切；补全和弹窗关闭不覆盖后到的编辑或光标位置。不提供自动指派开关或数据共享确认门禁；助手正文中的 `@` 不会触发派发。

会话操作报错、路由澄清和权限模式切换失败显示在输入框上方的浮层中，右上角提供圆形关闭按钮。关闭提示保留草稿并将焦点返回输入框，不发送消息、不更改权限，也不重试执行；新的请求仍可显示新的提示。任务清单和任务详情没有输入框，操作错误仍在页面中显示。

用量页在时间范围和统计维度下方常驻项目、成员、CLI 三项筛选。可组合筛选，刷新保留当前条件，重置只清除这三项。筛选旁说明用量包含缓存命中和失败尝试，费用优先采用 CLI 实报，缺失时按模型定价表估算。「按成员」分布按成员 ID 读取全局档案中的头像。未设置头像或已删除档案时，保留统计名称并显示首字。高消耗会话与任务显示类型、标题、总用量、执行次数和缓存读取命中率。「最近执行明细」默认显示最近 10 条，右上角注明实际展示条数。点击「展示更多」每次追加最多 10 条，最多展示报表返回的最近 50 条。可以收起，切换统计时间或筛选条件后也会恢复默认条数。展开单条明细可查看项目、时间、执行器和用量构成，并可打开未删除的任务或会话。

外观支持浅色（Quartz）、深色（Obsidian）或跟随系统。可在 `洞察 → 设置` 中切换主题和界面语言，偏好保存在本机。`洞察 → 用量` 提供今天、近 7 天、近 30 天和全部四个区间。今天按自然日统计。图表节点支持悬停与键盘聚焦。`洞察 → 越用越好` 顶部汇总记忆总数、生效条目、累计采用次数与使用率。新建成员可选 10 款内置像素猫猫形象，与研发室联动。页面支持移动端、键盘操作、焦点反馈及减少动态效果。消息可查看原文和模型信息，长内容分页，报告可打开阅读并导出。

### 回收站与清理

会话先软删除，保留身份及完整历史，可在保留期内恢复。侧栏删除会话直接移入回收站，不再二次确认；回收站顶部可调整保留周期，支持多选、全选后批量恢复或永久删除，永久删除前仍需确认。默认保留 7 天，可在全局设置中调整为 1–3650 天；到期由维护任务清理，也可显式永久删除。永久删除不可恢复。

正在运行或仍有待核实归属进程的会话不能删除；删除空间也受活跃协作及进程检查约束。移入回收站会撤销持续授权、取消挂起审批，但冻结保留未应用的候选 worktree 与 IO 目录，恢复后代码改动完好。永久删除、到期清理和删除空间会回收对应候选 worktree、IO 目录并 `git worktree prune`，主仓不留孤儿元数据。永久删除会清理对应运行、消息、来源、产物、事件和正文，保留独立的全局成员档案。

## 协作方式

### 单一动态协作内核

用户可显式 `@` 一个或多个成员，或在 Composer 选择收件成员；显式收件人优先于会话协调者。正文没有明确收件人时，消息直接进入会话协调者的流式首步。发送前没有串行的模型预路由，也没有 `/` 协作模式菜单：`@` 与自然语言中的成员称呼都只由后端确定性解析，未点名即交给协调者。

会话框和研发室输入框中，单独输入 `@` 会展开候选列表，按 Enter 原样发送。可用方向键选人后按 Enter，或用 Tab、点击选人。输入成员名前缀后仍可按 Enter 补全。普通中文短语（如 `@某个成员的方式去做`）、邮箱、路径和作用域包名中的 `@` 不指定收件人。显示名和别名须完整匹配，账号可直接接中文指令（如 `请@maine确认`）。

一次 `@A` 产生一个可写步骤；`@A @B` 产生两个互不可见的并行步骤，该轮并行盲答自动带上 `Step.ReadOnly`，项目目录被锁为只读。正文中的否定与条件式提及仍会触发澄清，不会误派给被排除的成员；明确指定不存在的账号（如 `@missing`）或已停用的成员时报告错误并保留草稿。

成员在步骤内通过受控 `handoff_task` 自行组织后续工作：`mode="relay"` 把控制权直接交给下一位成员（执行 → 独立复核），`delegate` 则让平台在该成员完成后回到它继续。没有固定 DAG、固定角色槽位或必填报告模板；成功交付就是成员已提交的回复或它自愿发布的 `note`/`research_report`。

### 复核收敛与防乒乓

独立复核与验收（`reviewer` / `critic` / `qa`）不能是作者本人，且必须引用已提交的确切上游引用。复核/验收步骤可调用 `submit_review_verdict`：`approved` 表示问题已核实、无需返工（非阻塞建议、风格偏好或未来担忧记入可选 `non_blocking_notes`，最多 5 条）；`changes_requested` 必须提供 1–3 条结构化 `blocking_issues`（限定 `bug | regression | missing_requirement | broken_test | in_scope_security`，写明改动或直接调用链的 `location` 与可复现失败/具体触发条件的 `evidence`）。第 2 轮起自动进入收敛模式，只核验已登记阻塞项是否修复及是否引入新回归，禁止追加新范围阻塞项。同一复核者对同一作者的点对点返工上限由有效协作预算的 `rework_rounds` 显式控制（默认 2 轮，支持手动调大或设为 0 不限制），单轮交接总数由 `max_handoffs` 显式控制（默认 80 次，支持设为 0 不限制），不再硬编码步骤总数和委派嵌套深度上限；达到有限上限时，宿主记录 `collaboration_limit_reached` 事件并在测试通过且无高风险阻塞时引导按最小改动静默收口交付，未采纳建议附注记录。工作区 diff 检查另提供剔除测试文件的生产代码膨胀两档刹车：黄灯在 `StepTail` 注入客观行数/模块统计促作者自纠，黄灯后继续明显膨胀或触发返工上限升级红灯，记录 `code_expansion_brake` 并拦停继续返工，给出保留当前方案或回退精简的二选一收口建议。

### 设置

「洞察 → 设置」首页提供外观与语言、执行权限、授权记录和团队成员。点击头像直接进入对应档案。显示名、Handle、执行器和默认协调者位于顶部，下方依次显示职责与称呼、头像与猫猫形象、执行与模型、启用状态。新成员首次保存后可指定为默认协调者。成员工具数组仅保留为历史审计数据。

首页下方按行显示五个入口和摘要。选择后只显示当前详情。「返回设置」反向滑回并恢复首页的滚动位置和入口焦点。启用减少动态效果时直接切换。

- **协作**。首页摘要显示返工轮数与并行分支数。详情内的七项滑轨控制新任务和新协作的默认预算，可通过「精确调整」输入数值、设置不限或恢复推荐值。验收与交付设置包括本地自动应用、Git 提交和测试通过后自动推送并创建 PR。草稿、收尾动作及合并策略在「PR 选项」中。
- **技能**。管理全局共享技能开关。展开「高级」可打开全局技能目录、查看官方更新和本地改动、管理自定义全局技能。技能文件与内置开关分别保存。文件保存失败时，编辑器保留本次输入。
- **学习**。可切换自动学习、选择学习成员和设置每日 Token 上限，点击「保存」后生效。自动学习默认开启。关闭后不再收集新的推断信号，已排队的自动任务暂停，重新开启后可继续。正在执行的学习任务允许完成。明确要求记住的内容仍按额度规则处理，已有记忆继续生效。高级选项包含外部语义检索和索引维护。
- **服务**。查看本机 CLI 和连接状态，展开每行可查看版本及协议诊断。执行限制包括并发、重试、超时、卡死检测和历史窗口，共九项，保存后立即生效。在「验证连接」中选择 CLI，模型留空时使用 CLI 默认模型。点击「验证连接」才会发送简短测试请求，可能产生少量用量。下方提供搜索与目录范围信息和工作空间锁定。
- **回收站**。设置保留周期，恢复或永久删除已移入回收站的会话。

### 个性化全局习惯与长期记忆（越用越好）

系统在后台安静沉淀用户的个人习惯（`habit`）与客观事实记忆（`fact`），采用 Markdown 原生真相源 + 可重建独立索引库的架构：

- **真相源与索引分离**：所有用户行为状态（作用域、置顶、替代链、`dormant_key` 撤销屏蔽、已聚合统计）全部落在 `$COCOGEM_DATA_DIR/habits/` 与 `$COCOGEM_DATA_DIR/memories/` 的 Markdown YAML frontmatter 中（含原子写入、落盘前密钥脱敏、单文件损坏隔离告警、`HABITS.md` / `MEMORY.md` ≤200 行短索引）；`$COCOGEM_DATA_DIR/learning.sqlite`（`WAL`、`auto_vacuum=INCREMENTAL`）只存放可重建派生物、任务队列与 90 天滚存明细，删库重启可 100% 无损还原。
- **中文混合检索（纯 Go 零 CGO）**：`learning.sqlite` 启用 FTS5 `trigram` 与渐进放宽（精确短语 → AND → OR → 2 字中文 `LIKE` 回退）。可选在「洞察 → 设置 → 学习 → 高级」配置外部 HTTP `/v1/embeddings`（兼容 Ollama / OpenAI，3s 超时、批大小 64、中文非对称 RRF 向量权重 1.5x），未配置或不可达时自动 fail-open 降级为纯 FTS5。
- **习惯外挂层与事实记忆分工**：习惯默认跨所有项目全局生效（单技能习惯在 `read_skill` 时附后注入，**绝不改写官方 `SKILL.md`**）；全局通用习惯常驻上限 10 条、单技能上限 5 条。事实记忆默认开启且按 Pull-only 语义存储（未转正条目仅供 `search_memory` 按需检索，采用 2 次自动转正；自动出示上限 3 条 / 600 Token），单次检索返回上限 5 条 / 2000 Token。60 天未使用且未置顶的活跃条目自动降权为按需检索而不静默删除。
- **触发、预算与防学歪**：仅在无活跃 Run 且冷却 ≥2 分钟、无 `QuotaWaits` 额度等待、且未超过用户设置的每日 Token 上限时，由可指定的学习成员以有界只读方式分析 ≤30k 字符预裁剪证据包（60s 超时，允许 0 产出）。后台学习**默认不设每日 Token 硬上限**（`daily_token_limit: 0`）；可在「洞察 → 设置 → 学习」主界面直接切换为「限制每日上限」并填写输入 + 输出 Token 上限，满额后当日暂停、次日自动恢复。明确跨次指令立即生效并在聊天展示 L1 轻回执（`[改为仅本项目] [撤销]`）；推断习惯第 1 次观察、第 2 次生效；撤销写入 `dormant_key` 精确屏蔽防复学；写时冲突替代旧版并保留「恢复旧版」；生效后复发 2 次标记「可能没用」。
- **查看与管理记忆**。`洞察 → 越用越好` 可按习惯或事实筛选、搜索和内联新增条目。每条记忆显示作用范围和生效状态，可查看已有来源对话、编辑或撤销。点击「已启用」后，卡片保留在管理页，可点「已撤销」重新启用。停用期间该条目不进入会话上下文或成员检索结果。通过管理菜单删除或从聊天回执撤销的条目仍会从列表移除。没有历史记录的条目不显示虚构计数。聊天现场 0 条引用不显示，有引用时仅显示极淡可折叠标（区分 `已采用` / `已带上` / `历史未知`，可回源可秒撤）。「洞察 → 设置 → 技能」默认层仅保留中文名、一句话人话用途、开关与「含 N 条个人习惯」标记，本地文件维护、官方三方升级 diff/应用/忽略/恢复备份与自定义全局技能全部收进折叠的「高级」区。
- **迁移与项目清理**：首次启动从 `state.sqlite` 幂等只读迁移旧有效/待审记忆到 `memories/`（保留原表便于回退）；删除项目时同步级联清理对应项目级 Markdown 与 `learning.sqlite` 索引。

### 成员交接与共享技能

自由协作使用现有的 scoped MCP bridge，不解析助手正文派发任务：

| 工具 | 契约 |
| --- | --- |
| handoff_task | 同任务、同线程与同候选树内协作的首选工具（90% 场景），支持 `delegate`（默认，子步骤结束后回到发送者汇总）和 `relay`（点对点接力，直接将控制权与当前步骤成果移交目标成员，如执行者完成后直接唤起复核者或 QA 在共享工作根内验收并按需编写测试、探针或修复）两种模式，角色含 `responder`、`engineer`、`researcher`、`analyst`、`reviewer`、`critic`、`qa`、`coordinator`、`member`；严禁用 `delegate_task` 做代码审查、QA 或简单问答接力 |
| delegate_task | 仅在当前会话已为持久 `Task`、且子目标需要独立代码候选 Worktree、独立多轮迭代周期与任务板独立子任务追踪时使用；允许同一轮内并发调用多次拆出多个子任务，本轮正常返回后宿主自动将父 Run 置为 `yielded`（`WaitingReason="subtasks"`），并在全部子任务结算后自动唤醒续跑 |
| ask_question | 向用户发起阻塞当前任务的必要澄清问题，原子设置 `WaitingReason="question"` 并挂起等待回答后通过唤醒继续 |
| submit_review_verdict | 独立复核步骤提交结构化结论（`approved` 可附 `non_blocking_notes` 提前收敛，`changes_requested` 必填 1–3 条带证据的 `blocking_issues`；上限动态遵循协作预算 `rework_rounds`，默认 2 轮，0 为不限制） |
| submit_delivery | 仅在关联远程仓库的 PR 模式可写代码任务步按需挂载（`additionalProperties: false`），提交受宿主强校验的 `commit_subject`（单行 ≤72 字）、1–5 条 `summary_bullets`（每条 ≤120 字）与可选 0–3 条 `risks`（每条 ≤120 字）；不合规直接返回确切长度/条数错误让成员自修，不做粗暴截断 |
| get_task | 查询当前 Run 中任务自己的持久状态及后续回传结果 |
| list_history / read_context | 按需列出并分页读取滑出内联历史窗口的更早会话归档消息，避免长会话失忆 |
| read_skill | 按需读取当前 Run 启用的共享技能和允许的参考文件 |
| read_context / read_source | 分页读取当前步骤已获授权的确切消息、产物版本和捕获来源 |

`handoff_task` 使用发送步骤内稳定的 `request_id` 幂等去重，同一 ID 修改内容会被拒绝。不允许虚构成员、自我委派或跨空间派发。`context_refs` 最多 12 个，必须是完整消息 ID、来源 ID 或 `产物ID@版本号`；短 ID、步骤 ID 和越权引用被拒绝，独立复核也不能引用目标成员自己的作品作为待审对象。`mode="relay"` 下由当前作者把本步成果直接接力给复核者时，平台自动传递已提交回复与捕获的 diff/test 来源，复核无异议可直接结束整轮而不强制绕回发送者。

平台接收任务不等于任务完成。`delegate` 模式下当前 CLI 调用结束后运行子任务并在收敛后回传发送者；`relay` 模式下直接调度下一位接力成员。独立步骤可并行，嵌套委派会延后消费者；单轮交接上限由协作预算 `max_handoffs` 显式控制（默认 80 次，支持设为 0 不限制）。运行期间立项/编排步与已完成的中间上游步骤收纳在协作过程抽屉展示。

共享技能唯一源为顶层 `skills/` 目录（由 `skills/embed.go` 精确通配嵌入，并由 `internal/skill` 注入加载）。内置技能库不锁死数量与 90 行正文上限，可按实际收益增删、合并或精简；当前内置核心工程与协作技能包含 `task-orchestration`、`task-handoff`、`independent-review`、`synthesize-results`、`file-delivery`、`writing-plans`、`debugging`、`tdd`、`quality-gate`、`receive-review`。为控制常驻索引开销，每条 `description` 必须包含 `Use when` / `Not for` / `Output` 且 ≤240 字符，正文受 64 KiB 安全上限约束，由 `internal/skill/registry_test.go` 校验无死链、零品牌耦合与比例化目录预算。跨技能方法位于 `skills/_shared/references/*.md`，通过 `read_skill(skill_id="_shared")` 读取；任一技能或 `_shared` 内容变化都会改变 `SnapshotHash`。项目可在 `.agents/skills/<id>/SKILL.md` 只读提供最多 32 个项目技能：符号链接越界、敏感路径、同名内置技能均被拒绝，项目技能只读、只接受 `SKILL.md`，并纳入同一快照。

启动时提供 bootstrap 与索引，正文和参考文件按需读取，不安装到用户 CLI 配置目录。技能只描述运行时角色、能力及方法，不绑定具体成员、handle、CLI 或模型。

共享协作技能由全局设置 `Settings.skill_ids`（洞察 → 设置 → 技能）统一控制，工作空间表单不再提供技能开关（`Workspace.skill_ids` 仅保留为只读历史字段用于历史 Run 兼容）。全局 `skill_ids` 为 `null` 时默认启用全部内置技能，空数组 `[]` 表示全部停用，非空数组表示仅启用所列内置 ID；提交全部内置 ID 会归一化回 `null`，`PATCH /api/v1/settings` 缺省或显式 `null` 均保留原值。项目级 `.agents/skills/<id>/SKILL.md` 与用户级技能始终可用、不受全局开关控制，且永不遮蔽同名内置技能。修改全局技能不推进权限版本也不取消在途 Run：新 Run 在准入时将当前全局选择物化冻结到 `Run.skill_ids`、`skill_versions` 与 `skill_snapshot`；历史 Run（`Run.skill_ids == nil`）回退读取自身工作空间快照以保持可恢复；失败重试继承源 Run 的冻结选择；`skill_read` 表示返回了内容，不证明模型遵守了全部说明。

## 工具与执行边界

成员统一使用标准工具目录，有效操作由全局模式、当前任务与步骤角色、会话操作授权及适配器实际能力共同决定。全局成员和空间成员表单不再配置工具数组，旧数组和空间 Grant 保留为历史兼容，不参与新执行的隐藏交集。停用、移出成员、任务修订、只读和独立审核约束继续在派发及执行前验证。权限变化推进授权版本并使旧请求/持续授权失效；旧 Attempt 不能就地扩权，预算与不可变历史保持原样。

全局保存两档权限：`workspace_autonomous`（默认）与 `full_access`。

- `workspace_autonomous`：候选 worktree、`/tmp`、私有 `$TMPDIR`、本机工具链目录内自动读写、测试与命令；允许子进程绑定随机本地端口并仅回环自连；公共检索与依赖经受控代理；高敏凭据路径内核默认拒绝，显式访问时标记 `Risk="sensitive_path"` 发起只能「仅本次允许」的高危审批。跨出工作台、系统安装、`git push` 和外部发布/写入在执行前按确切范围申请；批准目录后该子树内新文件可复用（动作层级 read < write/execute），`/`、`$HOME`、`/Users`、顶层 `/tmp` 不能存为宽泛授权。
- `full_access`：保留原生 CLI 的本机信任执行，可按任务读写本机文件、执行命令并联网。这不是沙箱隔离；「仅规划」和并行盲答等只读步骤限制仍然有效。

CLI 连接配置与正常运行依赖由适配器复用，不要求用户额外登录。没有绑定目录的文件任务使用自己的持久任务目录。

审批提供「仅本次允许」「本会话持续允许」「拒绝」；关闭只隐藏提示，保留请求与输入草稿。单次决定绑定完整调用身份、参数摘要和资源并持久消费，批准后只继续该次尚未执行的操作。持续授权按动作层级（读 < 写/执行）与物理目录子树匹配：批准某目录后，同 Thread 内合格成员对该子树中新文件的覆盖动作复用同一授权，读授权永不放开写或命令；`/`、`$HOME`、`/Users`、顶层 `/tmp` 不能存为宽泛授权。高敏凭据路径禁建持续授权。持续授权跨刷新/重启有效；其他 Thread 不继承。撤销、切模式和会话删除会使授权失效，恢复回收站会话不复活授权。等待决定不持有数据库写事务，也不算 CLI 无响应或自动重试理由。

macOS 上的适配器按各自协议验证，具体版本与覆盖范围见验收记录；真实供应商任务单独验证。Claude 使用双向 stream-json，OpenCode 使用私有执行前插件，Antigravity/Pi 使用私有原生工具 gate 与双向调用。Codex 沙箱自主（`workspace_autonomous`）使用 app-server 与显式拒绝根目录的窄权限配置；当前原生审批不能表达按次外部范围，项目外操作由范围受限的宿主工具承接，不能为一次批准放开整轮权限或自动重放已发生部分效果的命令。原生及宿主命令采用实际执行约束，额外范围仅用于已批准操作；未验证的平台/协议失败关闭并报告能力缺口。Linux 构建兼容不代表命令隔离已实测。原生效果审计仍为 partial，保留无法强制的约束，不把工作目录、提示词或某条正例冒充所有操作的完整隔离。

| 工具 | 行为 |
| --- | --- |
| list_files / read_file / search_content / git_inspect | 在项目/任务范围内读取，或在批准后读取该次确切外部范围；搜索命中只作导航线索；git_inspect 只读仓库状态/差异/历史，禁用外部 diff 与 hook |
| preview_page | 从项目内入口渲染页面；CDP 只放行宿主唯一 origin，截图注册为 image 来源，不写项目或候选树 |
| web_search / fetch_url | 发现公共资料、读取原文并捕获来源；搜索摘要不算已读原文 |
| read_source / read_context / read_task | 读取已授权快照和同一协作域的任务，支持有界分页，不扩大范围 |
| publish_file | 发布真实文件快照并返回成果下载入口，不接受仅路径文字冒充交付 |
| view_image | 通过已授权原件或任务路径返回实际图片像素；宿主解码支持 PNG、JPEG、GIF，并受大小与像素预算限制 |
| run_command | `workspace_autonomous` 下在 OS 沙箱边界内执行，额外范围先申请确切操作；`full_access` 沿用信任执行；保存退出码与有界日志 |
| publish_artifact | 校验来源并生成执行披露范围，发布不可变 `note` / `research_report` 产物版本；`accepted` / `supported` 不自动降低资料可见性（数据集清单 `dataset_manifests` 转为内部机制随 CSV 与 `analyze_csv` 维护，不再暴露独立 MCP 工具） |
| analyze_csv | 只分析已授权的不可变 CSV 原件，执行有界进程内统计并生成安全 SVG 图表与内部数据集版本，不启动 shell、网络或原文件读写 |
| handoff_task / delegate_task / ask_question | 分别处理同 Run 内交接（默认首选）、独立工作树持久子任务（含同轮多调用与自动收敛唤醒）及任务级提问挂起；`yield_run` 已转为内部私有机制，不再作为 MCP 工具暴露 |
| write_file / patch_file | 按任务/角色与全局模式执行，研究文件交付不要求切工程模式；检查确切路径、文件哈希、内容限制和操作授权 |
| run_test | 按任务、步骤只读状态与全局模式通过支持的 OS 沙箱执行固定白名单工具链（`auto \| go \| npm \| pnpm \| yarn \| pytest \| cargo` × `test \| typecheck \| lint \| build`）；非只读的复核与 QA 步骤同样可直接执行测试与写入补充用例 |

### 原生 CLI

Web 默认每个步骤使用新会话和独立配置，复用本机 CLI 现有 API Key、endpoint、provider、默认模型和允许的执行配置。平台不继承无关 hooks、插件或外部 MCP；权限 gate 是宿主生成的私有适配组件。两档全局权限共享托管会话协议：只要适配器证明确切 resume ACK 且模型、连接、角色、上下文、`work_root` 及全局授权版本等指纹一致，即可复用宿主私有 session。模型错误按实际原因报告，不能用要求 CLI 登录代替配置转发诊断。

只读步骤（如「仅规划」或并行盲答）按有效范围仅启用 Read、Glob、Grep、WebSearch、WebFetch 等原生只读工具；沙箱自主（`workspace_autonomous`）与完全访问（`full_access`）在非只读步骤（包括在共享工作根执行的 `reviewer` / `critic` / `qa` 步骤）按真实适配能力启用原生文件、命令及图片工具，额外范围通过可发现的 `request_tool_access` 路径申请；Cocogem 的 handoff、资料引用和成品发布继续经 scoped MCP。明确只读步骤（「仅规划」或并行盲答）的写执行限制不会被会话持续授权绕过。

文件任务在持久任务工作目录处理输入副本和输出，无需切换其他模式。附件按原件接收，文本提取成功时直接可读；受支持的图片可通过 `view_image` 返回真正的 MCP image 内容；无法直接解析的文件可由已授权原生/宿主命令使用可用程序和库处理。每次最多 5 份附件、原件各不超过 8 MiB；交付文件各不超过 32 MiB。格式不决定能否上传或发布，解析失败不冒充已读。`publish_file` 捕获真实输出字节、文件名、类型和 SHA-256，并在成果中提供绑定确切版本的下载链接。沙箱自主或可信完全访问的可写最终步骤成功时，若允许发布、未委派且尚未显式交付文件，还会尝试收集 `outputs/` 直属的本轮新增或改变的文件；只读步骤不收集 `outputs/`，明确交付仍应显式调用 `publish_file`。旧轮未改变的输出不会冒充本轮成果，失败/取消不自动发布。下载不依赖临时目录继续存在。调用内的瞬态重试不会自动重放已记录的原生命令效果；重启恢复的限制见下文，外部副作用保持部分可观察。

OpenCode 复用用户配置目录（支持 JSON/JSONC、`OPENCODE_CONFIG`、`OPENCODE_CONFIG_CONTENT` 及连接字段的环境/文件变量）、有效凭据与 `provider/model` 默认选择。Web 每步只复制连接配置和有效凭据到临时目录，不复制用户数据库、会话历史、成员提示、插件或外部 MCP。连接检查冻结实际模型、供应商与端点；`provider/model#variant` 可指定供应商支持的变体，成员思考级别按当前模型声明的 variants 动态显示，可通过 thinking_level 显式选择；选择优先于模型标识中的 #variant，不支持的值在执行前拒绝。未知模型、认证失败、截断与缺失完成结果均按失败处理。

Codex 内置的 MCP 资源助手不等于宿主工具授权。平台不提供资源读取：仅将空资源发现结果或 scoped bridge 明确返回的“不支持该资源方法”视为可继续的反馈，并记录诊断通知，让模型继续使用本步已授权工具。非空资源结果、陌生服务器、未知工具及缺少完成结果的调用仍终止执行。

CLI 原生工具库存由 CLI 强制限制，解析器再核对调用和结果配对，只有匹配的结果可捕获为来源。原生网页结果是 CLI 处理后的观察，不等同于宿主抓取的原始网页；原生网络由 CLI/供应商策略约束，不承诺宿主的 URL/DNS/SSRF 校验覆盖该路径。

「洞察 → 设置 → 服务」区分安装、版本、调用适配、隔离状态及 CLI/模型连接验证时间。版本只作诊断和已知不兼容拦截，关键协议与工具隔离须实际探测。每次尝试及重启恢复前重新检查程序路径、大小、修改时间和 inode；程序变化不能复用旧结论。无法确认隔离时阻止执行并保留检查点。

### 候选执行目录与会话

正式服务在创建工程写分支时，通过 SQLite 租约创建独立候选目录：Git 来源使用 `git worktree add --detach`（共享源仓对象池，毫秒级），非 Git 来源或未提交的仓库回退到有大小、文件数和敏感路径限制的副本；记录基线提交、受影响工作集快照 `base_tree_digest`、树摘要、owner、lease epoch 和实际差异。派生时同步原工作区未提交的已跟踪改动与未被忽略、非敏感的未跟踪文件。同一作用域（持久任务，否则会话）在同一源根只允许一个活跃候选；并行子任务和普通会话可以各自持有候选。过期租约或原 owner 未核实停止时拒绝接管，不以 TTL 到期证明进程已退出。目录互斥不是 OS 沙箱；候选结果不会自动合并或部署。

绑定项目目录的可写 Run 建立独立候选目录（写分支），成员写入落在候选目录而非用户原目录；未绑定项目的文件任务使用任务目录。候选目录未应用前持续复用：同一会话/任务在 Apply 或 Discard 前，后续可写轮次继续在同一 worktree 上演进。会话交付条列出未应用候选及其 `CandidateVerification`（`verified` / `unverified_mutation` / `unchanged`）和变更文件；「应用到项目目录」逐文件核对源目录自 `base_tree_digest` 起未发生外部修改后写回（含新建与删除），拒绝时返回 409 并列出冲突路径；「丢弃变更」只销毁候选，源目录字节不变。两者都需二次确认，协作运行期间禁用；应用或丢弃后下一轮写操作从最新源目录派生新候选。没有可覆盖的 diff/test 证据时一律显示为未验证变更。实际外部副作用不能仅凭目录或树摘要认定已核实。

附件与交付件位于 `$COCOGEM_DATA_DIR/io/<thread|task>/{inputs,outputs}`，与代码候选正交：上传素材和收集的成品不进入代码树，也不进入候选 diff。命令步骤以当前步骤根（绑定工作区或共享候选 worktree）为工作目录，IO 目录只作为显式交换区。

独立复核、质疑与黑盒/白盒测试步骤（`reviewer` / `critic` / `qa`）直接运行在共享候选 worktree 或绑定工作区，不再派生一次性 `verify_dir` 副本或因非 Git 大目录降级只读；文件读写、测试与命令权限统一由 `step.ReadOnly`（显式「仅规划」与多人并行盲答）和全局权限模式控制，同时保留非作者独立复核约束、`submit_review_verdict` 结论工具与 `rework_rounds` 返工轮数上限，并支持在稳定共享工作根上复用托管原生会话。

会话移入回收站时撤销持续授权、取消挂起审批并冻结保留未应用候选与 IO 目录，恢复后代码改动完好。永久删除、到期 Purge 和删除工作空间会回收候选 worktree、IO 目录并 `git worktree prune` 主仓元数据。存在未应用候选时修改 `Workspace.Root` 返回 409；换根提交后该空间下绑定旧根的原生会话被标记为 sealed，下一轮在新项目路径开启新会话。

### 远程仓库项目 PR 交付（双轨兼容）

平台严格保持三类执行轨道互不干扰：普通未升级单人对话（`thread.TaskID == ""`）直写受限沙箱目录；纯本地项目（未配置 `Workspace.RepoURL` 或非 Git 目录）完整保留隔离 worktree 与验收自动应用/本地范围提交模式；关联远程仓库的 Git 项目（配置了 `Workspace.RepoURL`）自动启用「惰性单任务分支 + 隐藏快照 QA 闭环 + 强校验结构化 Commit/PR + 跨平台 PR 交付」工作流：

- **三级配置体系**：全局默认位于 `洞察 → 设置 → 协作`（`pr_delivery_policy`：`auto_push_on_qa_pass` 默认 `false`、`pr_draft` 默认 `true`、`on_accept_action` 默认 `mark_complete_only`、`merge_strategy` 默认 `squash`，field-merge `PATCH /api/v1/settings` 持久化）；工作空间表单支持 `GET /api/v1/directories/git-info` 自动探测 `origin` 远程地址与 `origin/HEAD` 基线分支，配置 `repo_url`（清空即回退纯本地模式）、`base_branch`、`pr_provider`（`auto | github | gitlab | git_only | custom`）、`pr_custom_command` 及项目级覆盖指针 `pr_delivery_override`；人工验收弹窗在「提交验收」上方允许单次切换「仅标记完成」或「验收并合并 PR」。
- **并发安全的干净基线与惰性建分支**：PR 模式从干净的 `origin/<base_branch>`（回退 `<base_branch>`/HEAD）派生 `--detach` worktree，绝不把主项目目录里用户未提交的脏文件带入任务分支；按仓库根维护轻量 per-repo mutex 仅包裹毫秒级 `.git` 元数据操作（fetch、worktree add/remove/prune、分支与追踪更新），30 秒窗口复用同一次 `git fetch origin`，并发 `git push` 不加锁并避免 `.git/config.lock` 竞争。纯调研、0 代码改动或中途取消的任务不创建任何命名分支；仅在有实际净改动且准备落正式 commit 时才挂上 `cocogem/task-<shortID>`。
- **隐藏快照 QA 闭环与增量返工**：开发 ↔ QA 内部返工阶段直接在共享候选 worktree 上记录不挂分支引用的隐藏快照 commit（`RecordPRSnapshot` 追加 `SnapshotOIDs`），QA 与复核步骤直接在共享候选 worktree 运行测试、编写补充用例或探针，并在第 2 轮起获得 `prevOID..currOID` 增量 diff；首次收敛通过后生成 1 条干净 commit（遵循 `.gitignore` 与 diff hygiene 检查）。PR 已推送后的评审打回则在同一分支追加新的独立 commit，再次推送幂等复用已有 `PRNumber`/`PRURL` 并追加简短更新评论。
- **三层分离的零噪音结构化摘要**：由 `submit_delivery` 工具契约 + 宿主硬校验、按需动态注入的 1–2 句系统提示（未挂载时 0 token 开销）以及 `task-handoff` / `_shared/references/delivery-summary.md` 写作规范共同保障；宿主自动补充真实通过的 `run_test` 命令、仅最终 `approved` 的 QA 验证结论以及折叠的 `git diff --stat` 与 `Cocogem-Task` 元数据，异常未调用时回退为纯客观极简模板（绝不拼入聊天正文）。生成的 PR 草稿持久化在任务上，可在任务详情页预览、编辑（`PATCH /api/v1/tasks/{id}/pr-draft`）并一键推送/重试（`POST /api/v1/tasks/{id}/pr/push`）。
- **2+1 跨平台 PR 抽象与优雅降级**：`internal/codehost` 不内置重型 SDK、不存明文 Token，支持 GitHub（复用本机 `gh` CLI，兼容 GHE）、GitLab（优先 `git push -o merge_request.*`，可选兼容 `glab`）、通用 Git（`git_only` 解析远端 stderr 建 PR/MR 链接）与 `custom` 外部命令 Hook。网络/鉴权/权限失败时优雅降级为 `push_failed`，保留本地分支与 worktree 供一键重试，不阻塞任务进入待验收。
- **任务板展示与安全收尾**：任务列表与轨道复用单事务批量查询结果展示 PR 状态徽标与直达链接。验收通过选「仅标记完成」时保留远端 PR 与本地分支，仅在已推送且工作区干净时安全回收临时 worktree（未推送分支绝不删除）；选「验收并合并 PR」时调用平台合并，合并成功后清理 worktree 并删除本地临时分支，若合并失败（如 CI 未通过或保护分支拦截）仍保留已完成的验收记录、错误原因以及本地分支与 worktree。

宿主模型与原生 CLI 的 Task Attempt 都持久化独立 ExecutionSession，保存成员/角色/连接/执行目录/授权/上下文指纹、已暴露引用和 visibility epoch。适配器报告 `session_resume_ack=supported` 且 Run 指纹与 visibility epoch 未变化、runner 返回匹配的原生 session 身份时，才复用同一会话/任务、成员、角色、执行分支和 `work_root` 的 session：续接时通过 `session_delta/v1` 仅增量发送未确认的消息与变更的工作项，不重复注入已确认的历史；引用已确认但被替换的约束明确列为 superseded。原生会话不可恢复时注入宿主采集的检查点摘要（候选变更文件、最近工具调用、中断原因），让成员接着半程工作继续而不是从头重来；上下文超限或残损时把旧 `ExecutionSession` 标记为 `sealed` 并换新桌。各家 CLI 的真实会话文件保存在各自原生目录（`~/.claude`、`~/.codex`、`~/.gemini/antigravity`、`~/.pi` 与 OpenCode 原生存储），宿主只传该次 MCP/规则参数，不覆盖 `CODEX_HOME`、`CLAUDE_CONFIG_DIR` 或加常规 `--ephemeral`；沙箱仅放行当前成员所属那一家 CLI 的状态目录。复核与 QA 步骤在稳定共享工作根上同样复用托管会话。没有可核对的 ACK 时仍从工作记录新建，跨线程、成员或 CLI 从工作记录继续。撤销关联资料权限后旧 session 不能继续派生发布：宿主只把数据库中的会话标记为 `revoked` 并清空原生 session ID，不删除也不修改用户自己 CLI 目录中的会话文件。

### 受控工程写入与测试

`write_file` 创建或替换最多 32 KiB 的 UTF-8 文件。已有文件必须提供完整文件 `expected_sha256`；新建要求目标不存在。`patch_file` 对最多 1 MiB 的已有 UTF-8 文件执行一次精确替换：旧片段非空且恰好匹配一次，新旧片段合计最多 32 KiB，也须匹配完整文件哈希。两者按当前权限模式、任务与角色准入；项目内操作不一定逐次审批，项目外目标需获得相应的确切授权。

写入限定于执行根或已批准的确切范围；未绑定项目的文件任务以任务目录为根。工具拒绝符号链接、硬链接、敏感路径、非普通文件、非 UTF-8、过大内容和过期哈希。重复提交相同修改只在能证明已应用时幂等返回。成功写入生成实际 unified diff 来源；进程内写入与证据读取共享锁，但不提供针对外部编辑器并发写入的完整 compare-and-swap 保证。

非只读步骤（含在共享工作根执行的 `reviewer`、`critic` 与 `qa`）可使用成员获准的 `write_file`、`patch_file`、`run_test` 与 `run_command`；标为 `ReadOnly` 的步骤（例如「仅规划」或多人并行盲答）不提供写入与执行工具。

`run_test` 不启动 shell，宿主从校验过的枚举组合固定 argv：`toolchain` 支持 `auto | go | npm | pnpm | yarn | pytest | cargo`，`kind` 为 `test | typecheck | lint | build`，`filter` 只接受 `^[A-Za-z0-9_./:-]+$`（用于 `go -run`、`pytest -k` 或包管理器脚本参数），`target` 是项目内相对目录。默认 120 秒，上限 600 秒。只有 `kind=test` 能验证行为；typecheck/lint/build 只是支持性证据并在输出里明确说明。macOS 使用 deny-default sandbox-exec，限制网络、系统路径、凭据、进程和 AppleEvents；Linux 先运行最小无害 `bwrap` 实测探针，受限 AppArmor/userns 主机报告 `linux_bwrap_userns_unavailable` 并失败关闭，不以 `LookPath` 假装沙箱已生效；其他不支持的平台同样失败关闭。

新增确定性只读 `git_inspect`：`status | diff | log | show`，宿主硬编码 `--no-ext-diff --no-textconv -c core.hooksPath=/dev/null` 并禁用外部 diff 与 hook，不联网、不写仓库；`path` 限定仓库内相对路径，`revision` 限定分支/标签/提交，日志有上限。供只读步骤与「仅规划」核对实际变更与历史。

新增 `preview_page`：不接受 URL 或端口，只接受项目内相对入口（`mode=static` 由宿主在 `127.0.0.1:0` 起只读静态服务，仅暴露入口所在子树）或精确预览 argv（`mode=command` 在宿主分配的随机回环端口以独立进程组启动，退出时整组回收）。无头 Chromium 的 CDP 请求拦截器只放行本次唯一 origin 与 `data:/blob:`，其他本机端口、管理端口和公网请求一律中止；截图以 `Source{Kind:"image"}` 注册并返回 `console_errors` 与 AXTree 摘要，项目与候选 worktree 不新增文件、不改 `TreeDigest`。没有可用浏览器内核时返回 `browser_engine_unavailable`，不声称已渲染。只读轮次只能使用 `static` 模式。

候选 diff 增加非阻塞静态提示：单文件净增 ≥3 层兜底控制流分支（连续 `else if`、空值回退或吞错分支）时，在写入观测与候选 verdict 中附加提示，引导检查根因与状态契约；它不改变 `verified` 判定。

测试本身仍能改写允许的工程路径。复核结论引用来源时，文件、diff 与测试记录必须匹配本次 Run 的实际捕获；证据缺失或已过期时只能标记 insufficient_evidence，不能声称变更已验证。

## 来源、上下文与交付

来源保存捕获内容、类型、标识、时间、完整性及截断信息。文件行号、网页正文、原生工具观察、diff 与测试记录各自保留来源性质。搜索结果和未读取的 URL 仅为线索，不能提升成已核实结论；没有公开搜索或原文时明确说明限制。

每个步骤只读取派发时冻结的可见范围，包括必要的共享历史和确切上游产物。未提交内容、失败消息正文、其他会话和未授权兄弟步骤的正文不能进入证据；最近失败轮次中已成功提交的回复仍可作为共享历史上下文，但不自动升级为交付或已验证结论。长消息、来源和产物支持基于确切引用的分页，模型输入预算不截断已保存的原始正文。最近失败、取消或中断的状态可作为诊断上下文，但不是研究依据。

ContextManifest 保存任务版本、scope digest、渲染 digest、真实宿主输入字节数及 inline/reference 条目数，并对相同政策、范围和渲染内容生成稳定复用键；这些值描述可复用条件和实际测量，不代表供应商缓存命中或模型已理解。当前没有基于真实对照任务集的后台摘要质量/成本结论，不默认宣称压缩节省费用。

### 资料、研究与披露

CSV 以内容寻址原件保存，解析最多 5000 行和 32 KiB/单元格，支持行列定位；本地 CSV 读取和附件上传各有 8 MiB 的入口限制。`analyze_csv` 对已捕获原件另设 32 MiB 的分析上限，统计有限数值的计数、缺失、非法、最小/最大/求和/均值，图表最多绘制前 100 个数值；统计覆盖所有数据行，图表不是全量散点。数据集 manifest 记录来源、schema、处理步骤和 digest，新版本不覆盖旧结果。SVG 由前端白名单重建，不直接注入原始 SVG/HTML。

文本 PDF 当前只支持恰好一页、非加密、无对象流且能提取文字的文件，保留原件和 `page:1` 定位。其他 PDF、扫描件/OCR 和复杂版式明确报告未支持，不能把空解析当作已读。

DOCX/XLSX/PPTX 通过统一的 OOXML 容器解析正文、表格单元格、幻灯片文本和共享字符串，保留原件并记录 `paragraph`/`sheet`/`slide` 定位；图片、图表、批注、修订痕迹和嵌入对象不进入正文。旧版 `.doc`、RTF、ODT 由本机 `textutil` 或 `pandoc` 转换，转换器不可用或转换失败时返回具体原因；旧版 `.xls/.ppt` 不支持。所有提取都有解压和文本预算，解析失败的原件仍可下载；仅尚未进入任务证据链的上传资料可以单独删除。不能把空解析或二进制原文当作已读证据。

DatasetManifest 与 Artifact 继承显式证据和生成 Attempt 的全部可证明暴露范围。没有 refs 的改写不是“干净房间”证明；私密派生资料跨 Task、跨协作域或跨角色发布会被拒绝。

成功 Run 在同一事务中记录最终消息 ID 和确切 `产物ID@版本号`。会话的正式产物列表以该交付记录为准，不按最后时间戳或最新版本猜测。中间草稿保留为可追溯历史；旧记录没有 Delivery 时不推断、不回填，保留原有终态产物可见性。

产物类型包括 note、research_report、data_chart。发现需要相应来源、状态和限制；人工反馈独立保存，不改模型原始正文。界面可下载所选确切版本的 Markdown 报告，以及该版本实际交付的文件；版本数据也可通过接口查询。

## 状态、长任务与恢复

Run 可处于 queued、running、canceling、succeeded、failed、canceled、interrupted，以及内部等待状态使用的 yielded。yielded 由宿主内部机制（`ask_question` 阻塞提问或调用 `delegate_task` 后本轮正常结束触发的自动子任务汇聚挂起）记录，保存 continuation、等待谓词和已知 effect 状态后释放执行约束，不是成功交付；唤醒创建关联 `continued_from_run_id` 的新 Run（例如问题回答触发的 `question` 唤醒或全部子任务结算触发的 `subtasks` 唤醒事件）。等待登记与当前事实原子核对，事件先到可补配，重复事件、旧 wait generation 和旧 lease 不能推进新任务，重启会扫描未决条件。桌面服务关闭时不执行唤醒，定时 Schedule 尚未提供。

当前使用有界并发调度处理独立任务的 Run，默认服务最多同时执行 8 个，可在「洞察 → 设置 → 服务 → 执行限制」或通过 `COCOGEM_MAX_PARALLEL_RUNS` 调整为 1–32；同一 Task、同一 Thread 各最多一个活跃 Run，独立任务和 Run 内独立步骤可并行。默认不设 Run 或步骤累计时长上限，不保证供应商 token、费用和存储有硬上限；可以通过设置或环境变量启用期限。原生 CLI 默认等待首个有效响应 10 分钟：到一半先提示，到期限仍无响应则中断该步骤。取得首响应后，默认无有效进展 15 分钟时按 `COCOGEM_STALL_ACTION` 处理：`warn` 只报告，`stop` 才停止停滞步骤。0 关闭对应检测，非法或负数配置拒绝启动。

「洞察 → 设置 → 协作」统一配置未来根任务与无任务协作的默认预算：评审打回返工 2 轮、单轮交接上限 80 次、自动续办 150 次、并行分支 8、写分支 4、跨轮同问题修复 8 轮、连续无进展失败 4 次（非并发上限均支持设为 0 不限制）；已有根任务可在任务详情页或撞限提示中按需弹出预算调额窗口实时调整。每个根任务分别累计，其 owned descendants、修订、续办和重试共享所属账户。已有根账户的 policy、用量和预留不因全局修改或模式切换清零，也不因提高未来默认值自动解锁。持久 reservation、并发准入和有限修复继续生效。当前账本覆盖 Run、Run 内 Step 和 owned 子 Task；独立后台作业及逃逸后代没有可靠持久计数，不宣称完整并发、副作用审计或硬 token/美元上限。

网络、限流和供应商暂态错误默认最多自动重试 5 次（可在「洞察 → 设置 → 服务 → 执行限制」调整为 0–20），使用有上限的退避；认证、未知错误、用户取消、期限、结果不确定或已提交交接不能盲目重放。失败尝试和重试原因独立持久化。

服务停止或异常退出后，先核对旧执行租约和进程归属，只处理本平台记录且身份匹配的进程。已完成步骤不重跑；进程归属或停止状态无法核实时保留中断并要求人工处理。若进程已退出或已确认终止，但结果尚未提交，当前恢复逻辑仍可能将未完成步骤重新排队，不能保证已发生而未记录的原生副作用不会再次发生。用户取消的协作不会自动复活。

显式「继续执行」会重新验证 CLI 程序、模型/连接、目录绑定和权限。模型、供应商或服务地址变化时保留检查点并要求新 Run；恢复是新的执行尝试，不等于恢复用户原生交互 session。失败的子任务仍可将缺口回传协调者，整轮保留真实失败状态。

成员回复失败或执行停止后，失败回复旁直接显示「重试 成员名」；输入框上方同时显示本轮失败成员的同一入口，每个用户轮次只提示一次，不持久记录弹出状态。界面不再提供「重试此轮」。手动重试只补跑选中的失败、已停止步骤（或父 Run 处于 `failed`/`canceled` 终态且上游依赖已满足的未启动 `skipped` 根步骤），以及原计划中因它阻塞、尚未执行且依赖已满足的后续步骤。已成功成员不重跑，上游消息与产物用确切版本引用复用；其他独立失败成员仍可分别重试，后续流程可使用这些已成功补跑的结果。独立观点重试不会把同轮兄弟回复当作共享历史注入。

每次成员重试创建新的 queued Run，以 `retry_of_run_id` 和 `retry_of_step_id` 关联原记录；原 Run、步骤和尝试保持不变，不重复用户消息。受理重试时丢弃该步骤尚未完成的旧回复，按原步骤位置展示补跑产生的新回复，不追加重复消息；已完成同伴回复保持不变。新的执行沿用原任务版本与根预算，并核对当前成员、权限、目录、CLI 连接及旧进程状态。同一任务已建立未应用候选目录时，重试继续在同一 worktree 上演进，保留作者半程成果而不是另复制一份；候选目录已变化、来源越界或进程未核实时拒绝重放。部分成员补跑成功只表示其结果已交付，不等于原流程或 Task 已验收。

成员重试接口 `POST /api/v1/runs/{id}/retry` 强制要求请求体 `step_id` 与请求头 `Idempotency-Key`（已移除无 `step_id` 的整轮重建旧接口）；重复请求或旧按钮再次触发返回该步骤已接受的重试，即使它已经完成也不重复执行；再次失败时重试新的失败或未启动根步骤。关闭浮层保留草稿，失败回复旁的成员重试入口仍可用。

后续追问会带上会话内最近一轮已提交消息；即使该轮最终失败或中断，成员先前已完成并提交的回复仍作为共享历史进入上下文，失败、未完成或其他会话的正文不会进入。完整轮次优先于零散片段，四人讨论在常规长度内可整轮保留；更早的完整成功轮次在有界预算内继续保留，超长内容通过确切 ID 分页读取。

共享历史默认上限为 256 条消息 / 120,000 估算 tokens；成员显式设置 `context_size` 时，其历史预算按该输入 token 预算的 60% 缩放，其余留给当前任务、角色指令、上游交接、来源指针和工具定义。成员未设置 `context_size` 时使用服务默认值，可在「洞察 → 设置 → 服务 → 执行限制」热调整，或启动时通过 `COCOGEM_HISTORY_MESSAGES` 和 `COCOGEM_HISTORY_TOKENS` 提供默认值。滑出内联窗口的更早会话消息不会丢失，提示词会告知省略条数，成员可通过 `list_history` 与 `read_context` 按需分页检索。token 数使用保守估算（ASCII 约 4 字节/token，非 ASCII 字符按 1 token/字符），不保证与供应商 tokenizer 完全一致；单条消息预览默认约 4K tokens，大上下文成员最高约 32K tokens，超出部分仍可通过 `read_context` 读取完整正文。

## 配置与启动

开发需要 Go 1.26 系列且至少 1.26.11、Node.js 22.12+ 和 npm，建议 Node.js 24 LTS。构建后的 Web 服务无需 Node.js；CLI 执行仍依赖本机可执行程序。

```sh
make setup
make dev                 # 前端 127.0.0.1:5173，代理本地服务
make build
./dist/cocogem-server     # 默认 127.0.0.1:8741
```

服务参数：

| 参数 | 默认与用途 |
| --- | --- |
| --listen | 127.0.0.1:8741，只接受回环 IP |
| --fallback-port | 可选；首选端口被占用时自动回退至空闲回环端口（桌面端默认启用） |
| --exit-on-stdin-eof | 可选；stdin 到达 EOF 时优雅退出（供桌面宿主防孤儿进程） |
| --web-dir | 优先可执行文件同目录的 web/，否则使用 web/dist |
| --allow-root | 可重复；限制可绑定目录及其子目录 |

macOS 桌面应用（`desktop/`，Tauri v2，要求 macOS 14+ / Apple Silicon）通过 `externalBin` 内嵌 `cocogem-server` 与构建好的 `web/` 静态资源，启动前读取用户 login shell 环境以保留 Homebrew/nvm/cargo/go 等 `PATH`，监听首选端口 `127.0.0.1:8741`（冲突自动回退）并在就绪行 `COCOGEM_READY` 后导航至同源页面。安装包使用免费 ad-hoc 签名（`signingIdentity: "-"`），自动更新通过 Minisign 验签并从 GitHub Releases `latest.json` 获取（更新前先优雅停止 `cocogem-server`）。

环境变量必须在启动时传入，程序不自动加载 `.env`；示例见 [`.env.example`](../.env.example)。

| 变量 | 默认与用途 |
| --- | --- |
| COCOGEM_DATA_DIR | os.UserConfigDir()/cocogem，保存 SQLite 与本地访问密码派生值 |
| COCOGEM_SEARCH_PROVIDER | auto；可选 brave、bing、duckduckgo、public、off |
| BRAVE_SEARCH_API_KEY | 可选，仅用于 Brave 在线搜索，无关模型连接 |
| COCOGEM_EXTERNAL_EGRESS_HOSTS | 默认未配置；逗号分隔的精确 host 或 host:port，启用宿主外部 HTTP 写入入口；权限与重定向限制见下文 |
| COCOGEM_WEB_PROXY | 默认直连；env 使用代理环境变量，system 读取 macOS 系统代理，也可指定 HTTP/HTTPS/SOCKS5 地址 |
| COCOGEM_RUN_TIMEOUT / COCOGEM_STEP_TIMEOUT | 0，关闭累计期限；支持 Go duration，如 2h（可在「洞察 → 设置 → 服务」热调整） |
| COCOGEM_MAX_PARALLEL_RUNS | 8；同时执行的独立 Run 数，范围 1–32；同一 Task 和 Thread 仍各自串行（可在「洞察 → 设置 → 服务」热调整） |
| COCOGEM_TRANSIENT_RETRY_LIMIT | 5；无副作用瞬态故障自动重试次数，范围 0–20，0 为关闭（可在「洞察 → 设置 → 服务」热调整） |
| COCOGEM_HISTORY_MESSAGES | 256；默认共享历史消息条数，范围 1–2000（可在「洞察 → 设置 → 服务」热调整） |
| COCOGEM_HISTORY_TOKENS | 120000；默认共享历史估算 token 预算，范围 1024–2000000（可在「洞察 → 设置 → 服务」热调整） |
| COCOGEM_FIRST_RESPONSE_TIMEOUT | 10m；0 关闭首响应检测（可在「洞察 → 设置 → 服务」热调整） |
| COCOGEM_STALL_TIMEOUT | 15m；0 关闭无进展检测（可在「洞察 → 设置 → 服务」热调整） |
| COCOGEM_STALL_ACTION | warn；stop 才停止停滞执行（可在「洞察 → 设置 → 服务」热调整） |
| COCOGEM_EVENTS_ARCHIVE_DAYS | 30；严格终态（`succeeded`/`failed`/`canceled`）Run 的 `events` 热库保留天数，范围 1–3650，`0` 为关闭按月冷归档 |

auto 优先使用已配置的 Brave，否则回退公共搜索（Bing RSS，再到 DuckDuckGo HTML）；搜索失败明确报告。`make dev` 在未设置代理变量时选择 system，显式空值表示直连。系统代理只读取 host/port，不处理 PAC、订阅或代理凭据；启用原生联网的 CLI 子进程可接收已解析代理，loopback MCP 保持直连并保留原 NO_PROXY。

配置 `COCOGEM_EXTERNAL_EGRESS_HOSTS` 后，宿主可提供外部发布、部署、发布版本或安装的 HTTP 写操作；沙箱自主模式（`workspace_autonomous`）仍按操作申请授权，完全访问（`full_access`）在任务允许时可直接准入。当前实现只在首次请求前检查 HTTPS 和目标名单，默认 HTTP 客户端可能跟随重定向，后续目标未重新检查名单；不要将其视为对整个重定向链的范围保证。完全访问下的原生联网不受此宿主入口约束。真实公开发布与部署尚未验证。

### 本地访问与数据管理

网页使用首次初始化的密码，长度 12–128 字符。随机盐与 PBKDF2-HMAC-SHA256（600,000 次迭代）的派生值写入私有 auth.json，不保存明文。会话使用 HttpOnly、SameSite=Strict cookie，并将 token 的 SHA-256 摘要、CSRF token 与过期时间（绑定当前 auth.json 指纹）原子持久化到私有 sessions.json，24 小时后失效，服务更新重启后在有效期内保持登录；变更请求检查 CSRF、Host 与 Origin，连续 5 次密码错误暂停 1 分钟。「锁定工作空间」撤销当前浏览器会话并同步写入 sessions.json，后台协作继续。

数据目录权限为 0700，auth.json 与 sessions.json 均为 0600。停止服务后整体备份数据目录，恢复前也先停止服务；不要遗漏 SQLite WAL、密码文件、sessions.json 或 `archives/` 冷归档目录。忘记密码时，停止服务并将 auth.json 移到安全备份位置，再启动重新初始化（旧会话随 auth.json 指纹变化自动失效）；数据库保留，网页不提供免密码重置。

#### 历史事件按月冷归档（30 天）

服务在启动时及每 6 小时空闲维护窗口（无活跃 `queued`/`running`/`canceling` Run）自动将超过 30 天（`COCOGEM_EVENTS_ARCHIVE_DAYS`，设为 `0` 关闭）的严格终态（`succeeded`/`failed`/`canceled`）Run 的过程事件 `events` 按月迁移至 `$COCOGEM_DATA_DIR/archives/runs-YYYY-MM.sqlite`（`journal_mode=DELETE`、`synchronous=FULL`、`auto_vacuum=INCREMENTAL`，关闭后无 `-wal`/`-shm` 伴生文件）。归档前校验每个 Run 的写入条数，绝不归档 `interrupted`/`yielded`/`queued`/`running`/`canceling`。

- **`TTL=0` 永久保留**：绝不删除或修改 `messages`、`message_chunks`、`artifacts`、`sources`、`attempts`、`steps`、`runs` 与 `tasks`。
- **空间回收**：新建 `state.sqlite` 默认开启 `PRAGMA auto_vacuum = INCREMENTAL`；历史 `auto_vacuum=0` 老库在空闲维护窗口自动升级并 `VACUUM`；每次归档后执行 `PRAGMA incremental_vacuum` 回收空闲页。
- **透明回读与删除级联**：所有事件历史、SSE 回放、游标与 `skill_read` 轨迹读取在热库为空时透明回落只读冷库（冷库缺失或损坏时 fail-open）；永久删除会话或项目时同步清除对应月库记录并在月库为空时删除文件。

本地存储的消息、捕获来源和工程内容可能敏感。模型服务会收到执行所需问题与片段，搜索服务会收到查询；只处理允许分享的数据。完整威胁边界与漏洞报告方式见 [SECURITY.md](../SECURITY.md)。

## 项目结构

```text
cmd/
  cocogem-server/     本地 Web 服务入口（Composition Root）
  contract/           OpenAPI 生成（仅反射 internal/httpapi/dto）
  checksecrets/       已跟踪文件的凭据扫描
  smoke/              正式服务、持久化和备份恢复检查
  release/            本地候选包与校验和
skills/               唯一源内嵌共享技能资产（embed.go 精确通配 + BOOTSTRAP.md + _shared/ + 可演化的内置技能）
internal/
  domain/             [L5] 零 IO 纯领域实体与不变式（id/workspace/conversation/task/execution/permission/learning/skill）
  storage/sqlite/     [L5] Clean Cutover v2、writerDB 单写 + readerDB WAL 并发读池与按域仓储、30 天按月冷归档
  storage/learningfs/ [L5] 个性化习惯与事实记忆 Markdown + YAML frontmatter 真相源（原子写、脱敏、损坏隔离）
  storage/learningdb/ [L5] 独立可重建 learning.sqlite（FTS5 trigram、可选向量、90 天聚合裁剪与增量回收）
  security/           [L4] 统一安全底座（pathscope 符号链接与敏感路径 / shellast / sandbox Seatbelt & bwrap）
  worktree/           [L4] 候选目录、并发 Git worktree、惰性任务分支与快照 QA
  codehost/           [L4] 2+1 跨平台 PR/MR 提供者抽象（GitHub/GitLab/GenericGit/Custom Hook）
  proc/               [L4] 进程身份和归属核实
  tool/               [L4] 自包含 ToolSpec 宿主工具（registry/fs/exec/web/doc/preview）
  adapter/            [L4] 原生 CLI 与可选外部 HTTP Embedding 适配层（contract/bridge/probe/embedding/claude/codex/agy/pi/opencode）
  context/            [L3] 单一上下文编译器、结构化 Manifest、历史滑窗、Handoff 与分页读取
  session/            [L3] 执行会话引擎（稳定 ContinuityScopeID、指纹、session_delta/v1、ContinuityCapsule）
  skill/              [L3] 注入式三层技能注册表、全局层解压与三方升级保护、习惯外挂渲染器
  app/                [L2] 应用编排服务层（admission/engine/tasksvc/permissionsvc/usagesvc/learningsvc）
  httpapi/            [L1] 薄 REST/SSE/认证传输层与公开 wire 模型（dto/）
  testutil/           仅测试使用的合成 Runner 与假上游服务
web/src/
  app/                应用壳层、路由、模态与流合并状态
  api/                统一类型化 API 客户端（http/system/workspaces/threads/tasks/permissions/client）及生成类型 schema.ts
  features/           按领域拆分的页面与组件（workspace/conversation/tasks/permissions/members/settings/studio/usage/learning）
  components/ui/      通用纯展示原子组件
  lib/                展示、重试、任务状态与交付辅助函数
  styles/             CSS Modules
  test/               前端测试环境
web/e2e/              浏览器行为测试
api/openapi.yaml      生成的 HTTP 契约
scripts/              开发进程与许可工具
examples/             可公开的样例资料
```

入口保留在 cmd/，实现放在 internal/，测试与实现同目录。后端使用标准库 HTTP、显式依赖注入和 SQLite，前端使用 React、TypeScript、Vite。web/go.mod 只阻止 Go 工具遍历 node_modules，不是独立后端模块。

### HTTP 与生成契约

完整接口以 [`api/openapi.yaml`](../api/openapi.yaml) 为准，前端类型为 [`web/src/api/schema.ts`](../web/src/api/schema.ts)，由 `make contract` 生成，不手改。认证入口为 `/auth/status`、`/auth/setup`、`/auth/login`；其余接口位于 `/api/v1`：

| 分组 | 主要接口 |
| --- | --- |
| 服务与配置 | system、system/verify、system/model-options、directories、directories/git-info、settings、bootstrap、auth/logout |
| 空间与成员 | workspaces、agents、agents/{id}、workspaces/{id}/agents（GET）、workspaces/{id}/members/{agentID}（PUT/PATCH/DELETE） |
| 会话与清理 | workspaces/{id}/threads、threads/{id}、trash、threads/{id}/restore、threads/{id}/permanent、threads/{id}/file、threads/{id}/candidates（及 diff/export-branch/apply/discard） |
| 项目与任务 | tasks（全局任务清单）、tasks/delete、usage、workspaces/{id}/overview、workspaces/{id}/studio、workspaces/{id}/tasks、tasks/{id}、tasks/{id}/start、deliveries（无来源的确切交付投影）、tasks/{id}/pr-draft、tasks/{id}/pr/push、completions、actions |
| 补充与问题 | tasks/{id}/inbox（POST）、tasks/{id}/questions、questions/{questionID}/answers |
| 预算与授权 | settings（全局执行权限与未来根预算）、tasks/{id}/budget（内部账本）、threads/{id}/permission-requests、permission-requests/{id}/decisions、threads/{id}/permission-grants、permission-grants/{id}/revoke；旧空间授权/预算写接口退役 |
| 运行与调度 | threads/{id}/runs、runs/{id}、cancel、resume、retry（必填 `step_id` + `Idempotency-Key`） |
| 输出与历史 | runs/{id}/events（SSE）、event-history、messages/{messageID}/content |
| 学习与全局技能 | learning/overview、learning/entries（POST/PATCH/revoke/restore）、learning/settings（GET/PATCH）、learning/embedding/test、learning/rebuild、threads/{id}/learning、skills/global（GET/PUT/DELETE/apply-official/ignore-update/restore-backup/open-dir） |
| 来源与产物 | threads/{id}/sources（POST 导入）、sources/{id}、sources/{id}/original、DELETE sources/{id}、threads/{id}/artifacts、artifacts/{id}/versions/{version}（PATCH 反馈）、export、files/{sourceID} |

配置修改使用 revision/If-Match 防止过期覆盖，提交与交接有稳定幂等标识。提交结果因断网而未确认时，页面保留原请求与重试入口；重试复用原幂等键，不新建重复 Run。SSE 使用持久事件序号重放，刷新、断线和较晚快照不得丢失较新消息或把终态回退为执行中。API、OpenAPI、生成类型、fixtures 和行为测试必须同步。

## 验证与验收

GitHub Actions 在 push 与 Pull Request 时只运行 test 任务：保留 Go 版本和操作系统矩阵，安装依赖后执行 `make test`。构建、契约、浏览器、安全扫描和候选包命令保留为本地验证入口；工作流不执行打包、发布或部署。

| 命令 | 验证范围 |
| --- | --- |
| make test | Node 脚本、gofmt、go vet、全包 race/shuffle、前端 Lint/类型/单元测试 |
| make check-contract | 重新生成 OpenAPI 和前端类型，并检查两文件相对 Git HEAD 是否有差异；未提交的预期改动也会导致失败 |
| make build | 前端生产包及 Web 服务可执行文件 |
| make e2e | 构建、正式服务 HTTP smoke、持久化/备份恢复及隔离浏览器流程 |
| make verify-redesign | 使用临时数据库、独立端口与真实已配置 CLI，验证首问、持久任务导航、全局权限及未来预算不改写既有根账本；默认使用已安装的 Chrome，可用 `PLAYWRIGHT_CHANNEL` 选择其他 channel |
| make probe-cli | 已安装 CLI 对本地假模型和 scoped MCP 的实际协议检查 |
| make probe-isolation | 已安装 CLI 的生产隔离能力检查 |
| make security | 已跟踪文件的凭据检查、Go 可达漏洞扫描及 npm 生产依赖审计 |
| make notices / make release | 第三方许可；本地候选包和 SHA-256，不推送、不发布 |

首次浏览器测试在 web/ 下执行 `npx playwright install chromium`，或用 `PLAYWRIGHT_CHANNEL=chrome make e2e`。浏览器 fixture 服务仅测试启动，不作为产品运行模式。

验收应覆盖以下行为：

- Web 密码与 CLI 凭据独立，既有模型连接配置正确转发，安装与真实连接状态明确区分。
- 全局成员跨空间复用、授权取交集、稳定 ID、运行快照和历史不被编辑改写。
- 路由歧义不误派发；明确收件人直接执行，未指定时交给会话协调者；跨成员协作用只经受控 MCP 的 `handoff_task` 派发，`@` 文本本身不派发工作。
- 研究和工程复核读取确切上游成果，分歧与证据缺口进入最终产物，草稿不冒充交付。
- 工程协作按成员授权写入与测试，路径/哈希/内容限制、独立复测和工程树证据成立；未获写权限时绝不升级。
- 停止、暂态重试、失败重跑、并行会话、重启、显式恢复、权限撤销和不确定进程应保留真实状态；重点验证不重复交接、不复活已取消任务，以及上述重启时未知副作用的缺口。
- 成员重试只执行选中的失败步骤与可继续的后续工作，在原用户轮次内原位替换未完成回复，保留成功同伴、上游引用和候选目录；多个失败成员、请求去重、独立输入隔离及根预算不重置通过行为测试。
- 长正文完整保存并有界读取，SSE 重放与快照合并正确，回收站恢复/过期清理及数据备份有效。
- Enter/换行、IME、`@` 补全、移动端、主题、键盘焦点和可访问性保持兼容；会话提示位于输入框上方，右上角圆形关闭按钮保留草稿且不触发执行。
- 简单问答无任务、原会话升级、任务派生会话、开始请求去重、历史迁移和确切会话交付验收通过行为测试；任务/会话导航、高亮、筛选恢复、文件交付和移动端布局通过浏览器合成旅程。

2026-11-05 本机文件任务实测：macOS 上的 Claude、Codex、Gemini、Pi、OpenCode 已分别通过真实供应商调用的原生文件写入，以及图片内容识别、成品发布和下载字节校验；Claude 另通过现有 Word 论文的读取、修改与 DOCX 下载链路。该证据只覆盖本机安装版本和这些任务，不推导其他 OS 隔离或全部复杂任务质量。

2026-11-07 本机任务触发实测：使用当前 Codex CLI 与既有供应商配置，简单问答、明确不执行、假设讨论均未建任务；明确报告交付请求通过 `promote_to_task` 建立任务并在原会话完成后续执行。该证据覆盖四个合成输入及当前 Codex 安装/模型配置，不推导所有表达、其他 CLI 或 OS 的语义质量。

2026-11-07 本机 Gemini 实测：Gemini CLI 0.67.0、`gemini-3.8-flash` 使用既有连接配置，通过受控读取两份合成文档并比较内容变化，终止结果确认成功。成员重试另经 API 行为及浏览器故障注入旅程验证；本次未重放用户原文件任务，不推导其历史失败的具体上游原因。

真实模型验收可使用[公开合成研究样例](../examples/research-scenario.md)，核对约束、过期信息、来源冲突及未决项是否保留。

自动化与合成模型只能证明被测行为。真实 CLI 安装、真实供应商调用、Linux 沙箱、长期运行及公开发布必须按实际环境另行验证；本产品文档不替代这些实机证据。
