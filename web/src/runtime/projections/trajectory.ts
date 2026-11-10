// 执行时间线投影（批次五百五十六 P3-b task-4c1）。
//
// 本文件承 utils/execTimeline.ts 的 buildExecTimeline / ExecStepLike / fmtDur 实现体
//（**搬移，非重写**——下方函数体逐字来自旧文件，只有 import 路径与对外投影名
//（execTimeline）变化；旧模块 utils/execTimeline.ts 保留同名转调壳，调用点零改动）。
// 步骤簿记（seq/时刻/状态全是平台事实）→ timeline 图表 spec。零 LLM、零编造——
//「先干了什么、各花了多久、卡在哪」的时间维度此前只有诊断大脑瀑布图可见，
// 现在读终报卡即见。不足 2 步不成图（单步无时序语义，快问快答不出噪声）；
// 时刻缺失的步骤照常入列（状态点本身是信息）。
// 等价性判据 = 本目录 trajectory.golden.json（搬迁前旧实现固化的输出快照）。
import type { ChartEventVM, ChartNodeStatus, ChartSpecVM } from '../../types/domain';

// 结构兼容 StepView（types/api/sessions.ts）；派生只依赖簿记字段，report 正文不读。
export interface ExecStepLike {
  id?: number;
  agent_slug?: string;
  step_type?: string;
  status?: string;
  error?: string;
  seq?: number;
  depth?: number;
  started_at?: string | null;
  finished_at?: string | null;
}

// 步骤状态（statemachine/step.go 枚举）→ 视觉状态：终态成功绿、失败族橙红、
// 等待/中断/回滚黄；created/running/skipped 等过程态不做颜色断言（未知态空心点）。
const STEP_STATUS_VIS: Record<string, ChartNodeStatus> = {
  succeeded: 'ok',
  approved: 'ok',
  failed: 'down',
  rejected: 'down',
  expired: 'down',
  cancelled: 'down',
  interrupted: 'warn',
  rolled_back: 'warn',
  waiting_approval: 'warn',
};

// step_type → 人话（model.CaseStep 注释枚举 readonly|plan|approval|execute|verify；
// 未收录回落类型字面，不硬造——TYPE_NOUN 同纪律）。
const STEP_TYPE_NOUN: Record<string, string> = {
  readonly: '只读采集',
  plan: '方案制定',
  approval: '审批',
  execute: '执行',
  verify: '校验',
};

const EVENT_CAP = 24; // 展示侧兜底（真实步骤数是个位数；协议层 chartEvents 上限 40 是外层）

// fmtDur 时长字面：59s / 3m04s / 1h02m（秒级精度对审批等待足够）。
export function fmtDur(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return '';
  const s = Math.round(ms / 1000);
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m${String(s % 60).padStart(2, '0')}s`;
  const h = Math.floor(m / 60);
  return `${h}h${String(m % 60).padStart(2, '0')}m`;
}

export function execTimeline(steps: ExecStepLike[] | undefined): ChartSpecVM | null {
  if (!steps || steps.length < 2) return null;
  const sorted = [...steps].sort((a, b) => (a.seq ?? 0) - (b.seq ?? 0) || (a.id ?? 0) - (b.id ?? 0));
  const events: ChartEventVM[] = [];
  for (const s of sorted.slice(0, EVENT_CAP)) {
    const start = Date.parse(s.started_at || '');
    const end = Date.parse(s.finished_at || '');
    const dur = Number.isFinite(start) && Number.isFinite(end) && end >= start ? fmtDur(end - start) : '';
    const label = `${(s.depth ?? 0) > 0 ? '└ ' : ''}${s.agent_slug || `步骤 ${s.seq ?? events.length + 1}`}`;
    const desc = [
      STEP_TYPE_NOUN[s.step_type ?? ''] ?? s.step_type,
      dur ? `耗时 ${dur}` : '',
      s.error ? s.error.slice(0, 80) : '',
    ]
      .filter(Boolean)
      .join(' · ');
    events.push({
      // 时间列 = 开始时刻 HH:MM 字面（本地时区）；缺失留空，轴对齐不晃
      time: Number.isFinite(start) ? new Date(start).toTimeString().slice(0, 5) : undefined,
      label,
      status: STEP_STATUS_VIS[s.status ?? ''],
      desc: desc || undefined,
    });
  }
  return { kind: 'timeline', title: '执行时间线', events };
}
