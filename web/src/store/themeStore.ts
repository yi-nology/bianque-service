// 主题 store（批三百一十八 octop 全面模仿）：明暗×调色板双维外观——data-theme/
// data-palette 首帧前落 <html>（防闪烁，octop bootTheme 同款纪律），localStorage
// 持久化；明暗缺省跟随系统 prefers-color-scheme 并监听变化（octop ThemeContext 行为）；
// custom 调色板=单 hex 派生（WCAG 对比度迭代，themePalettes.deriveCustomBrandColors）
// +运行时注入 <style>（--fn-* 变量面，与策展色板同构）。
import { create } from 'zustand';
import { lsGetString, lsSetString } from '../utils/localStorage';
import {
  DEFAULT_CUSTOM_COLOR,
  DEFAULT_PALETTE,
  PALETTE_STORAGE_KEY,
  customPaletteCssVars,
  isCuratedPalette,
  normalizeHexColor,
  type ThemePalette,
} from '../themePalettes';

export type ThemeMode = 'dark' | 'light';

const MODE_KEY = 'bq-theme';
const CUSTOM_COLOR_KEY = 'bq-ui-palette-custom';
const CUSTOM_STYLE_ID = 'bq-custom-palette';

export function resolveInitialMode(): ThemeMode {
  const saved = lsGetString(MODE_KEY);
  if (saved === 'light' || saved === 'dark') return saved;
  return window.matchMedia?.('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
}

// 默认调色板=tech 蓝（批三百二十一取舍）：设计体系整体移植 octop，但品牌色延续扁鹊
// 历史蓝族（#5b8ff6→#4B74FA 同族）——octop 默认 rose 仍在调色板里一键可切。
export const BQ_DEFAULT_PALETTE: ThemePalette = 'tech';

export function resolveInitialPalette(): ThemePalette {
  const saved = lsGetString(PALETTE_STORAGE_KEY);
  if (saved && (isCuratedPalette(saved) || saved === 'custom')) return saved;
  return BQ_DEFAULT_PALETTE;
}

export function resolveInitialCustomColor(): string {
  return normalizeHexColor(lsGetString(CUSTOM_COLOR_KEY) || '') || DEFAULT_CUSTOM_COLOR;
}

export function applyTheme(mode: ThemeMode) {
  document.documentElement.dataset.theme = mode;
}

export function applyPalette(palette: ThemePalette) {
  document.documentElement.dataset.palette = palette;
}

// applyCustomPaletteVars custom 色板 CSS 变量注入/清除（策展色板走 octop-tokens.css
// 静态块；custom 只能运行时生成——themePalettes.customPaletteCssVars 同款）。
export function applyCustomPaletteVars(hex: string, isDark: boolean, active: boolean) {
  const prev = document.getElementById(CUSTOM_STYLE_ID);
  if (!active) {
    prev?.remove();
    return;
  }
  const style = prev ?? document.createElement('style');
  style.id = CUSTOM_STYLE_ID;
  style.textContent = customPaletteCssVars(hex, isDark);
  if (!prev) document.head.appendChild(style);
}

// watchSystemTheme 系统明暗偏好监听（preference=system 时生效；显式选择不监听）。
export function watchSystemTheme(onChange: (mode: ThemeMode) => void): () => void {
  const mq = window.matchMedia?.('(prefers-color-scheme: light)');
  if (!mq) return () => {};
  const handler = (e: MediaQueryListEvent) => onChange(e.matches ? 'light' : 'dark');
  mq.addEventListener('change', handler);
  return () => mq.removeEventListener('change', handler);
}

interface ThemeState {
  mode: ThemeMode;
  palette: ThemePalette;
  customColor: string;
  toggle: () => void;
  setMode: (mode: ThemeMode) => void;
  setPalette: (palette: ThemePalette) => void;
  setCustomColor: (hex: string) => void;
}

export const useThemeStore = create<ThemeState>((set, get) => ({
  mode: resolveInitialMode(),
  palette: resolveInitialPalette(),
  customColor: resolveInitialCustomColor(),
  setMode: (mode) => {
    lsSetString(MODE_KEY, mode);
    applyTheme(mode);
    set({ mode });
    // custom 色板变量随明暗重算（暗色品牌提亮语义）
    const { palette, customColor } = get();
    applyCustomPaletteVars(customColor, mode === 'dark', palette === 'custom');
  },
  // toggle 与设置页外观 Tab 的显式 setMode 共用一条落库路径（避免两份持久化实现漂移）。
  toggle: () => get().setMode(get().mode === 'dark' ? 'light' : 'dark'),
  setPalette: (palette) => {
    lsSetString(PALETTE_STORAGE_KEY, palette);
    applyPalette(palette);
    set({ palette });
    applyCustomPaletteVars(get().customColor, get().mode === 'dark', palette === 'custom');
  },
  setCustomColor: (hex) => {
    const norm = normalizeHexColor(hex);
    if (!norm) return;
    lsSetString(CUSTOM_COLOR_KEY, norm);
    set({ customColor: norm });
    if (get().palette === 'custom') {
      applyCustomPaletteVars(norm, get().mode === 'dark', true);
    }
  },
}));
