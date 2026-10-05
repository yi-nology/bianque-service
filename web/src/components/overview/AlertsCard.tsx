// 总览告警动态卡（admin）：窗口告警按级别着色计数 + 最近告警行列表，行点击直达会话。
import { Card, List, Typography } from 'antd';
import { fmtRelative } from '../../utils/datetime';
import type { OverviewAlertsView } from '../../types/api';
import { SEVERITY_COLORS } from './overviewConstants';

// 告警动态卡：total=0 显空态；否则级别计数行 + recent 列表（severity 色点，未识别级别灰色）。
export function AlertsCard(props: { alerts: OverviewAlertsView; days: number; onOpenSession: (id: string) => void }) {
  const { alerts, days, onOpenSession } = props;
  return (
    <Card size="small" title={`告警动态（${days} 日）`} style={{ marginTop: 12 }}>
      {alerts.total === 0 ? (
        <Typography.Text type="secondary">窗口内无告警接入</Typography.Text>
      ) : (
        <>
          <Typography.Text style={{ fontSize: 13 }}>
            {alerts.total} 条
            <Typography.Text style={{ fontSize: 12, marginInlineStart: 12, color: SEVERITY_COLORS.critical }}>
              critical {alerts.critical}
            </Typography.Text>
            <Typography.Text style={{ fontSize: 12, marginInlineStart: 12, color: SEVERITY_COLORS.warning }}>
              warning {alerts.warning}
            </Typography.Text>
            <Typography.Text style={{ fontSize: 12, marginInlineStart: 12, color: SEVERITY_COLORS.info }}>
              info {alerts.info}
            </Typography.Text>
          </Typography.Text>
          <List
            size="small"
            dataSource={alerts.recent}
            style={{ marginTop: 6 }}
            renderItem={(al) => (
              <List.Item
                style={{ padding: '4px 0', cursor: al.session_id ? 'pointer' : 'default' }}
                onClick={() => al.session_id && onOpenSession(al.session_id)}
              >
                <div style={{ width: '100%', display: 'flex', alignItems: 'center', gap: 8, minWidth: 0 }}>
                  <span style={{ width: 8, height: 8, borderRadius: '50%', background: SEVERITY_COLORS[al.severity] ?? '#d9d9d9', flexShrink: 0 }} />
                  <span style={{ flex: 1, minWidth: 0, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', fontSize: 13 }}>
                    {al.title || '(无标题)'}
                  </span>
                  {al.host && (
                    <span className="mono" style={{ fontSize: 11, color: '#d48806', flexShrink: 0 }}>
                      {al.host}
                    </span>
                  )}
                  <span style={{ flexShrink: 0, fontSize: 11, color: 'var(--text-secondary)' }}>
                    {fmtRelative(al.created_at, Date.now(), '')}
                  </span>
                </div>
              </List.Item>
            )}
          />
        </>
      )}
    </Card>
  );
}
