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

- 代码：直接在共享候选 worktree 或绑定工作区里运行项目测试，按需编写补充单元测试、端到端测试脚本或最小复现探针；提交 `approved` 前清理临时调试与探针脚本，并在最后一次修改后重新运行测试确保通过；若本轮显式设为「仅规划」或并行盲答等只读步骤，则仅用只读证据并说明限制。
- 页面：`preview_page` 只用宿主给定的 origin；纯后端、CLI 或算法改动不需要截图。
- 历史：`git_inspect` 看实际 diff 和提交，不依赖作者描述。

## 视觉 Gate-0

纯后端、命令行或算法改动硬豁免截图要求。没有可用浏览器内核时报告 `browser_engine_unavailable`，说明未做渲染验证，不假装看过页面。

## 结论

用 `submit_review_verdict` 给出 `approved` 或 `changes_requested`。返工必须指出文件、失败命令或缺失证据；遵守当前运行配置的返工轮数上限（见工具说明与系统提示），达到上限后不再打回，如实交付分歧。
