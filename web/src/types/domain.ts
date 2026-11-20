// 领域词表：状态机/事件类型联合 + SSE 帧形状 + 时间线视图模型。
// 状态词表与后端状态机同源；事件词表与 internal/engine/eventbus/eventbus.go L27-38 同源。
import type { ApprovalView, StepView } from './api';

export type SessionStatus =
  | 'created'
  | 'running'
  | 'waiting_approval'
  | 'succeeded'
  | 'failed'
  | 'timed_out'
  | 'cancelled';

export type StepStatus =
  | 'created'
  | 'running'
  | 'waiting_approval'
  | 'approved'
  | 'rejected'
  | 'expired'
  | 'cancelled'
  | 'succeeded'
  | 'failed';

export type ApprovalStatus = 'pending' | 'approved' | 'rejected' | 'expired' | 'cancelled';

// 执行策略模式（spec 2026-09-14-policy-modes-audit-gate-design；与 internal/engine/policy 同源）。
export type PolicyMode = 'confirm' | 'auto' | 'plan' | 'full';

// 结论合议三值裁决（verdict_judged 事件 stances / 报告 verdicts 字段；spec 2026-09-15-verdict-judge-design §6）。
export type VerdictStance = 'adopt' | 'dispute' | 'reject';

// 事件词表运行时清单：SSE 帧带命名 event 字段，EventSource 需按类型注册监听。
// 与 eventbus.go 词表 + 调度器/执行器附加类型（tool_call/tool_result/execution_*）同源。
export const EVENT_TYPES = [
  'session_created',
  'intent_routed',
  'dispatch_denied',
  'spawn_started', // 派工生命周期起（批次二百四十一 R4 笼子四）：spawn_id/caller/target/mode/detail
  'spawn_finished', // 派工收口：status=ok|error|timeout + latency_ms（spawn_id 配对）
  'step_started',
  'step_finished',
  'report_validated',
  'report_violation',
  'approval_requested',
  'approval_decided',
  'approval_expired',
  'execution_dryrun',
  'session_finished',
  'reasoning',
  'text',
  'reasoning_delta', // 思考流式增量分片（真流式）：生成中逐片到达，权威 reasoning 快照到达即吸收
  'text_delta', // 正文流式增量分片（真流式）：seq 单调、text=分片非快照
  'tool_call',
  'tool_result',
  'todo_updated', // 任务清单变更（执行进程浮层数据源）：todos=完整清单，done/total=完成数/总数
  'memory_recalled', // 记忆召回留痕（批次一百三十五，诊断大脑海马区数据源）：chars/preview
  'report_delta', // 报告增量流（SSE 真打字机）：seq/total/text，按 seq 归并、终态权威报告覆盖
  'execution_result',
  'execution_error',
  'llm_usage',
  'model_fallback', // 选模档案悬空回落留痕（批次二百五十二）：profile/returned_model——本轮按缺省链跑，显形不静默
  'operation_audited', // 操作审计门逐次裁决留痕（spec 2026-09-14）
  'alert_received', // 外部告警接入留痕（A2 告警驱动面，spec 2026-09-14）
  'verdict_judged', // 结论合议裁决留痕（spec 2026-09-15-verdict-judge-design §8）
  'chain_node', // 链节点执行留痕（path/节点类型/状态；path 与画布节点 id 同构，运行时拓扑数据源）
  'chain_graph_started', // 图模型：图开始执行（node_count/edge_count）——批次四百二十二前端消费
  'chain_graph_completed', // 图模型：图执行完成（executed/skipped/waves/aborted：被中止的原因）
  'chain_node_var_unresolved', // 图模型：节点模板引用了**未解析**的变量（不静默——模板写错的唯一显式信号）
  'chain_node_retried', // 图模型：节点级重试发生（瞬态错误；attempt/max_attempts）
  'chain_condition', // 链内 condition 节点判定留痕（field/op/value/命中分支）
  'chain_gate_requested', // 链内 approval 节点提请人工闸门
  'chain_parallel', // 并行子图起跑标记
  'chain_execute_blocked', // execute 节点被拦降级
  'notify_skipped', // notify 节点降级（有损不阻塞）
] as const;

export type EventType = (typeof EVENT_TYPES)[number] | (string & {});

// SSE 帧即 eventbus.Event 的 JSON（internal/engine/eventbus/eventbus.go L14-23）。
// created_at：REST format=json 回填形（model.Event 序列化）才有的字段——与 occurred_at
// 同一时间戳的旧名，入口处经 normalizeWireEvent 归一到 occurred_at（二百一十一）。
export interface WireEvent {
  id: number;
  type: EventType;
  level: 'info' | 'warn' | 'error' | (string & {});
  session_id: string;
  case_id?: string;
  step_id?: number;
  payload?: Record<string, unknown>;
  occurred_at: string;
  created_at?: string;
}

