// 侧栏会话列表：状态过滤 + 待审批置顶；标题金点提示；刷新/新建。
// 列表项默认只留 标题+状态+主机（spec 2026-09-19-console-workbench-simplify）；
// case_id / token / 成本收进整行悬浮 Tooltip。
import { Badge, Button, Empty, List, Segmented, Space, Tooltip, Typography } from 'antd';
import { PlusOutlined, ReloadOutlined } from '@ant-design/icons';
import { useMemo, useState } from 'react';
import { useSessionStore } from '../../store/sessionStore';
import { formatTokens } from '../../utils/usage';
import { SessionStatusTag } from '../shared/StatusTag';

type FilterKey = 'all' | 'waiting' | 'active' | 'done';

const TERMINAL_STATUSES = new Set(['succeeded', 'failed', 'timed_out', 'cancelled']);

export function SessionList(props: { refresh: () => void; onCreate: () => void }) {
  const { refresh, onCreate } = props;
  const sessions = useSessionStore((s) => s.sessions);
  const selectedId = useSessionStore((s) => s.selectedId);
  const selectSession = useSessionStore((s) => s.selectSession);
  const [filter, setFilter] = useState<FilterKey>('all');

  const counts = useMemo(
    () => ({
      waiting: sessions.filter((s) => s.status === 'waiting_approval').length,
      active: sessions.filter((s) => s.status === 'running' || s.status === 'created').length,
      done: sessions.filter((s) => TERMINAL_STATUSES.has(s.status)).length,
    }),
    [sessions],
  );

  const filtered = useMemo(() => {
    const waiting = sessions.filter((s) => s.status === 'waiting_approval');
    const rest = sessions.filter((s) => s.status !== 'waiting_approval');
    switch (filter) {
      case 'waiting':
        return waiting;
      case 'active':
        return rest.filter((s) => s.status === 'running' || s.status === 'created');
      case 'done':
        return rest.filter((s) => TERMINAL_STATUSES.has(s.status));
      default:
        return [...waiting, ...rest]; // 待审批永远置顶
    }
  }, [sessions, filter]);

  return (
    <div style={{ padding: 12 }}>
      <Space style={{ width: '100%', justifyContent: 'space-between', marginBottom: 8 }}>
        <b>会话</b>
        <Space size={4}>
          <Button size="small" icon={<ReloadOutlined />} onClick={refresh} />
          <Button size="small" type="primary" icon={<PlusOutlined />} onClick={onCreate}>
            新建
          </Button>
        </Space>
      </Space>
      <Segmented
        block
        size="small"
        value={filter}
        onChange={(v) => setFilter(v as FilterKey)}
        options={[
          { value: 'all', label: `全部 ${sessions.length}` },
          { value: 'waiting', label: `待审批 ${counts.waiting}` },
          { value: 'active', label: `进行中 ${counts.active}` },
          { value: 'done', label: `已结束 ${counts.done}` },
        ]}
        style={{ marginBottom: 8 }}
      />
      {filtered.length === 0 ? (
        <Empty description="暂无会话：点上方「+」发起第一次诊断" imageStyle={{ height: 48 }} />
      ) : (
        <List
          size="small"
          dataSource={filtered}
          renderItem={(s) => (
            <List.Item
              className="fade-up"
              onClick={() => selectSession(s.session_id)}
              style={{
                cursor: 'pointer',
                padding: '6px 8px',
                borderRadius: 6,
                background: s.session_id === selectedId ? 'rgba(91,143,246,0.15)' : undefined,
              }}
            >
              <Tooltip
                title={
                  <span className="mono" style={{ fontSize: 11 }}>
                    case_id {s.case_id}
                    {s.llm_calls > 0 &&
                      ` · ⚡${formatTokens(s.prompt_tokens + s.completion_tokens)} tok${
                        s.cost_usd > 0
                          ? ` · ≈$${s.cost_usd < 0.01 ? s.cost_usd.toFixed(4) : s.cost_usd.toFixed(2)}`
                          : ''
                      }`}
                  </span>
                }
              >
                <div style={{ width: '100%' }}>
                  <div style={{ fontSize: 13, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                    {s.status === 'waiting_approval' && (
                      <Badge color="gold" style={{ marginRight: 6 }} />
                    )}
                    {s.title || s.case_id}
                  </div>
                  <Space size={6} wrap>
                    <SessionStatusTag status={s.status} />
                    {s.host && (
                      <Typography.Text
                        className="mono"
                        style={{ fontSize: 11, color: '#d48806', whiteSpace: 'nowrap' }}
                      >
                        {s.host}
                      </Typography.Text>
                    )}
                  </Space>
                </div>
              </Tooltip>
            </List.Item>
          )}
        />
      )}
    </div>
  );
}
