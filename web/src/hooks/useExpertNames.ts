// slug→专家人话名（spec 2026-09-20-workbench-round2 M3）：时间线各卡面把
// specialists/xxx 之类 raw slug 换成名册里的专家名。名册未加载时懒拉一次
// （每次挂载至多尝试一次，失败静默——名字是渐进增强，回落 slug 尾段不阻塞渲染）。
import { useEffect, useMemo, useRef } from 'react';
import { useExpertsStore } from '../store/expertsStore';
import type { ExpertView } from '../types/api';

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

// useExpertOptions 编辑器/抽屉的专家名册单源：复用同一份 store 缓存懒拉一次——
// 此前三处抽屉打开各自裸调 listExperts（重复请求、错误处理三写、失败静默下拉空）。
export function useExpertOptions(): {
  experts: ExpertView[];
  bySlug: Record<string, string>;
} {
  const experts = useExpertsStore((s) => s.experts);
  const loaded = useExpertsStore((s) => s.loaded);
  const tried = useRef(false);
  useEffect(() => {
    if (loaded || tried.current) return;
    tried.current = true;
    void useExpertsStore.getState().loadExperts();
  }, [loaded]);
  return useMemo(
    () => ({
      experts,
      bySlug: Object.fromEntries(experts.filter((e) => e.name).map((e) => [e.slug, e.name])),
    }),
    [experts],
  );
}
