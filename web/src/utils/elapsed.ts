// 耗时构成（端到端 = 执行 + 审批等待）——纯函数，唯一事实源。
//
// # 为什么要有这个面（台账 §1.4「耗时不可见」+ §2.3 的核心洞察）
//
// 运维在会话头只看到「步骤级耗时」，看不到**这次诊断总共花了多久**；而更关键的
// 是：扁鹊的端到端时间（实测 ≈8 分钟）里，**约 7 分钟是人工审批等待**（诊断本身
// ≈45 秒）⇒ 「慢」不在系统，在**人**。
//
// ⇒ 「8 分钟」这个数字对运维是**误导**的（会得出「平台慢」的错误结论），而
// 「端到端 8m02s ＝ 执行 47s + 审批等待 7m15s」才是**可用于决策**的事实：
// 要提速就去改审批策略（自动批/风险分档），而不是优化引擎（那部分只有 47 秒）。
//
// ⚠️ 与台账 §2.3 的口径一致性：诊断段 ≈45s、端到端 ≈8min、差额≈7min 是人工审批
// 等待——本面把这个差额**显式化**到界面上，避免运维把审批闸门误读成系统性能问题。
//
// 判定面与渲染面分离：本文件只做纯计算（可单测），渲染在 SessionElapsedChip。

/** 审批记录（只取本面需要的字段；与 types/api 的 ApprovalView 兼容）。 */
export interface TimingApproval {
  session_id?: string;
  created_at?: string;
  decided_at?: string;
}

/** 环节记录（只取本面需要的字段；与 types/api 的 StepView 兼容）。 */
export interface TimingStep {
  started_at?: string;
  finished_at?: string;
}

/** 一次会话的耗时构成。 */
export interface SessionTiming {
  /** 端到端耗时（首环节开始 → 末环节结束；仍在跑 ⇒ 到「现在」）。 */
  totalMs: number;
  /** 审批等待合计（提审 → 决策；未决的按「到此刻」计——等待仍在累计）。 */
  waitingMs: number;
  /** 执行合计（端到端 − 审批等待；下限 0）。 */
  activeMs: number;
  /** 是否拿到时间数据（无带 started_at 的环节 ⇒ false ⇒ 界面不显示，别显 0）。 */
  hasTiming: boolean;
  /** 未决审批数（>0 ⇒ 「还在等」）。 */
  pendingApprovals: number;
}

/** 空结果（无时间数据）。 */
const EMPTY_TIMING: SessionTiming = {
  totalMs: 0,
  waitingMs: 0,
  activeMs: 0,
  hasTiming: false,
  pendingApprovals: 0,
};

/** 解析 RFC3339（空/非法 ⇒ 0）。 */
function parseTs(v?: string | null): number {
  if (!v) return 0;
  const t = Date.parse(v);
  return Number.isNaN(t) ? 0 : t;
}

/**
 * 计算一次会话的耗时构成。
 *
 * @param steps 本会话的环节（含 started_at/finished_at）
 * @param approvals 本会话的审批单（按 session_id 过滤已在调用方做；这里只吃传入的）
 * @param nowMs 「现在」（毫秒）；用于未完成环节/未决审批的累计
 */
export function computeSessionTiming(
  steps: TimingStep[] | undefined,
  approvals: TimingApproval[] | undefined,
  nowMs: number,
): SessionTiming {
  if (!steps || steps.length === 0) return EMPTY_TIMING;

  let start = 0;
  let end = 0;
  let unfinished = false;
  for (const s of steps) {
    const st = parseTs(s.started_at);
    const fi = parseTs(s.finished_at);
    if (st > 0 && (start === 0 || st < start)) start = st;
    if (fi > 0) {
      if (fi > end) end = fi;
    } else if (st > 0) {
      // 有开始无结束 ⇒ 该环节仍在跑（运行中的会话）⇒ 端到端算到「现在」。
      unfinished = true;
    }
  }
  if (start === 0) return EMPTY_TIMING;
  // 「现在」必须是真数字：调用方传了非数字 ⇒ 退化为当前时间（不产出 NaN 污染输出）。
  if (!Number.isFinite(nowMs)) nowMs = Date.now();
  if (end === 0 || unfinished) {
    // 运行中：末环节未收尾 ⇒ 端到端到此刻（但不得早于已知的最晚结束时刻）。
    end = Math.max(end, nowMs);
  }
  if (end < start) return EMPTY_TIMING;

  // 审批等待：逐单累计（未决 ⇒ 算到此刻）；跨单不重叠取并集是理想态，这里按
  // 「单笔求和」近似——同一人并行审批多单属少数场景，宁可略高也不要低估等待。
  let waiting = 0;
  let pending = 0;
  for (const a of approvals ?? []) {
    const c = parseTs(a.created_at);
    if (c === 0) continue;
    const d = parseTs(a.decided_at);
    if (d > 0) {
      waiting += Math.max(0, d - c);
    } else {
      pending += 1;
      waiting += Math.max(0, nowMs - c);
    }
  }
  const total = end - start;
  return {
    totalMs: total,
    waitingMs: waiting,
    activeMs: Math.max(0, total - waiting),
    hasTiming: true,
    pendingApprovals: pending,
  };
}

/**
 * 耗时格式化（人读）：`47s` / `8m02s` / `1h03m` / `2d4h`。
 *
 * ⚠️ 只到「秒」——运维看的是量级，毫秒级精度反而是噪音。
 */
export function formatElapsed(ms: number): string {
  if (!Number.isFinite(ms) || ms < 0) return '—';
  // ⚠️ **不足 1 秒显「<1s」而不是「0s」**：mock/缓存命中的快路径会算出 0 毫秒，
  // 「耗时 0s」在运维眼里像故障（像「计时器坏了」），而「<1s」是如实的。
  if (ms < 1000) return '<1s';
  const total = Math.floor(ms / 1000);
  if (total < 60) return `${total}s`;
  const m = Math.floor(total / 60);
  const s = total % 60;
  if (m < 60) return `${m}m${String(s).padStart(2, '0')}s`;
  const h = Math.floor(m / 60);
  const mm = m % 60;
  if (h < 24) return `${h}h${String(mm).padStart(2, '0')}m`;
  const d = Math.floor(h / 24);
  return `${d}d${String(h % 24).padStart(2, '0')}h`;
}
