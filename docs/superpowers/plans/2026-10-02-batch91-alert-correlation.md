# 批次九十一 · 告警关联降噪 + 事件→记忆沉淀 实施计划

> **执行方式**：executing-plans 内联执行。步骤 checkbox 跟踪。
> **纪律**：改完即提交（并行会话会卷 index）；CGO_ENABLED=0；e2e 改后 bash -n + 全量。

**Goal**: 同拓扑键告警窗口内聚组（首条建会话余者挂组注入）、部署类 webhook 事件摘要附进告警
输入（变更-告警归因）、webhook 事件源 sink=memory 沉淀事实卡候选（needs_review 审批态）。

**Architecture**: 关联组插在风暴合并之前（correlate→merge→新建三级）；关联键=host 回落
labels.cluster，落库 `bq_alert.correlation_key` 供 UI/溯源；conf `alert.correlate_window`
缺省 0=关（不改存量会话拓扑）、`alert.change_sources` 缺省空=关。事件沉淀走既有签名去重
（repo.CreateMemoryAtom）+ needs_review（机器生成不直接生效，与蒸馏晋升同纪律）。

**Spec**: docs/PHASE4_PLAN.md 批次九十一；差距报告 G1b+G14。

### Task 1: 关联组 + 变更关联（alert_svc/models/conf/status + 单测）→ 即刻提交

- [ ] status.go：`AlertCorrelated = "correlated"`（注释提醒 CAS Where 同步——本特性不经 CAS）
- [ ] models.go Alert：`CorrelationKey string gorm:"size:128;index"`（host/cluster 拓扑键）
- [ ] conf Alert：`CorrelateWindow Duration`（缺省 0=关）+ `ChangeSources []string`（缺省空=关；
  变更回看窗固定 30m 常量，不做旋钮）
- [ ] alert_svc：`SetCorrelation(window, sources)` 注入；claim 落 correlation_key；
  `tryCorrelate`（非 critical、键非空、窗内有 session_created/correlated 行→注入该会话+
  行转 correlated；失败放行新建）；`recentChangeBlock`（名单内事件源 accepted 事件
  ≤5 条×120 字，logredact 后拼「最近变更」附块，仅新建路径携带——merge/correlate 注入
  不重复带）；emit 增 correlated 标记；AlertWebhookResult.Correlated
- [ ] 单测：alertCorrKey 双态+脏键；tryCorrelate 首条放行/次条挂组/critical 直建/窗过期新建；
  recentChangeBlock 名单过滤+脱敏+无命中空
- [ ] 装配点接线（NewAlertSvc 调用方 SetCorrelation）+ `go build/test ./internal/...` 绿 → git add 定点提交

### Task 2: webhook sink=memory（IDL+models+memory_svc+webhook_svc+单测）→ 即刻提交

- [ ] idl/webhook.thrift：WebhookSourceView/Create/Update 加 `sink`（string，注释 空=会话|memory=事实卡候选）→ `make idl-gen`（hz update 增量）→ 检查 diff 仅增量
- [ ] models：WebhookSource.Sink；MemoryAtom.CreatedBy 注释补 event
- [ ] memory_svc.CreateFromEvent（锚点 host|cluster 必填、assertion 截 500、Kind=fact
  Importance=low、Status=needs_review、CreatedBy=event、repo 签名幂等、置脏）
- [ ] webhook_svc：Sink 校验（""|memory）；Ingest 分流——memory 支路锚点缺失拒
  （新拒绝原因 no_anchor）、CreateFromEvent 幂等、留痕照走；SetMemory 注入
- [ ] handler 平移 sink 字段（biz/handler create/update/view 三处）
- [ ] 单测：CreateFromEvent 幂等/锚点校验；Ingest sink=memory 落 needs_review+不建会话+无锚点拒
- [ ] 绿 → 定点提交

### Task 3: e2e A87 + 全量复跑

- [ ] A87 段（独立实例，correlate_window=2m + change_sources）：同 host 三指纹→1 会话
  （1 created + 2 correlated + 注入排队）；critical 同 host→独立新会话；部署事件→告警
  会话输入含「最近变更」；sink=memory 事件→bq_memory_atom needs_review + 重复事件幂等
- [ ] bash -n + 全量（8939）；闪失归属核查（并行在途面不计账）
- [ ] 提交 e2e；更新记忆
