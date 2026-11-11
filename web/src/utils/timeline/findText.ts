// 旧实现转调壳（批次五百五十六 P3-b task-4d1）：实现体已搬入投影层
// （runtime/projections/findText.ts），此处纯 re-export 同名同型导出 ⇒
// barrel 与既有调用点零改动。等价性判据 = timelineDerived.golden.json。
export { findTextOf, obsFindText } from '../../runtime/projections/findText';
