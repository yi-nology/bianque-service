// 工作台自有类型（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §3.1）。
//
// ⚠️ 不放 web/src/types/api/：那个目录是 IDL 生成件（make ts-gen 产出，禁手编）。
// 工作台的 UI 形态类型（面板/tab/位置）**不是 wire 契约**，不入 IDL。

/** 四个子面板的种类。顺序即 tab 栏展示顺序。 */
export type WorkbenchTabKind = 'trajectory' | 'terminal' | 'workspace' | 'changes';

/** 停靠位置：右侧竖栏 / 底部横栏。移动端强制 bottom。 */
export type WorkbenchDockMode = 'right' | 'bottom';

export interface WorkbenchTabDef {
  kind: WorkbenchTabKind;
  /** 中文短标签（tab 栏文字）。 */
  label: string;
  /** 未实现时的占位说明——阶段一每个 tab 都是壳，标注清楚避免「点开是白的」。 */
  placeholder: string;
}
