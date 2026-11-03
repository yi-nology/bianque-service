// 一句话创建资产端点（批次四百六十三）：四类资产统一草稿口 + 专家/包落盘。
//
// 类型单源：IDL 生成件（types/api，idl/asset.thrift + idl/expert.thrift）——本模块只
// re-export + 请求体锚 IDL Req。
//
// ⚠️ 草稿与落盘**分离**：nlAssetDraft 只产草稿（服务端不落盘），确认后由各类型自己的
// 创建接口落地（skills/experts/packs/chains）。两道口子各有权限面与审计面。
import type {
  AssetNlDraftReq,
  AssetNlDraftView,
  CreateExpertReq,
  CreateExpertView,
  CreatePackReq,
  CreatePackView,
} from '../types/api';
import { BASE, post } from './client';

export type {
  AssetNlDraftReq,
  AssetNlDraftView,
  CreateExpertReq,
  CreateExpertView,
  CreatePackReq,
  CreatePackView,
} from '../types/api';

// 一句话生成资产草稿（**不落盘**）：text + type（skill|expert|pack|chain）+ pack。
export function nlAssetDraft(req: AssetNlDraftReq): Promise<AssetNlDraftView> {
  return post(`${BASE}/assets/nl-draft`, req);
}

// 专家落盘（写 experts/<pack>/<dir>/agent.yaml + prompt.md + 热生效）。
export function createExpert(req: CreateExpertReq): Promise<CreateExpertView> {
  return post(`${BASE}/experts`, req);
}

// 领域包落盘（写 experts/<name>/pack.yaml + CHANGELOG.md + 热生效）。
export function createPack(req: CreatePackReq): Promise<CreatePackView> {
  return post(`${BASE}/packs`, req);
}
