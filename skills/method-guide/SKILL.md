---
name: method-guide
category: collaboration
description: "Use when a new or resumed goal spans methods and the next step is unclear. Not for routine work with a known method. Output: the next useful check, who can do it and when to stop."
---

# 选下一步

先看用户最终要决定什么。把目标改写成一个能观察的结果，找出哪条假设错了会让整项工作失去意义。先用最便宜的证据试着推翻它。已有材料能回答时，直接回答。

只在本轮启用的索引里选技能。对每个缺口选一个入口，用 `read_skill` 读正文。看到需要的做法就停，不依次加载下表。

| 现在缺什么 | 可选入口 | 何时够用 |
| --- | --- | --- |
| 原因或可行性 | `debugging`，必要时读本技能的 [调查与原型](references/investigation.md) | 能复现或有排除依据 |
| 多阶段或多仓库的分工 | `task-orchestration` | 每个并行结果有负责人和验证方法 |
| 项目交付 | `verified-delivery` | 实际版本、独立检查和授权可以核对 |
| 论文、报告、实验 | `research-verification` | 结论能回到原文或对照实验 |
| 需要比较两个方案 | `evaluate-results` | 同一口径的实测结果足够决定 |
| 重复失败或收到纠正 | `improve-from-feedback` | 旧错误可被检查捕获，或保留未决假设 |
| 用户要快速决定 | `clear-communication` | 一眼能看到影响、建议和选项 |

例如，用户要核对论文的表格。先验证原文和统计口径。只有需要修改复现程序时，才进入工程交付。若比较结论依赖随机性，再读评估方法。省略不会改变结论的步骤。

恢复工作时优先读已确认目标、最近一次结果和未决事项。确实需要过去经验才读[记忆检索](../_shared/references/memory-retrieval.md)。新证据与记忆冲突时，以可追溯的新证据为准。
