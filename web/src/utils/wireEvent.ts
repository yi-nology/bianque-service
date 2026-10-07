// wire 事件归一化（批次二百一十一）：REST format=json 回填下发的是 model.Event 序列化形
// （时间字段 created_at），前端 WireEvent 契约是 occurred_at（SSE 路径由服务端
// eventbus.Event 补齐）。缺映射时 buildRounds 轮次归并拿 undefined 比较，收尾事件全堆到
// 循环尾结算，尾轮待审批卡被首轮旧 closer 错误折叠进「已完成本轮」组且自动定位静默失效
// （sess-1007-k5sfsw2x 实弹）。服务端 JSON 路径已同批补 occurred_at，此处兜底旧部署/
// 分享页等未经新服务端的路径。
import type { WireEvent } from '../types/domain';

export function normalizeWireEvent<T extends WireEvent>(e: T): T {
  if (!e.occurred_at && e.created_at) return { ...e, occurred_at: e.created_at };
  return e;
}
