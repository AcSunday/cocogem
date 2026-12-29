---
name: task-orchestration
category: collaboration
description: "Use when a task needs delegation, review or synthesis across members. Not for a direct answer one member finishes alone. Output: a lane (solo, relay review, durable parallel task) plus the exact roster and a decidable delivery condition."
---

# 编排任务

先确定用户要解决的问题、允许范围和可判定的交付条件，再决定是否需要其他成员。能直接完成的简单任务不必增加交接。

## 怎样分工

拿不准时才读 [共享分工参考](../_shared/references/lane-selection.md)（通过 `read_skill`，`skill_id="_shared"`，`resource="references/lane-selection.md"`），结合可逆性、影响面、证据和任务跨度选择分工方式。

- 局部、可逆、证据充分 → 单人直达。需要自动推送或自动验收时，预留独立核验步骤。改项目时按需读取 `verified-delivery`，调研、论文、复现实验时按需读取 `research-verification`。只使用已启用的技能。
- 有风险但边界清楚 → `handoff_task(mode="relay")`（默认首选）交给执行者，由执行者直接找独立复核者或测试角色（同线程同工作根内完成，复核与测试步以实际授权为准，不把测试工作再转交给其他成员）。
- 跨阶段、可并行、需独立工作树与看板追踪 → 升级为持久 `Task` 后用 `delegate_task` 拆出独立子任务（同轮可连续调用多次；本轮返回后由宿主自动挂起，待所有子任务收敛后自动唤醒汇总）。严禁用 `delegate_task` 做代码审查、QA 测试或简单问答接力。

## 名册

只从本轮实际可用的名册里选人，按职责、能力和实际工具授权匹配，不按名字或 CLI 品牌推断角色。用户明确点名的成员优先。没有合适成员时说明缺口，不要虚构一个。

先看能力和独立性，再比较成员的思考深度与已知输入、输出单价。简单判断优先交给能胜任的低成本成员。遇到跨系统影响、实质分歧或反复失败再提高推理深度。未知费用不能按免费计算，不能自行改变用户的模型设置。

## 交付条件

在交接前写清：要产出什么、如何判定完成、允许改哪些范围、需要什么证据。先查证可自行解决的不确定性。只有存在会改变目标的取舍时才向用户澄清。

多阶段、跨仓库、暂停或恢复时，按需读取[长任务与恢复](references/long-running.md)。恢复时先确认已生效的结果，重试只针对未完成的部分。
