// 链运行时域的类型与入口判定（批621 收缩：v2 树折叠器 chainRunStates / 路径扁平
// flattenChainPaths 已随单模型化删除；图运行态折叠在 ChainTopologyDrawer.graphRunStates）。
// 后端 scheduler.pubChainNode 按节点发 running/succeeded/failed/skipped/blocked/
// waiting/approved/rejected/expired，node_id 与画布节点 id 同构。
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
   * ⭐ 图模型下分支表达在边上（edge.port），命中的是 **case id**（形如 low / default）
   * ⇒ 类型放宽为 string（批次四百二十一；此前只认 then/else ⇒ case id 被静默丢弃）。
   */
  branch?: string;
  approvalId?: string; // approval 节点等待/裁决的审批单
  at: number; // 事件 id（时序基准，后者覆盖后者）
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
