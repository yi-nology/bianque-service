// 定时任务页（spec 2026-09-11-automation §7；批次一百七十二由「自动化页」正名）：定时规则表
// （启停/立即执行/编辑/删除/运行历史）+ 新建/编辑走共享抽屉 AutomationFormDrawer
// （时间线建议卡复用同一抽屉）+ 运行历史抽屉（跳转会话时间线）。
// 语义提醒：到点动作=创建会话，编排/审批全链与手工会话一致；停用后已挂任务到点自愈丢弃。
// 工作流统一面下本页是「定时任务」Tab——定时触发器既可指向工作流（entry=chain）也可直派专家。
import { App as AntApp, Alert, Badge, Button, Drawer, Segmented, Space, Spin, Switch, Table, Tag, Tooltip, Typography } from 'antd';
import { fmtDateTime } from '../../utils/datetime';
import { CaretRightOutlined, HistoryOutlined, PlusOutlined, ReloadOutlined } from '@ant-design/icons';
import { useMemo, useState } from 'react';
import * as autoApi from '../../api/automations';
import type { AutomationRunView, AutomationView } from '../../types/api';
import { useAssetNav } from '../../store/assetNavStore';
import { AutomationFormDrawer } from './AutomationFormDrawer';
import { BianqueEmpty } from '../shared/BianqueEmpty';
import { errMsg } from '../../api/client';
import { confirmOnDisable } from '../shared/confirmOnDisable';
import { useListResource } from '../../hooks/useListResource';
import { entryPlain, RUN_STATUS_TAG } from '../../utils/vocab';
import { describeCron } from '../../utils/cron';

