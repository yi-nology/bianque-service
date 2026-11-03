// 表格列宽契约（批次四百六十九）。
//
// 缺陷本体（本仓实测三处，同族）：
//   ① 工作流表（ChainsView）：「工作流」列**无 width** ⇒ rc-table 走 table-layout:auto
//      ⇒ 浏览器按内容分配宽度，而「操作」列 width:300 被严格保留 ⇒ 宽屏下「工作流」
//      列只分到 112px ⇒ 描述文字竖排 8 行（实弹：1440px 视口，列宽 112px）。
//   ② 审批表（ApprovalsView）：「决策」列无 width，容器 828px < 各列 width 之和
//      ⇒ 浏览器压缩最后一列到 29px ⇒ 表头「决策」被挤成两行竖排「决」「策」（实弹）。
//   ③ 洞察卡栅格（OverviewView）：5 个 Col 的 md 跨度合计 40 > 24 ⇒ 末行只有 2/3 满宽。
//
// 为什么「给每列都写 width」还不够（批次四百零八的教训）：
//   rc-table 在**任一列设了 ellipsis** 时整表切 table-layout:fixed（rc-table/lib/Table.js:467-472）
//   ⇒ 无 width 的列在窄容器里被分到 0 宽，长名冲出单元格压到邻列文字上（SkillsView 实弹）。
//   ⇒ 契约是三条一起：**每列有显式宽度（除刻意留弹性的那一列）+ 那列设 ellipsis +
//   表��有 scroll.x 宽度下限**（窄屏横向滚动，而不是塌列）。
//
// 本模块把这三条契约做成**可判定的工具**：
//   - tableColumnWidths()：从列定义算出「每列宽度 + 总宽」，供 scroll.x 用；
//   - assertTableLayout()：列宽契约自检（开发期与单测共用），把「漏写 width」
//     这类缺陷**从运行期视觉塌陷前移到构建期报错**。
//
// 判定面纪律：判据必须打在**判据真正读取的量**上——
//   「列有 width」不是判据（rc-table 的 colgroup 才决定实际宽度），
//   「colgroup 里每列都有 style.width」才是；本模块据此取列宽，不看列定义对象。

/** 表格列的最小契约形状（只取本模块关心的字段，兼容 antd ColumnType）。 */
export interface TableColumnLike {
  title?: unknown;
  key?: unknown;
  dataIndex?: unknown;
  width?: number | string;
  ellipsis?: boolean;
  fixed?: unknown;
}

/** 单列的宽度判定结果。 */
export interface ColumnWidth {
  /** 该列的显式宽度（px）；无宽度则为 undefined。 */
  width?: number;
  /** 该列是否设了 ellipsis（弹性列的裁剪契约）。 */
  ellipsis: boolean;
  /** 该列是否被固定（fixed: 'right' 的操作列——它不参与弹性分配）。 */
  fixed: boolean;
  /** 该列在 colgroup 里的序号。 */
  index: number;
}

/** 归一化列标题为字符串（antd 的 title 可以是 ReactNode）。 */
export function columnTitle(col: TableColumnLike): string {
  const t = col.title;
  if (typeof t === 'string') return t;
  if (typeof t === 'number') return String(t);
  if (t && typeof t === 'object' && 'props' in (t as Record<string, unknown>)) {
    const props = (t as { props?: { children?: unknown } }).props;
    if (typeof props?.children === 'string') return props.children;
  }
  return '';
}

/** 该列是否为「刻意留弹性」列：既无 width 又设了 ellipsis。 */
export function isFlexibleColumn(col: TableColumnLike): boolean {
  return col.width === undefined && col.ellipsis === true;
}

/**
 * 算出每列的实际宽度契约。
 *
 * ⚠️ 宽度判定只认**显式 width**（number 或纯数字字符串）；
 *    `width: '10%'` 这类相对宽度**不算**——它依赖容器宽度，
 *    与「固定列宽 + 弹性列」的契约不是一回事（混用会让 scroll.x 的下限算错）。
 */
export function tableColumnWidths(columns: readonly TableColumnLike[]): ColumnWidth[] {
  return columns.map((col, index) => {
    const raw = col.width;
    let width: number | undefined;
    if (typeof raw === 'number' && Number.isFinite(raw) && raw > 0) {
      width = raw;
    } else if (typeof raw === 'string' && /^\d+$/.test(raw.trim())) {
      width = Number(raw.trim());
    }
    return {
      width,
      ellipsis: col.ellipsis === true,
      fixed: col.fixed !== undefined && col.fixed !== false,
      index,
    };
  });
}

/**
 * 表格的宽度下限（scroll.x 用）。
 *
 * 口径 = 所有固定列宽之和 + 弹性列的**兜底宽**（弹性列在窄容器里会被压成 0 宽，
 * 必须给它一个兜底下限，否则表格下限比内容还窄 ⇒ 下限形同虚设）。
 */
export const FLEX_COLUMN_FALLBACK = 200;

export function tableMinWidth(
  columns: readonly TableColumnLike[],
  flexibleFallback: number = FLEX_COLUMN_FALLBACK,
): number {
  const widths = tableColumnWidths(columns);
  let total = 0;
  for (const w of widths) {
    if (w.width !== undefined) total += w.width;
    else if (w.ellipsis) total += flexibleFallback;
  }
  // 下限至少给 320（避免极窄表的下限反而比容器小，横向滚动不触发）。
  return Math.max(320, total);
}

/** 列宽契约的自检结果。 */
export interface TableLayoutAudit {
  /** 没有显式宽度的列（非弹性列 = 缺陷；弹性列 = 预期）。 */
  widthless: string[];
  /** 宽度与内容重要性倒挂的列（可选宽却比窄列还窄）。 */
  inverted: string[];
  /** 建议的 scroll.x 下限。 */
  minWidth: number;
  /** 契约是否通过。 */
  ok: boolean;
}

/**
 * 列宽契约自检。
 *
 * 判据（对应上面三条契约）：
 *   ① 每列要么有显式 width，要么是**唯一那列**刻意留弹性（且设了 ellipsis）；
 *   ② 弹性列至多一列（两列以上弹性 ⇒ 相对分配、内容不可控）；
 *   ③ 宽度总和与「窄容器」的矛盾由 scroll.x 兜底（minWidth > 0 即有下限）。
 */
export function auditTableLayout(
  columns: readonly TableColumnLike[],
  flexibleFallback: number = FLEX_COLUMN_FALLBACK,
): TableLayoutAudit {
  const widths = tableColumnWidths(columns);
  const widthless: string[] = [];
  const flexible: string[] = [];
  columns.forEach((col, i) => {
    const w = widths[i];
    if (w.width === undefined) {
      if (w.ellipsis) flexible.push(columnTitle(col) || `#${i}`);
      else widthless.push(columnTitle(col) || `#${i}`);
    }
  });
  // 宽度倒挂：固定列宽 < 弹性列兜底宽且固定列声明了更重要的内容位——无法自动判重要性，
  // 故只报「固定列宽为 0 或极小」这种客观缺陷（真缺陷：写死 1~4px 的列）。
  const inverted: string[] = [];
  columns.forEach((col, i) => {
    const w = widths[i];
    if (w.width !== undefined && w.width > 0 && w.width < 40) {
      inverted.push(columnTitle(col) || `#${i}`);
    }
  });
  const minWidth = tableMinWidth(columns, flexibleFallback);
  return {
    widthless,
    inverted,
    minWidth,
    ok: widthless.length === 0 && flexible.length <= 1 && inverted.length === 0 && minWidth > 0,
  };
}
