// 用户输入排队态派生投影（批次五百五十六 P3-b task-4d1）。
// 实现体由 utils/timeline/queueState.ts 原样搬入（函数体逐字未动，仅 import 路径适配）；
// 旧模块现为纯 re-export 转调壳。等价性判据 = timelineDerived.golden.json。
// 用户输入排队态派生（批三百，自 assemble user_input 分支抽出单源）：时间线气泡的
// 状态标签与 SessionControls 排队徽标共用同一套判定——两处各写一份必漂移（徽标曾
// 硬编码 0，「真值」即事件派生实时数）。纯函数无 IO。
import type { WireEvent } from '../../types/domain';

const str = (v: unknown): string => (typeof v === 'string' ? v : '');

export interface UserMsgQueueState {
  queued: boolean;
  takeover: boolean;
  consumed: boolean;
  removed: boolean;
  dropped: boolean;
}

// queueStateOf 单条用户输入的排队态（sorted=会话全事件按 id 升序）：
// queued=运行中注入排队；takeover=接管注入（当前轮将以本消息重启）；
// consumed=其后出现新一轮 session_created → 已续跑；
// removed=其后 queue_removed 前缀关联本气泡（载荷带前 80 字预览）；
// dropped=其后取消终局（steered 除外——接管轮其后必开新一轮）或 queue_abandoned
//   且无新一轮 → 随取消作废（治停止后气泡永久卡「排队中」）。
export function queueStateOf(ev: WireEvent, sorted: WireEvent[]): UserMsgQueueState {
  const queued = ev.payload?.queued === true;
  const takeover = ev.payload?.takeover === true;
  const text = str(ev.payload?.text);
  const consumed = queued && sorted.some((e) => e.type === 'session_created' && e.id > ev.id);
  const removed =
    queued &&
    sorted.some((e) => e.type === 'queue_removed' && e.id > ev.id && text.startsWith(str(e.payload?.text)));
  const dropped =
    queued &&
    !consumed &&
    !removed &&
    sorted.some(
      (e) =>
        e.id > ev.id &&
        ((e.type === 'session_finished' && e.payload?.status === 'cancelled' && e.payload?.steered !== true) ||
          e.type === 'queue_abandoned'),
    );
  return { queued, takeover, consumed, removed, dropped };
}

// pendingQueueCount 排队徽标真值：仍在排队中的输入数（queued 且未续跑/未移除/未作废）。
export function pendingQueueCount(events: WireEvent[]): number {
  const sorted = [...events].sort((a, b) => a.id - b.id);
  let n = 0;
  for (const ev of sorted) {
    if (ev.type !== 'user_input') continue;
    const s = queueStateOf(ev, sorted);
    if (s.queued && !s.consumed && !s.removed && !s.dropped) n++;
  }
  return n;
}
