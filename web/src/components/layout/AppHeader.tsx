// 顶栏：品牌 + 全局 SSE 连接状态 + 待审批直达 + 操作者 + 鉴权入口。
import { Badge, Button, Layout, Segmented, Space, Tooltip, Typography } from 'antd';
import { ExclamationCircleFilled, MoonOutlined, SettingOutlined, SunOutlined } from '@ant-design/icons';
import { operator } from '../../api/client';
import { useSessionStore } from '../../store/sessionStore';
import { useThemeStore } from '../../store/themeStore';
import { BianqueMark } from '../shared/BianqueMark';

export function AppHeader({
  view,
  onViewChange,
  onOpenAuth,
}: {
  view: 'sessions' | 'experts' | 'skills' | 'mcp' | 'credentials' | 'plugins' | 'automation';
  onViewChange: (v: 'sessions' | 'experts' | 'skills' | 'mcp' | 'credentials' | 'plugins' | 'automation') => void;
  onOpenAuth: () => void;
}) {
  const connected = useSessionStore((s) => s.connected);
  const waitingCount = useSessionStore((s) =>
    s.sessions.reduce((n, x) => n + (x.status === 'waiting_approval' ? 1 : 0), 0),
  );
  const hasRunning = useSessionStore((s) => s.sessions.some((x) => x.status === 'running'));
  const selectSession = useSessionStore((s) => s.selectSession);
  const themeMode = useThemeStore((s) => s.mode);
  const toggleTheme = useThemeStore((s) => s.toggle);

  // 点击直达最早挂起的待审批会话
  const gotoPending = () => {
    const first = useSessionStore
      .getState()
      .sessions.find((s) => s.status === 'waiting_approval');
    if (first) selectSession(first.session_id);
  };

  return (
    <Layout.Header
      style={{
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'space-between',
        padding: '0 16px',
      }}
    >
      <Space>
        <BianqueMark size={22} live={hasRunning} />
        <b>扁鹊 · 智能运维</b>
        <Segmented
          size="small"
          value={view}
          onChange={(v) => onViewChange(v as 'sessions' | 'experts' | 'skills' | 'mcp' | 'credentials' | 'plugins' | 'automation')}
          options={[
            { label: '会话', value: 'sessions' },
            { label: '专家', value: 'experts' },
            { label: '技能', value: 'skills' },
            { label: 'MCP', value: 'mcp' },
            { label: '配置', value: 'credentials' },
            { label: '插件', value: 'plugins' },
            { label: '自动化', value: 'automation' },
          ]}
        />
        <Badge
          status={connected ? 'processing' : 'error'}
          text={connected ? 'SSE 已连接' : 'SSE 未连接'}
          style={{ fontSize: 12 }}
        />
      </Space>
      <Space>
        <Badge count={waitingCount} size="small" offset={[-2, 2]}>
          <Button
            size="small"
            icon={<ExclamationCircleFilled style={{ color: waitingCount > 0 ? '#d48806' : undefined }} />}
            onClick={gotoPending}
          >
            待审批
          </Button>
        </Badge>
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          操作者：{operator()}
        </Typography.Text>
        <Tooltip title={themeMode === 'dark' ? '切换为明亮模式' : '切换为暗黑模式'}>
          <Button
            size="small"
            icon={themeMode === 'dark' ? <SunOutlined /> : <MoonOutlined />}
            onClick={toggleTheme}
            aria-label="切换主题"
          />
        </Tooltip>
        <Button size="small" icon={<SettingOutlined />} onClick={onOpenAuth}>
          鉴权
        </Button>
      </Space>
    </Layout.Header>
  );
}
