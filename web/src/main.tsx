// 扁鹊 · 智能运维 — Web 控制台入口
// 主题（批三百一十八 octop 全面模仿）：明暗×调色板双维由 themeStore 驱动
//（localStorage 持久化，明暗缺省跟随系统且监听变化）；data-theme/data-palette 需在
// 首帧前落到 <html> 上（CSS 变量层 octop-tokens.css 按属性选择器生效），避免首屏闪烁
//（octop bootTheme 同款纪律）。custom 色板=运行时注入 <style>（WCAG 派生）。
// XProvider（@ant-design/x）继承 antd ConfigProvider 全部 props：同一份 theme token
// 同时喂给 antd 与 X 组件族（Sender/Prompts/Think 等），亮暗两套零分叉。
import React, { useEffect, useMemo } from 'react';
import ReactDOM from 'react-dom/client';
import { App as AntApp } from 'antd';
import { XProvider } from '@ant-design/x';
import zhCN from 'antd/locale/zh_CN';
import App from './App';
import { buildTheme } from './theme';
import {
  applyCustomPaletteVars,
  applyPalette,
  applyTheme,
  resolveInitialCustomColor,
  resolveInitialMode,
  resolveInitialPalette,
  useThemeStore,
  watchSystemTheme,
} from './store/themeStore';
import { lsGetString } from './utils/localStorage';
import './octop-tokens.css';
import './styles.css';

// 首帧前落外观属性（防闪烁）：明暗+调色板+custom 色板注入。
const bootMode = resolveInitialMode();
const bootPalette = resolveInitialPalette();
applyTheme(bootMode);
applyPalette(bootPalette);
applyCustomPaletteVars(resolveInitialCustomColor(), bootMode === 'dark', bootPalette === 'custom');

function ThemedApp() {
  const mode = useThemeStore((s) => s.mode);
  const palette = useThemeStore((s) => s.palette);
  const customColor = useThemeStore((s) => s.customColor);
  const setMode = useThemeStore((s) => s.setMode);
  const themeConfig = useMemo(() => buildTheme(mode, palette, customColor), [mode, palette, customColor]);

  // 系统偏好跟随：仅在用户未显式选过明暗时生效（显式选择=用户意图压过系统）。
  useEffect(() => {
    if (lsGetString('bq-theme')) return;
    return watchSystemTheme(setMode);
  }, [setMode]);

  return (
    <XProvider locale={zhCN} theme={themeConfig}>
      <AntApp>
        <App />
      </AntApp>
    </XProvider>
  );
}

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <ThemedApp />
  </React.StrictMode>,
);
