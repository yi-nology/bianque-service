// 顶栏：品牌 + 全局 SSE 连接状态 + 待审批直达 + 操作者 + 鉴权入口。
import { Badge, Button, Layout, Segmented, Space, Tooltip, Typography } from 'antd';
import { ExclamationCircleFilled, MoonOutlined, SettingOutlined, SunOutlined } from '@ant-design/icons';
import { useEffect, useState } from 'react';
import { listApprovals } from '../../api/approvals';
import { operator } from '../../api/client';
import { useSessionStore } from '../../store/sessionStore';
import type { AssetView } from '../../store/assetNavStore';
import { useThemeStore } from '../../store/themeStore';
import { BianqueMark } from '../shared/BianqueMark';

const BADGE_POLL_MS = 10_000;

export function AppHeader({
  view,
  onViewChange,
  onOpenAuth,
}: {
  view: AssetView;
  onViewChange: (v: AssetView) => void;
  onOpenAuth: () => void;
}) {
  const connected = useSessionStore((s) => s.connected);
  const hasRunning = useSessionStore((s) => s.sessions.some((x) => x.status === 'running'));
  // 徽标与审批中心同源（pending 审批单总数）：决策后即时归零，不再滞后于会话列表轮询
  const [waitingCount, setWaitingCount] = useState(0);
  useEffect(() => {
    let alive = true;
    const poll = () => {
      if (document.hidden) return;
      void listApprovals('pending', 1, 0)
        .then((r) => alive && setWaitingCount(r.total ?? 0))
        .catch(() => {});
    };
    poll();
    const timer = setInterval(poll, BADGE_POLL_MS);
    return () => {
      alive = false;
      clearInterval(timer);
    };
  }, []);
  const themeMode = useThemeStore((s) => s.mode);
  const toggleTheme = useThemeStore((s) => s.toggle);

  // 点击直达审批中心（跨会话集中决策）
  const gotoPending = () => onViewChange('approvals');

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
          onChange={(v) => onViewChange(v as AssetView)}
          options={[
            { label: '总览', value: 'overview' },
            { label: '会话', value: 'sessions' },
            { label: '专家', value: 'experts' },
            { label: '技能', value: 'skills' },
            { label: 'MCP', value: 'mcp' },
            { label: '配置', value: 'credentials' },
            { label: '插件', value: 'plugins' },
            { label: '自动化', value: 'automation' },
            { label: '诊断链', value: 'chains' },
            { label: '审批', value: 'approvals' },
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
