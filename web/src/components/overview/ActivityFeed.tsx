// 总览实时活动流卡（洞察面中卡）：SSE 连接状态点 + 事件行列表，行点击直达会话。
// 根元素用 .bq-insight-cell（flex 单元）而非 antd Col——洞察面改为 flex 自适应
// 栅格后，末行卡片靠 flex-grow 撑满（Col 固定跨度做不到，批次四百六十九）。
import { Card, List, Tooltip } from 'antd';
import { fmtRelative } from '../../utils/datetime';
import type { ActivityItemView } from '../../types/api/overview';
import { ACTIVITY_LABELS } from './overviewConstants';

// 活动流行：级别色点 + 类型标签 + 会话标题 + 相对时间，行点击直达会话。
function ActivityRowView({ e, onOpen }: { e: ActivityItemView; onOpen: (id: string) => void }) {
  const levelColor = e.level === 'error' ? '#ff4d4f' : e.level === 'warn' ? '#d48806' : '#52c41a';
  return (
    <List.Item style={{ padding: '4px 0', cursor: e.session_id ? 'pointer' : 'default' }} onClick={() => e.session_id && onOpen(e.session_id)}>
      <div style={{ width: '100%', display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
        <span style={{ width: 7, height: 7, borderRadius: '50%', background: levelColor, flexShrink: 0 }} />
        <span style={{ flexShrink: 0, fontSize: 12, color: 'var(--text-secondary)', minWidth: 64 }}>{ACTIVITY_LABELS[e.type] ?? e.type}</span>
        <span style={{ flex: 1, minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', fontSize: 13 }}>
          {e.title || e.session_id}
        </span>
        <span style={{ flexShrink: 0, fontSize: 11, color: 'var(--text-secondary)' }}>{fmtRelative(e.created_at, Date.now(), '')}</span>
      </div>
    </List.Item>
  );
}

// 实时活动卡：connected 点亮 SSE 状态点；items=活动事件，onOpen=行点击跳会话时间线。
export function ActivityFeed(props: { items: ActivityItemView[]; connected: boolean; onOpen: (id: string) => void }) {
  const { items, connected, onOpen } = props;
  return (
    <div className="bq-insight-cell">
      <Card
        size="small"
        style={{ height: '100%' }}
        title={
          <span>
            实时活动
            <Tooltip title={connected ? 'SSE 已连接，事件实时推送' : '连接中/断线，自动重连'}>
              <span
                style={{
                  display: 'inline-block', width: 8, height: 8, borderRadius: '50%', marginLeft: 8,
                  background: connected ? '#52c41a' : '#d9d9d9', verticalAlign: 'middle',
                }}
              />
            </Tooltip>
          </span>
        }
      >
        <List
          size="small"
          dataSource={items}
          locale={{ emptyText: '暂无活动——发起对话后此处实时滚动生命周期/审批/告警/合议事件' }}
          renderItem={(e) => <ActivityRowView e={e} onOpen={onOpen} />}
        />
      </Card>
    </div>
  );
}
