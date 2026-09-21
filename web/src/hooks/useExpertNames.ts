// slug→专家人话名（spec 2026-09-20-workbench-round2 M3）：时间线各卡面把
// specialists/xxx 之类 raw slug 换成名册里的专家名。名册未加载时懒拉一次
// （每次挂载至多尝试一次，失败静默——名字是渐进增强，回落 slug 尾段不阻塞渲染）。
import { useEffect, useMemo, useRef } from 'react';
import { useExpertsStore } from '../store/expertsStore';

// 无名册时的兜底口径：去前缀取尾段（specialists/perf-tuning → perf-tuning），
// 与 SpecialistGroup 原 shortName 一致。
export function expertFallbackName(slug: string): string {
  return slug.split('/').pop() || slug;
}

export function useExpertNames(): (slug: string) => string {
  const experts = useExpertsStore((s) => s.experts);
  const loaded = useExpertsStore((s) => s.loaded);
  const tried = useRef(false);
  useEffect(() => {
    if (loaded || tried.current) return;
    tried.current = true;
    void useExpertsStore.getState().loadExperts();
  }, [loaded]);
  return useMemo(() => {
    const bySlug = new Map(experts.filter((e) => e.name).map((e) => [e.slug, e.name]));
    return (slug: string) => (slug && bySlug.get(slug)) || expertFallbackName(slug || '');
  }, [experts]);
}
