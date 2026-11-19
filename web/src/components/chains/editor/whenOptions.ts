// 条件判定域（when.field）的候选路径（批617，ChainDagEditor 拆分件）：
// 判定域是**自由文本**输入时的病根=typo 要到运行期「变量未解析」才显形。后端校验
// （internal/agents/graph_v3.go ValidateGraphWhen + 上游引用检查）只接受
// 「<上游节点id>.<键>」形态（head 必须是上游节点；head=='sys' 放行）——本函数把
// **同一判据面**做成候选表：上游节点 × varKeys.nodeKeys[节点类型] + 系统变量。
// 键表单源=后端导出（GraphVarKeys），这里不持有副本、不猜键（表里没有就不给选项）。
import type { GraphNodeVM } from '../../../utils/chainGraph';
import { graphNodeType } from '../../../utils/chainGraph';
import type { GraphVarKeys } from '../../../utils/chainGraph/varKeys';

export interface WhenFieldOption {
  value: string;
  label: string;
}

// whenFieldOptions 判定域候选（纯）：上游节点每种类型按权威键表展开成
// `<id>.<key>`，再拼系统变量（sys.input 等——后端对 head=='sys' 放行）。
// 同值去重（多节点同键不同 id 不会重，但 sys 与节点键理论上可撞，防御性去重）。
export function whenFieldOptions(upstream: GraphNodeVM[], varKeys: GraphVarKeys): WhenFieldOption[] {
  const seen = new Set<string>();
  const out: WhenFieldOption[] = [];
  const push = (value: string): void => {
    if (seen.has(value)) return;
    seen.add(value);
    out.push({ value, label: value });
  };
  for (const n of upstream) {
    for (const k of varKeys.nodeKeys[graphNodeType(n)] ?? []) {
      push(`${n.id}.${k}`);
    }
  }
  for (const v of varKeys.sysVars) push(v);
  return out;
}