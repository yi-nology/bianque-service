// 图模型变量键表的**加载与缓存**（批次四百二十一）。
//
// ⭐ 为什么要有这个模块：变量键表此前只有**前端手抄**的一份
// （components/chains/editor/PropPanels.tsx 的 GRAPH_VAR_KEYS / GRAPH_SYS_VARS），
// 与后端实际写入面**双向漂移**：
//
//	前端给了、后端不写：output.evidence（Report.Evidence 明明存在，只是没导出）、
//	                    sys.now（后端从不写时间戳）；
//	后端写了、前端给不出：output.domain / output.symptom / output.scope /
//	                    output.agent / output.exec_action；
//	两边都错：approval / notify / execute **不写任何变量**，前端却给了 output；
//	          default-value 策略写的是 output.default，前端键表里没有。
//
// ⇒ 用户在控制台插进去的变量**运行期可能恒为空**（静默空串），而该给的键反而选不到。
//
// ⇒ 现在：**后端导出**（单一事实源 = agents.GraphVarKeys）+ 前端**消费**它。
// 本模块只负责「取一次 + 缓存 + 失败回落」，**不持有键表副本**。
import { getChainVarKeys } from '../../api/chains';
import type { ChainVarKeysView } from '../../types/api';

/** 键表形态：节点类型 → 可引用的产出键；系统变量键；v2 兼容占位键。 */
export interface GraphVarKeys {
  nodeKeys: Record<string, string[]>;
  sysVars: string[];
  legacyVars: string[];
}

/** 键表为空时的**兜底**（后端不可达时用；**刻意保守**）。 */
export const EMPTY_VAR_KEYS: GraphVarKeys = { nodeKeys: {}, sysVars: [], legacyVars: [] };

/**
 * 兜底键表（后端不可达时用）。
 *
 * ⚠️ 兜底**只给确定存在的键**（不猜 `output.evidence` / `sys.now`）——
 * 兜底表的职责是「别让编辑器打不开」，不是「假装键表完整」。
 * 猜错的键 = 用户插进去运行期恒为空（静默），比不提供更坏。
 */
export const FALLBACK_VAR_KEYS: GraphVarKeys = {
  nodeKeys: {
    agent: ['output', 'output.summary', 'output.conclusion', 'output.confidence', 'output.has_exec_advice'],
    tool: ['output', 'output.snippet'],
    condition: ['output.case'],
    approval: [],
    notify: [],
    execute: [],
  },
  sysVars: ['sys.input', 'sys.host', 'sys.session_id', 'sys.chain'],
  legacyVars: ['input', 'host', 'summary', 'followups'],
};

let cache: GraphVarKeys | null = null;
let inflight: Promise<GraphVarKeys> | null = null;

/**
 * 取变量键表（**缓存一次**）。
 *
 * ⭐ 缓存的原因：键表是**编译期常量**（后端 agents.GraphVarKeys），运行期不变 ⇒
 * 每个编辑器实例各拉一次是纯浪费。
 *
 * 后端不可达 ⇒ 回落 `FALLBACK_VAR_KEYS`（保守键表），**不抛错**（编辑器不能因为
 * 一个辅助接口不可达就打不开）。
 */
export async function loadVarKeys(): Promise<GraphVarKeys> {
  if (cache) return cache;
  if (inflight) return inflight;
  inflight = getChainVarKeys()
    .then((v: ChainVarKeysView) => {
      const keys: GraphVarKeys = {
        nodeKeys: v.node_keys ?? {},
        sysVars: v.sys_vars ?? [],
        legacyVars: v.legacy_vars ?? [],
      };
      cache = keys;
      return keys;
    })
    .catch(() => FALLBACK_VAR_KEYS)
    .finally(() => {
      inflight = null;
    });
  return inflight;
}

/** 已缓存的键表（同步取；未加载过返回 null）。供测试与需要同步读取的场景用。 */
export function cachedVarKeys(): GraphVarKeys | null {
  return cache;
}

/** 仅测试用：清缓存。 */
export function resetVarKeysCache(): void {
  cache = null;
  inflight = null;
}
