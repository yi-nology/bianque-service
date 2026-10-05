// 组装后处理 pass：对 buildTimeline 产出的 items 依次收敛（审计行聚合 → 重试折叠），
// 只做「防刷屏」形态变换，不引入新语义；由 assemble.ts 在返回前调用。
import type { TimelineItem } from '../../types/domain';

// aggregateAuditNotices 操作审计行聚合（批次一百五十七）：巡检链一次采集产出 20 条
// 「工具调用 → 自动放行」同模板弱化行平铺刷屏（sess-1005-afzbzq9q 实弹）——连续
// auto_proceed 审计段合并为一条带工具计数的汇总；deny/need_human 保持独立显形
//（重要裁决不并入）。单条不合并（保持既有粒度），无法解析工具名的行不并入（防吞）。
const AUDIT_AUTO_RE = /^操作审计：工具调用 (\S+) → 自动放行（([^）]*)）/;

type NoticeItem = Extract<TimelineItem, { kind: 'notice' }>;

export function aggregateAuditNotices(items: TimelineItem[]): TimelineItem[] {
  const out: TimelineItem[] = [];
  let run: { tool: string; rule: string; first: NoticeItem }[] = [];
  const flushRun = () => {
    if (run.length > 1) {
      const byTool = new Map<string, number>();
      let rule = '';
      for (const r of run) {
        byTool.set(r.tool, (byTool.get(r.tool) ?? 0) + 1);
        if (!rule) rule = r.rule;
        else if (rule !== r.rule) rule = '混合规则';
      }
      const tools = [...byTool.entries()]
        .sort((a, b) => b[1] - a[1])
        .map(([t, n]) => (n > 1 ? `${t}×${n}` : t));
      out.push({
        kind: 'notice',
        level: 'info',
        subtle: true,
        ev: run[0].first.ev,
        text: `操作审计：${run.length} 次工具调用全部自动放行（${rule}）：${tools.join('、')}`,
      });
    } else if (run.length === 1) {
      out.push(run[0].first);
    }
    run = [];
  };
  for (const it of items) {
    if (it.kind === 'notice' && it.subtle && it.level === 'info') {
      const m = AUDIT_AUTO_RE.exec(it.text);
      if (m) {
        run.push({ tool: m[1], rule: m[2], first: it });
        continue;
      }
    }
    flushRun();
    out.push(it);
  }
  flushRun();
  return out;
}

// collapseRetriedSteps 重试折叠（批次一百五十一）：同 agent 连续 failed 且紧随的后继
// 同 agent 环节 succeeded 时，failed 尝试折叠为成功节点的 retries（计数+各次失败原因）
// 并从主时间线移除——重试失败史不再刷屏（215 实弹：heal-plan 5 连失败把成功轮淹没）。
// 仅折叠 top-level step 项（step-group 内的并行子环节不折叠）；尾部失败无后继成功=
// 真实失败态，保留不折。
export function collapseRetriedSteps(items: TimelineItem[]): TimelineItem[] {
  type Ref = { idx: number; agent: string; status: string };
  const stepRefs: Ref[] = [];
  items.forEach((it, idx) => {
    if (it.kind === 'step') stepRefs.push({ idx, agent: it.node.step.agent_slug, status: it.node.step.status });
  });
  const remove = new Set<number>();
  for (let i = 0; i < stepRefs.length; i++) {
    const cur = stepRefs[i];
    if (cur.status !== 'failed') continue;
    // 后继扫描：同 agent failed=连续重试（一并折叠）；不同 agent failed=旁支失败不阻断
    //（其自身按同规则处理）；不同 agent succeeded=本 agent 轮次已推进，停止（跨 agent 不折）
    for (let j = i + 1; j < stepRefs.length; j++) {
      const nxt = stepRefs[j];
      if (nxt.agent !== cur.agent) {
        if (nxt.status === 'failed') continue;
        break;
      }
      if (nxt.status === 'failed') {
        remove.add(stepRefs[j].idx); // 连续失败串：除最后一个外全部折叠（下面统一归并）
        continue;
      }
      if (nxt.status === 'succeeded') {
        remove.add(cur.idx);
      }
      break;
    }
  }
  if (remove.size === 0) return items;
  // 归并：按 agent 聚集被折叠项的失败原因，写入后继成功节点
  const errorsByAgent = new Map<string, string[]>();
  const out: TimelineItem[] = [];
  for (let idx = 0; idx < items.length; idx++) {
    const it = items[idx];
    if (it.kind !== 'step' || !remove.has(idx)) {
      out.push(it);
      continue;
    }
    const agent = it.node.step.agent_slug;
    const err = it.node.step.error || '运行失败（含重试）';
    const list = errorsByAgent.get(agent) ?? [];
    list.push(err);
    errorsByAgent.set(agent, list);
  }
  for (const it of out) {
    if (it.kind !== 'step') continue;
    const errs = errorsByAgent.get(it.node.step.agent_slug);
    if (errs?.length && it.node.step.status === 'succeeded') {
      it.node.retries = { count: errs.length, errors: errs };
    }
  }
  return out;
}
