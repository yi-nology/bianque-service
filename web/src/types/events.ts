// 事件载荷的 typed 面（批次五百一十 P1）。
//
// 两段单源、各管一头：
//   - 类型联合 EVENT_KINDS：Go 生成（web/src/types/eventkinds.ts，禁手编）；
//   - 载荷形状 Ev*：IDL 生成（web/src/types/api/sessions.ts，禁手编）。
// 本文件是**唯一手写件**：把「哪类事件已类型化」这件事显式登记出来。
//
// 为什么不做全量 mapped type（{ [K in EventKind]: Payload }）：那是 P3 的目标。
// P1 一次只迁 7 类，全量映射会逼人立刻写 78 个 interface——产物是 78 份
// 「看起来 typed 其实全靠 as」的壳，比现在的 Record<string, unknown> 更骗人。
// 因此本表按批增长，TYPED_KINDS.length 由测试钉住（涨一批改一次数字）。
import type {
  EvReasoning,
  EvStepFinished,
  EvText,
  EvTextDelta,
  EvToolCall,
  EvToolResult,
} from './api/sessions';
import { EVENT_KINDS } from './eventkinds';
import type { EventKind } from './eventkinds';

export interface EventPayloads {
  reasoning: EvReasoning;
  text: EvText;
  reasoning_delta: EvTextDelta;
  text_delta: EvTextDelta;
  tool_call: EvToolCall;
  tool_result: EvToolResult;
  step_finished: EvStepFinished;
}

export type TypedKind = keyof EventPayloads;
export type PayloadOf<K extends TypedKind> = EventPayloads[K];

// 元素类型是 TypedKind（写一个 EventPayloads 里没有的键 ⇒ 编译失败）；
// 「漏写一个」由下面的 _AllTypedKindsListed 编译期断言兜住（不是靠测试计数——
// 计数只在「同时改 EventPayloads 与 TYPED_KINDS」时才有效，而漏写恰恰是只改前者）。
export const TYPED_KINDS = [
  'reasoning',
  'text',
  'reasoning_delta',
  'text_delta',
  'tool_call',
  'tool_result',
  'step_finished',
] as const satisfies readonly TypedKind[];

// Pair 一次，事件流逐帧调用（不要每次 new Set）。
export const TYPED_KIND_SET: ReadonlySet<string> = new Set<string>(TYPED_KINDS);

/** 事件类型是否已类型化；未类型化 ≠ 未知（EventKind 里有，只是 P1 没迁）。 */
export function isTypedKind(kind: string): kind is TypedKind {
  return TYPED_KIND_SET.has(kind);
}

// 词表成员判定——**未知桶的判据只能是它，不能是 isTypedKind**。
// 词表 90 条里 P1 只迁了 7 条载荷；拿 isTypedKind 当未知判据，会把 83 条「已登记但
// 未迁载荷」的类型全算成未知 ⇒ 未知桶恒满，真正的新类型（后端新增、前端词表未更新）
// 被淹没在噪声里，等于没有观测面。
export const EVENT_KIND_SET: ReadonlySet<string> = new Set<string>(EVENT_KINDS);

/** 事件类型是否在词表内（Go 侧 kinds.go 单源生成）。false = 前端不认识该类型。 */
export function isKnownKind(kind: string): kind is EventKind {
  return EVENT_KIND_SET.has(kind);
}

// ── 编译期断言（tsc 才算，无运行时产物）────────────────────────────────
//
// 两条都必须能**真的让 tsc 报错**。把断言写成裸 type 别名（例如
// export type X = never）是没用的：未被约束引用的别名 tsc 不报（实测零错）——
// 那就是一条永不报警的死规则。故一律经 AssertTrue 约束（false ⇒ 不满足 true）。
type AssertTrue<T extends true> = T;

/** TYPED_KINDS 必须覆盖 EventPayloads 的全部键（漏写一个 ⇒ 这里 tsc 红）。 */
type MissingTypedKind = Exclude<TypedKind, (typeof TYPED_KINDS)[number]>;
export type _AllTypedKindsListed = AssertTrue<[MissingTypedKind] extends [never] ? true : false>;

/** 每个 typed kind 必须落在生成词表 EVENT_KINDS 内（写错名字 ⇒ 这里 tsc 红）。 */
export type _TypedKindsAreEventKinds = AssertTrue<TypedKind extends EventKind ? true : false>;
