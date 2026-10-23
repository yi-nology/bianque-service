// ── 步骤树视图模型（镜像 Go ChainStep/ChainWhen/ChainBranch）──
export interface ChainWhenVM {
  field: string;
  op: string;
  value: unknown;
}

export interface ChainBranchVM {
  name?: string;
  steps: ChainStepVM[];
}

export interface ChainStepVM {
  type: string; // ''|agent|tool|condition|approval|notify|execute|parallel（''=agent，v1 兼容）
  agent?: string;
  instruction?: string;
  // agent 节点钉扎技能（spec 2026-09-30-chain-skill-pin）：skill=技能名；skill_version=
  // 可选版本区间（YAML 往返映射形态 {name,version}，仅名=裸串；画布编辑无损保留）。
  skill?: string;
  skill_version?: string;
  tool?: string;
  args?: Record<string, unknown>;
  when?: ChainWhenVM;
  then?: ChainStepVM[];
  else?: ChainStepVM[];
  prompt?: string;
  message?: string;
  reason?: string;
  steps?: string[];
  rollback?: string;
  branches?: ChainBranchVM[];
}

export interface ChainSpecVM {
  slug: string;
  name: string;
  description: string;
  steps: ChainStepVM[];
  // ── v3 图模型字段（顶层 version ≥ 3 时有值；v2 树模型恒 undefined）──
  //
  // 为什么挂在同一个文档类型上而不是另立一个 GraphSpec：控制台编辑器持有**一份**
  // 文档状态，v2/v3 只是同一文档的两种模型（顶层 version 是模型闸，后端
  // ParseChainDefYAML 同款分派）。分两个类型会让编辑器多一份同步状态。
  version?: number;
  nodes?: GraphNodeVM[];
  edges?: GraphEdgeVM[];
  // 路由字段（Go GraphDef 与 ChainDef 同源同义；v3 解析/回写要保真，丢了即数据损失）
  route_priority?: string;
  route_group?: string;
  route_keywords?: string[];
  symptoms?: string[];
  route_desc?: string;
}

// 节点类型全集（键域单源）：CHAIN_TYPE_META/图标表/面板表都以它为键——新增节点类型
// 在联合类型加一项后，META 漏登记、下游图标表漏配都会编译期报错（此前两表各自枚举
// 七类，漏一处即画布/菜单静默无图标或「未知类型」）。
export type ChainNodeType = 'agent' | 'tool' | 'condition' | 'approval' | 'notify' | 'execute' | 'parallel';

export interface ChainTypeMeta {
  label: string;
  color: string;
  desc: string;
}

// 七类节点元数据：label 术语与后端校验文案同源（平台管理组词汇准确性优先，不人话化）。
export const CHAIN_TYPE_META: Record<ChainNodeType, ChainTypeMeta> = {
  agent: { label: '专家', color: '#5b8ff6', desc: '叶子专家委派' },
  tool: { label: '工具', color: '#36cfc9', desc: '只读 MCP 工具' },
  condition: { label: '条件', color: '#faad14', desc: '确定性分支判定' },
  approval: { label: '闸门', color: '#9254de', desc: '人工审批闸门' },
  notify: { label: '通知', color: '#3fb950', desc: 'IM 通知' },
  execute: { label: '处置', color: '#ff4d4f', desc: '预置命令处置（必过审批）' },
  parallel: { label: '并行', color: '#f759ab', desc: '并发只读子图' },
};

// 动态键访问（YAML 手编的 step.type 可能是任意串）：查表 miss 回 undefined 由调用方兜底。
export function chainTypeMeta(t: string): ChainTypeMeta | undefined {
  return (CHAIN_TYPE_META as Record<string, ChainTypeMeta>)[t];
}

export function stepType(s: ChainStepVM): string {
  return s.type || 'agent';
}

// 扁平节点总数（与 Go FlattenChainSteps 同口径：分支内均计入）。
export function flattenCount(steps: ChainStepVM[]): number {
  let n = 0;
  for (const s of steps) {
    n++;
    const t = stepType(s);
    if (t === 'condition') n += flattenCount(s.then ?? []) + flattenCount(s.else ?? []);
    else if (t === 'parallel') for (const br of s.branches ?? []) n += flattenCount(br.steps ?? []);
  }
  return n;
}

export const CHAIN_NODE_MAX = 12;

