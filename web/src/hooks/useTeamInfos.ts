// 团队候选按角色分源单源 hook：admin=全量名册（listTeams），成员=本队（myTeams slugs，
// 无名称）。此前 5 个消费方各自复制同款加载块（ChainDagEditor/WebhooksView/TicketsView/
// AutomationFormDrawer/ImView，逐字三连拷）。enabled=false 不发请求——抽屉未开零流量，
// 消费方用「抽屉/表单开着」作为 enabled 即可保持原有惰性。
import { useEffect, useState } from 'react';
import { listTeams, myTeams } from '../api/teams';
import { useAuthStore } from '../store/authStore';

export interface TeamInfo {
  slug: string;
  /** 名册团队有名称；成员本队（myTeams 只回 slugs）为空串，展示层回退用 slug */
  name: string;
}

export function useTeamInfos(enabled: boolean): TeamInfo[] {
  const isAdmin = useAuthStore((s) => s.role) === 'admin';
  const [infos, setInfos] = useState<TeamInfo[]>([]);
  useEffect(() => {
    if (!enabled) return;
    let alive = true;
    if (isAdmin) {
      listTeams()
        .then((r) => {
          if (alive) setInfos((r.items ?? []).map((t) => ({ slug: t.slug, name: t.name })));
        })
        .catch(() => {
          if (alive) setInfos([]);
        });
    } else {
      myTeams()
        .then((r) => {
          if (alive) setInfos((r.slugs ?? []).map((slug) => ({ slug, name: '' })));
        })
        .catch(() => {
          if (alive) setInfos([]);
        });
    }
    return () => {
      alive = false;
    };
  }, [enabled, isAdmin]);
  return infos;
}

// Select 候选标准形态：名册团队标签=「name（slug）」，无名（成员本队）回退 slug。
export function toTeamOptions(infos: TeamInfo[]): { label: string; value: string }[] {
  return infos.map((t) => ({ label: t.name ? `${t.name}（${t.slug}）` : t.slug, value: t.slug }));
}
