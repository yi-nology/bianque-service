# 工具输出溢出取回走授予制而非隐式注入

- 日期：2026-10-11（批次二百八十五）
- 状态：已实施
- 对标：deepseek-harness spill seam（Service Definition / Provider / Consumer 三角色，
  locator+retrieval hint+检索工具三件套）

## 背景

budgetTool（批五十六）超预算已做「头尾截断+全文落盘 data/spills/<session>/」，但
截断提示里给模型的是**服务器本地文件路径**——模型没有任何工具能读回，提示形同虚设
（dsh 三件套里扁鹊只有前两件的一半：落盘有、locator 语义错、检索工具无）。

## 选项

1. **read_spill 自动注入给所有 agent**：最省事，但违背 2026-10-07 兼容清扫确立的
   「内置工具唯一来源=agent.yaml platform 授予」纪律——隐式工具面正是当时删掉
   legacy slug 注入通道的原因（工具清单不可审计、授予面与能力声明不同构）。
2. **授予制（选定）**：read_spill 进 builtinRegistry，暴露面=各包 agent.yaml 显式
   platform allow 声明；hub os-basics 六 LLM 专家 + 平台侧 _shared generalist/explore。
3. **不做模型面取回，只做控制台人工查看**：补 API+前端即可，但丢掉 dsh 模式的核心
   价值——模型自助取回中段证据（报错栈/关键行）不重放昂贵远端采集。

## 决定

选 2，并配两件：①截断提示双形态——retrievable（该 agent 实际被授予 read_spill）时
提示带 spill 定位符（裸文件名，不泄漏服务器路径）+取回指引；未授予时保持存量落盘
路径提示（提示与能力面同构：不引导模型调用它没有的工具）；②system-patrol 不授予
（kind=engine 无 LLM 工具面，采集走编排面直调，提示保持路径形态）。

## 理由

授予制多付的成本=hub 内容手术（六份 agent.yaml+版本+CHANGELOG+index+validator+
seed-sync），换来的是工具面可审计纪律不破例；retrievable 探测在 toolsFor 装配点
（builtins 名单在手），零额外状态。会话隔离三重守卫（ctx 归属+定位符单段净化+路径
前缀校验）与 limit 钳制（缺省 8K/上限 16K）防「分页取回」退化成「全文重塞」。

## 后果与拆除条件

- hub 手术教训钉档：agent.yaml 键序不定（k8s-health/system-patrol 的 dispatch_allow
  先于 tools），按 dispatch_allow 锚点批量插入会打进顶层映射炸 YAML——授权面插入
  必须锚 tools 列表本体；kind=engine 专家无工具面不授予。
- 存档保留是按数（32 份/会话）不是按龄：真实磁盘增长出现后再上按龄清理（dsh
  retention-period 同款），触发器=data/spills 体量进运维视野。
- 前端「全文已存档」徽标+控制台取回面挂账批二百九十一（需 IDL 端点）。