export function AutomationsView() {
  const { message, modal } = AntApp.useApp();
  const [formOpen, setFormOpen] = useState(false);
  const [editing, setEditing] = useState<AutomationView | null>(null);
  const [runsFor, setRunsFor] = useState<AutomationView | null>(null);
  const [runs, setRuns] = useState<AutomationRunView[]>([]);
  const [runsLoading, setRunsLoading] = useState(false);
  // 状态筛选胶囊（批次三十七，对标 ZCode AutomationsSection）：全部/启用/停用/已完结
  const [statusFilter, setStatusFilter] = useState<'all' | 'enabled' | 'disabled' | 'completed'>('all');

  const openSession = useAssetNav((s) => s.openSession);

  const { rows, loading, refetch: fetchList } = useListResource<AutomationView>(
    async () => (await autoApi.listAutomations()).automations ?? [],
    '定时任务清单加载失败',
  );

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
        .catch((e) => message.error(errMsg(e, '操作失败')));
    confirmOnDisable(modal, enabled, {
      title: `停用「${r.title}」？`,
      content: '停用后不再到点触发；历史保留，可随时重新启用。',
      okText: '停用',
    }, apply);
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
          .catch((e) => message.error(errMsg(e, '删除失败'))),
    });
  };

  const runNow = (r: AutomationView) => {
    void autoApi
      .triggerAutomation(r.id)
      .then((res) => {
        message.success('已触发，正在编排');
        fetchList();
        openSession(res.session_id);
      })
      .catch((e) => message.error(errMsg(e, '触发失败')));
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
    openSession(sessionID);
  };

  const triggerTag = (r: AutomationView) => {
    if (r.trigger_type !== 'cron') {
      return <Tag color="purple">一次性 {fmtDateTime(r.run_at)}</Tag>;
    }
    const plain = describeCron(r.cron_expr);
    return (
      <Tooltip title={plain ? `cron：${r.cron_expr}` : ''}>
        <Tag color="blue" style={{ cursor: 'default' }}>
          {plain ?? `${r.cron_expr}（自定义）`}
        </Tag>
      </Tooltip>
    );
  };

  const filtered = useMemo(() => {
    if (statusFilter === 'all') return rows;
    if (statusFilter === 'enabled') return rows.filter((r) => r.enabled);
    if (statusFilter === 'disabled') return rows.filter((r) => !r.enabled);
    return rows.filter((r) => r.status === 'completed');
  }, [rows, statusFilter]);

  const columns = [
    {
      title: '规则',
      dataIndex: 'title',
      render: (_: string, r: AutomationView) => (
        <Space size={6}>
          <Badge status={r.enabled ? (r.status === 'active' ? 'processing' : 'default') : 'warning'} />
          <Space size={4} direction="vertical" style={{ lineHeight: 1.2 }}>
            <Space size={4}>
              <b style={{ fontSize: 13 }}>{r.title}</b>
              {r.team_id ? (
                <Tooltip title="团队规则：本队成员可管理，到点产出的会话归属该团队">
                  <Tag color="geekblue" style={{ fontSize: 11, lineHeight: '16px' }}>团队 {r.team_id}</Tag>
                </Tooltip>
              ) : (
                <Tooltip title="全局规则：仅管理员可管理，产出的会话为全局机器会话">
                  <Tag style={{ fontSize: 11, lineHeight: '16px' }}>全局</Tag>
                </Tooltip>
              )}
            </Space>
            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
              {entryPlain(r.entry, '巡检')}
              {/* 集群目标如实显示，不冒认 localhost（与会话头/起点卡诚实化同原则） */}
              {r.cluster ? ` @ K8s·${r.cluster}` : r.host ? ` @ ${r.host}` : ' @ localhost'} · 由 {r.created_by || '-'} 创建
            </Typography.Text>
          </Space>
        </Space>
      ),
    },
    {
      title: '触发',
      key: 'trigger',
      width: 190,
      render: (_: unknown, r: AutomationView) => (
        <Space size={2} direction="vertical" style={{ lineHeight: 1.2 }}>
          {triggerTag(r)}
          {r.trigger_type === 'cron' && (
            <Typography.Text code className="mono" style={{ fontSize: 11 }}>
              {r.cron_expr}
            </Typography.Text>
          )}
        </Space>
      ),
    },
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
        !r.enabled ? <Tag color="orange">已停用</Tag> : r.status === 'completed' ? '-' : v ? fmtDateTime(v) : '-',
    },
    {
      title: '最近',
      key: 'last',
      width: 170,
      render: (_: unknown, r: AutomationView) => (
        <Space size={4} direction="vertical" style={{ lineHeight: 1.2 }}>
          <Typography.Text style={{ fontSize: 12 }}>{fmtDateTime(r.last_run_at)}</Typography.Text>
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
    { title: '登记时间', dataIndex: 'created_at', width: 165, render: (v: string) => fmtDateTime(v) },
    {
      title: '拍',
      dataIndex: 'fire_ts',
      width: 150,
      render: (v: string, r: AutomationRunView) => (r.manual ? <Tag color="geekblue">手动</Tag> : fmtDateTime(v)),
    },
    {
      title: '状态',
      dataIndex: 'status',
      width: 120,
      render: (v: string) => {
        const m = RUN_STATUS_TAG[v];
        return m ? <Tag color={m.color}>{m.label}</Tag> : <Tag>{v}</Tag>;
      },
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
          message="定时任务：按排期到点自动创建会话（报障/巡检/查询/工作流）。编排、风险守门与审批链与手动发起完全一致——高危变更仍需人工批准。cron 为服务器本地时区。"
        />
        <Space>
          <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
            新建定时任务
          </Button>
          <Button icon={<ReloadOutlined />} onClick={fetchList}>
            刷新
          </Button>
          <Segmented
            size="small"
            value={statusFilter}
            onChange={(v) => setStatusFilter(v as typeof statusFilter)}
            options={[
              { label: `全部 ${rows.length}`, value: 'all' },
              { label: '启用', value: 'enabled' },
              { label: '停用', value: 'disabled' },
              { label: '已完结', value: 'completed' },
            ]}
          />
        </Space>
        <Spin spinning={loading}>
          <Table<AutomationView>
            size="small"
            rowKey="id"
            columns={columns}
            dataSource={filtered}
            pagination={{ pageSize: 10 }}
            locale={{
              emptyText: (
                <div style={{ display: 'grid', placeItems: 'center', padding: 40 }}>
                  <BianqueEmpty />
                  <Typography.Text type="secondary">还没有定时任务——把每天要做的巡检交给扁鹊</Typography.Text>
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

