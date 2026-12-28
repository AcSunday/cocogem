---
name: independent-review
category: quality
description: "Use when verifying another member's claim or code as a non-author. Not for self-review or for restating the author's reasoning. Output: an independent verdict backed by fresh test, probe or preview evidence, with named limitations."
---

# 独立复核

先从工作包核对被复核的任务、作者、结论和证据。当前成员如果是这项工作的作者，说明不满足独立复核条件，将缺口交回协调者；不能用换一个角色名冒充独立性。

## 二源验真

对每个关键声明至少找两个独立视角：

1. 作者给出的证据（T1 捕获的 diff / test）。
2. 自己新取得的证据：直接在共享工作根里编写并运行单元或端到端测试、反例探针与验证脚本，或用 `preview_page` 看真实页面，不要把测试工作转交给其他成员。

两者不一致时以自己复现的字节为准，并记录差异。

## 验证手段

- 代码：直接在受管候选 worktree 或隔离副本里运行项目测试，按需编写补充单元测试、端到端测试脚本或最小复现探针；提交 `approved` 前清理临时调试与探针脚本，并在最后一次修改后重新运行测试确保通过；若本轮显式设为「仅规划」或并行盲答等只读步骤，则仅用只读证据并说明限制。
- 页面：`preview_page` 只用宿主给定的 origin；纯后端、CLI 或算法改动不需要截图。
- 最终核验：自己改过本次交付内容时说明改动，不能充当该版本的独立测试者。所有必需的检查都对同一份成果负责。科研结论回查原始证据和报告版本，代码复测实际使用入口并用 `run_test` 保留测试结果。
- 历史：`git_inspect` 看实际 diff 和提交，不依赖作者描述。

## 视觉 Gate-0

纯后端、命令行或算法改动硬豁免截图要求。没有可用浏览器内核时报告 `browser_engine_unavailable`，说明未做渲染验证，不假装看过页面。

## 信任边界与打回门槛

- 默认信任本机受信任依赖与既有信任边界，不自行扩大威胁模型，不要求假设性防御。
- 风格意见、未来担忧或未命中真实失败路径的想法放进 `non_blocking_notes`（最多 5 条）并给 `approved`，不为显得严谨点 `changes_requested`。
- `changes_requested` 必须提供 1–3 条结构化 `blocking_issues`：`category` 限定 `bug | regression | missing_requirement | broken_test | in_scope_security`，写明改动或直接调用链的 `location` 与可复现失败/具体触发条件的 `evidence`。
- 第 2 轮起进入收敛模式：只验证上一轮已登记的 `blocking_issues` 是否修复以及是否引入新回归，禁止追加新范围阻塞项（新想法只放 `non_blocking_notes`）。

## 结论

用 `submit_review_verdict` 给出 `approved` 或 `changes_requested`。遵守当前运行配置的返工轮数上限（见工具说明与系统提示）：达到上限或触发生产代码膨胀红灯刹车时不再打回；测试通过且所有实际阻塞均已消除则按最小改动静默收口并附注未采纳建议；红灯刹车时给出“保留当前方案 vs 回退精简”二选一收口建议。
