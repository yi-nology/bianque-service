// antd 主题 token（批三百一十八 octop 全面模仿）：调色板×明暗双维——brandTokensFor
// 产出色板 token（themePalettes.ts=octop 移植件，8 策展色板+custom WCAG 派生），
// 暗色基础 token/组件覆盖照抄 octop App.tsx 配方（#0f1117 族+文字四级透明度+
// colorFill 四级）。CSS 变量层（--fn-*，octop-tokens.css）与 antd token 层由同一
// palette 状态驱动（themeStore 单源），双轨桥形态与 octop 同构。
// 密度决策：fontSize 保留 13（octop 桌面 14）——运维台数据密度优先，外观模仿面在
// 色板/圆角/阴影/气泡配方，字号是密度轴不是品牌轴。
import { theme } from 'antd';
import type { ThemeConfig } from 'antd';
import type { CSSProperties } from 'react';
import { brandTokensFor, DEFAULT_PALETTE, type ThemePalette } from './themePalettes';

export type ThemeMode = 'dark' | 'light';

// buildTheme 按（明暗×调色板）产 antd 配置——main.tsx ConfigProvider 与设置页外观
// 预览共用；缺省调色板=octop 默认 Elegant Rose。
export function buildTheme(
  mode: ThemeMode,
  palette: ThemePalette = DEFAULT_PALETTE,
  customColor?: string,
): ThemeConfig {
  const isDark = mode === 'dark';
  const brandTokens = brandTokensFor(palette, isDark, customColor);
  return {
    algorithm: isDark ? theme.darkAlgorithm : theme.defaultAlgorithm,
    token: {
      borderRadius: 10,
      fontSize: 13,
      ...(isDark
        ? {
            // octop 暗色基础配方（App.tsx:79-106 照抄）
            colorBgBase: '#0f1117',
            colorTextBase: '#e7e7ed',
            colorBgContainer: '#0f1117',
            colorBgElevated: '#1a1c28',
            colorBgLayout: '#0b0d14',
            colorBgSpotlight: 'rgba(0, 0, 0, 0.85)',
            colorBgMask: 'rgba(5, 5, 8, 0.80)',
            colorBorder: 'rgba(255,255,255,0.08)',
            colorBorderSecondary: 'rgba(255,255,255,0.05)',
            colorText: 'rgba(255, 255, 255, 0.92)',
            colorTextSecondary: 'rgba(255, 255, 255, 0.64)',
            colorTextTertiary: 'rgba(255, 255, 255, 0.38)',
            colorTextQuaternary: 'rgba(255, 255, 255, 0.22)',
            colorFill: 'rgba(255, 255, 255, 0.06)',
            colorFillSecondary: 'rgba(255, 255, 255, 0.04)',
            colorFillTertiary: 'rgba(255, 255, 255, 0.03)',
            colorFillQuaternary: 'rgba(255, 255, 255, 0.02)',
            colorBgTextHover: 'rgba(255, 255, 255, 0.06)',
            ...brandTokens,
            boxShadow: '0px 4px 6px 0px rgba(0, 0, 0, 0.3)',
            boxShadowSecondary:
              '0px 12px 24px -16px rgba(0, 0, 0, 0.2), 0px 8px 40px 0px rgba(0, 0, 0, 0.3)',
          }
        : {
            colorBgLayout: '#f5f6f8',
            ...brandTokens,
          }),
    },
    components: isDark
      ? {
          Modal: { headerBg: '#1a1c28', contentBg: '#1a1c28' },
          Input: { colorBgBase: '#0f1117' },
          InputNumber: { colorBgBase: '#0f1117' },
          Select: { colorBgBase: '#0f1117', selectorBg: '#0f1117' },
          DatePicker: { colorBgBase: '#0f1117' },
          Segmented: { itemSelectedBg: '#1a1c28' },
          Card: { colorBgContainer: '#161822' },
          Tooltip: { colorBgSpotlight: '#424242' },
          Layout: { headerBg: '#0f1117', siderBg: '#0f1117' },
        }
      : {
          Layout: { headerBg: '#ffffff', siderBg: '#ffffff' },
        },
  };
}

// 兼容面：缺省调色板产物（存量 darkTheme/lightTheme 消费点不破；main.tsx 改走 buildTheme）。
export const darkTheme: ThemeConfig = buildTheme('dark');
export const lightTheme: ThemeConfig = buildTheme('light');

// ── 步骤/审批状态 → 颜色 token（时间线节点、专家卡边框、状态图标/圆点共用的唯一出处）──
// color=主色（图标/圆点填充），border=深色描边（卡片边框），preset=antd Timeline 预设色名。
export interface StepTone {
  color: string;
  border: string;
  preset: 'green' | 'red' | 'gray' | 'gold' | 'blue';
}

// ── 语义状态色单源：非状态机场景（同环比徽标/严重度分级/复制成功反馈）的十六进制
// 唯一定义点——此前同款 hex 字面量散布 22 个文件。状态机颜色仍走 stepTone()。
export const TONE = {
  success: '#52c41a',
  danger: '#ff4d4f',
  warning: '#d48806',
  info: '#1677ff',
  accent: '#5b8ff6',
} as const;

const STEP_TONES: Record<string, StepTone> = {
  succeeded: { color: TONE.success, border: '#389e0d', preset: 'green' },
  approved: { color: TONE.success, border: '#389e0d', preset: 'green' },
  failed: { color: TONE.danger, border: '#a61d24', preset: 'red' },
  rejected: { color: TONE.danger, border: '#a61d24', preset: 'red' },
  expired: { color: '#8c8c8c', border: '#8c8c8c', preset: 'gray' },
  cancelled: { color: '#8c8c8c', border: '#595959', preset: 'gray' },
  waiting_approval: { color: TONE.warning, border: TONE.warning, preset: 'gold' },
  interrupted: { color: '#faad14', border: TONE.warning, preset: 'gold' },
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
