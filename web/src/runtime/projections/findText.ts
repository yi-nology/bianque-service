// 会话内查找文本提取投影（批次五百五十六 P3-b）。
// 承 `utils/timeline/findText.ts`：TimelineItem 各 kind → 查找条目文本（流式/树形共用同一映射）。
// 当前为转调版：实现体仍在旧模块，本文件只转发同名导出；
// 等价性测试钉住「转调不漂移」，搬实现体时由它兜底。
import type { ObservationVM, TimelineItem } from '../../types/domain';
import { findTextOf as oldFindTextOf, obsFindText as oldObsFindText } from '../../utils/timeline/findText';

export function obsFindText(o: ObservationVM): string {
  return oldObsFindText(o);
}

export function findTextOf(it: TimelineItem): string {
  return oldFindTextOf(it);
}
