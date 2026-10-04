// 工单取单源管理页（批次一百一十七补页；端点批次一百零二起）：Jira 源 CRUD/启停。
// 写面守卫同入口平面（admin 全局/成员本队——后端裁决，前端团队字段随角色显隐）。
// 产出会话随源落团；链路行（issue↔会话）留痕可在会话页按 slug 追溯。
import { App as AntApp, Button, Card, Form, Input, InputNumber, Modal, Select, Space, Switch, Table, Tag, Tooltip, Typography } from 'antd';
import { PlusOutlined } from '@ant-design/icons';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useState } from 'react';
import { errMsg } from '../../api/client';
import {
  createTicketSource, deleteTicketSource, listTicketSources,
  setTicketSourceEnabled, updateTicketSource,
  type TicketSource,
} from '../../api/tickets';
import { listCredentials } from '../../api/credentials';
import { listTeams, myTeams } from '../../api/teams';
import { useAuthStore } from '../../store/authStore';
import { fmtDateTime } from '../../utils/datetime';
import { BianqueEmpty } from '../shared/BianqueEmpty';

const ENTRY_OPTIONS = [
  { value: 'query', label: 'query · 快速咨询' },
  { value: 'incident', label: 'incident · 故障诊断' },
];

interface SourceForm {
  slug: string;
  credential_ref?: string;
  jql?: string;
  entry: string;
  project?: string;
  poll_interval_sec?: number;
  enabled: boolean;
  team_id?: string;
}

