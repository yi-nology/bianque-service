// 扁鹊 · 智能运维 — Web 控制台入口
// 主题：亮/暗由 themeStore 驱动（localStorage 持久化，缺省跟随系统）；
// data-theme 需在首帧前落到 <html> 上（CSS 变量层），避免首屏闪烁。
// XProvider（@ant-design/x）继承 antd ConfigProvider 全部 props：同一份 theme token
// 同时喂给 antd 与 X 组件族（Sender/Prompts/Think 等），亮暗两套零分叉。
import React from 'react';
import ReactDOM from 'react-dom/client';
import { App as AntApp } from 'antd';
import { XProvider } from '@ant-design/x';
import zhCN from 'antd/locale/zh_CN';
import App from './App';
import { darkTheme, lightTheme } from './theme';
import { applyTheme, resolveInitialMode, useThemeStore } from './store/themeStore';
import './styles.css';

applyTheme(resolveInitialMode());

function ThemedApp() {
  const mode = useThemeStore((s) => s.mode);
  return (
    <XProvider locale={zhCN} theme={mode === 'dark' ? darkTheme : lightTheme}>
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
