// 环节树投影（批次五百五十六 P3-b）。
//
// 承 `utils/stepTree.ts`：按 parent_step_id 建树，观测/用量按 step_id 归附，
// 父环节缺失的孤儿提升为根（详情与事件不一致时不丢数据）。
//
// 本文件同时承载树视图的文本索引（buildTreeFind）——它与树结构同源，
// 拆到两处会让「渲染序」与「查找序」漂移（按 Enter 高亮错卡）。
//
// 当前为转调版：实现体仍在 utils/stepTree.ts，本文件只转发同名导出；
// 等价性测试（steps.test.ts）钉住「转调不漂移」，搬实现体时由它兜底。
import type { StepView } from '../../types/api';
import type { StepTreeVM, TimelineItem, WireEvent } from '../../types/domain';
import { buildStepTree, buildTreeFind, type TreeFindIndex } from '../../utils/stepTree';

export function stepTree(steps: StepView[], events: WireEvent[]): StepTreeVM[] {
  return buildStepTree(steps, events);
}

export function treeFindIndex(
  ctx: TimelineItem[],
  roots: StepTreeVM[],
  tailText?: string,
): TreeFindIndex {
  return buildTreeFind(ctx, roots, tailText);
}

export type { TreeFindIndex };
