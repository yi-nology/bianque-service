// 设置页·个人段「外观」Tab：明暗×调色板双维（批三百一十八 octop 全面模仿）——
// 调色板选择器=octop 外观交互同款：8 策展色板 swatch 即时生效+自定义单色派生
//（WCAG 对比度迭代加深/提亮，themePalettes.deriveCustomBrandColors）。
import { Card, ColorPicker, Segmented, Space, Tooltip, Typography } from 'antd';
import { useThemeStore } from '../../../store/themeStore';
import type { ThemeMode } from '../../../store/themeStore';
import { PALETTE_SWATCH, VALID_PALETTES } from '../../../themePalettes';
import type { ThemePalette } from '../../../themePalettes';

const PALETTE_LABELS: Record<string, string> = {
  rose: '玫瑰（octop 默认）',
  tech: '科技蓝',
  indigo: '靛蓝',
  teal: '青碧',
  violet: '紫罗兰',
  emerald: '翡翠',
  amber: '琥珀',
  slate: '石板灰',
  custom: '自定义色',
};

export function AppearancePane() {
  const mode = useThemeStore((s) => s.mode);
  const setMode = useThemeStore((s) => s.setMode);
  const palette = useThemeStore((s) => s.palette);
  const setPalette = useThemeStore((s) => s.setPalette);
  const customColor = useThemeStore((s) => s.customColor);
  const setCustomColor = useThemeStore((s) => s.setCustomColor);
  const swatches: ThemePalette[] = [...VALID_PALETTES, 'custom'];
  return (
    <Card title="外观">
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        主题与品牌色板立即生效并记住偏好（明暗跟随系统初始化，此后以本选择为准）；侧栏底部按钮为明暗快捷切换。
      </Typography.Text>
      <div style={{ marginTop: 12 }}>
        <Segmented
          value={mode}
          onChange={(v) => setMode(v as ThemeMode)}
          options={[
            { value: 'dark' as ThemeMode, label: '🌙 暗黑' },
            { value: 'light' as ThemeMode, label: '☀️ 明亮' },
          ]}
        />
      </div>
      <div style={{ marginTop: 16 }}>
        <Typography.Text style={{ fontSize: 12, fontWeight: 600 }}>品牌色板</Typography.Text>
        <div style={{ marginTop: 8 }}>
          <Space size={8} wrap>
            {swatches.map((p) => (
              <Tooltip key={p} title={PALETTE_LABELS[p] ?? p}>
                <button
                  type="button"
                  aria-label={`品牌色板 ${PALETTE_LABELS[p] ?? p}`}
                  aria-pressed={palette === p}
                  onClick={() => setPalette(p)}
                  style={{
                    width: 28,
                    height: 28,
                    borderRadius: 8,
                    cursor: 'pointer',
                    padding: 0,
                    border: palette === p ? '2px solid var(--fn-text-primary)' : '1px solid var(--fn-border-primary)',
                    background:
                      p === 'custom'
                        ? 'conic-gradient(#e85d75, #f59e0b, #10b981, #3b82f6, #7c3aed, #e85d75)'
                        : PALETTE_SWATCH[p],
                    outline: palette === p ? '2px solid var(--fn-color-brand-glow)' : undefined,
                    outlineOffset: 1,
                  }}
                />
              </Tooltip>
            ))}
            {palette === 'custom' && (
              <ColorPicker
                size="small"
                value={customColor}
                onChange={(c) => setCustomColor(c.toHexString())}
                aria-label="自定义品牌色"
              />
            )}
          </Space>
        </div>
      </div>
    </Card>
  );
}
