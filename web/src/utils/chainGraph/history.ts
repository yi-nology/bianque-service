// ── 编辑器撤销/重做历史栈（快照式）──
//
// 为什么是快照而不是命令/差分：图是**纯数据**（nodes+edges 的普通对象），
// 快照即「一次编辑前的完整状态」——撤销 = 弹栈回填，重做 = 反向弹栈。
// 差分/命令式要维护每个算子的逆操作，新增算子时漏写逆操作＝撤销出静默错误，
// 快照没有这个面（代价：每次编辑存一份 ≤20 节点的小对象，可接受）。
//
// 栈语义：
//   - past[i] = 第 i 次编辑**之前**的快照（撤销目标）；
//   - future   = 被撤销掉的状态（重做来源）；
//   - 任何新编辑清空 future（撤销后另起编辑 = 放弃重做分支，与常规编辑器同款）。
//
// 合并（coalesce）：属性面板里连续打字会一格一格地推快照——不合并的话撤销一次
// 只退一个字符，用户会以为「撤销坏了」。同 coalesceKey 且在时间窗内的连续编辑
// 合并成一次撤销（保留该段编辑**最早**的快照）。结构性编辑（增删节点/连边/断边）
// 不带 coalesceKey ⇒ 永远独立成步。
//
// 边界纪律：
//   - **保存/运行不入栈**——它们不改 spec 内容，不是编辑（副作用不算历史）；
//   - **输入框内正在编辑的文本**由浏览器原生撤销负责（快捷键在输入框聚焦时让位），
//     离开输入框后按「连续编辑合并」一次性撤销——两者不打架。
import type { ChainSpecVM } from './types';

// 历史栈上限（默认 50 步）：够回退一整段编排，又不至于把内存堆成历史博物馆。
export const HISTORY_LIMIT = 50;

// 连续编辑合并窗口（毫秒）：同键编辑间隔在窗内即合并。
export const HISTORY_COALESCE_MS = 800;

export interface HistoryEntry {
  // 该次编辑**之前**的 spec 快照（撤销目标）。
  spec: ChainSpecVM;
  // 合并键：同键 + 时间窗内的连续编辑合成一次撤销（缺省=不可合并）。
  coalesceKey?: string;
  // 入栈时刻（合并窗口判据；合并时刷新为最近一次编辑的时刻）。
  ts: number;
}

export interface HistoryState {
  past: HistoryEntry[];
  future: HistoryEntry[];
  current: ChainSpecVM;
}

export interface HistoryPushOptions {
  /** 合并键（同键连续编辑合成一次撤销）。 */
  coalesceKey?: string;
  /** 栈上限（默认 HISTORY_LIMIT）。 */
  limit?: number;
  /** 合并窗口毫秒（默认 HISTORY_COALESCE_MS）。 */
  coalesceMs?: number;
  /** 当前时刻（默认 Date.now()；测试可注入）。 */
  now?: number;
}

export function createHistory(spec: ChainSpecVM): HistoryState {
  return { past: [], future: [], current: spec };
}

export function historyCanUndo(h: HistoryState): boolean {
  return h.past.length > 0;
}

export function historyCanRedo(h: HistoryState): boolean {
  return h.future.length > 0;
}

// 提交一次编辑：把「编辑前的状态」压进 past，current 换成新状态。
export function pushHistory(h: HistoryState, next: ChainSpecVM, opts?: HistoryPushOptions): HistoryState {
  const limit = Math.max(1, opts?.limit ?? HISTORY_LIMIT);
  const window = Math.max(0, opts?.coalesceMs ?? HISTORY_COALESCE_MS);
  const now = opts?.now ?? Date.now();
  const key = opts?.coalesceKey;
  if (key) {
    const top = h.past[h.past.length - 1];
    // 同键 + 时间窗内 ⇒ 合并：保留该段编辑最早的快照（撤销=退回整段编辑前），
    // 只刷新时间戳（连续打字不中断就一直是同一段）。
    if (top && top.coalesceKey === key && now - top.ts <= window) {
      const past = [...h.past];
      past[past.length - 1] = { ...top, ts: now };
      return { past, future: [], current: next };
    }
  }
  const past = [...h.past, { spec: h.current, coalesceKey: key, ts: now }];
  while (past.length > limit) past.shift();
  return { past, future: [], current: next };
}

// 撤销：current 退回上一份快照，被撤销的状态进 future（供重做）。
export function undoHistory(h: HistoryState): HistoryState {
  if (h.past.length === 0) return h;
  const entry = h.past[h.past.length - 1];
  const past = h.past.slice(0, -1);
  const future = [...h.future, { spec: h.current, coalesceKey: entry.coalesceKey, ts: entry.ts }];
  while (future.length > HISTORY_LIMIT) future.shift();
  return { past, future, current: entry.spec };
}

// 重做：future 栈顶回到 current，被覆盖的状态进 past。
export function redoHistory(h: HistoryState): HistoryState {
  if (h.future.length === 0) return h;
  const entry = h.future[h.future.length - 1];
  const future = h.future.slice(0, -1);
  const past = [...h.past, { spec: h.current, coalesceKey: entry.coalesceKey, ts: entry.ts }];
  while (past.length > HISTORY_LIMIT) past.shift();
  return { past, future, current: entry.spec };
}
