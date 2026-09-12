// 自动化页（spec 2026-09-11-automation §7）：定时规则表（启停/立即执行/编辑/删除/运行历史）
// + 新建/编辑走共享抽屉 AutomationFormDrawer（时间线建议卡复用同一抽屉）
// + 运行历史抽屉（跳转会话时间线）。
// 语义提醒：到点动作=创建会话，编排/审批全链与手工会话一致；停用后已挂任务到点自愈丢弃。
import { App as AntApp, Alert, Badge, Button, Drawer, Space, Spin, Switch, Table, Tag, Typography } from 'antd';
import { CaretRightOutlined, HistoryOutlined, PlusOutlined, ReloadOutlined } from '@ant-design/icons';
import { useEffect, useState } from 'react';
import * as autoApi from '../../api/automations';
import type { AutomationRunView, AutomationView } from '../../types/api';
import { useAssetNav } from '../../store/assetNavStore';
import { useSessionStore } from '../../store/sessionStore';
import { AutomationFormDrawer } from './AutomationFormDrawer';
import { BianqueEmpty } from '../shared/BianqueEmpty';

export function AutomationsView() {
  const { message, modal } = AntApp.useApp();
  const [rows, setRows] = useState<AutomationView[]>([]);
  const [loading, setLoading] = useState(false);
  const [formOpen, setFormOpen] = useState(false);
  const [editing, setEditing] = useState<AutomationView | null>(null);
  const [runsFor, setRunsFor] = useState<AutomationView | null>(null);
  const [runs, setRuns] = useState<AutomationRunView[]>([]);
  const [runsLoading, setRunsLoading] = useState(false);

  const navigate = useAssetNav((s) => s.navigate);
  const selectSession = useSessionStore((s) => s.selectSession);

  const fetchList = () => {
    setLoading(true);
    void autoApi
      .listAutomations()
      .then((r) => setRows(r.automations ?? []))
      .catch(() => message.error('自动化清单加载失败'))
      .finally(() => setLoading(false));
  };

  useEffect(() => {
    fetchList();
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  const openCreate = () => {
    setEditing(null);
    setFormOpen(true);
  };

  const openEdit = (r: AutomationView) => {
    setEditing(r);
    setFormOpen(true);
  };

  const toggle = (r: AutomationView, enabled: boolean) => {
    const apply = () =>
      void autoApi
        .setAutomationEnabled(r.id, enabled)
        .then(() => {
          message.success(enabled ? `已启用「${r.title}」` : `已停用「${r.title}」（已挂任务到点自动丢弃）`);
          fetchList();
        })
        .catch((e) => message.error(e instanceof Error ? e.message : '操作失败'));
    if (!enabled) {
      modal.confirm({
        title: `停用「${r.title}」？`,
        content: '停用后不再到点触发；历史保留，可随时重新启用。',
        okText: '停用',
        okButtonProps: { danger: true },
        cancelText: '取消',
        onOk: apply,
      });
    } else {
      apply();
    }
  };

  const remove = (r: AutomationView) => {
    modal.confirm({
      title: `删除「${r.title}」？`,
      content: '规则将被删除（运行历史保留可追溯）。此操作不可恢复。',
      okText: '删除',
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: () =>
        void autoApi
          .deleteAutomation(r.id)
          .then(() => {
            message.success('已删除');
            fetchList();
          })
          .catch((e) => message.error(e instanceof Error ? e.message : '删除失败')),
    });
  };

  const runNow = (r: AutomationView) => {
    void autoApi
      .triggerAutomation(r.id)
      .then((res) => {
        message.success('已触发，正在编排');
        fetchList();
        navigate('sessions');
        void selectSession(res.session_id);
      })
      .catch((e) => message.error(e instanceof Error ? e.message : '触发失败'));
  };

  const openRuns = (r: AutomationView) => {
    setRunsFor(r);
    setRunsLoading(true);
    void autoApi
      .listAutomationRuns(r.id)
      .then((res) => setRuns(res.runs ?? []))
      .catch(() => message.error('运行历史加载失败'))
      .finally(() => setRunsLoading(false));
  };

  const gotoSession = (sessionID: string) => {
    navigate('sessions');
    void selectSession(sessionID);
  };

  const triggerTag = (r: AutomationView) =>
    r.trigger_type === 'cron' ? <Tag color="blue">{r.cron_expr}</Tag> : <Tag color="purple">一次性 {fmtTime(r.run_at)}</Tag>;

  const columns = [
    {
      title: '规则',
      dataIndex: 'title',
      render: (_: string, r: AutomationView) => (
        <Space size={6}>
          <Badge status={r.enabled ? (r.status === 'active' ? 'processing' : 'default') : 'warning'} />
          <Space size={4} direction="vertical" style={{ lineHeight: 1.2 }}>
            <b style={{ fontSize: 13 }}>{r.title}</b>
            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
              {entryLabel(r.entry)}
              {r.host ? ` @ ${r.host}` : ' @ localhost'} · 由 {r.created_by || '-'} 创建
            </Typography.Text>
          </Space>
        </Space>
      ),
    },
    { title: '触发', key: 'trigger', width: 190, render: (_: unknown, r: AutomationView) => triggerTag(r) },
    {
      title: '进度',
      key: 'progress',
      width: 90,
      render: (_: unknown, r: AutomationView) =>
        r.status === 'completed' ? (
          <Tag color="default">已完结 {r.run_count} 次</Tag>
        ) : (
          <Typography.Text style={{ fontSize: 12 }}>
            {r.run_count}
            {r.max_runs > 0 ? ` / ${r.max_runs}` : ' 次'}
          </Typography.Text>
        ),
    },
    {
      title: '下次触发',
      dataIndex: 'next_run_at',
      width: 160,
      render: (v: string, r: AutomationView) =>
        !r.enabled ? <Tag color="orange">已停用</Tag> : r.status === 'completed' ? '-' : v ? fmtTime(v) : '-',
    },
    {
      title: '最近',
      key: 'last',
      width: 170,
      render: (_: unknown, r: AutomationView) => (
        <Space size={4} direction="vertical" style={{ lineHeight: 1.2 }}>
          <Typography.Text style={{ fontSize: 12 }}>{fmtTime(r.last_run_at)}</Typography.Text>
          {r.last_session_id && (
            <Button size="small" type="link" style={{ padding: 0, height: 18, fontSize: 11 }} onClick={() => gotoSession(r.last_session_id)}>
              查看会话
            </Button>
          )}
        </Space>
      ),
    },
    {
      title: '操作',
      key: 'actions',
      width: 250,
      render: (_: unknown, r: AutomationView) => (
        <Space size={2}>
          <Switch size="small" checked={r.enabled} onChange={(v) => toggle(r, v)} />
          <Button size="small" type="link" icon={<CaretRightOutlined />} onClick={() => runNow(r)}>
            执行
          </Button>
          <Button size="small" type="link" icon={<HistoryOutlined />} onClick={() => openRuns(r)}>
            历史
          </Button>
          <Button size="small" type="link" onClick={() => openEdit(r)}>
            编辑
          </Button>
          <Button size="small" type="link" danger onClick={() => remove(r)}>
            删除
          </Button>
        </Space>
      ),
    },
  ];

  const runColumns = [
    { title: '登记时间', dataIndex: 'created_at', width: 165, render: (v: string) => fmtTime(v) },
    {
      title: '拍',
      dataIndex: 'fire_ts',
      width: 150,
      render: (v: string, r: AutomationRunView) => (r.manual ? <Tag color="geekblue">手动</Tag> : fmtTime(v)),
    },
    {
      title: '状态',
      dataIndex: 'status',
      width: 120,
      render: (v: string) => RUN_TAG[v] ?? <Tag>{v}</Tag>,
    },
    {
      title: '会话',
      dataIndex: 'session_id',
      render: (v: string) =>
        v ? (
          <Button size="small" type="link" style={{ padding: 0 }} onClick={() => gotoSession(v)}>
            {v}
          </Button>
        ) : (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            -
          </Typography.Text>
        ),
    },
    { title: '说明', dataIndex: 'error', ellipsis: true, render: (v: string) => v || '-' },
  ];

  return (
    <div style={{ flex: 1, overflowY: 'auto', padding: '12px 16px' }}>
      <Space direction="vertical" size={10} style={{ width: '100%' }}>
        <Alert
          type="info"
          showIcon
          message="自动化：按排期到点自动创建会话（报障/巡检/查询）。编排、风险守门与审批链与手动发起完全一致——高危变更仍需人工批准。cron 为服务器本地时区。"
        />
        <Space>
          <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
            新建自动化
          </Button>
          <Button icon={<ReloadOutlined />} onClick={fetchList}>
            刷新
          </Button>
        </Space>
        <Spin spinning={loading}>
          <Table<AutomationView>
            size="small"
            rowKey="id"
            columns={columns}
            dataSource={rows}
            pagination={{ pageSize: 10 }}
            locale={{
              emptyText: (
                <div style={{ display: 'grid', placeItems: 'center', padding: 40 }}>
                  <BianqueEmpty />
                  <Typography.Text type="secondary">还没有自动化——把每天要做的巡检交给扁鹊</Typography.Text>
                </div>
              ),
            }}
          />
        </Spin>
      </Space>

      <AutomationFormDrawer
        open={formOpen}
        editing={editing}
        draft={null}
        onClose={() => setFormOpen(false)}
        onSaved={fetchList}
      />

      <Drawer
        title={`运行历史：${runsFor?.title ?? ''}`}
        width={640}
        open={!!runsFor}
        onClose={() => setRunsFor(null)}
      >
        <Spin spinning={runsLoading}>
          <Table<AutomationRunView>
            size="small"
            rowKey="id"
            columns={runColumns}
            dataSource={runs}
            pagination={{ pageSize: 15 }}
          />
        </Spin>
      </Drawer>
    </div>
  );
}

const RUN_TAG: Record<string, React.ReactNode> = {
  created: <Tag color="green">已建会话</Tag>,
  skipped_overlap: <Tag color="orange">跳过·重叠</Tag>,
  failed_enqueue: <Tag color="red">触发失败</Tag>,
  run_pending: <Tag>处理中</Tag>,
};

function entryLabel(entry: string): string {
  return entry === 'patrol' ? '巡检' : entry === 'incident' ? '报障' : entry === 'query' ? '问询' : entry || '巡检';
}

function fmtTime(v?: string | null): string {
  if (!v) return '-';
  const d = new Date(v);
  return Number.isNaN(d.getTime()) ? '-' : d.toLocaleString();
}