// ── protocol.Report 的 TS 镜像（internal/engine/protocol/report.go L147-170）──

export interface EvidenceVM {
  tool: string;
  snippet: string;
  interpretation: string;
}

export interface RecVM {
  action: string;
  steps: string[];
  requires_execution: boolean;
  requires_approval: boolean;
  /** 编目变更块出处（批次九十五「受审执行」）：命令本体来自受审编目；空=未编目自由处方 */
  change_ref?: string;
}

// ── 报告图表（protocol.Report.charts；utils/charts.ts 归一后的干净形态，组件只画）──

export interface ChartItemVM {
  label: string;
  value: number;
}

export interface ChartPointVM {
  t: string;
  v: number;
}

export interface ChartSeriesVM {
  label: string;
  points: ChartPointVM[];
}

export type ChartNodeStatus = 'ok' | 'warn' | 'down';

export interface ChartNodeVM {
  id: string;
  label: string;
  status?: ChartNodeStatus;
  group?: string;
}

export interface ChartEdgeVM {
  from: string;
  to: string;
  label?: string;
  status?: ChartNodeStatus;
}

// 时间线事件（kind=timeline）：time 是展示字面（"14:02"/"12s"），协议不解析时刻语义。
export interface ChartEventVM {
  time?: string;
  label: string;
  status?: ChartNodeStatus;
  desc?: string;
}

export type ChartSpecVM =
  | { kind: 'pie'; title: string; unit?: string; items: ChartItemVM[] }
  | { kind: 'line'; title: string; unit?: string; series: ChartSeriesVM[] }
  | { kind: 'bar'; title: string; unit?: string; series: ChartSeriesVM[] } // 柱状图：类目对比，多系列=分组柱
  | { kind: 'topo'; title: string; nodes: ChartNodeVM[]; edges: ChartEdgeVM[] } // 拓扑图：部署/依赖关系，节点按 group 分层列排
  | { kind: 'timeline'; title: string; events: ChartEventVM[] }; // 时间线：故障演进/执行时序，纵向事件列

export interface PlanReport {
  agent_name: string;
  domain: string;
  symptom: string;
  conclusion: string;
  evidence?: EvidenceVM[];
  charts?: ChartSpecVM[];
  impact?: string;
  recommendation?: RecVM;
  request_type?: string;
  risk?: string;
  rollback?: string;
  rollback_steps?: string[];
  needs_followup?: string[];
  confidence: string;
  summary: string;
  verdicts?: { agent: string; stance: VerdictStance; reason?: string }[]; // 合议裁决（workflow/verdict-judge 专属）
  decision?: string; // 审批结论（pending_approval|approved|rejected；展示层补全批次起消费）
  executed_steps?: string[]; // 已执行环节 slug 留痕（对照建议步骤读执行面）
}

// ── 时间线视图模型（utils/timeline.ts 的产物）──

// 步骤执行过程的观测记录（思考/中间答复/工具/执行命令），归附到所属步骤或环节组。
// iteration = LLM 轮次（后端 reasoning/tool_call/text payload 携带）；call_id/latency_ms 配对工具调用。
// spillLocator = 输出超预算被截断时的存档定位符（批次二百九十一，budgetTool retrievable
// 提示「spill:<名>」解析产物）——时间线「已存档」徽标数据源；模型面凭 read_spill 取回。
export type ObservationVM =
  | { type: 'thought'; agent: string; text: string; iteration?: number }
  | { type: 'reply'; agent: string; text: string; iteration?: number }
  | { type: 'tool-call'; agent: string; tool: string; args: string; iteration?: number; callId?: string; program?: string }
  | { type: 'tool-result'; agent: string; tool: string; output: string; callId?: string; latencyMs?: number; spillLocator?: string; spillTruncated?: boolean }
  | { type: 'execution'; seq: number; cmd: string; output: string; error: string; host?: string };

// 单次 LLM 调用用量摘要（llm_usage 事件 payload 的类型化子集）。
export interface UsageDigest {
  prompt: number;
  completion: number;
  calls: number;
  cached?: number; // prompt 缓存命中 token（未上报缺省）
  reasoning?: number; // 推理 token（reasoning_content 思维链消耗；未上报缺省）
  costUsd?: number; // conf llm.pricing 计价；未配价缺省
  unpricedCalls?: number; // 「价格未知」的调用数（运维没配该模型单价）；缺省=0
}

