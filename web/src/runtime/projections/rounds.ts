// 轮级折叠分段（timeline 路线）投影（批次五百五十六 P3-b task-4d1）。
// 实现体由 utils/timeline/rounds.ts 原样搬入（函数体逐字未动，仅 import 路径适配）；
// 旧模块现为纯 re-export 转调壳。等价性判据 = timelineDerived.golden.json。
// ── 轮级折叠分段（批次四十一，对标 ZCode ConversationTurnGroup 的 "Worked for Ns"）──
// 把已收尾轮次的工作明细收成一行可展开的摘要，最终报告与用户气泡永远外露。
// 收尾判定用原始 session_finished 事件（成功收尾不产 notice 项，items 里看不见）。
import type { ObservationVM, TimelineItem, WireEvent } from '../../types/domain';

export type RoundStatus = 'succeeded' | 'needs_review' | 'failed' | 'interrupted' | 'live';

// RoundStats 轮汇总计数（批次二百五十三，对标 ZCode "Worked for Ns · M tool uses"）：
// 从轮内 items 前端派生零后端——工具数=观测流 tool-call 计数（step 与 step-group 两路
// 归并）、审批数=approval 卡数、tokens=各环节 usage digest 求和（缺 usage 不计）。
export interface RoundStats {
  tools: number;
  approvals: number;
  tokens: number;
}

function statsOf(group: TimelineItem[]): RoundStats {
  const s: RoundStats = { tools: 0, approvals: 0, tokens: 0 };
  const countObs = (obs: ObservationVM[]) => {
    for (const o of obs) if (o.type === 'tool-call') s.tools++;
  };
  for (const it of group) {
    switch (it.kind) {
      case 'step':
        countObs(it.node.observations);
        if (it.node.usage) s.tokens += (it.node.usage.prompt || 0) + (it.node.usage.completion || 0);
        break;
      case 'step-group':
        countObs(it.observations);
        for (const st of it.steps) {
          countObs(st.observations);
          if (st.usage) s.tokens += (st.usage.prompt || 0) + (st.usage.completion || 0);
        }
        break;
      case 'approval':
        s.approvals++;
        break;
    }
  }
  return s;
}

export interface RoundSegment {
  kind: 'item' | 'group';
  item?: TimelineItem; // kind=item：独立渲染（用户气泡/会话起点/终态报告——永不折叠）
  items?: TimelineItem[]; // kind=group：轮内工作明细（含收尾项）
  key: string; // 稳定 React key + 展开态索引（首项事件 id 派生）
  status?: RoundStatus; // live=未收尾（进行中/回放尾段）
  count: number; // 工作明细项数
  stats?: RoundStats; // 轮汇总计数（折叠头密度行，批次二百五十三）
  startedAt?: string;
  endedAt?: string;
  collapsible: boolean; // succeeded/needs_review 默认收合；failed/interrupted 默认展开；live 不可收合
}

function itemTime(it: TimelineItem): string {
  if ('ev' in it) return it.ev?.occurred_at ?? '';
  if ('node' in it) return it.node.step.started_at || it.node.step.finished_at || '';
  return '';
}

function itemKey(it: TimelineItem, idx: number): string {
  if ('ev' in it) return `e${it.ev?.id ?? idx}`;
  if ('node' in it) return `s${it.node.step.id}`;
  return `x${idx}`;
}

function roundStatusOf(finished: WireEvent): RoundStatus {
  const st = typeof finished.payload?.status === 'string' ? finished.payload.status : '';
  if (st === 'failed') return 'failed';
  if (st === 'cancelled' || st === 'timed_out') return 'interrupted';
  if (finished.payload?.needs_review === true) return 'needs_review';
  return 'succeeded';
}

// 含待审批卡的组永不默认折叠（二百一十一防御纵深）：轮次时间归并出任何偏差（如历史
// 数据缺 occurred_at 致收尾事件错位关组）都不允许把审批卡藏进「已完成」摘要里——
// sess-1007-k5sfsw2x 实弹：待审批卡被折进折叠组，用户误读会话已收尾。
function groupHasPendingApproval(group: TimelineItem[]): boolean {
  return group.some((it) => it.kind === 'approval' && it.approval.status === 'pending');
}

// buildRounds 轮分段：user-msg / session-start / 终态报告独立成段（关键节点外露）；
// 其余工作项滚入当前轮组，session_finished 事件（按 occurred_at 与 items 归并）关闭轮组。
// 异常轮（failed/interrupted）默认展开——错误上下文不该被折叠藏起来（对标 ZCode
// forceOpenHistory）；live 组（无收尾的进行中/回放尾段）恒展开。
export function buildRounds(items: TimelineItem[], finished: WireEvent[]): RoundSegment[] {
  const closers = [...finished].sort((a, b) => (a.occurred_at < b.occurred_at ? -1 : 1));
  const segs: RoundSegment[] = [];
  let group: TimelineItem[] = [];
  let groupKey = '';
  let startedAt: string | undefined;
  let fi = 0;

  const flush = () => {
    if (group.length === 0) return;
    segs.push({
      kind: 'group', items: group, key: `g-${groupKey || `x${segs.length}`}`,
      status: 'live', count: group.length, stats: statsOf(group), startedAt, collapsible: false,
    });
    group = [];
    groupKey = '';
    startedAt = undefined;
  };
  const closeWith = (closer: WireEvent) => {
    if (group.length === 0) return; // 空组（连续收尾事件）不产段
    const status = roundStatusOf(closer);
    segs.push({
      kind: 'group', items: group, key: `g-${groupKey || `c${closer.id}`}`,
      status, count: group.length, stats: statsOf(group), startedAt, endedAt: closer.occurred_at,
      collapsible: (status === 'succeeded' || status === 'needs_review') && !groupHasPendingApproval(group),
    });
    group = [];
    groupKey = '';
    startedAt = undefined;
  };

  for (let i = 0; i < items.length; i++) {
    const it = items[i];
    const t = itemTime(it);
    while (fi < closers.length && t !== '' && closers[fi].occurred_at < t) {
      closeWith(closers[fi]);
      fi++;
    }
    if (it.kind === 'user-msg' || it.kind === 'session-start' || it.kind === 'report') {
      flush(); // 关键节点外露：用户气泡/会话起点/终态报告不进折叠组
      segs.push({ kind: 'item', item: it, key: itemKey(it, i), count: 1, collapsible: false });
      continue;
    }
    if (group.length === 0) {
      groupKey = itemKey(it, i);
      startedAt = t || undefined;
    }
    group.push(it);
  }
  // 收尾事件全部结算后，剩余闭合组收掉；仍开放的组（无收尾=进行中/回放尾段）原样保留
  while (fi < closers.length) {
    closeWith(closers[fi]);
    fi++;
  }
  flush();
  return segs;
}
