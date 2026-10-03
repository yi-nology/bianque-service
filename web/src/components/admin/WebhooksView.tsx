// 事件源管理页（批次八十四建，批次九十二重排）：通用 webhook 事件源 CRUD + 密钥重置 +
// 最近触发留痕。接入端点 POST /api/v1/hooks/<name>（Bearer/X-Webhook-Token 或 HMAC
// 签名，签名模式不收裸 token）。secret 仅创建/重置响应返回一次——弹窗展示强调复制。
// 形态=卡片网格（与插件市场页同语言）：端点常驻卡面一键复制（此前只在创建弹窗出现
// 一次）、空态=三步接入向导、触发留痕会话可跳转。
import { App as AntApp, Button, Card, Descriptions, Drawer, Dropdown, Form, Input, InputNumber, Select, Space, Switch, Table, Tag, Tooltip, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { CopyOutlined, DeleteOutlined, EllipsisOutlined, PlusOutlined, ReloadOutlined } from '@ant-design/icons';
import { useCallback, useEffect, useState } from 'react';
import { errMsg } from '../../api/client';
import {
  createWebhookSource, deleteWebhookSource, listWebhookEvents, listWebhookSources,
  resetWebhookSecret, updateWebhookSource,
  createAlertRoute, deleteAlertRoute, listAlertRoutes, setAlertRouteEnabled,
  type AlertRoute, type WebhookEvent, type WebhookFilter, type WebhookSource,
} from '../../api/webhooks';
import { fmtDateTime } from '../../utils/datetime';
import { copyText } from '../../utils/clipboard';
import { useAssetNav } from '../../store/assetNavStore';
import { useAuthStore } from '../../store/authStore';
import { listTeams, myTeams } from '../../api/teams';
import { Tile } from '../shared/Tile';

const HOOK_BASE = '/api/v1/hooks';

const ENTRY_OPTIONS = [
  { value: 'incident', label: 'incident · 故障诊断' },
  { value: 'query', label: 'query · 快速咨询' },
  { value: 'patrol', label: 'patrol · 巡检' },
  { value: 'chain', label: 'chain · 诊断链（专家 slug 填链 slug）' },
];

const OP_OPTIONS = [
  { value: 'eq', label: '等于' },
  { value: 'ne', label: '不等于' },
  { value: 'contains', label: '包含' },
  { value: 'exists', label: '字段存在' },
  { value: 'regex', label: '正则' },
];

const filtersCountOf = (s: WebhookSource): number => {
  try {
    return s.filters ? (JSON.parse(s.filters) as WebhookFilter[]).length : 0;
  } catch {
    return 0;
  }
};

interface SourceForm {
  name: string;
  entry: WebhookSource['entry'];
  expert_slug?: string;
  host?: string;
  cluster?: string;
  rows?: { path: string; op: WebhookFilter['op']; value?: string }[];
  template?: string;
  signature_required: boolean;
  rate_per_min?: number;
  enabled: boolean;
  team_id?: string;
}

export function WebhooksView() {
  const { message, modal } = AntApp.useApp();
  const isAdmin = useAuthStore((s) => s.role) === 'admin';
  const [teamOptions, setTeamOptions] = useState<{ label: string; value: string }[]>([]);
  const [routes, setRoutes] = useState<AlertRoute[]>([]);
  const [routeTeamDraft, setRouteTeamDraft] = useState<string | undefined>(undefined);

  const loadRoutes = useCallback(async () => {
    try {
      const r = await listAlertRoutes();
      setRoutes(r.items ?? []);
    } catch {
      setRoutes([]); // 路由面不可达不阻塞事件源主面（503 语义=旧实例）
    }
  }, []);

  const addRoute = async () => {
    try {
      await createAlertRoute({ team_id: routeTeamDraft || undefined });
      message.success('路由已建（默认全匹配落团；编辑 labels/severity 后生效过滤）');
      await loadRoutes();
    } catch (e) {
      message.error(errMsg(e, '路由创建失败'));
    }
  };

  const toggleRoute = async (r: AlertRoute, next: boolean) => {
    try {
      await setAlertRouteEnabled(r.id, next);
      await loadRoutes();
    } catch (e) {
      message.error(errMsg(e, '路由启停失败'));
    }
  };

  const removeRoute = (r: AlertRoute) => {
    modal.confirm({
      title: `删除路由 #${r.id}？`,
      content: '删除后对应告警回落 severity 缺省映射（产出全局会话）。',
      okText: '删除',
      okButtonProps: { danger: true },
      onOk: async () => {
        try {
          await deleteAlertRoute(r.id);
          message.success('路由已删除');
          await loadRoutes();
        } catch (e) {
          message.error(errMsg(e, '删除失败'));
        }
      },
    });
  };
  const openSession = useAssetNav((s) => s.openSession);
  const [items, setItems] = useState<WebhookSource[]>([]);
  const [loading, setLoading] = useState(false);
  const [editor, setEditor] = useState<{ open: boolean; editing: WebhookSource | null }>({ open: false, editing: null });
  const [events, setEvents] = useState<{ open: boolean; source: string; rows: WebhookEvent[] }>({ open: false, source: '', rows: [] });
  const [form] = Form.useForm<SourceForm>();

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await listWebhookSources();
      setItems(res.items ?? []);
    } catch (e) {
      message.error(errMsg(e, '事件源列表加载失败'));
    } finally {
      setLoading(false);
    }
  }, [message]);

  useEffect(() => {
    void load();
    void loadRoutes();
  }, [load, loadRoutes]);

  useEffect(() => {
    if (!editor.open) return;
    if (isAdmin) {
      void listTeams()
        .then((r) => setTeamOptions((r.items ?? []).map((t) => ({ label: t.name ? `${t.name}（${t.slug}）` : t.slug, value: t.slug }))))
        .catch(() => setTeamOptions([]));
    } else {
      void myTeams()
        .then((r) => setTeamOptions((r.slugs ?? []).map((slug) => ({ label: slug, value: slug }))))
        .catch(() => setTeamOptions([]));
    }
  }, [editor.open, isAdmin]);

  const openCreate = () => {
    setEditor({ open: true, editing: null });
    form.setFieldsValue({
      entry: 'incident', host: '', rows: [], template: '',
      signature_required: false, rate_per_min: 0, enabled: true,
    });
  };

  const openEdit = (s: WebhookSource) => {
    setEditor({ open: true, editing: s });
    let rows: SourceForm['rows'] = [];
    try {
      rows = s.filters ? (JSON.parse(s.filters) as WebhookFilter[]) : [];
    } catch {
      rows = [];
    }
    form.setFieldsValue({
      name: s.name, entry: s.entry, expert_slug: s.expert_slug, host: s.host, cluster: s.cluster,
      rows, template: s.template, signature_required: s.signature_required,
      rate_per_min: s.rate_per_min, enabled: s.enabled, team_id: s.team_id ?? undefined,
    });
  };

  const filtersOf = (rows: SourceForm['rows']): string => {
    const fs = (rows ?? [])
      .filter((r) => r.path?.trim())
      .map((r) => ({ path: r.path.trim(), op: r.op, value: r.value ?? '' }));
    return fs.length ? JSON.stringify(fs) : '';
  };

  const submit = async () => {
    const v = form.getFieldsValue();
    const input = {
      entry: v.entry,
      expert_slug: v.expert_slug?.trim() || '',
      host: v.host?.trim() || '',
      cluster: v.cluster?.trim() || '',
      filters: filtersOf(v.rows),
      template: v.template ?? '',
      signature_required: v.signature_required ?? false,
      rate_per_min: v.rate_per_min ?? 0,
      enabled: v.enabled ?? true,
      team_id: v.team_id || undefined,
    };
    try {
      if (editor.editing) {
        await updateWebhookSource(editor.editing.name, input);
        message.success('已保存');
        setEditor({ open: false, editing: null });
      } else {
        const created = await createWebhookSource({ ...input, name: v.name.trim() });
        setEditor({ open: false, editing: null });
        secretModal('事件源已创建', created.name, created.secret ?? '');
      }
      await load();
    } catch (e) {
      message.error(errMsg(e, '保存失败'));
    }
  };

  const secretModal = (title: string, name: string, secret: string) => {
    modal.success({
      title,
      width: 560,
      content: (
        <div style={{ marginTop: 8, display: 'grid', gap: 8 }}>
          <Typography.Text type="warning">接入密钥仅此一次展示，请立即复制保存：</Typography.Text>
          <code style={{ userSelect: 'all', wordBreak: 'break-all', background: 'rgba(0,0,0,0.06)', padding: '6px 10px', borderRadius: 6 }}>{secret}</code>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            接入：<code>POST {HOOK_BASE}/{name}</code>，头 <code>Authorization: Bearer &lt;secret&gt;</code>
            {form.getFieldValue('signature_required') ? '，或 HMAC 签名 X-Bianque-Signature: sha256=&lt;hex(body)&gt;' : ''}
          </Typography.Text>
        </div>
      ),
      okText: '已复制备用',
    });
  };

  const resetSecret = async (s: WebhookSource) => {
    try {
      const r = await resetWebhookSecret(s.name);
      secretModal('密钥已重置（旧密钥立即失效）', r.name, r.secret);
    } catch (e) {
      message.error(errMsg(e, '重置失败'));
    }
  };

  const openEvents = async (s: WebhookSource) => {
    setEvents({ open: true, source: s.name, rows: [] });
    try {
      const res = await listWebhookEvents(s.name);
      setEvents({ open: true, source: s.name, rows: res.items ?? [] });
    } catch (e) {
      message.error(errMsg(e, '触发留痕加载失败'));
    }
  };

  const del = async (name: string) => {
    try {
      await deleteWebhookSource(name);
      message.success('已删除');
      await load();
    } catch (e) {
      message.error(errMsg(e, '删除失败'));
    }
  };

  const toggleEnabled = async (s: WebhookSource, next: boolean) => {
    try {
      await updateWebhookSource(s.name, {
        entry: s.entry, expert_slug: s.expert_slug ?? '', host: s.host ?? '', cluster: s.cluster ?? '',
        filters: s.filters ?? '', template: s.template ?? '',
        signature_required: s.signature_required, rate_per_min: s.rate_per_min, enabled: next,
      });
      message.success(next ? `已启用 ${s.name}` : `已停用 ${s.name}（送达不动作）`);
      await load();
    } catch (e) {
      message.error(errMsg(e, '启停失败'));
    }
  };

  const endpointOf = (name: string) => `${HOOK_BASE}/${name}`;
  const curlOf = (name: string) =>
    `curl -X POST <origin>${endpointOf(name)} \\\n  -H 'Authorization: Bearer <secret>' \\\n  -H 'Content-Type: application/json' \\\n  -d '{"level":"critical","labels":{"ns":"prod","job":"api"},"summary":"OOMKilled"}'`;
  const curlLive = (name: string) => curlOf(name).replace('<origin>', window.location.origin);

  const copyEndpoint = (name: string) =>
    void copyText(`${window.location.origin}${endpointOf(name)}`).then(() => message.success('接入 URL 已复制'));

  const copyCurl = (text: string) =>
    void copyText(text).then(() => message.success('curl 示例已复制'));

  const menuOf = (s: WebhookSource) => ({
    items: [
      { key: 'edit', label: '编辑' },
      { key: 'events', label: '触发记录' },
      { key: 'reset', label: '重置密钥', danger: true },
      { key: 'delete', label: '删除', danger: true },
    ],
    onClick: ({ key }: { key: string }) => {
      if (key === 'edit') openEdit(s);
      else if (key === 'events') void openEvents(s);
      else if (key === 'reset') {
        modal.confirm({
          title: `重置 ${s.name} 的接入密钥？`,
          content: '旧密钥立即失效，调用方需同步换新。',
          okText: '重置',
          onOk: () => resetSecret(s),
        });
      } else if (key === 'delete') {
        modal.confirm({
          title: `删除事件源 ${s.name}？`,
          content: '触发留痕保留可溯源。',
          okText: '删除',
          okButtonProps: { danger: true },
          onOk: () => del(s.name),
        });
      }
    },
  });

  const eventColumns: ColumnsType<WebhookEvent> = [
    { title: '时间', dataIndex: 'created_at', width: 150, render: (v: string) => fmtDateTime(v, '—') },
    {
      title: '结果',
      dataIndex: 'status',
      width: 120,
      render: (v: string, r) =>
        v === 'accepted'
          ? <Tag color="green" style={{ marginRight: 0 }}>已建会话</Tag>
          : <Tooltip title={r.reason}><Tag color="red" style={{ marginRight: 0 }}>拒绝</Tag></Tooltip>,
    },
    {
      title: '会话',
      dataIndex: 'session_id',
      width: 190,
      render: (v: string) =>
        v ? (
          <a onClick={() => openSession(v)} title="打开会话详情">
            <code style={{ fontSize: 12 }}>{v}</code>
          </a>
        ) : (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>—</Typography.Text>
        ),
    },
    {
      title: '载荷',
      dataIndex: 'payload',
      ellipsis: true,
      render: (v: string) =>
        v ? (
          <Typography.Text style={{ fontSize: 12 }} ellipsis={{ tooltip: v }} copyable={{ text: v }}>
            {v}
          </Typography.Text>
        ) : (
          '—'
        ),
    },
  ];

  return (
    <div className="page">
      {/* 页头 */}
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', marginBottom: 12 }}>
        <div>
          <Typography.Title level={3} style={{ margin: 0 }}>
            事件源
          </Typography.Title>
          <Typography.Text type="secondary">
            外部系统 POST /api/v1/hooks/&lt;源名&gt; 触发诊断会话；鉴权 Bearer 密钥或 HMAC 签名
          </Typography.Text>
        </div>
        <Space size={8}>
          <Button icon={<ReloadOutlined />} onClick={() => void load()} title="刷新列表" />
          <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
            新建事件源
          </Button>
        </Space>
      </div>

      {/* 告警路由（批次一百一十二 DB 化）：命中路由的 team_id 决定告警产出会话归属 */}
      <Card size="small" style={{ maxWidth: 860, marginBottom: 12 }} title="告警路由（labels 匹配 → 链 / 团队）"
        extra={
          <Space size={4}>
            <Select
              size="small" style={{ width: 150 }} allowClear
              placeholder="新建：挂团队（可空=全局）"
              value={routeTeamDraft}
              onChange={setRouteTeamDraft}
              options={teamOptions}
            />
            <Button size="small" icon={<PlusOutlined />} onClick={() => void addRoute()}
              disabled={!isAdmin && !routeTeamDraft}
              title={!isAdmin && !routeTeamDraft ? '成员建路由须挂本队' : '新建路由（severity/labels 后续在行内补）'}
            >新建路由</Button>
          </Space>
        }
      >
        {routes.length === 0 ? (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            暂无路由：告警走 severity 缺省映射（产出全局会话）。conf chain_routes 已一次性 seed 入此表，此后以本页为单源。
          </Typography.Text>
        ) : (
          <div style={{ display: 'grid', gap: 6 }}>
            {routes.map((r) => (
              <div key={r.id} style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                <Switch size="small" checked={r.enabled} onChange={(next) => void toggleRoute(r, next)} />
                <code style={{ fontSize: 12 }}>#{r.id}</code>
                {r.name && <span style={{ fontSize: 12 }}>{r.name}</span>}
                {r.severity && <Tag style={{ marginRight: 0 }}>{r.severity}</Tag>}
                {r.source && <Tag style={{ marginRight: 0 }}>{r.source}</Tag>}
                {r.labels && <code style={{ fontSize: 11 }}>{r.labels}</code>}
                <span style={{ fontSize: 12 }}>→</span>
                {r.chain ? <Tag color="blue" style={{ marginRight: 0 }}>{r.chain}</Tag> : <Tag style={{ marginRight: 0 }}>默认映射</Tag>}
                {r.team_id ? <Tag color="geekblue" style={{ marginRight: 0 }}>团队 {r.team_id}</Tag> : <Tag style={{ marginRight: 0 }}>全局</Tag>}
                {r.origin === 'conf' && <Tooltip title="conf seed 行（控制台此后单源）"><Tag style={{ marginRight: 0 }}>conf</Tag></Tooltip>}
                <Button size="small" type="text" danger icon={<DeleteOutlined />}
                  onClick={() => void removeRoute(r)}
                  title="删除路由"
                />
              </div>
            ))}
          </div>
        )}
      </Card>

      {items.length === 0 && !loading ? (
        /* 空态=三步接入向导 */
        <Card style={{ maxWidth: 860, marginTop: 8 }} styles={{ body: { padding: '20px 24px' } }}>
          <Typography.Text strong>把外部告警接进扁鹊，三步：</Typography.Text>
          <ol style={{ margin: '12px 0', paddingLeft: 20, display: 'grid', gap: 6 }}>
            <li>
              点右上「<b>新建事件源</b>」——起名、选入口（incident/query/patrol/chain），保存后立即复制一次性展示的接入密钥。
            </li>
            <li>
              外部系统（监控/告警/CI）向 <code>POST /api/v1/hooks/&lt;源名&gt;</code> 发 JSON，头带 <code>Authorization: Bearer &lt;secret&gt;</code>；命中过滤条件即建诊断会话。
            </li>
            <li>
              回到本页点「<b>触发记录</b>」核对送达与建会话结果，会话号可直达诊断详情。
            </li>
          </ol>
          <div style={{ display: 'flex', alignItems: 'center', gap: 8, marginBottom: 8 }}>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>curl 示例（源名以 prod-alerts 为例）：</Typography.Text>
            <Button size="small" type="text" icon={<CopyOutlined />} onClick={() => copyCurl(curlLive('prod-alerts'))}>
              复制
            </Button>
          </div>
          <pre style={{ margin: 0, padding: '10px 12px', background: 'rgba(0,0,0,0.06)', borderRadius: 8, fontSize: 12, overflowX: 'auto', userSelect: 'all' }}>
            {curlLive('prod-alerts')}
          </pre>
          <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 8 }}>
            提示：载荷字段可在「会话输入模板」里引用（<code>{'{{path}}'}</code>），过滤条件全部命中才触发；不命中=送达留痕但不动作。
          </Typography.Text>
        </Card>
      ) : (
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(430px, 1fr))', gap: 12 }}>
          {items.map((s) => {
            const nFilters = filtersCountOf(s);
            const target = s.cluster ? `集群 ${s.cluster}` : s.host || '按事件识别';
            const meta = [
              `目标 ${target}`,
              s.rate_per_min > 0 ? `限频 ${s.rate_per_min}/分` : '不限频',
              nFilters > 0 ? `${nFilters} 条过滤` : '无过滤',
              s.expert_slug ? `绑定 ${s.expert_slug}` : '自动路由',
              `更新 ${fmtDateTime(s.updated_at, '—')}`,
            ].join(' · ');
            return (
              <Card key={s.name} size="small" styles={{ body: { padding: '14px 16px' } }}>
                <div style={{ display: 'flex', gap: 12 }}>
                  <Tile name={s.name} />
                  <div style={{ flex: 1, minWidth: 0 }}>
                    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
                      <Space size={6} style={{ minWidth: 0 }}>
                        <code>{s.name}</code>
                        <Tag style={{ marginRight: 0 }}>{s.entry}</Tag>
                        {s.team_id ? (
                          <Tooltip title="团队源：本队成员可管理，事件产出的会话归属该团队">
                            <Tag color="geekblue" style={{ marginRight: 0 }}>团队 {s.team_id}</Tag>
                          </Tooltip>
                        ) : (
                          <Tag style={{ marginRight: 0 }}>全局</Tag>
                        )}
                        {s.signature_required && <Tag color="purple" style={{ marginRight: 0 }}>HMAC 签名</Tag>}
                        {!s.enabled && <Tag color="warning" style={{ marginRight: 0 }}>停用</Tag>}
                      </Space>
                      <Space size={4}>
                        <Switch size="small" checked={s.enabled} onChange={(next) => void toggleEnabled(s, next)} />
                        <Dropdown menu={menuOf(s)}>
                          <Button size="small" icon={<EllipsisOutlined />} />
                        </Dropdown>
                      </Space>
                    </div>
                    {/* 接入端点：常驻卡面 + 一键复制 */}
                    <div style={{ display: 'flex', alignItems: 'center', gap: 6, marginTop: 8, minWidth: 0 }}>
                      <code style={{ fontSize: 12, padding: '2px 8px', background: 'rgba(0,0,0,0.06)', borderRadius: 5, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                        POST {endpointOf(s.name)}
                      </code>
                      <Button type="text" size="small" icon={<CopyOutlined />} onClick={() => copyEndpoint(s.name)} title="复制完整接入 URL" />
                    </div>
                    <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 6 }}>
                      {meta}
                    </Typography.Text>
                  </div>
                </div>
              </Card>
            );
          })}
        </div>
      )}

      {/* 编辑/新建抽屉 */}
      <Drawer
        title={editor.editing ? `编辑事件源：${editor.editing.name}` : '新建事件源'}
        width={560}
        open={editor.open}
        onClose={() => setEditor({ open: false, editing: null })}
        extra={
          <Button type="primary" onClick={() => void submit()}>
            保存
          </Button>
        }
      >
        <Form form={form} layout="vertical">
          <Typography.Text strong style={{ display: 'block', marginBottom: 12 }}>基础</Typography.Text>
          <Form.Item name="name" label="源名（URL 段，创建后不可改）" rules={[{ required: true, pattern: /^[a-z0-9][a-z0-9-]{1,63}$/, message: '小写字母数字连字符，3-64 位' }]}>
            <Input disabled={!!editor.editing} placeholder="如 prod-alerts" />
          </Form.Item>
          <Space size={12} style={{ display: 'flex' }}>
            <Form.Item name="entry" label="入口" style={{ width: 240 }} rules={[{ required: true }]}>
              <Select options={ENTRY_OPTIONS} />
            </Form.Item>
            <Form.Item name="rate_per_min" label="限频（次/分钟，0=不限）" style={{ width: 160 }}>
              <InputNumber min={0} max={10000} style={{ width: '100%' }} />
            </Form.Item>
          </Space>

          <Typography.Text strong style={{ display: 'block', margin: '8px 0 12px' }}>目标路由</Typography.Text>
          <Space size={12} style={{ display: 'flex' }}>
            <Form.Item name="host" label="诊断目标主机（可空=按事件识别）" style={{ width: 240 }}>
              <Input placeholder="localhost / IP / 主机名" />
            </Form.Item>
            <Form.Item name="cluster" label="K8s 集群（kubeconfig 凭证名）" style={{ width: 240 }}>
              <Input placeholder="如 106" />
            </Form.Item>
          </Space>
          <Form.Item name="expert_slug" label="绑定专家/链 slug（可空=自动路由）">
            <Input placeholder="如 specialists/k8s-health（chain 入口填链 slug）" />
          </Form.Item>

          <Typography.Text strong style={{ display: 'block', margin: '8px 0 12px' }}>输入模板与过滤</Typography.Text>
          <Form.Item label="会话输入模板（{{path}} 取载荷字段；{{_raw}} 全文；空=载荷原文）">
            <Form.Item name="template" noStyle>
              <Input.TextArea rows={3} placeholder="如：生产环境 {{labels.ns}} 的 {{labels.job}} 触发 {{level}} 告警，请诊断" />
            </Form.Item>
          </Form.Item>
          <Form.Item label="过滤条件（全部命中才触发；不命中=送达但不动作）">
            <Form.List name="rows">
              {(fields, { add, remove }) => (
                <div style={{ display: 'grid', gap: 6 }}>
                  {fields.map((f) => (
                    <Space key={f.key} size={6} style={{ display: 'flex' }}>
                      <Form.Item name={[f.name, 'path']} noStyle>
                        <Input placeholder="字段路径如 level" style={{ width: 180 }} />
                      </Form.Item>
                      <Form.Item name={[f.name, 'op']} noStyle initialValue="eq">
                        <Select options={OP_OPTIONS} style={{ width: 100 }} />
                      </Form.Item>
                      <Form.Item name={[f.name, 'value']} noStyle>
                        <Input placeholder="比较值" style={{ width: 160 }} />
                      </Form.Item>
                      <a onClick={() => remove(f.name)} style={{ color: '#cf1322' }}>
                        移除
                      </a>
                    </Space>
                  ))}
                  <Button size="small" type="dashed" onClick={() => add({ op: 'eq' })} style={{ width: 120 }}>
                    + 加过滤条件
                  </Button>
                </div>
              )}
            </Form.List>
          </Form.Item>

          <Typography.Text strong style={{ display: 'block', margin: '8px 0 12px' }}>安全</Typography.Text>
          <Space size={24} style={{ display: 'flex' }}>
            <Form.Item name="signature_required" label="强制 HMAC 签名" valuePropName="checked">
              <Switch />
            </Form.Item>
            <Form.Item name="enabled" label="启用" valuePropName="checked">
              <Switch />
            </Form.Item>
          </Space>
          <Descriptions column={1} size="small" style={{ marginTop: 4 }}>
            <Descriptions.Item label="鉴权形态">
              {form.getFieldValue('signature_required')
                ? 'X-Bianque-Signature: sha256=<HMAC(body)>（不收裸 token）'
                : 'Authorization: Bearer <secret> 或 X-Webhook-Token: <secret>'}
            </Descriptions.Item>
          </Descriptions>

          {/* 编辑态：接入示例常驻（新建态由创建后的密钥弹窗给出） */}
          {editor.editing && (
            <div style={{ marginTop: 20, padding: '12px 14px', background: 'rgba(0,0,0,0.06)', borderRadius: 8 }}>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>接入端点（URL 右侧按钮复制，含站点origin）</Typography.Text>
                <Button size="small" type="text" icon={<CopyOutlined />} onClick={() => copyEndpoint(editor.editing!.name)}>
                  复制 URL
                </Button>
              </div>
              <code style={{ fontSize: 12 }}>POST {endpointOf(editor.editing.name)}</code>
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8, marginTop: 10 }}>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>curl 示例（secret 换成实际密钥）</Typography.Text>
                <Button size="small" type="text" icon={<CopyOutlined />} onClick={() => copyCurl(curlLive(editor.editing!.name))}>
                  复制
                </Button>
              </div>
              <pre style={{ margin: 0, fontSize: 12, overflowX: 'auto', userSelect: 'all' }}>{curlLive(editor.editing.name)}</pre>
            </div>
          )}
        </Form>
      </Drawer>

      {/* 触发留痕抽屉 */}
      <Drawer
        title={
          <Space size={10}>
            <span>触发留痕：{events.source}</span>
            <code style={{ fontSize: 12, fontWeight: 400 }}>POST {endpointOf(events.source)}</code>
          </Space>
        }
        width={760}
        open={events.open}
        onClose={() => setEvents({ open: false, source: '', rows: [] })}
        extra={
          <Button
            size="small"
            icon={<ReloadOutlined />}
            onClick={() => {
              const s = items.find((x) => x.name === events.source);
              if (s) void openEvents(s);
            }}
          >
            刷新
          </Button>
        }
      >
        <Table
          size="small"
          rowKey="id"
          columns={eventColumns}
          dataSource={events.rows}
          pagination={{ pageSize: 20 }}
          locale={{ emptyText: '暂无触发记录——外部系统首次 POST 后这里会出现送达/建会话结果' }}
        />
      </Drawer>
    </div>
  );
}
