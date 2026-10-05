// 主题模式 store：亮/暗两态，localStorage 持久化；缺省跟随系统 prefers-color-scheme。
// applyTheme 在首帧渲染前调用（main.tsx 入口），避免首屏闪烁。
import { create } from 'zustand';
import { lsGetString, lsSetString } from '../utils/localStorage';

export type ThemeMode = 'dark' | 'light';

const STORAGE_KEY = 'bq-theme';

export function resolveInitialMode(): ThemeMode {
  const saved = lsGetString(STORAGE_KEY);
  if (saved === 'light' || saved === 'dark') return saved;
  return window.matchMedia?.('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
}

export function applyTheme(mode: ThemeMode) {
  document.documentElement.dataset.theme = mode;
}

interface ThemeState {
  mode: ThemeMode;
  toggle: () => void;
  setMode: (mode: ThemeMode) => void;
}

export const useThemeStore = create<ThemeState>((set, get) => ({
  mode: resolveInitialMode(),
  setMode: (mode: ThemeMode) => {
    lsSetString(STORAGE_KEY, mode);
    applyTheme(mode);
    set({ mode });
  },
  // toggle 与设置页外观 Tab 的显式 setMode 共用一条落库路径（避免两份持久化实现漂移）。
  toggle: () => get().setMode(get().mode === 'dark' ? 'light' : 'dark'),
}));
