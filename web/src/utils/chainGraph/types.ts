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
