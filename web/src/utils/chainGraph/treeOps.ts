// ── 路径寻址与树编辑（约定见文件头注释）──
import { newStep } from './spec';
import { stepType } from './types';
import type { ChainStepVM } from './types';

interface StepLoc {
  list: ChainStepVM[];
  index: number;
}

function locate(steps: ChainStepVM[], path: string): StepLoc | null {
  const segs = path.split('/');
  let list = steps;
  let i = 0;
  while (i < segs.length) {
    const idx = Number(segs[i]);
    if (!Number.isInteger(idx)) return null;
    if (i === segs.length - 1) return { list, index: idx };
    const kind = segs[i + 1];
    const step = list[idx];
    if (!step) return null;
    if (kind === 'then' || kind === 'else') {
      list = step[kind] ?? [];
      i += 2;
    } else if (kind === 'branch') {
      const bi = Number(segs[i + 2]);
      if (!Number.isInteger(bi)) return null;
      list = step.branches?.[bi]?.steps ?? [];
      i += 3;
    } else {
      return null;
    }
  }
  return null;
}

export function getStep(steps: ChainStepVM[], path: string): ChainStepVM | null {
  const loc = locate(steps, path);
  return loc ? (loc.list[loc.index] ?? null) : null;
}

export function insertAfter(steps: ChainStepVM[], path: string, node: ChainStepVM): boolean {
  const loc = locate(steps, path);
  if (!loc) return false;
  loc.list.splice(loc.index + 1, 0, node);
  return true;
}

// 向 branch 容器尾追加步骤；branchIdx -1=then、-2=else。
export function appendIntoBranch(steps: ChainStepVM[], path: string, branchIdx: number, node: ChainStepVM): boolean {
  const step = getStep(steps, path);
  if (!step) return false;
  if (branchIdx < 0) {
    const key = branchIdx === -1 ? 'then' : 'else';
    if (!step[key]) step[key] = [];
    step[key]!.push(node);
    return true;
  }
  if (!step.branches?.[branchIdx]) return false;
  step.branches[branchIdx].steps.push(node);
  return true;
}

export function appendBranch(steps: ChainStepVM[], path: string, name?: string): boolean {
  const step = getStep(steps, path);
  if (!step || stepType(step) !== 'parallel') return false;
  if (!step.branches) step.branches = [];
  step.branches.push({ name, steps: [newStep('tool')] });
  return true;
}

export function removeBranch(steps: ChainStepVM[], path: string, branchIdx: number): boolean {
  const step = getStep(steps, path);
  if (!step?.branches?.[branchIdx]) return false;
  step.branches.splice(branchIdx, 1);
  return true;
}

export function removeStep(steps: ChainStepVM[], path: string): boolean {
  const loc = locate(steps, path);
  if (!loc || !loc.list[loc.index]) return false;
  loc.list.splice(loc.index, 1);
  return true;
}

// 原位替换节点（类型切换=该类型出厂值覆写，位置与子路径不漂移）。
export function replaceStep(steps: ChainStepVM[], path: string, node: ChainStepVM): boolean {
  const loc = locate(steps, path);
  if (!loc || loc.index >= loc.list.length) return false;
  loc.list[loc.index] = node;
  return true;
}

// 同层内上下移（delta -1 上移 / +1 下移）。
export function moveStep(steps: ChainStepVM[], path: string, delta: -1 | 1): boolean {
  const loc = locate(steps, path);
  if (!loc) return false;
  const j = loc.index + delta;
  if (j < 0 || j >= loc.list.length) return false;
  [loc.list[loc.index], loc.list[j]] = [loc.list[j], loc.list[loc.index]];
  return true;
}

// 深拷贝（链很小，JSON 往返足够；args 模板值本就是 JSON 可表达的标量）。
export function cloneSteps(steps: ChainStepVM[]): ChainStepVM[] {
  return JSON.parse(JSON.stringify(steps)) as ChainStepVM[];
}
