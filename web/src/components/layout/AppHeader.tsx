// 顶栏：品牌 + 全局 SSE 连接状态 + 待审批直达 + 操作者 + 鉴权入口。
import { Badge, Button, Layout, Space, Typography } from 'antd';
import { ExclamationCircleFilled, SettingOutlined } from '@ant-design/icons';
import { operator } from '../../api/client';
import { useSessionStore } from '../../store/sessionStore';

export function AppHeader({ onOpenAuth }: { onOpenAuth: () => void }) {
  const connected = useSessionStore((s) => s.connected);
  const waitingCount = useSessionStore((s) =>
    s.sessions.reduce((n, x) => n + (x.status === 'waiting_approval' ? 1 : 0), 0),
  );
  const selectSession = useSessionStore((s) => s.selectSession);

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
        <b>扁鹊 · Linux 智能运维</b>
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
        <Button size="small" icon={<SettingOutlined />} onClick={onOpenAuth}>
          鉴权
        </Button>
      </Space>
    </Layout.Header>
  );
}
