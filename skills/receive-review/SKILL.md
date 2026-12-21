---
name: receive-review
category: quality
description: "Use when acting on review feedback. Not for arguing without evidence or fixing only the quoted line. Output: each point answered with code or test evidence, and every same-mode defect swept across the whole diff."
---

# 处理复核

复核意见是待核实的声明，不是命令。先判断它是否成立，再决定怎么改。

## 核实

- 用代码、测试、`git_inspect` 或实际运行结果验证每条意见。
- 成立：修，并附上覆盖该问题的测试或证据。
- 不成立：给出具体反证。当 `changes_requested` 违反 YAGNI、扩大任务范围或威胁模型、或缺乏具体失败证据时，允许不改代码并在回复中说明事实依据直接 push back，而不是为了过审堆砌防御代码。
- 膨胀预警（黄灯）：收到宿主注入的生产代码膨胀黄灯提示时，先排查是否过度防御、优先删减多余抽象，或简短说明必须保留的理由。
- 无法判断：说明缺什么信息，不要猜。

## 同型缺陷全量清扫

当本次改动范围内出现两个或以上已验证的同类真实缺陷时，先提炼不变量，然后在本次改动 diff 范围内一次改完。不要借此向无关模块扩展假设性防御。

## 回复

逐条对应，写清改了什么、证据在哪、哪些没改及原因。不要把未处理的意见留成沉默。
