// v2 树模型结构编辑（ChainDagEditor 拆分件，批611）：clone → mutate → set 提交面 +
// 增删/移位/分支管理/换型/属性改写 handler。全部由 useTreeEditing 收拢，
// 主组件原逻辑逐字搬迁（applySpec 提交唯一，coalesce 语义不变）。
import {
  appendBranch,
  appendIntoBranch,
  cloneSteps,
  getStep,
  insertAfter,
  moveStep,
  newStep,
  removeBranch,
  removeStep,
  replaceStep,
} from '../../../utils/chainGraph';
import type { ChainSpecVM, ChainStepVM } from '../../../utils/chainGraph';
import { joinPath, siblingInsert } from './helpers';

// 与主组件 applySpec 同签名（提交进撤销栈；coalesceKey 相同且时间窗内合成一次撤销）。
export type ApplySpec = (next: ChainSpecVM | ((prev: ChainSpecVM) => ChainSpecVM), opts?: { coalesceKey?: string }) => void;

export interface TreeEditing {
  mutate: (fn: (steps: ChainStepVM[]) => string | null) => void;
  addNode: (type: string) => void;
  addToContainer: (branchIdx: number) => void;
  addBranchToSelected: () => void;
  removeBranchAt: (bi: number) => void;
  renameBranchAt: (bi: number, branchName: string) => void;
  changeType: (type: string) => void;
  updateSelected: (patch: Partial<ChainStepVM>) => void;
  moveSelected: (delta: -1 | 1) => void;
  removeSelected: () => void;
}

export function useTreeEditing(opts: {
  spec: ChainSpecVM;
  applySpec: ApplySpec;
  selected: string | null;
  setSelected: (s: string | null) => void;
}): TreeEditing {
  const { spec, applySpec, selected, setSelected } = opts;

  const mutate = (fn: (steps: ChainStepVM[]) => string | null): void => {
    const steps = cloneSteps(spec.steps);
    const np = fn(steps);
    if (np !== null) setSelected(np);
    applySpec({ ...spec, steps });
  };

  const addNode = (type: string): void => {
    const node = newStep(type);
    if (!selected) {
      mutate((steps) => {
        steps.push(node);
        return `${steps.length - 1}`;
      });
      return;
    }
    const { prefix, index } = siblingInsert(selected);
    mutate((steps) => (insertAfter(steps, selected, node) ? joinPath(prefix, index) : null));
  };

  const addToContainer = (branchIdx: number): void => {
    if (!selected) return;
    const step = getStep(spec.steps, selected);
    if (!step) return;
    const key = branchIdx === -1 ? 'then' : branchIdx === -2 ? 'else' : `branch/${branchIdx}`;
    const len = branchIdx === -1 ? (step.then ?? []).length : branchIdx === -2 ? (step.else ?? []).length : (step.branches?.[branchIdx]?.steps ?? []).length;
    // 并行分支内仅 agent/tool 合法，出厂给 tool；then/else 通用，出厂给 agent
    const node = newStep(branchIdx >= 0 ? 'tool' : 'agent');
    mutate((steps) => (appendIntoBranch(steps, selected, branchIdx, node) ? `${selected}/${key}/${len}` : null));
  };

  const addBranchToSelected = (): void => {
    if (!selected) return;
    mutate((steps) => {
      const n = (getStep(steps, selected)?.branches?.length ?? 0) + 1;
      return appendBranch(steps, selected, `分支${n}`) ? selected : null;
    });
  };

  const removeBranchAt = (bi: number): void => {
    if (!selected) return;
    mutate((steps) => {
      removeBranch(steps, selected, bi);
      return null;
    });
  };

  const renameBranchAt = (bi: number, branchName: string): void => {
    if (!selected) return;
    const steps = cloneSteps(spec.steps);
    const node = getStep(steps, selected);
    if (node?.branches?.[bi]) node.branches[bi] = { ...node.branches[bi], name: branchName.trim() || undefined };
    applySpec({ ...spec, steps }, { coalesceKey: `step:${selected}:branch${bi}` });
  };

  const changeType = (type: string): void => {
    if (!selected) return;
    mutate((steps) => {
      const old = getStep(steps, selected);
      const node = newStep(type);
      // 换型保留新类型同样暴露的已填字段（误触换型不再清空 agent/tool 配置；
      // 类型专属字段如 condition.when/parallel.branches 不跨型搬运）
      if (old) {
        if (node.agent !== undefined && old.agent) node.agent = old.agent;
        if (node.instruction !== undefined && old.instruction) node.instruction = old.instruction;
        // 钉扎技能随 agent 语义保属性（agent→其它→agent 往返不丢）
        if (node.agent !== undefined && old.skill) {
          node.skill = old.skill;
          if (old.skill_version) node.skill_version = old.skill_version;
        }
        if (node.tool !== undefined && old.tool) node.tool = old.tool;
        if (node.args !== undefined && old.args && Object.keys(old.args).length > 0) node.args = old.args;
      }
      return replaceStep(steps, selected, node) ? selected : null;
    });
  };

  const updateSelected = (patch: Partial<ChainStepVM>): void => {
    if (!selected) return;
    const steps = cloneSteps(spec.steps);
    const node = getStep(steps, selected);
    if (node) Object.assign(node, patch);
    applySpec({ ...spec, steps }, { coalesceKey: `step:${selected}:${Object.keys(patch).join(',')}` });
  };

  const moveSelected = (delta: -1 | 1): void => {
    if (!selected) return;
    const segs = selected.split('/');
    const idx = Number(segs[segs.length - 1]);
    mutate((steps) => (moveStep(steps, selected, delta) ? joinPath(segs.slice(0, -1).join('/'), idx + delta) : null));
  };

  const removeSelected = (): void => {
    if (!selected) return;
    mutate((steps) => {
      removeStep(steps, selected);
      return null;
    });
    setSelected(null);
  };

  return {
    mutate,
    addNode,
    addToContainer,
    addBranchToSelected,
    removeBranchAt,
    renameBranchAt,
    changeType,
    updateSelected,
    moveSelected,
    removeSelected,
  };
}
