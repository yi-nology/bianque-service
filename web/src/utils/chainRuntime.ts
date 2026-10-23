// 链运行时状态折叠器：会话事件流（chain_node）→ 画布节点状态表。
// 后端 scheduler.pubChainNode 按节点发 running/succeeded/failed/skipped/blocked/
// waiting/approved/rejected/expired，path 与画布节点 id 同构（utils/chainGraph.ts 头注释）——
// 折叠只做「同 path 取最新事件」，分支走向由后端 skip 留痕显式表达，不做前端推断。
import type { WireEvent } from '../types/domain';

export type ChainNodeRunStatus =
  | 'running'
  | 'succeeded'
  | 'failed'
  | 'skipped'
  | 'blocked'
  | 'waiting'
  | 'approved'
  | 'rejected'
  | 'expired';

export interface ChainNodeRunState {
  status: ChainNodeRunStatus;
  /**
   * condition 节点命中的分支标识。
   *
   * ⭐ v2 树模型下只有 'then' / 'else' 两个分支；**v3 图模型下分支表达在边上**
   * （edge.port），命中的是**case id**（形如 low / default）⇒ 类型放宽为 string。
   * 此前两处折叠器都只认 'then'/'else' ⇒ 图模型的 case id 被**静默丢弃**
   * （批次四百二十一）⇒ 用户看到「condition 节点绿了」，但看不出走的是哪条边。
   */
  branch?: string;
  approvalId?: string; // approval 节点等待/裁决的审批单
  at: number; // 事件 id（时序基准，后者覆盖后者）
}

export function chainRunStates(events: WireEvent[]): Record<string, ChainNodeRunState> {
  const out: Record<string, ChainNodeRunState> = {};
  for (const ev of events) {
    if (ev.type !== 'chain_node') continue;
    const p = ev.payload ?? {};
    const path = typeof p.path === 'string' ? p.path : null;
    const status = typeof p.status === 'string' ? p.status : null;
    if (!path || !status) continue;
    const st: ChainNodeRunState = { status: status as ChainNodeRunStatus, at: ev.id };
    // ⭐ 保留**任意**分支标识（v3 图模型下是 case id，不只是 then/else）——
    // 只认 then/else ⇒ 图模型的命中分支被静默丢弃（批次四百二十一）。
    if (typeof p.branch === 'string' && p.branch) st.branch = p.branch;
    if (typeof p.approval_id === 'string' && p.approval_id) st.approvalId = p.approval_id;
    const prev = out[path];
    if (!prev || prev.at <= ev.id) out[path] = st;
  }
  return out;
}

// 会话是否可展示链拓扑：entry=chain（三入口触发的链会话，pinned_expert=链 slug）。
// 不放宽到任意 workflow/ 绑定——fault-diagnosis/patrol 等平台链当前编排硬编码在
// scheduler（experts 资产无 chain.yaml），寻不到结构定义，放宽只会产出负体验；
// /chains/def 端点已就绪，未来 chain.yaml 资产落地后放开 entry 条件即可。
// 返回 slug（画布标题与结构寻址键）；非链会话返回 null（调用方不渲染入口）。
export function chainSlugOf(session: { entry?: string | null; pinned_expert?: string | null }): string | null {
  if (session.entry !== 'chain') return null;
  const slug = session.pinned_expert ?? '';
  return slug.startsWith('workflow/') ? slug : null;
}

// ── 节点扁平序（迷你轨道灯/节点详情定位）：路径格式与引擎 walkChainPaths 逐字对齐
//（"2"=主干第 3 步 / "2/then/0" / "2/else/1" / "3/branch/1/0"=并行分支）。──
import type { ChainSpecVM, ChainStepVM } from './chainGraph';
import { stepType } from './chainGraph';

export interface ChainPathNode {
  path: string;
  type: string; // agent|tool|condition|approval|notify|execute|parallel
  label: string; // 短标签（专家名/slug 或类型中文名）
}

export function flattenChainPaths(spec: ChainSpecVM): ChainPathNode[] {
  const out: ChainPathNode[] = [];
  const TYPE_CN: Record<string, string> = {
    agent: '专家', tool: '工具', condition: '条件', approval: '闸门',
    notify: '通知', execute: '处置', parallel: '并行',
  };
  const labelOf = (s: ChainStepVM): string => s.agent || s.tool || TYPE_CN[stepType(s)] || stepType(s);
  const walk = (steps: ChainStepVM[], prefix: string): void => {
    steps.forEach((s, i) => {
      const p = `${prefix}${i}`;
      out.push({ path: p, type: stepType(s), label: labelOf(s) });
      if (s.then?.length) walk(s.then, `${p}/then/`);
      if (s.else?.length) walk(s.else, `${p}/else/`);
      (s.branches ?? []).forEach((b, bi) => walk(b.steps ?? [], `${p}/branch/${bi}/`));
    });
  };
  walk(spec.steps ?? [], '');
  return out;
}
