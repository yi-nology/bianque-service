// 行级差异（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §8.1）。
//
// ⭐ 本仓**自实现行级 diff，不引第三方 diff 库**——依赖地板纪律（仓里不留自研代码
// 生成器/重型依赖；先找现成工具，找不到就自实现并把取舍写清楚）。
//
// ⭐ 算法：公共前后缀裁剪 + 中段 LCS 动态规划。
//   · 裁剪：绝大多数改动是「改中间几行」，前后缀裁掉后 LCS 规模骤降；
//   · 规模上限：两侧行数超阈值时**降级为整块替换**（并显式标注「已降级」）——
//     宁可给一个粗但正确的 diff，也不给一个算 30 秒的假精确结果。
//
// ⭐ 判据面是「真正被读取的量」：diff 结果要能**还原**成新文本（add 行拼起来
// 必须等于 newText 的对应部分）——这比断言「行数对」强得多。
export type DiffLineType = 'equal' | 'add' | 'del';

export interface DiffLine {
  type: DiffLineType;
  text: string;
  /** 旧文件行号（1 起）；add 行为 undefined。 */
  oldNo?: number;
  /** 新文件行号（1 起）；del 行为 undefined。 */
  newNo?: number;
}

export interface DiffResult {
  lines: DiffLine[];
  /** 降级标记（true = 规模超阈值，已整块替换）。 */
  degraded: boolean;
  added: number;
  removed: number;
}

/** LCS 规模上限（两侧行数各不超过此值才做精确 LCS）。 */
export const DIFF_MAX_LINES = 1500;

function splitLines(text: string): string[] {
  if (text === '') return [];
  // 保留末尾空行的语义：统一去掉尾部换行再按 \n 切。
  return text.replace(/\r\n/g, '\n').replace(/\n$/, '').split('\n');
}

/**
 * 计算两段文本的行级差异。
 *
 * @param oldText 旧版本内容
 * @param newText 新版本内容
 */
export function diffLines(oldText: string, newText: string): DiffResult {
  const a = splitLines(oldText);
  const b = splitLines(newText);

  // ① 公共前后缀裁剪。
  let pre = 0;
  while (pre < a.length && pre < b.length && a[pre] === b[pre]) pre += 1;
  let suf = 0;
  while (
    suf < a.length - pre &&
    suf < b.length - pre &&
    a[a.length - 1 - suf] === b[b.length - 1 - suf]
  ) {
    suf += 1;
  }
  const midA = a.slice(pre, a.length - suf);
  const midB = b.slice(pre, b.length - suf);

  const lines: DiffLine[] = [];
  for (let i = 0; i < pre; i += 1) lines.push({ type: 'equal', text: a[i], oldNo: i + 1, newNo: i + 1 });

  // ② 规模超限 ⇒ 降级为整块替换（显式标注）。
  if (midA.length > DIFF_MAX_LINES || midB.length > DIFF_MAX_LINES) {
    midA.forEach((t, i) => lines.push({ type: 'del', text: t, oldNo: pre + i + 1 }));
    midB.forEach((t, i) => lines.push({ type: 'add', text: t, newNo: pre + i + 1 }));
    for (let i = 0; i < suf; i += 1) {
      const oi = a.length - suf + i;
      const ni = b.length - suf + i;
      lines.push({ type: 'equal', text: a[oi], oldNo: oi + 1, newNo: ni + 1 });
    }
    return {
      lines,
      degraded: true,
      added: midB.length,
      removed: midA.length,
    };
  }

  // ③ 中段 LCS。
  const lcs = lcsTable(midA, midB);
  let i = 0;
  let j = 0;
  while (i < midA.length && j < midB.length) {
    if (midA[i] === midB[j]) {
      lines.push({ type: 'equal', text: midA[i], oldNo: pre + i + 1, newNo: pre + j + 1 });
      i += 1;
      j += 1;
    } else if (lcs[i + 1][j] >= lcs[i][j + 1]) {
      lines.push({ type: 'del', text: midA[i], oldNo: pre + i + 1 });
      i += 1;
    } else {
      lines.push({ type: 'add', text: midB[j], newNo: pre + j + 1 });
      j += 1;
    }
  }
  while (i < midA.length) {
    lines.push({ type: 'del', text: midA[i], oldNo: pre + i + 1 });
    i += 1;
  }
  while (j < midB.length) {
    lines.push({ type: 'add', text: midB[j], newNo: pre + j + 1 });
    j += 1;
  }

  for (let k = 0; k < suf; k += 1) {
    const oi = a.length - suf + k;
    const ni = b.length - suf + k;
    lines.push({ type: 'equal', text: a[oi], oldNo: oi + 1, newNo: ni + 1 });
  }

  return {
    lines,
    degraded: false,
    added: lines.filter((l) => l.type === 'add').length,
    removed: lines.filter((l) => l.type === 'del').length,
  };
}

/** LCS 长度表（dp[i][j] = midA[i:] 与 midB[j:] 的 LCS 长度）。 */
function lcsTable(a: string[], b: string[]): number[][] {
  const n = a.length;
  const m = b.length;
  const dp: number[][] = Array.from({ length: n + 1 }, () => new Array<number>(m + 1).fill(0));
  for (let i = n - 1; i >= 0; i -= 1) {
    for (let j = m - 1; j >= 0; j -= 1) {
      dp[i][j] = a[i] === b[j] ? dp[i + 1][j + 1] + 1 : Math.max(dp[i + 1][j], dp[i][j + 1]);
    }
  }
  return dp;
}

/**
 * 校验：把 diff 的 equal+add 行拼起来应等于新文本。
 * 供单测与「结果可还原」的自检使用。
 */
export function reconstructNew(lines: DiffLine[]): string {
  return lines
    .filter((l) => l.type === 'equal' || l.type === 'add')
    .map((l) => l.text)
    .join('\n');
}
