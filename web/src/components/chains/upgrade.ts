// 「升级为图模型 v3」的动作封装（spec 2026-10-22-workflow-orchestration-v3-design §5.9）。
//
// 为什么单独一个文件：升级动作要做「调端点 → 解析服务端回的 v3 YAML → 交回画布」
// 三件事，其中**解析用的是与服务端同源的 YAML 解析器**（chainGraph/spec.ts）——
// 前端不复刻迁移规则（规则单源在服务端 internal/agents.MigrateChainToGraph）。
//
// 抽成独立可测函数：编辑器组件很大，把「调端点 + 判成败 + 解析」摊在这里，
// 判据能直接覆盖「端点失败时**不改**画布」这类边界（错改画布会丢用户的编辑）。

import { migrateChain } from '../../api/chains';
import { parseChainSpec } from '../../utils/chainGraph';
import type { ChainSpecVM } from '../../utils/chainGraph';

/** 升级结果：成功给新 spec；失败给问题清单（**画布保持原样**）。 */
export interface UpgradeResult {
  ok: boolean;
  spec: ChainSpecVM | null;
  issues: string[];
}

/**
 * 把 v2 树模型 spec 升级为 v3 图模型（服务端做迁移）。
 *
 * @param slug 目标 slug（迁移不改 slug，只校验一致）
 * @param yaml 当前 spec 的 YAML 文本（编辑器里的实时内容）
 */
export async function upgradeSpecToGraph(slug: string, yaml: string): Promise<UpgradeResult> {
  let view;
  try {
    view = await migrateChain(slug, yaml);
  } catch (e) {
    return { ok: false, spec: null, issues: [e instanceof Error ? e.message : String(e)] };
  }
  if (!view.migrated) {
    return { ok: false, spec: null, issues: view.issues ?? [] };
  }
  try {
    return { ok: true, spec: parseChainSpec(view.spec_yaml), issues: [] };
  } catch (e) {
    // 服务端回的 YAML 解析不了＝契约破损，不是用户的问题——照样不碰画布。
    return { ok: false, spec: null, issues: [e instanceof Error ? e.message : String(e)] };
  }
}
