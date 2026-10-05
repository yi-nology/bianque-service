// 设置页·个人段「外观」Tab：主题切换（即时生效并记住偏好，跟随系统初始化）。
import { Card, Segmented, Typography } from 'antd';
import { useThemeStore } from '../../../store/themeStore';
import type { ThemeMode } from '../../../store/themeStore';

export function AppearancePane() {
  const mode = useThemeStore((s) => s.mode);
  const setMode = useThemeStore((s) => s.setMode);
  return (
    <Card title="外观">
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        主题立即生效并记住偏好（跟随系统初始化，此后以本选择为准）；侧栏底部按钮为快捷切换。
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
    </Card>
  );
}
