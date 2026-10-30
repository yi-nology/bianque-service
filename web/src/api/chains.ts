// 工作流（链模板）端点（spec 2026-09-18-chain-v2-workflow §7）：模板 CRUD/启停/手动触发。
// 触发语义：run=entry "chain" 建会话，编排/审批全链与手工会话一致（治理零旁路）。
// 类型单源：IDL 生成件（types/api，idl/chain.thrift）——本模块只 re-export + 请求体锚 IDL Req。
import type {
  ChainIDReq,
  ChainMigrateReq,
  ChainNlDraftReq,
  ChainNodeProbeReq,
  ChainPromoteDraftReq,
  ChainValidateReq,
  CreateChainReq,
  RunChainReq,
  SetChainEnabledReq,
  UpdateChainReq,
} from '../types/api';
import type {
  ChainAlertRoutesView, ChainDefGetView, ChainMigrateView, ChainNlDraftView, ChainNodeProbeView, ChainPromoteDraftView, ChainVarKeysView, ChainRunsView, ChainTemplateView, ChainValidateView, CreateChainView, ListChainsView, RunChainView, StaleChainImpactsView,
} from '../types/api';
import { BASE, get, post } from './client';

export type {
  ChainAlertRoutesView,
  ChainDefGetView,
  ChainMigrateView,
  ChainNodeProbeView,
  ChainRunsView,
  ChainTemplateView,
  ChainValidateView,
  CreateChainReq,
  CreateChainView,
  ListChainsView,
  RunChainView,
  StaleChainImpactView,
  StaleChainImpactsView,
  UpdateChainReq,
} from '../types/api';

export function listChains(): Promise<ListChainsView> {
  return get(`${BASE}/chains`);
}

/**
 * 存量体检：已启用但引用了**未注册专家**的链。
 *
 * ⭐ 为什么需要它（批次四百六十八）：包级停用 = 整包跳过（专家不注册）
 * ⇒ 引用该包专家的已启用链运行期瘫（派发被 Guard 拒，reason=not_allowed）⇒
 * 此前**零告警**，直到运行期才爆出来。本面把「已经处于该状态」的链显性化。
 */
export function listStaleChainImpacts(): Promise<StaleChainImpactsView> {
  return get(`${BASE}/chains/stale-impacts`);
}

/**
 * 变量键表（权威）：下游可引用的产出键 + 系统变量 + v2 兼容占位。
 *
 * ⭐ **不要在前端手抄键表**（批次四百二十一）：此前手抄的一份与后端实际写入面双向漂移
 * ⇒ 用户插进去的变量运行期可能恒为空。现在由后端导出（单一事实源 agents.GraphVarKeys），
 * 控制台消费它。
 */
export function getChainVarKeys(): Promise<ChainVarKeysView> {
  return get(`${BASE}/chains/var-keys`);
}

export function createChain(spec: CreateChainReq): Promise<CreateChainView> {
  return post(`${BASE}/chains/create`, spec);
}

export function getChain(chainId: string): Promise<ChainTemplateView> {
  return get(`${BASE}/chains/get?chain_id=${encodeURIComponent(chainId)}`);
}

// IDL UpdateChainReq 含 chain_id；body 直用全量 Req（slug 内嵌一致性校验兜漂移）。
export function updateChain(chainId: string, spec: Omit<UpdateChainReq, 'chain_id'>): Promise<ChainTemplateView> {
  const body: UpdateChainReq = { chain_id: chainId, ...spec };
  return post(`${BASE}/chains/update`, body);
}

export function setChainEnabled(chainId: string, enabled: boolean): Promise<ChainTemplateView> {
  const body: SetChainEnabledReq = { chain_id: chainId, enabled };
  return post(`${BASE}/chains/enabled`, body);
}

export function deleteChain(chainId: string): Promise<void> {
  const body: ChainIDReq = { chain_id: chainId };
  return post(`${BASE}/chains/delete`, body);
}

