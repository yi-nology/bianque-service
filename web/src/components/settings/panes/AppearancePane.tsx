// 设置页·个人段「外观」Tab（批次六百一十五重设计）：明暗×调色板双维。
// 交互形态（对齐 octop 外观面，但补上可读性）：模式=两张预览卡（不再是一个
// Segmented 文字段）；色板=带名称的色点网格（名称不再只藏在 Tooltip 里）；
// 末尾一张「预览」卡展示当前主题下的按钮/标签/链接真实形态——颜色是即时生效的，
// 但用户此前无从确认「选完长什么样」。
// 调色板语义保持原样：8 个策展色板 + 自定义单色派生（themePalettes.deriveCustomBrandColors，
// WCAG 对比度迭代加深/提亮）。
import { Button, ColorPicker, Space, Tag, Typography } from 'antd';
import { CheckOutlined } from '@ant-design/icons';
import { useThemeStore } from '../../../store/themeStore';
import type { ThemeMode } from '../../../store/themeStore';
import { PALETTE_SWATCH, VALID_PALETTES } from '../../../themePalettes';
import type { ThemePalette } from '../../../themePalettes';
import { SettingCard } from '../ui';

const PALETTE_LABELS: Record<string, string> = {
  rose: '玫瑰（默认）',
  tech: '科技蓝',
  indigo: '靛蓝',
  teal: '青碧',
  violet: '紫罗兰',
  emerald: '翡翠',
  amber: '琥珀',
  slate: '石板灰',
  custom: '自定义色',
};

const CUSTOM_SWATCH = 'conic-gradient(#e85d75, #f59e0b, #10b981, #3b82f6, #7c3aed, #e85d75)';

// 模式预览卡：两枚小样窗口（侧栏条 + 内容行）用固定色示意明暗，不随主题变量走
// （它们本身就是「选它以后长什么样」的示意，必须同时显示两种）。
function ModePreview({ target }: { target: ThemeMode }) {
  const light = target === 'light';
  return (
    <span className={`appearance-mode-shot appearance-mode-shot--${target}`} aria-hidden>
      <span className="appearance-mode-shot-side" style={{ background: light ? '#e9ecf1' : '#16181d' }} />
      <span className="appearance-mode-shot-main">
        <span className="appearance-mode-shot-line" style={{ background: light ? '#c9ced8' : '#2e323b', width: '70%' }} />
        <span className="appearance-mode-shot-line" style={{ background: light ? '#dfe3ea' : '#242830', width: '90%' }} />
        <span className="appearance-mode-shot-line" style={{ background: light ? '#dfe3ea' : '#242830', width: '55%' }} />
      </span>
    </span>
  );
}

export function AppearancePane() {
  const mode = useThemeStore((s) => s.mode);
  const setMode = useThemeStore((s) => s.setMode);
  const palette = useThemeStore((s) => s.palette);
  const setPalette = useThemeStore((s) => s.setPalette);
  const customColor = useThemeStore((s) => s.customColor);
  const setCustomColor = useThemeStore((s) => s.setCustomColor);
  const swatches: ThemePalette[] = [...VALID_PALETTES, 'custom'];
  return (
    <>
      <SettingCard
        title="主题模式"
        desc="明暗立即生效并记住偏好（首次进入跟随系统，此后以本选择为准）；侧栏底部按钮为明暗快捷切换。"
      >
        <div className="appearance-mode-grid" role="group" aria-label="主题模式">
          {(['light', 'dark'] as ThemeMode[]).map((m) => (
            <button
              key={m}
              type="button"
              className={mode === m ? 'appearance-mode-card is-active' : 'appearance-mode-card'}
              aria-pressed={mode === m}
              onClick={() => setMode(m)}
            >
              <ModePreview target={m} />
              <span className="appearance-mode-name">{m === 'light' ? '☀️ 明亮' : '🌙 暗黑'}</span>
              {mode === m && <CheckOutlined className="appearance-mode-check" />}
            </button>
          ))}
        </div>
      </SettingCard>

      <SettingCard
        title="品牌色板"
        desc="决定主按钮、链接与强调色的品牌色。自定义单色会按 WCAG 对比度派生整套色阶（自动加深/提亮）。"
      >
        <div className="appearance-swatch-grid" role="group" aria-label="品牌色板">
          {swatches.map((p) => (
            <button
              key={p}
              type="button"
              className={palette === p ? 'appearance-swatch is-active' : 'appearance-swatch'}
              aria-label={`品牌色板 ${PALETTE_LABELS[p] ?? p}`}
              aria-pressed={palette === p}
              onClick={() => setPalette(p)}
            >
              <span
                className="appearance-swatch-dot"
                style={{ background: p === 'custom' ? CUSTOM_SWATCH : PALETTE_SWATCH[p] }}
              >
                {palette === p && <CheckOutlined />}
              </span>
              <span className="appearance-swatch-name">{PALETTE_LABELS[p] ?? p}</span>
            </button>
          ))}
        </div>
        {palette === 'custom' && (
          <div className="appearance-custom-row">
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              自定义品牌色
            </Typography.Text>
            <ColorPicker
              size="small"
              value={customColor}
              onChange={(c) => setCustomColor(c.toHexString())}
              aria-label="自定义品牌色"
            />
            <Typography.Text type="secondary" className="mono" style={{ fontSize: 12 }}>
              {customColor}
            </Typography.Text>
          </div>
        )}
      </SettingCard>

      <SettingCard
        title="预览"
        desc="当前主题与色板下的关键控件形态——外观改动即时生效，无需保存。"
      >
        <div className="appearance-preview">
          <Space size={8} wrap>
            <Button type="primary">主要按钮</Button>
            <Button>次要按钮</Button>
            <Tag color="processing">状态标签</Tag>
            <Typography.Link>链接文字</Typography.Link>
          </Space>
          <div className="appearance-preview-text">
            正文示例：诊断结论、审批回链与执行留痕使用当前文字色；品牌色用于强调与可点击元素。
          </div>
        </div>
      </SettingCard>
    </>
  );
}