// 会话用量账本（store 增量累计——事件窗口 MAX_EVENTS 会丢老事件，统计不能事后聚合）。
export interface UsageTally {
  promptTokens: number;
  completionTokens: number;
  cachedTokens: number;
  reasoningTokens: number;
  llmCalls: number;
  costUsd: number;
  unpricedCalls: number; // 「价格未知」的调用数——「没配价」≠「免费」，两者要分开显示
  byAgent: Record<string, UsageDigest>;
  byModel: Record<string, UsageDigest>; // 按实际模型名分解（定价/缓存画像用）
}

// 步骤节点：steps[] 提供权威骨架，SSE 补 confidence/证据数/执行过程/用量等运行时语义。
export interface StepNodeVM {
  step: StepView;
  running: boolean;
  confidence?: string;
  evidenceCount?: number;
  // 环节语义标签（批次一百八十四）：step_started payload.label——三棱镜勘探「勘探·站内」
  // 等子任务语义，对标 ZCode 子智能体卡的 description 位；空=不渲染。
  label?: string;
  observations: ObservationVM[];
  usage?: UsageDigest; // 本环节 LLM 用量（llm_usage 按 step_id 归附）
  roundUsage?: Record<number, UsageDigest>; // 按 LLM 轮次的用量细目（轮次卡显示）
  // 重试折叠（批次一百五十一）：同 agent 连续 failed 且后继 succeeded 时，failed 尝试
  // 折叠进成功节点——count=折叠次数，errors=各次失败原因（tooltip 展开）。
  retries?: { count: number; errors: string[] };
}

// 意图路由决策树节点（intent_routed payload.trace[] 元素，后端 scheduler.TraceNode 镜像）：
// 路由决策链每层的 tried/hit/miss。hit=true 且 winner=false = 被 LLM 抢跑的词表命中
// （语义面与词表面的分歧，路由复盘取证用）；winner 恰一个，与路由落点一致。
export interface RouteTraceNode {
  layer: string; // hard|disambig|p0|llm|keyword|fallback|self|dispatch|clarify|plug|pinned
  label: string;
  hit: boolean;
  winner?: boolean;
  target?: string; // 分支指向（agent slug；self/concept 类节点缺省）
  detail?: string;
}

// 意图槽位视图（intent_routed payload.slots[key]，后端 scheduler.Slot 镜像）：
// value=槽位值；source=填充来源（keyword-hard|keyword|llm|decision|disambig）；evidence=命中词。
export interface IntentSlotView {
  value: string;
  source: string;
  evidence?: string;
}

// 澄清选项（intent_routed payload.options[] 元素，后端 scheduler.ClarifyOption 镜像）：
// label 可直接作为用户回答发送（快捷应答按钮）；target=命中后的落点。
export interface ClarifyOption {
  label: string;
  target?: string;
}

// 接入引导卡（intent_routed payload.guide，后端 scheduler.GuideCard 镜像，批次一百八十六）：
// 凭证配置构式确定性出卡——候选类型深链凭证页「用一句话创建」（?nl= 预填话术）。
export interface CredentialGuideCard {
  input?: string; // 用户原话（凭证页 nl 参数预填）
  hint: string; // 引导话术
  types: { name: string; title: string; category?: string }[]; // 候选类型（空=泛引导已垫底 generic）
}