export function runChain(chainId: string, input: string, host?: string): Promise<RunChainView> {
  const body: RunChainReq = { chain_id: chainId, input, host: host ?? '' };
  return post(`${BASE}/chains/run`, body);
}

// 运行历史（entry=chain 会话，新→旧；slug=pinned_expert 查询键）。
// 批次一百七十四：slug 空缺省=全工作流运行统一视图（服务端空串跳过 pinned_expert 过滤）。
export function getChainRuns(slug = '', limit = 20): Promise<ChainRunsView> {
  const q = new URLSearchParams({ limit: String(limit) });
  if (slug) q.set('slug', slug);
  return get(`${BASE}/chains/runs?${q.toString()}`);
}

// 保存前校验+结构回显（不落库）：复用服务端全量校验清单，通过则返回只读缩进结构。
export function validateChain(slug: string, spec_yaml: string): Promise<ChainValidateView> {
  const body: ChainValidateReq = { slug, spec_yaml };
  return post(`${BASE}/chains/validate`, body);
}

// v2 树模型 → v3 图模型 迁移（不落库；返回迁移后的 YAML 与问题清单）。
//
// **迁移规则单源在服务端**（internal/agents.MigrateChainToGraph）：前端不再自己
// 实现一份映射——两份规则必然漂，而迁移规则漂的后果是「用户改了一版图、引擎跑
// 的是另一版语义」，且极难发现。
export function migrateChain(slug: string, spec_yaml: string): Promise<ChainMigrateView> {
  const body: ChainMigrateReq = { slug, spec_yaml };
  return post(`${BASE}/chains/migrate`, body);
}

// 包声明链 def 只读面（运行时拓扑按 slug 寻结构；slug 不在包链集合 → spec_yaml 空串）。
export function getChainDef(slug: string): Promise<ChainDefGetView> {
  return get(`${BASE}/chains/def?slug=${encodeURIComponent(slug)}`);
}

// 告警→链路由规则只读清单（含链可用性校验；规则由服务端 conf 配置，改后重启生效）。
export function getChainAlertRoutes(): Promise<ChainAlertRoutesView> {
  return get(`${BASE}/chains/routes`);
}

// 自然语言创建草稿（批次一百七十九）：LLM 产 YAML→服务端 ValidateSpec 全量校验，
// 不落库——ok 走 DAG 编辑器预填人工审阅；issues 原样回显。走真 LLM 实测 10~30s
//（自修轮最坏 ~54s），10s 全站缺省必断（批次一百八十二实弹：openresty 499 三连=
// 客户端到点弃单，服务端 200 被整份丢弃）——宽限 120s。
export function nlDraftChain(text: string, sessionId?: string): Promise<ChainNlDraftView> {
  // sessionId 非空=评估报告→链草稿预填（批三百零四，R7「交接」件）：素材=服务端
  // 终报机读面直读（不回传前端再上传）；text 仅作补充指示。
  return post(`${BASE}/chains/nl-draft`, (sessionId ? { text, session_id: sessionId } : { text }) satisfies Partial<ChainNlDraftReq>, 120_000);
}

// 会话沉淀草稿（批次二百零三，spec 2026-10-07-promotion-channel-generalexec §2）：
// 环节序列确定性抽取（LLM 零参与，秒级返回），复用 nl-draft 草稿确认制——ok 走
// DAG 编辑器预填，人工修剪确认才落库。
export function promoteDraftChain(sessionId: string): Promise<ChainPromoteDraftView> {
  return post(`${BASE}/chains/promote-draft`, { session_id: sessionId } satisfies Partial<ChainPromoteDraftReq>);
}

// 工具节点试调（单节点 dry-run）：只读直调一次；变异工具被审计门拦成待批文案。
export function probeChainNode(tool: string, argsJson: string, host?: string): Promise<ChainNodeProbeView> {
  const body: ChainNodeProbeReq = { tool, args_json: argsJson, host: host ?? '' };
  return post(`${BASE}/chains/node-probe`, body);
}
