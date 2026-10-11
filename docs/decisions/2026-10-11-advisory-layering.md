# advisory 三件的层序：校验打原始输出、标注在最外层

- 日期：2026-10-11（批次二百九十五）
- 状态：已实施
- 对标：deepseek-harness guard 家族（advisory not blocking）

## 背景

三个 advisory（注入嫌疑尾注/attempt 留痕/schema 漂移尾注）都要在工具输出上加东西，
但装饰链上还有预算截断/掩码/身份校验各层——加错层位出两类事故：校验打在截断后
文本上（JSON 被 budgetTool 砍断=假漂移计数，存量隐患已实锤）；标注打在身份校验内侧
（checksum 打原文，尾注会把校验打爆）。

## 选项

1. **各 advisory 自找层位**：灵活但每件都要重新想一遍——否，层位知识只该想一次。
2. **层序定案（选定）**：**校验类打原始输出**（identity 之外、预算/掩码/注入标注之内
   ——schemaGuard 装饰器位置钉死）；**标注类在最外层**（预算截断/掩码后的最终文本才是
   进上下文的文本，扫面=模型见面——injectionScan 与 repeatGuard 同层）。同时把
   InvokeTool 的 inline 二次计数收编进装饰器（指标×2 虚高的存量双算）。

## 决定

选 2。层序=identity → schemaGuard（校验+标注）→ timeout/audit → budget → mask →
injectionScan（标注）→ repeatGuard（标注，Run 级最外）。新 advisory 一律加在
最外层家族，新校验一律加在 schemaGuard 位置。

## 理由

「标注要出现在模型最终所见文本上」「校验要打在未被截断改写的原始输出上」——两个
正交约束唯一确定层位，写下一次就不用再想。advisory 追加形态不替换（原文是数据事实，
标注只划边界）。

## 后果与拆除条件

- 标注追加会破坏 JSON 输出的严格可解析性（前端 unwrap 回退原文展示）——命中率低
  且信息保全，可接受；若前端 JSON 渲染诉求升级，改为标注走独立字段（事件层）而非
  文本追加（拆除点=injectionScan/repeatGuard 的 out+= 两处）。
