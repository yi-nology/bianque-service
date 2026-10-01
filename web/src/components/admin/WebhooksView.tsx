// 事件源管理页（批次八十四，admin-only）：通用 webhook 事件源 CRUD + 密钥重置 +
// 最近触发留痕。接入端点 POST /api/v1/hooks/<name>（Bearer/X-Webhook-Token 或 HMAC
// 签名，签名模式不收裸 token）。secret 仅创建/重置响应返回一次——弹窗展示强调复制。
import { App as AntApp, Button, Descriptions, Drawer, Form, Input, InputNumber, Popconfirm, Select, Space, Switch, Table, Tag, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useState } from 'react';
import { errMsg } from '../../api/client';
import {
  createWebhookSource, deleteWebhookSource, listWebhookEvents, listWebhookSources,
  resetWebhookSecret, updateWebhookSource,
  type WebhookEvent, type WebhookFilter, type WebhookSource,
} from '../../api/webhooks';
import { fmtDateTime } from '../../utils/datetime';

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
}

export function WebhooksView() {
  const { message, modal } = AntApp.useApp();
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
  }, [load]);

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
      rate_per_min: s.rate_per_min, enabled: s.enabled,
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
            接入：<code>POST /api/v1/hooks/{name}</code>，头 <code>Authorization: Bearer &lt;secret&gt;</code>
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

  const columns: ColumnsType<WebhookSource> = [
    {
      title: '源名',
      dataIndex: 'name',
      render: (v: string, r) => (
        <Space size={6}>
          <code>{v}</code>
          {!r.enabled && <Tag color="default">停用</Tag>}
          {r.signature_required && <Tag color="purple">签名</Tag>}
        </Space>
      ),
    },
    { title: '入口', dataIndex: 'entry', width: 90 },
    { title: '目标', width: 180, render: (_, r) => r.cluster || r.host || <span style={{ color: 'var(--text-tertiary, #999)' }}>按事件识别</span> },
    { title: '限频', dataIndex: 'rate_per_min', width: 90, render: (v: number) => (v > 0 ? `${v}/分` : '不限') },
    { title: '更新时间', dataIndex: 'updated_at', width: 170, render: (v: string) => fmtDateTime(v, '—') },
    {
      title: '操作',
      width: 240,
      render: (_, r) => (
        <Space size={10}>
          <a onClick={() => openEdit(r)}>编辑</a>
          <a onClick={() => void openEvents(r)}>触发记录</a>
          <Popconfirm title="重置后旧密钥立即失效，确认？" onConfirm={() => void resetSecret(r)}>
            <a>重置密钥</a>
          </Popconfirm>
          <Popconfirm
            title="删除事件源？"
            description="触发留痕保留可溯源"
            onConfirm={() => void del(r.name)}
          >
            <a style={{ color: '#cf1322' }}>删除</a>
          </Popconfirm>
        </Space>
      ),
    },
  ];

  const del = async (name: string) => {
    try {
      await deleteWebhookSource(name);
      message.success('已删除');
      await load();
    } catch (e) {
      message.error(errMsg(e, '删除失败'));
    }
  };

  const eventColumns: ColumnsType<WebhookEvent> = [
    { title: '时间', dataIndex: 'created_at', width: 170, render: (v: string) => fmtDateTime(v, '—') },
    {
      title: '结果',
      dataIndex: 'status',
      width: 110,
      render: (v: string, r) =>
        v === 'accepted' ? <Tag color="green">已建会话</Tag> : <Tag color="red">{r.reason || 'rejected'}</Tag>,
    },
    {
      title: '会话',
      dataIndex: 'session_id',
      width: 200,
      render: (v: string) => (v ? <code style={{ fontSize: 12 }}>{v}</code> : '—'),
    },
    {
      title: '载荷',
      dataIndex: 'payload',
      ellipsis: true,
      render: (v: string) => (
        <Typography.Text style={{ fontSize: 12 }} ellipsis={{ tooltip: v }}>
          {v || '—'}
        </Typography.Text>
      ),
    },
  ];

  return (
    <div className="page">
      <Space style={{ marginBottom: 12 }}>
        <Button type="primary" onClick={openCreate}>
          新建事件源
        </Button>
        <span style={{ color: 'var(--text-tertiary, #999)', fontSize: 12 }}>
          外部系统 POST /api/v1/hooks/&lt;源名&gt; 触发诊断会话；鉴权 Bearer 密钥或 HMAC 签名
        </span>
      </Space>
      <Table size="small" rowKey="name" loading={loading} columns={columns} dataSource={items} pagination={false} />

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
        </Form>
      </Drawer>

      <Drawer
        title={`触发留痕：${events.source}`}
        width={760}
        open={events.open}
        onClose={() => setEvents({ open: false, source: '', rows: [] })}
      >
        <Table size="small" rowKey="id" columns={eventColumns} dataSource={events.rows} pagination={{ pageSize: 20 }} />
      </Drawer>
    </div>
  );
}
