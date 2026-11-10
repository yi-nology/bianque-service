// LLM 轮次视图（ObservationVM 路线）投影（批次五百五十六 P3-b）。
// 承 `utils/rounds.ts`：ObservationVM[] → RoundVM[]（思维链卡片数据源；与 timeline 路线 buildRounds 同名不同义，勿混）。
// 当前为转调版：实现体仍在旧模块，本文件只转发同名导出；
// 等价性测试钉住「转调不漂移」，搬实现体时由它兜底。
import type { ObservationVM, UsageDigest } from '../../types/domain';
import {
  buildRounds as oldBuildRounds,
  groupByAgent as oldGroupByAgent,
} from '../../utils/rounds';

export function buildRounds(items: ObservationVM[], usageByIteration?: Record<number, UsageDigest>) {
  return oldBuildRounds(items, usageByIteration);
}

export function groupByAgent(items: ObservationVM[]): { agent: string; items: ObservationVM[] }[] {
  return oldGroupByAgent(items);
}
