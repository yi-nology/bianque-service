// Package model 定义扁鹊的全部持久化表（数据层）。
//
// 约定：JSON 列一律 json.RawMessage + serializer:json + type:text——双方言
// （SQLite/PostgreSQL）同构；时间比较在应用层做，不使用数据库时间函数（Phase① §6.0）。
//
// 本文件曾把 47 个 struct / 约 60 张表堆在单文件（1036 行），改为**按域分文件**：
// 每个文件一个业务域，改一个域不必读全包。分域清单如下（新增类型请归入对应域）。
//
//   - session.go — 会话域：一次交互的生命周期载体（会话行 / 环节 / 输入 / 目标 / 分享 /
//   - approval.go — 审批域：执行前的唯一硬门。审批单与「审批前请求快照」配套。
//   - event.go — 事件域：append-only 事件审计表（SSE 与审计的共同事件源，禁止 UPDATE）。
//   - platform.go — 可插拔平面：专家 / MCP server / 插件的 DB 状态
//   - credential.go — 凭证域：AES-256-GCM 信封密文落库；明文永不进本表，也不回 API。
//   - eval.go — 评测域：金标准评测集 / 运行 / 用例结果。
//   - automation.go — 自动化域：定时任务与其运行记录。
//   - alert.go — 告警域：告警事件、路由与入站 webhook 源/事件。
//   - chain.go — 诊断链域：链模板与断点续跑状态。
//   - identity.go — 身份与配额域：用户 / 团队 / 成员 / 邀请码 / 配额用量 / 系统设置。
//   - audit.go — 审计与运维域：行为日志、防篡改审计链、迁移版本、实例心跳。
//   - memory.go — 记忆域：记忆原子与其分页游标。
//   - im.go — IM 通道域：通道定义与用户绑定。
//   - ticket.go — 外部来源接入域：工单来源与链接、用户反馈。
//   - artifact.go — 产出物域：报告/附件等产物及其版本；诊断大脑基线分布。
//   - invocation.go — 工具调用账本域：调用身份与执行进度（kernel invocation.Store 的落点）。
//   - effect_gate.go — 副作用闸域：幂等键级状态 + 资源级栅栏（kernel sideeffect.Store 的落点）。
package model
