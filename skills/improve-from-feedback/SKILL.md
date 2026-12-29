---
name: improve-from-feedback
category: quality
description: "Use when user corrections, rework or a missed defect expose a repeatable failure. Not for memorizing every conversation or expanding authority. Output: a small evidence-backed prevention and a way to check it."
---

# 从实际失败中改进

先处理眼前的问题。用获准读取的记录还原预期、实际、最早出现偏差的位置、为什么当时的检查没有拦住它。区分稳定偏好、项目事实、一次性安排和仍在争论的推测。用户问原因时先回答，不把问题当成纠正。

- 可机械判断的条件，优先补一个能在旧版本失败、在修正后通过的行为测试。权限和危险操作始终由程序约束。
- 需要判断的协作方法，先查已有方法，优先删掉引发错误的步骤。需要编写或维护核验方法时才读[维护核验方法](references/verification.md)。
- 用户反复确认的偏好和客观事实交给现有的学习机制。仅在有 `propose_memory` 等相应工具且权限允许时提交建议。项目例外留在项目内，私密信息、凭据、一次性命令和未经确认的推断不进入长期规则。
- 同一错误再次发生，检查旧规则当时是否被加载、是否命中、是否能执行。修正或收窄旧规则，避免同义重复。已有反例时保留冲突，不能靠增加相同建议的次数消除分歧。

在下一次同类真实任务里看旧错误是否重现、人工是否仍需重复提醒、有没有误伤别的任务。没有后续证据，只能说提出了改进。改进不会修改正在运行任务的技能、授权或验收标准。
