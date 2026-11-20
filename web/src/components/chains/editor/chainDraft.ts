// 画布草稿自动保存（批620）：编辑中定时把「slug/名称/描述/团队/YAML 全文」落 localStorage，
// 跨页 hash 跳走或误关标签后重新打开编辑器时提示恢复。
//
// 为什么是「自动保存+恢复」而不是「拦跳转」：本仓路由是 hash 驱动，跳走瞬间编辑树已被
// remount 销毁——事后弹确认再「继续编辑」也救不回状态（那是撒谎的确认框）。草稿把
// 「跳走的代价」从「丢修改」降为「重开时一键恢复」；beforeunload 负责刷新/关标签原生确认。
import { lsGetJSON, lsRemove, lsSetJSON } from '../../../utils/localStorage';

export interface ChainEditDraft {
  v: 1;
  savedAt: number;
  slug: string;
  name: string;
  description: string;
  teamId?: string;
  yaml: string;
}

// 键空间：编辑按链 id、新建固定 new（同一条链的草稿互不串）。
export function chainDraftKey(chainId: string | null): string {
  return `bq_chain_draft:${chainId ?? 'new'}`;
}

export function saveChainDraft(key: string, draft: ChainEditDraft): void {
  lsSetJSON(key, draft);
}

// loadChainDraft 形状校验后返回（v 不符/字段缺失/解析失败一律 null——不产生半截恢复）。
export function loadChainDraft(key: string): ChainEditDraft | null {
  const raw = lsGetJSON(key);
  if (!raw || typeof raw !== 'object') return null;
  const d = raw as Partial<ChainEditDraft>;
  if (d.v !== 1 || typeof d.yaml !== 'string' || typeof d.slug !== 'string') return null;
  return {
    v: 1,
    savedAt: Number(d.savedAt) || 0,
    slug: d.slug,
    name: String(d.name ?? ''),
    description: String(d.description ?? ''),
    teamId: d.teamId ? String(d.teamId) : undefined,
    yaml: d.yaml,
  };
}

export function clearChainDraft(key: string): void {
  lsRemove(key);
}