export function TicketsView() {
  const { message, modal } = AntApp.useApp();
  const isAdmin = useAuthStore((s) => s.role) === 'admin';
  const [items, setItems] = useState<TicketSource[]>([]);
  const [loading, setLoading] = useState(false);
  const [credOptions, setCredOptions] = useState<{ label: string; value: string }[]>([]);
  const [teamOptions, setTeamOptions] = useState<{ label: string; value: string }[]>([]);
  const [formOpen, setFormOpen] = useState(false);
  const [editing, setEditing] = useState<TicketSource | null>(null);
  const [form] = Form.useForm<SourceForm>();

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await listTicketSources();
      setItems(res.items ?? []);
    } catch (e) {
      message.error(errMsg(e, '取单源列表加载失败'));
    } finally {
      setLoading(false);
    }
  }, [message]);

  useEffect(() => {
    void load();
  }, [load]);

  const openForm = (s?: TicketSource) => {
    setEditing(s ?? null);
    setFormOpen(true);
    form.setFieldsValue({
      slug: s?.slug ?? '',
      credential_ref: s?.credential_ref ?? undefined,
      jql: s?.jql ?? '',
      entry: s?.entry || 'query',
      project: s?.project ?? '',
      poll_interval_sec: s?.poll_interval_sec ?? 300,
      enabled: s ? s.enabled : true,
      team_id: s?.team_id ?? undefined,
    });
    void listCredentials()
      .then((r) => setCredOptions((r.credentials ?? []).filter((c) => c.type === 'jira' && c.enabled).map((c) => ({ label: c.name, value: c.name }))))
      .catch(() => setCredOptions([]));
    if (isAdmin) {
      void listTeams()
        .then((r) => setTeamOptions((r.items ?? []).map((t) => ({ label: t.name ? `${t.name}（${t.slug}）` : t.slug, value: t.slug }))))
        .catch(() => setTeamOptions([]));
    } else {
      void myTeams()
        .then((r) => setTeamOptions((r.slugs ?? []).map((slug) => ({ label: slug, value: slug }))))
        .catch(() => setTeamOptions([]));
    }
  };

  const submit = async () => {
    const v = await form.validateFields();
    const input = {
      slug: v.slug.trim(),
      credential_ref: v.credential_ref ?? '',
      jql: v.jql?.trim() || '',
      entry: v.entry || 'query',
      project: v.project?.trim() || '',
      poll_interval_sec: v.poll_interval_sec ?? 300,
      enabled: v.enabled ?? true,
      team_id: v.team_id || undefined,
    };
    try {
      if (editing) {
        await updateTicketSource(editing.slug, input);
        message.success('取单源已更新');
      } else {
        await createTicketSource(input);
        message.success('取单源已创建（轮询按间隔自动取单建会话）');
      }
      setFormOpen(false);
      await load();
    } catch (e) {
      message.error(errMsg(e, editing ? '更新失败' : '创建失败'));
    }
  };

  const toggle = async (s: TicketSource, next: boolean) => {
    try {
      await setTicketSourceEnabled(s.slug, next);
      message.success(next ? '已启用' : '已停用（退出取单轮询）');
      await load();
    } catch (e) {
      message.error(errMsg(e, '启停失败'));
    }
  };

  const del = (s: TicketSource) => {
    modal.confirm({
      title: `删除取单源 ${s.slug}？`,
      content: '链路行保留——工单↔会话历史可追溯。',
      okText: '删除',
      okButtonProps: { danger: true },
      onOk: async () => {
        try {
          await deleteTicketSource(s.slug);
          message.success('已删除');
          await load();
        } catch (e) {
          message.error(errMsg(e, '删除失败'));
        }
      },
    });
  };

  const columns: ColumnsType<TicketSource> = [
    {
      title: '源',
      dataIndex: 'slug',
      render: (v: string, r) => (
        <Space size={6}>
          <Switch size="small" checked={r.enabled} onChange={(next) => void toggle(r, next)} />
          <code>{v}</code>
          {r.team_id ? (
            <Tooltip title="团队源：本队成员可管理，取单产出的会话归属该团队">
              <Tag color="geekblue" style={{ marginRight: 0 }}>团队 {r.team_id}</Tag>
            </Tooltip>
          ) : (
            <Tag style={{ marginRight: 0 }}>全局</Tag>
          )}
        </Space>
      ),
    },
    { title: '凭证', dataIndex: 'credential_ref', width: 150, render: (v: string) => <code style={{ fontSize: 12 }}>{v}</code> },
    { title: 'JQL', dataIndex: 'jql', ellipsis: true, render: (v: string) => v || <Typography.Text type="secondary">内置 created 水位</Typography.Text> },
    { title: '入口', dataIndex: 'entry', width: 90, render: (v: string) => v || 'query' },
    { title: '间隔', dataIndex: 'poll_interval_sec', width: 80, render: (v: number) => `${v}s` },
    { title: '最近轮询', dataIndex: 'last_poll_at', width: 150, render: (v: string) => fmtDateTime(v, '—') },
    {
      title: '操作',
      width: 130,
      render: (_, r) => (
        <Space size={4}>
          <Button size="small" onClick={() => openForm(r)}>编辑</Button>
          <Button size="small" danger onClick={() => del(r)}>删除</Button>
        </Space>
      ),
    },
  ];

  return (
    <div className="page">
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start', marginBottom: 12 }}>
        <div>
          <Typography.Title level={3} style={{ margin: 0 }}>工单取单源</Typography.Title>
          <Typography.Text type="secondary">
            定时按 JQL 搜 Jira 新工单 → 自动建诊断会话 → 结论评论回写（批次一百零二 G8 闭环）
          </Typography.Text>
        </div>
        <Space size={8}>
          <Button icon={<PlusOutlined />} onClick={() => openForm()}>新建取单源</Button>
        </Space>
      </div>
      <Card size="small">
        <Table<TicketSource>
          rowKey="slug"
          columns={columns}
          dataSource={items}
          loading={loading}
          pagination={false}
          size="small"
          locale={{
            emptyText: (
              <div style={{ display: 'grid', placeItems: 'center', padding: '20px 0' }}>
                <BianqueEmpty />
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  暂无取单源——先到「凭证」页创建 type=jira 实例（base_url/username/api_token）
                </Typography.Text>
              </div>
            ),
          }}
        />
      </Card>

      <Modal
        title={editing ? `编辑取单源 ${editing.slug}` : '新建取单源'}
        open={formOpen}
        onOk={() => void submit()}
        onCancel={() => setFormOpen(false)}
        width={560}
        destroyOnClose
      >
        <Form form={form} layout="vertical">
          <Form.Item
            name="slug"
            label="源 ID（slug，创建后不可改）"
            rules={[{ required: true, message: 'slug 必填' }, { pattern: /^[A-Za-z0-9][A-Za-z0-9._-]{1,63}$/, message: '2-64 位字母数字._-' }]}
            extra={editing ? '建后不可改' : '唯一标识（如 ops-jira）'}
          >
            <Input disabled={Boolean(editing)} placeholder="ops-jira" />
          </Form.Item>
          <Form.Item name="credential_ref" label="Jira 凭证" rules={[{ required: true, message: '请选择 jira 凭证实例' }]}
            extra={credOptions.length === 0 ? '暂无可用凭证：先到「凭证」页创建 type=jira 实例' : '密钥密封存储，本页只选引用'}>
            <Select placeholder="选择 type=jira 的凭证实例" options={credOptions} />
          </Form.Item>
          <Form.Item name="team_id" label="所属团队" rules={isAdmin ? [] : [{ required: true, message: '成员建源须挂本队' }]}
            extra={isAdmin ? '留空=全局源（仅管理员可管）；挂团队后成员可管理本队源，取单产出的会话归属该团队' : '成员建源须挂本队：取单产出的会话归属该团队'}>
            <Select allowClear={isAdmin} placeholder={isAdmin ? '留空=全局源' : '选择本队（必选）'} options={teamOptions} />
          </Form.Item>
          <Form.Item name="jql" label="JQL 叠加过滤（可选）" extra="叠加在 created 水位之上（如 project=OPS AND type=Bug）；空=仅按 created 水位取新单">
            <Input placeholder="project=OPS AND type=Bug" />
          </Form.Item>
          <Space size={12} wrap>
            <Form.Item name="entry" label="入口" style={{ width: 200 }}>
              <Select options={ENTRY_OPTIONS} />
            </Form.Item>
            <Form.Item name="poll_interval_sec" label="轮询间隔（秒）" style={{ width: 150 }}>
              <InputNumber min={30} step={30} />
            </Form.Item>
            <Form.Item name="project" label="自动开单项目键（可选）">
              <Input placeholder="OPS" style={{ width: 120 }} />
            </Form.Item>
          </Space>
          <Form.Item name="enabled" label="创建后立即启用" valuePropName="checked">
            <Switch />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
