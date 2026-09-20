# 批次三十三：工作台认知收敛第二轮（词表单源 v2 + 表单分层 + 英文枚举清零）

状态：已实施
日期：2026-09-20
前置：批次二十六（控制台 UX 骨架：导航分组/人话路由卡/总览行动台）、批次三十一（前端单源化）
审计：探索代理 7 节现状报告在案；方案 A 经用户拍板（2026-09-20）

## 0. 范围与红线

剩余认知成本集中在工作台面四个高频流的具体细节，不在页面结构。**平台管理组
（专家/技能/MCP/插件/诊断链/配置）文案不动**（批次二十六裁定：包作者词汇准确性
优先）；本轮平台组只修一处 bug（ChainsView 假加载空态），不碰任何列文案。

否决项：全站统一文案目录（违背上述裁定）；统一意图框一句话发起（依赖后端意图
解析，远期）；链编排画布化（作者工具 YAGNI）；自然语言转 cron（需 LLM 介入）。

## 1. M1 词表单源 v2（utils/vocab.ts 扩容）

现状 vocab.ts 只覆盖 policy_mode；entry 一词三译已漂移（发起弹窗「查询」vs 自动
化页「问询」）。扩容四组映射 + 消费方收口：

- `ENTRY_PLAIN/entryPlain`：incident→报障 / patrol→巡检 / query→**查询**（以发起
  弹窗口径统一）。消费：SessionHeader、EventTimeline、AutomationsView（删本地
  entryLabel）、AutomationFormDrawer 选项、AutomationSuggestCard。
- `REQUEST_TYPE_PLAIN/requestTypePlain`：request_type 是**开放枚举**（专家自由填
  kill/restart/tune/fsck…，见 heal-plan.md），已知值映射 + 未知回落原值。**L4 双
  确认短语保持原值不动**（后端按原值校验）——人话仅用于展示位，原值进 Tooltip。
  消费：ApprovalsView 操作类型列、ApprovalCard Tag、PlanReportView Tag。
- `RUN_STATUS_TAG`：自动化到点运行状态自 AutomationsView 迁入（consumer 渲染 Tag）。
- `VERDICT_STANCE_META`：合议立场自 VerdictCard 迁入（VerdictCard/ReportCard 改
  向 vocab 取，删 STANCE_META 导出）。
- 文件头约定改分级：工作台组强制走词表、共享组件建议走、平台组维持不消费。

## 2. M2 自动化表单两段式（AutomationFormDrawer）

11 字段平铺 → 基本段 5 项按用户心智排序：名称 → **任务内容**（原「到点会话输
入」上提）→ 触发方式+时刻（cron 模板/预览保留）→ 入口 → 目标机；高级选项折叠
（antd Collapse 单项 **forceRender**，防 CreateSessionModal 同款懒挂载缺值坑）：
执行专家 / 执行策略 / 重叠策略 / 次数上限。默认值与提交 payload 不变；建议卡
草稿预填不受影响（字段名不动）。

## 3. M3 诊断时间线分层

- 入口英文清零（M1 落地）。
- agent_slug 卡面人话名：新建 `hooks/useExpertNames`（slug→专家 name，名册未加载
  懒拉一次、失败回落 slug 尾段不重试不阻塞）；消费：StepNode 卡面、StepTree、
  SpecialistGroup（替代 shortName）、ThoughtStream（过滤 Segmented 标签+行归属）。
  raw slug 保留在数据层与 Tooltip，展示层换名。
- 工具调用 args 默认收起：ObservationFeed 两处（ToolCallRow/RoundBlock）args JSON
  由常驻 pre 改为一行摘要+点击展开（ArgPre 小组件）；tool-result 输出与终端块不动
  （排障深度保留）。

## 4. M4 审批/自动化列表收口

- 审批单号 220px 全串 → 短码 `appr-{caseID 段}`（split 截断，既有 e2e/vitest 断言
  的 `appr-a` 形态天然不受影响），Tooltip+复制仍给全串。
- 自动化运行历史「会话」列 session_id 全串 → 前 3 段短码 + Tooltip，点击深链不变
  （assetNavStore.openSession 复用）。
- request_type 人话列（见 M1）。

## 5. M5 空态与杂项

- SessionList 侧栏空态加行动引导（原来光秃「暂无会话」）。
- **修 bug**：ChainsView 表格 emptyText 是永久 Spin（空列表也假加载）→ BianqueEmpty，
  并删表格外重复的空态块。
- SkillsView 表格补 BianqueEmpty 空态（只换空态组件，8 列文案不动）。
- ThoughtStream 空态「等待 agent 推理」→「等待专家开始推理」。

## 6. 验收

- utils/vocab.test.ts 扩容：entry 三型全覆盖/未知回落原值、request_type 已知映射+
  兜底、RUN_STATUS_TAG/VERDICT_STANCE_META 与既有消费词一致。
- `pnpm vitest run` 全绿 + `make console-build` + e2e 全量（8933 隔离端口）。
