// 工作流触发器抽屉（批次一百七十二）：单个工作流的定时触发器与告警触发路由两段管理。
// 数据是对既有 automation(entry=chain)+告警路由两张清单的视图收拢（零后端变更）；
// 新建/编辑定时触发器复用 AutomationFormDrawer（本地挂载，onSaved 回刷徽标）。
// 事件路由的 CRUD 管理面在设置→事件源（DB 化，批次一百一十二）——此处只读+跳转。
import { App as AntApp, Badge, Button, Drawer, Empty, Space, Tag, Tooltip, Typography } from 'antd';
import { ClockCircleOutlined, PlusOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { useState } from 'react';
import type { AutomationView, ChainTemplateView } from '../../types/api';
import { useAssetNav } from '../../store/assetNavStore';
import { useAuthStore } from '../../store/authStore';
import { AutomationFormDrawer } from '../automation/AutomationFormDrawer';
import { fmtDateTime } from '../../utils/datetime';
import { describeCron } from '../../utils/cron';
import { CHAIN_ROUTE_STATUS } from '../../utils/vocab';
import type { WorkflowTriggers } from '../../utils/workflowTriggers';

function triggerLabel(a: AutomationView): string {
  if (a.trigger_type !== 'cron') return `一次性 ${fmtDateTime(a.run_at)}`;
  return describeCron(a.cron_expr) ?? `${a.cron_expr}（自定义）`;
}

export function ChainTriggersDrawer({
  chain,
  triggers,
  open,
  onClose,
  onChanged,
}: {
  chain: ChainTemplateView;
  triggers: WorkflowTriggers;
  open: boolean;
  onClose: () => void;
  onChanged: () => void;
}) {
  const { message } = AntApp.useApp();
  const navigate = useAssetNav((s) => s.navigate);
  const isAdmin = useAuthStore((s) => s.role) === 'admin';
  const [formOpen, setFormOpen] = useState(false);
  const [editing, setEditing] = useState<AutomationView | null>(null);

  const openCreate = () => {
    setEditing(null);
    setFormOpen(true);
  };

  const scheduleRows = triggers.schedules.map((a) => (
    <Space key={a.id} direction="vertical" size={2} style={{ width: '100%', padding: '8px 12px', border: '1px solid var(--border-secondary, #f0f0f0)', borderRadius: 8 }}>
      <Space size={6} style={{ width: '100%', justifyContent: 'space-between' }}>
        <Space size={6}>
          <Badge status={a.enabled ? (a.status === 'active' ? 'processing' : 'default') : 'warning'} />
          <b style={{ fontSize: 13 }}>{a.title}</b>
          <Tag color={a.trigger_type === 'cron' ? 'blue' : 'purple'} style={{ marginInlineEnd: 0, fontSize: 11, lineHeight: '16px' }}>
            {triggerLabel(a)}
          </Tag>
        </Space>
        <Button
          size="small"
          type="link"
          style={{ padding: 0 }}
          onClick={() => {
            setEditing(a);
            setFormOpen(true);
          }}
        >
          编辑
        </Button>
      </Space>
      <Typography.Text type="secondary" style={{ fontSize: 11 }}>
        {a.trigger_type === 'cron' && (
          <Typography.Text code className="mono" style={{ fontSize: 11, marginInlineEnd: 8 }}>
            {a.cron_expr}
          </Typography.Text>
        )}
        {!a.enabled ? '已停用 · ' : a.status !== 'completed' && a.next_run_at ? `下次 ${fmtDateTime(a.next_run_at)} · ` : ''}
        {a.team_id ? `团队 ${a.team_id}` : '全局'}
      </Typography.Text>
    </Space>
  ));

  const routeRows = triggers.alertRoutes.map((r, i) => {
    const st = CHAIN_ROUTE_STATUS[r.status] ?? { color: 'default', label: r.status };
    const cond = [
      r.severity && `档位 ${r.severity}`,
      r.source && `源 ${r.source}`,
      ...Object.entries(r.labels ?? {}).map(([k, v]) => `${k}=${v}`),
    ].filter(Boolean).join(' · ') || '任意告警';
    return (
      <Typography.Text key={i} style={{ fontSize: 12, display: 'block' }} className="mono">
        {cond} <ThunderboltOutlined style={{ fontSize: 11 }} /> {r.chain}{' '}
        <Tag color={st.color} style={{ marginInlineEnd: 0, fontSize: 11, lineHeight: '16px' }}>{st.label}</Tag>
      </Typography.Text>
    );
  });

  return (
    <Drawer
      title={`触发器：${chain.name}`}
      width={520}
      open={open}
      destroyOnClose
      onClose={onClose}
    >
      <Space direction="vertical" size={14} style={{ width: '100%' }}>
        <div>
          <Space style={{ width: '100%', justifyContent: 'space-between', marginBottom: 8 }}>
            <Space size={6}>
              <ClockCircleOutlined />
              <b>定时触发</b>
              <Typography.Text type="secondary" style={{ fontSize: 11 }}>到点以 entry=chain 建会话</Typography.Text>
            </Space>
            <Button size="small" type="primary" ghost icon={<PlusOutlined />} onClick={openCreate}>
              添加定时触发
            </Button>
          </Space>
          {scheduleRows.length > 0 ? (
            <Space direction="vertical" size={8} style={{ width: '100%' }}>{scheduleRows}</Space>
          ) : (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              还没有定时触发——把这条工作流交给排期自动跑。
            </Typography.Text>
          )}
        </div>

        <div>
          <Space style={{ width: '100%', justifyContent: 'space-between', marginBottom: 8 }}>
            <Space size={6}>
              <ThunderboltOutlined />
              <b>事件触发（告警路由）</b>
              <Typography.Text type="secondary" style={{ fontSize: 11 }}>命中即建会话，自上而下首条生效</Typography.Text>
            </Space>
            {isAdmin && (
              <Tooltip title="路由规则 CRUD 在设置→事件源页（conf 种子规则启动时同步入库）">
                <Button size="small" type="link" style={{ padding: 0 }} onClick={() => navigate('webhooks')}>
                  管理路由
                </Button>
              </Tooltip>
            )}
          </Space>
          {routeRows.length > 0 ? (
            routeRows
          ) : (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              还没有指向这条工作流的告警路由。
            </Typography.Text>
          )}
        </div>

        {scheduleRows.length === 0 && routeRows.length === 0 && (
          <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="此工作流暂无触发器，仍可手动运行" />
        )}
      </Space>

      <AutomationFormDrawer
        open={formOpen}
        editing={editing}
        draft={
          editing
            ? null
            : {
                title: `${chain.name || chain.slug} 定时触发`, // 空 name 兜底（215 生产实弹：部分存量链 name 为空串，预填变前导空格）
                entry: 'chain',
                input: '',
                host: '',
                cron_hint: '0 9 * * *',
                expert_slug: chain.slug,
              }
        }
        onClose={() => setFormOpen(false)}
        onSaved={() => {
          onChanged();
          message.success('触发器已保存');
        }}
      />
    </Drawer>
  );
}
