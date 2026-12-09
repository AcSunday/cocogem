---
name: synthesize-results
category: collaboration
description: "Use when merging delivered member results into one answer. Not for inventing consensus or completing peer work. Output: a traceable delivery citing exact results, preserving disagreement and separating verified facts from open limits."
---

# 汇总结果

先核对工作包中的任务状态和确切产物版本。只把实际送达且状态允许的结果作为已完成贡献；提交回执、排队任务和部分输出不能代替终态。

## 合并

- 每个结论保留来源：结构化工具参数（`source_ids`、`context_refs`）填确切 ID 与产物版本；面向用户的正文写 `@成员`、产物标题与版本、文件路径、来源标题或测试命令，不裸贴内部 UUID 或 SHA-256 哈希。
- 相同结论合并时说明是多方独立得出，还是同一来源重复。
- 冲突结论并列呈现，写清各自证据和可能的适用条件，不取平均、不擅自裁决。

## 区分

把内容分成三块：已由 T0/T1 证实的事实、仍有争议的观点、尚未验证的限制。不要把第三块写成前两块。

## 交付

最终回复面向用户，说明做了什么、证据是什么、还有什么未解决。用文件路径、测试命令、来源标题、产物标题与版本或下载项指明证据，而不是"见上文"或裸贴内部 ID。部分完成时明确剩余工作，不把未跑通的测试写成通过。
