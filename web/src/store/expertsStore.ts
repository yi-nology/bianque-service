// 专家名册 store（平台化）：拉取名册 / 启停（乐观更新，失败回滚重拉）/ 重载（错误清单留痕）。
import { errMsg } from '../api/client';
import { create } from 'zustand';
import * as expertsApi from '../api/experts';
import type { ExpertSkillView, ExpertView, ReloadImpactView } from '../types/api';

interface ExpertsState {
  experts: ExpertView[];
  groups: string[];
  allSkills: ExpertSkillView[];
  loading: boolean;
  loaded: boolean;
  loadError: string | null;
  reloadWarnings: string[];
  reloadImpact: ReloadImpactView[];
  reloadExpertCount: number;
  loadExperts: () => Promise<void>;
  toggle: (slug: string, enabled: boolean) => Promise<boolean>;
  reload: () => Promise<boolean>;
  setSkills: (slug: string, skills: string[], reset: boolean) => Promise<boolean>;
}

export const useExpertsStore = create<ExpertsState>((set, get) => ({
  experts: [],
  groups: [],
  allSkills: [],
  loading: false,
  loadError: null,
  loaded: false,
  reloadWarnings: [],
  reloadImpact: [],
  reloadExpertCount: 0,

  loadExperts: async () => {
    set({ loading: true });
    try {
      const r = await expertsApi.listExperts();
      set({ experts: r.experts, groups: r.groups, allSkills: r.all_skills ?? [], loading: false, loaded: true, loadError: null });
    } catch (e) {
      // 错误态如实显形（评审 P0）：静默吞会把故障伪装成「名册为空」误导空态。
      set({ loading: false, loadError: errMsg(e, '专家名册加载失败') });
    }
  },

  // 启停：先改本地视图（开关即时反馈），失败时重拉对齐服务端真值。
  toggle: async (slug, enabled) => {
    const prev = get().experts;
    set({ experts: prev.map((e) => (e.slug === slug ? { ...e, enabled } : e)) });
    try {
      await expertsApi.setExpertEnabled(slug, enabled);
      return true;
    } catch {
      await get().loadExperts();
      return false;
    }
  },

  // 技能挂摘：本地立即更新有效技能（乐观），失败重拉对齐。
  setSkills: async (slug, skills, reset) => {
    const prev = get().experts;
    // 乐观行优先取 allSkills 全量档（version/maturity/provides 齐全）；全库无此名
    // （跨包自由组合的边界）才落占位骨架——成功/失败两条路径都立即回拉服务端真值。
    const optimisticSkill = (n: string): ExpertSkillView => {
      const found = get().allSkills.find((s) => s.name === n);
      return (
        found ?? {
          name: n, description: '', version: '0.0.0', maturity: '', version_required: '',
          optional: false, provides: [],
        }
      );
    };
    set({
      experts: prev.map((e) =>
        e.slug === slug
          ? {
              ...e,
              skills: skills.map(optimisticSkill),
              overridden: !reset,
            }
          : e,
      ),
    });
    try {
      await expertsApi.setExpertSkills(slug, skills, reset);
      // 乐观视图可能只有占位骨架（丢了 version/maturity/provides 与基座约束 chip）——
      // 成功后回拉服务端全量真值对齐（审查 P1：否则降级芯片静默持续到下次 reload）。
      await get().loadExperts();
      return true;
    } catch {
      await get().loadExperts();
      return false;
    }
  },

  reload: async () => {
    try {
      const r = await expertsApi.reloadExperts();
      set({ reloadWarnings: r.warnings ?? [], reloadImpact: r.impact ?? [], reloadExpertCount: r.expert_count });
      await get().loadExperts();
      return true;
    } catch {
      return false;
    }
  },
}));