// ── 图模型视图模型（v3，镜像 Go agents.GraphDef/GraphNode/GraphEdge/GraphCase/GraphRetry）──
//
// 字段名与 yaml tag 逐字对齐 internal/agents/graph_v3.go——后端是唯一法律，这里是镜像。
// 节点 id 是稳定锚点（画布 id / 事件 / 续跑锚点同一口径），插删节点不漂移。

export interface GraphWhenVM {
  field: string;
  op: string;
  value: unknown;
}

export interface GraphCaseVM {
  id: string; // = 边的 port 名（条件节点出边必须命中某个 case id）
  when?: GraphWhenVM; // 缺省=兜底 case（Go GraphCase.When == nil）
}

export interface GraphRetryVM {
  max_attempts: number;
  backoff_ms: number;
}

export interface GraphNodeVM {
  id: string;
  type: string; // agent|tool|condition|approval|notify|execute（解析时归一，缺省=agent）
  title?: string;
  agent?: string;
  instruction?: string;
  skill?: string; // 钉扎技能名（YAML 裸串或 {name,version} 双形态，同 v2）
  skill_version?: string;
  tool?: string;
  args?: Record<string, unknown>;
  cases?: GraphCaseVM[];
  prompt?: string;
  message?: string;
  reason?: string;
  steps?: string[];
  rollback?: string;
  on_error?: string; // terminate|continue-on-error|default-value|fail-branch
  default_value?: unknown;
  retry?: GraphRetryVM;
  timeout_sec?: number;
}

export interface GraphEdgeVM {
  from: string;
  to: string;
  port?: string; // 缺省=out；condition 节点出边必须命中某个 case id
}

// 图模型版本闸（与 Go agents.GraphVersion 同值）：顶层 version ≥ 3 走图模型。
export const GRAPH_VERSION = 3;
// 图模型节点预算上限（Go agents.GraphNodeMax）：v2 树模型仍是 12，两套并存。
export const GRAPH_NODE_MAX = 20;
// 图模型层数（拓扑深度）预算上限（Go agents.GraphDepthMax）。
//
// ⭐ 与节点上限**同源同义**（批次四百二十）：执行期一直有深度闸，校验期此前
// **完全没有** ⇒ 一张 17 层的合法图能存能过校验、运行到第 17 波才被腰斩
// （「保存零提示、运行被腰斩」的隐形失败）。现在校验期也查。
export const GRAPH_DEPTH_MAX = 16;
// 节点 id 字符集（Go graphNodeIDRe）：[A-Za-z0-9_-]{1,64}
export const GRAPH_NODE_ID_RE = /^[A-Za-z0-9_-]{1,64}$/;
// 图模型节点类型全集（Go GraphNode* 常量；parallel 在 v3 退役）。
export const GRAPH_NODE_TYPES = ['agent', 'tool', 'condition', 'approval', 'notify', 'execute'] as const;
// 节点级错误策略全集（Go ErrPolicy* 常量）。
export const GRAPH_ON_ERRORS = ['terminate', 'continue-on-error', 'default-value', 'fail-branch'] as const;
// 通用端口（Go GraphPortOut / GraphPortFail）：out=普通出边，fail=错误分支端口。
export const GRAPH_PORT_OUT = 'out';
export const GRAPH_PORT_FAIL = 'fail';
// 兜底 case id（Go GraphCaseDefault）：condition 节点必须存在。
export const GRAPH_CASE_DEFAULT = 'default';

// 图模型节点类型归一（Go GraphNode.GraphNodeType：type 缺省 agent）。
export function graphNodeType(n: GraphNodeVM): string {
  return n.type || 'agent';
}

// 节点实际生效的错误策略（Go GraphNode.EffectiveOnError：显式优先，缺省按类型给）。
// 缺省表：agent/tool/notify = continue-on-error（v2 语义）；condition/approval/execute = terminate。
export function graphEffectiveOnError(n: GraphNodeVM): string {
  if (n.on_error) return n.on_error;
  const t = graphNodeType(n);
  if (t === 'condition' || t === 'approval' || t === 'execute') return 'terminate';
  return 'continue-on-error';
}

// 文档是不是图模型（顶层 version ≥ 3）——与后端 ParseChainDefYAML 的分派口径一致。
export function isGraphSpec(spec: ChainSpecVM): boolean {
  return (spec.version ?? 0) >= GRAPH_VERSION;
}