export type TimelineItem =
  | {
      kind: 'session-start';
      entry: string;
      host: string;
      cluster?: string;
      continued?: boolean; // 非首个 session_created=续跑复活（取消后注入输入开新 case 同 session），渲染「续跑起点」
      ev: WireEvent;
    }
  | {
      kind: 'user-msg'; // 用户输入气泡（多轮对话用户侧显性回显）
      text: string;
      queued: boolean; // 运行中注入排队（本轮不消费，收尾自动续跑）
      consumed: boolean; // 排队消息其后已开启新一轮 → 已续跑
      takeover: boolean; // 接管注入（中断当前轮，立即以本消息开新一轮）
      dropped: boolean; // 排队消息随取消/失败/预算尽作废（其后取消终局或 queue_abandoned 且无新一轮）
      removed: boolean; // 排队消息被用户从队列移除（queue_removed 按文本前缀关联）
      goalContinuation?: number; // 目标续跑合成消息（payload.iteration；>0 时按系统续跑卡渲染）
      sessionCreator?: string; // 会话创建者身份（批610定时来源徽标；conversationItems 从 session.creator 投影）
      ev: WireEvent;
    }
  | {
      kind: 'intent';
      target: string;
      priority: string;
      source: string;
      reason: string;
      question: string;
      autonomy?: string; // 自主面调整标记（批次一百六十一：clarify_auto 消歧自动消解|term_skipped 标准化反问跳过|memory_hint 记忆先读接管）
      slots?: Record<string, IntentSlotView>; // 意图槽位（plan/action，来源可复盘）
      options?: ClarifyOption[]; // clarify 反问的可枚举选项（快捷应答）
      guide?: CredentialGuideCard; // 接入引导卡（批次一百八十六：凭证配置构式出卡，payload.guide 镜像）
      trace?: RouteTraceNode[]; // 决策树留痕（老事件/异常 payload 无树，卡面退化）
      track?: string; // 轨道标记（批次一百九十六 R3 落点侧口径；批次二百四十一消费显形——deterministic|general）
      ev: WireEvent;
    }
  | {
      kind: 'spawn'; // 派工进行式卡（批次二百四十一 R4 笼子四）：spawn_started 建卡、
      // spawn_finished 按 spawn_id 配对收口（子任务无独立 bq_step，本卡是其唯一时间线显形）
      spawnId: string;
      caller: string;
      target: string;
      mode: string; // single=dispatch_agent 单派 | explore=dispatch_explore 勘探路
      detail: string; // 派工指令/勘探命题摘要（后端 160 rune 截断）
      host?: string;
      cluster?: string;
      running: boolean;
      status?: string; // 终态 ok|error|timeout
      latencyMs?: number;
      error?: string;
      ev: WireEvent;
    }
  | {
      kind: 'step-group';
      title: string;
      depth: number;
      steps: StepNodeVM[];
      observations: ObservationVM[];
    }
  | { kind: 'step'; node: StepNodeVM }
  | {
      kind: 'round-report'; // 历史轮结论卡（sess-1007-fqw8ks8r 实弹：session_created 作废尾卡后上一轮结论在时间线不可见）
      stepId: number; // 归属顶层环节 id（节点紧随其 step 项渲染）
      raw: string; // protocol.Report JSON 串（steps[].report，PlanReportView 渲染）
      at?: string; // 结论时刻（步骤 finished_at/started_at）——「已被后续对话取代」按**时间**判，
      // 不按渲染序（快照 fallback 步骤追加在事件条目之后，渲染序会失真；CDP 实弹 2026-11-20）
    }
  | { kind: 'approval'; approval: ApprovalView }
  | {
      kind: 'notice';
      level: 'info' | 'warn' | 'error';
      text: string;
      subtle: boolean; // 词表外杂项用弱化样式
      ev: WireEvent;
    }
  | {
      kind: 'automation-suggest'; // FR-11 定时化建议卡（巡检成功后引擎建议）
      draft: AutomationSuggestDraft;
      ev: WireEvent;
    }
  | {
      kind: 'verdict'; // 结论合议裁决卡（verdict_judged；跳过态由 ev.payload.skipped 识别）
      stances: { agent: string; stance: VerdictStance; reason?: string }[];
      confidence: string;
      trigger?: string; // 触发门（批次一百三十：action_conflict/…/actionable_no_conflict）
      calibration?: string; // 校准钳制标记（批次一百二十八：clamped_over/clamped_no_signal）
      coverageGap?: string[]; // 漏裁补记的报告 agent 列表（批次一百二十八）
      ev: WireEvent;
    }
  | {
      kind: 'artifact'; // 会话产物登记卡（批次八十六：版本化交付物，下载走产物端点）
      artifactID: string;
      artifactKind: string; // script|report|data|file
      title: string;
      seq: number;
      size: number;
      ev: WireEvent;
    }
  | { kind: 'report'; markdown: string };

// 定时化建议草稿（automation_suggested 事件 payload 镜像）：可直接预填进自动化抽屉。
export interface AutomationSuggestDraft {
  title: string;
  entry: string;
  input: string;
  host: string;
  cron_hint: string;
  expert_slug?: string; // 巡检会话绑定的执行专家（随建议带入规则，抽屉可改）
}

// 树形视图节点（buildStepTree 产物）：按 parent_step_id 嵌套，观测/用量归附各自环节。
export interface StepTreeVM {
  node: StepNodeVM;
  children: StepTreeVM[];
}

// LLM 轮次（buildRounds 产物）：思考 → 0..n 个工具调用/返回 → 可选中间答复。
export interface RoundVM {
  iteration: number;
  thought?: string;
  reply?: string;
  calls: { tool: string; args?: string; output?: string; latencyMs?: number; callId?: string }[];
  usage?: UsageDigest; // 本轮 LLM 用量（llm_usage 按 iteration 归附）
}
