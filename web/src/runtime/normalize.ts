// wire 帧 → 领域事件（批次五百一十 P1）。
//
// 唯一的类型断言点：wire 的 payload 是 Record<string, unknown>（上游
// eventbus.Event.Payload 就是 map[string]any），而 Ev* 形状由 IDL 声明。
// 断言成立的理由**不在前端**：Go 侧 events 构造器逐个键产出，
// internal/engine/events/payload_test.go 的 TestPayloadCoversIDLFields 钉住
// 「构造器键面 ≡ IDL struct 键面」（DisallowUnknownFields + 往返等价）。
// 前端因此可以信任形状，只有**可选键**需要运行期判存在。
//
// 未类型化/未知类型一律进 unknown 桶——不猜、不丢（与 eventsDropped 的诚实性同源）。
import type { EventKind } from '../types/eventkinds';
import type { EventPayloads, TypedKind } from '../types/events';
import { isTypedKind } from '../types/events';
import type { WireEvent } from '../types/domain';

interface EventBase {
  seq: number;
  at: string;
  raw: WireEvent;
}

/** 已类型化事件：kind 决定 payload 形状（mapped type ⇒ 判别联合）。 */
export type KnownEvent = {
  [K in TypedKind]: EventBase & {
    tag: 'known';
    kind: K;
    type: EventKind;
    payload: EventPayloads[K];
  };
}[TypedKind];

/** 未类型化事件：保留原始帧，运行面板可查看。 */
export type UnknownEvent = EventBase & {
  tag: 'unknown';
  type: string;
};

export type DomainEvent = KnownEvent | UnknownEvent;

export function normalizeEvent(w: WireEvent): DomainEvent {
  const seq = typeof w.id === 'number' ? w.id : 0;
  const at = w.occurred_at || w.created_at || '';
  const type = typeof w.type === 'string' ? w.type : '';
  const payload = w.payload ?? {};
  if (isTypedKind(type)) {
    return known(type, payload, seq, at, w);
  }
  return { tag: 'unknown', type, seq, at, raw: w };
}

function known<K extends TypedKind>(
  kind: K,
  payload: Record<string, unknown>,
  seq: number,
  at: string,
  raw: WireEvent,
): KnownEvent {
  // 断言成立的理由见文件头；这里是全仓唯一需要它的地方。
  // 过一层 unknown：Record<string, unknown> 与 Ev* 无结构重叠声明，直接 as 会被 tsc
  // 判为「疑似笔误」（TS2352）。这条断言的全部理由在文件头，此处只是形式化。
  const shaped = payload as unknown as EventPayloads[K];
  return { tag: 'known', kind, type: kind, payload: shaped, seq, at, raw } as KnownEvent;
}

/** 取指定 kind 的载荷；kind 不符或事件未类型化时 undefined（不抛）。 */
export function payloadOf<K extends TypedKind>(e: DomainEvent, kind: K): EventPayloads[K] | undefined {
  if (e.tag !== 'known' || e.kind !== kind) return undefined;
  return e.payload as EventPayloads[K];
}
