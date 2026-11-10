// 执行时间线投影（批次五百五十六 P3-b）。
// 承 `utils/execTimeline.ts`：步骤簿记（seq/时刻/状态全是平台事实）→ timeline 图表 spec。
// 零 LLM、零编造。
//
// 当前为转调版：实现体仍在 utils/execTimeline.ts，本文件只转发同名导出；
// 等价性测试（brain.test.ts）钉住「转调不漂移」，搬实现体时由它兜底。
import type { ChartSpecVM } from '../../types/domain';
import { buildExecTimeline, type ExecStepLike } from '../../utils/execTimeline';

export function execTimeline(steps: ExecStepLike[] | undefined): ChartSpecVM | null {
  return buildExecTimeline(steps);
}

export type { ExecStepLike };
