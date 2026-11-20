// 用户可用面端点（批次六百二十六）：按用户启停插件（包/专家/MCP/技能）。
// 类型单源：IDL 生成件（types/api，idl/assetscope.thrift）——本模块只 re-export + 请求体锚 IDL Req。
import type { AssetSurfaceView, SetAssetScopeReq, SetUserAssetScopeReq } from '../types/api';
import { BASE, get, post } from './client';

export type {
  AssetScopeItemView,
  AssetSurfaceView,
  SetAssetScopeReq,
  SetUserAssetScopeReq,
} from '../types/api';

// 我的可用面（四类资产 × 状态：全局启停/管理员天花板/本人开关/锁定位/最终可用）。
export function getMyAssetSurface(): Promise<AssetSurfaceView> {
  return get(`${BASE}/me/asset-surface`);
}

// 我的插件开关（整层全量替换的禁用集；只做减法）。
export function setMyAssetScope(req: SetAssetScopeReq): Promise<AssetSurfaceView> {
  return post(`${BASE}/me/asset-scope`, req);
}

// 指定用户的可用面（admin 天花板编辑器读面）。
export function getUserAssetSurface(username: string): Promise<AssetSurfaceView> {
  return get(`${BASE}/users/${encodeURIComponent(username)}/asset-surface`);
}

// 指定用户的天花板写入（admin；整层全量替换的禁用集）。
export function setUserAssetScope(
  username: string,
  req: Omit<SetUserAssetScopeReq, 'username'>,
): Promise<AssetSurfaceView> {
  const body: SetUserAssetScopeReq = { username, ...req };
  return post(`${BASE}/users/${encodeURIComponent(username)}/asset-scope`, body);
}