// 时间线后处理投影（批次五百五十六 P3-b task-4d1）。
// 实现体由 utils/timeline/postprocess.ts 原样搬入（函数体逐字未动，仅 import 路径适配）；
// 旧模块现为纯 re-export 转调壳。等价性判据 = timelineDerived.golden.json。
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

// mergeGeneralistShells 通用轨流程壳合并（批次二百一十五）：generalistFlow 的母环节
//（顾问追问/评估流）只承载流程报告，自身零观测零用量，与干活子环节（追问直答，depth≥2
// 同 slug）平铺成两张同貌卡，读起来像派了两个顾问（sess-1007-xc3h88ps 实弹）。壳项删除，
// 其上的置信度/证据数（report_validated 挂母环节 sid）搬运到子环节卡。仅合「紧邻的单张
// 子环节卡」——三棱镜扇出（step-group）自带组标题说明，不动。
const GENERALIST_SLUG = 'platform/generalist'; // 与 assemble.ts 同源（postprocess 不得反向依赖 assemble）

export function mergeGeneralistShells(items: TimelineItem[]): TimelineItem[] {
  const out: TimelineItem[] = [];
  for (let i = 0; i < items.length; i++) {
    const cur = items[i];
    const nxt = items[i + 1];
    if (
      cur.kind === 'step' &&
      cur.node.step.agent_slug === GENERALIST_SLUG &&
      cur.node.observations.length === 0 &&
      !cur.node.usage &&
      nxt?.kind === 'step' &&
      nxt.node.step.agent_slug === GENERALIST_SLUG &&
      nxt.node.step.parent_step_id === cur.node.step.id
    ) {
      if (nxt.node.confidence === undefined) nxt.node.confidence = cur.node.confidence;
      if (nxt.node.evidenceCount === undefined) nxt.node.evidenceCount = cur.node.evidenceCount;
      continue; // 丢壳保子：流程壳不单独成卡
    }
    out.push(cur);
  }
  return out;
}

// collapseRetriedSteps 重试折叠（批次一百五十一）：同 agent 连续 failed 且紧随的后继
// 同 agent 环节 succeeded 时，failed 尝试折叠为成功节点的 retries（计数+各次失败原因）
// 并从主时间线移除——重试失败史不再刷屏（生产实弹：heal-plan 5 连失败把成功轮淹没）。
// 仅折叠 top-level step 项（step-group 内的并行子环节不折叠）；尾部失败无后继成功=
// 真实失败态，保留不折。
// 轮界判定（批次二百追加二）：user-msg/intent 项断链——跨轮的同名失败不是重试
// （实弹：5 轮会话跨部署中断的失败被全会话聚合，成功卡挂「重试 6 次后成功」误导）；
// 折叠错误也只归属同轮后继成功卡，不再向该 agent 全部成功节点扩散。
export function collapseRetriedSteps(items: TimelineItem[]): TimelineItem[] {
  type StepItem = Extract<TimelineItem, { kind: 'step' }>;
  type Ref = { idx: number; agent: string; status: string; err: string; item: StepItem };
  const stepRefs: Ref[] = [];
  const boundaryPrefix: number[] = [];
  let boundaries = 0;
  items.forEach((it, idx) => {
    if (it.kind === 'step') {
      stepRefs.push({
        idx,
        agent: it.node.step.agent_slug,
        status: it.node.step.status,
        err: it.node.step.error || '运行失败（含重试）',
        item: it,
      });
    }
    if (it.kind === 'user-msg' || it.kind === 'intent') boundaries += 1;
    boundaryPrefix[idx] = boundaries;
  });
  // 两步之间存在轮界项（新一轮的用户输入/意图卡）= 不在同一轮段
  const crossedRound = (a: number, b: number): boolean => boundaryPrefix[b] - boundaryPrefix[a] > 0;

  const remove = new Set<number>();
  for (let i = 0; i < stepRefs.length; i++) {
    const cur = stepRefs[i];
    if (cur.status !== 'failed') continue;
    if (remove.has(cur.idx)) continue; // 已作为中间失败折入前链：不再自开链扫描（防覆写 retries 计数）
    const errs: string[] = [cur.err];
    for (let j = i + 1; j < stepRefs.length; j++) {
      const nxt = stepRefs[j];
      if (crossedRound(cur.idx, nxt.idx)) break;
      if (nxt.agent !== cur.agent) {
        if (nxt.status === 'failed') continue; // 旁支失败不阻断（其自身按同规则处理）
        break; // 不同 agent 已推进=本 agent 轮次结束，跨 agent 不折
      }
      if (nxt.status === 'failed') {
        errs.push(nxt.err);
        remove.add(nxt.idx);
        continue;
      }
      if (nxt.status === 'succeeded') {
        remove.add(cur.idx);
        nxt.item.node.retries = { count: errs.length, errors: errs };
      }
      break;
    }
  }
  if (remove.size === 0) return items;
  return items.filter((it, idx) => !(it.kind === 'step' && remove.has(idx)));
}
