// 总览审计折叠面板（admin）：系统活动事件列表，展开态受控、持久化在父层。
import { Collapse, List, Typography } from 'antd';
import { fmtDateTime } from '../../utils/datetime';
import type { AuditItemView } from '../../types/api';

// 审计折叠面板：items=审计事件；activeKey/onChange 受控（父层落 localStorage）。
export function AuditCollapse(props: { items: AuditItemView[]; activeKey: string[]; onChange: (keys: string | string[]) => void }) {
  const { items, activeKey, onChange } = props;
  return (
    <Collapse
      ghost
      size="small"
      style={{ marginTop: 12 }}
      activeKey={activeKey}
      onChange={onChange}
      items={[
        {
          key: 'audit',
          label: '系统活动（审计）',
          children:
            items.length === 0 ? (
              <Typography.Text type="secondary">暂无审计事件</Typography.Text>
            ) : (
              <List
                size="small"
                dataSource={items}
                renderItem={(e) => (
                  <List.Item style={{ padding: '4px 0' }}>
                    <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8, fontSize: 12 }}>
                      <span
                        style={{
                          width: 7,
                          height: 7,
                          borderRadius: '50%',
                          background: e.level === 'error' ? '#ff4d4f' : e.level === 'warn' ? '#d48806' : '#52c41a',
                        }}
                      />
                      <span className="mono" style={{ color: 'var(--text-secondary)' }}>
                        {fmtDateTime(e.created_at)}
                      </span>
                      <span className="mono">{e.type}</span>
                    </span>
                  </List.Item>
                )}
              />
            ),
        },
      ]}
    />
  );
}
