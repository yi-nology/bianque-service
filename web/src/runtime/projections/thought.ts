// 思维流投影（批次五百五十六 P3-b）。
//
// 承 `utils/thoughtStream.ts`：跨步骤抽取全部 reasoning（按事件 id 升序 = 发生序），
// 归附所属环节的 agent slug；孤儿（环节骨架缺失）保留原 payload agent 不丢数据；
// 尾部挂真流式活卡（deltas）与思考窗耗时（thinkSpans）。
//
// ⚠️ **只 import 类型，不 import store 的运行时值**：store 会 import 投影层，
// 投影若 import store 的值（如 deltaKey）⇒ 循环依赖（模块初始化顺序不确定 ⇒
// 偶发 undefined）。搬实现体阶段再把 deltaKey 一并处理，本文件只转发。
//
// 当前为转调版：实现体仍在 utils/thoughtStream.ts，本文件只转发同名导出；
// 等价性测试（thought.test.ts）钉住「转调不漂移」，搬实现体时由它兜底。
import type { DeltaBucket, ThinkSpan } from '../../store/sessionStore';
import type { StepView } from '../../types/api';
import type { WireEvent } from '../../types/domain';
import {
  buildThoughtStream,
  streamAgents,
  type ThoughtStreamItem,
} from '../../utils/thoughtStream';

export interface ThoughtInput {
  events: WireEvent[];
  steps: StepView[];
  deltas?: Record<string, DeltaBucket>;
  thinkSpans?: Record<string, ThinkSpan>;
}

export function thoughtStream(input: ThoughtInput): ThoughtStreamItem[] {
  return buildThoughtStream(input.events, input.steps, input.deltas, input.thinkSpans);
}

export { streamAgents, type ThoughtStreamItem };
