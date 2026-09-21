// antd 主题 token 唯一出处：亮/暗两套（暗色为默认——运维控制台气质 + 演示投影效果）。
// 页面级颜色走 styles.css 的 CSS 变量层（--border 等，data-theme 切换）；
// 这里只管 antd 组件的 algorithm 与 token。
import { theme } from 'antd';
import type { ThemeConfig } from 'antd';
import type { CSSProperties } from 'react';

// ChatGPT 式布局配色：侧栏与内容区两块底色分层（暗色 171717/212121，亮色 f9f9f9/ffffff），
// borderRadius 提到 10（欢迎台/输入台圆角气质）。
export const darkTheme: ThemeConfig = {
  algorithm: theme.darkAlgorithm,
  token: {
    colorPrimary: '#5b8ff6',
    borderRadius: 10,
    colorBgLayout: '#212121',
    fontSize: 13,
  },
  components: {
    Layout: {
      headerBg: '#212121',
      siderBg: '#171717',
    },
  },
};

export const lightTheme: ThemeConfig = {
  algorithm: theme.defaultAlgorithm,
  token: {
    colorPrimary: '#5b8ff6',
    borderRadius: 10,
    colorBgLayout: '#ffffff',
    fontSize: 13,
  },
  components: {
    Layout: {
      headerBg: '#ffffff',
      siderBg: '#f9f9f9',
    },
  },
};

// ── 步骤/审批状态 → 颜色 token（时间线节点、专家卡边框、状态图标/圆点共用的唯一出处）──
// color=主色（图标/圆点填充），border=深色描边（卡片边框），preset=antd Timeline 预设色名。
export interface StepTone {
  color: string;
  border: string;
  preset: 'green' | 'red' | 'gray' | 'gold' | 'blue';
}

const STEP_TONES: Record<string, StepTone> = {
  succeeded: { color: '#52c41a', border: '#389e0d', preset: 'green' },
  approved: { color: '#52c41a', border: '#389e0d', preset: 'green' },
  failed: { color: '#ff4d4f', border: '#a61d24', preset: 'red' },
  rejected: { color: '#ff4d4f', border: '#a61d24', preset: 'red' },
  expired: { color: '#8c8c8c', border: '#8c8c8c', preset: 'gray' },
  cancelled: { color: '#8c8c8c', border: '#595959', preset: 'gray' },
  waiting_approval: { color: '#d48806', border: '#d48806', preset: 'gold' },
  interrupted: { color: '#faad14', border: '#d48806', preset: 'gold' },
};

const STEP_TONE_DEFAULT: StepTone = { color: '#5b8ff6', border: '#5b8ff6', preset: 'blue' };

export function stepTone(status: string): StepTone {
  return STEP_TONES[status] ?? STEP_TONE_DEFAULT;
}

// <pre> 等宽文本块公共样式：保留换行 + 长串断词；边距/字号/颜色由调用方补充。
export const PRE_TEXT_STYLE: CSSProperties = {
  whiteSpace: 'pre-wrap',
  wordBreak: 'break-all',
};
