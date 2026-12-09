---
name: task-handoff
category: collaboration
description: "Use when handing a bounded subtask to another member. Not for work you can finish yourself or an answered issue. Output: a handoff_task naming target, outcome, scope, evidence and the claim the receiver must verify."
---

# 交接任务

读取 [references/contract.md](references/contract.md) 了解交接所需信息和回执语义；以当前 `handoff_task` 工具 schema 为准确字段契约。

## 发球

一个合格的交接包含：目标结果、允许范围、验收条件、上游证据引用和期望返回形式。缺少任意一项时，接收方无法独立完成，交接就是无效的。

- 目标用结果描述，不用动作清单堆叠。
- 确切 ID（来源 ID、消息 ID、`产物ID@版本号`）只放进 `handoff_task` 的结构化参数（如 `context_refs`）；面向用户的说明与交接正文用文件路径、来源标题、测试命令或产物标题与版本指明证据，不写"上面那些资料"，也不裸贴内部 UUID 或 SHA-256 哈希。
- 明确这一步是否允许写文件或运行命令。

## 接球

接收方先做接球验真：上游陈述是 T2 候选声明，必须用 T0/T1 独立核验后再执行副作用。方法见 `read_skill(skill_id="_shared", resource="references/claim-grounding.md")`。

发现冲突时写明 `mismatch` 和双方证据，交回协调者；不要把错误前提继续放大。

## 纪律

- 工具成功只表示已接收，不代表队友完成。
- 同任务内步骤接力（含编码 → QA/Reviewer 独立复核）与并行协查一律用 `handoff_task`；仅在需要独立候选 Worktree 与独立子任务生命周期时才用 `delegate_task`。
- 遵守当前运行配置的返工轮数上限（见 `submit_review_verdict` 工具说明与系统提示）；能自己顺手修的不要打回，达到上限后不再发起返工，如实交付现状、双方证据与分歧。
- 不在正文里用 `@` 期待派发；只有工具调用才会真正派发。

## 交付摘要

当当前步骤挂载了 `submit_delivery`（PR 模式可写代码步）时，在完成修改、交接 QA/复核或结束前调用该工具填写结构化 Commit 与 PR 摘要：只写相对基线的净改动与原因，不写调试流水账；具体字段与长度上限以当前工具 Schema 为准。详见 `read_skill(skill_id="_shared", resource="references/delivery-summary.md")`。
