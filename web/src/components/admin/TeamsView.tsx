// 团队管理页（admin-only，批次九十四 G2b）：建团队/改名/成员增删/删除（非空拒删由
// 后端裁决）。数据面 /api/v1/teams；资源（会话/凭证）team 侧引用键=slug。
import { App as AntApp, Button, Form, Input, Modal, Popconfirm, Space, Table, Tag } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useState } from 'react';
import { errMsg } from '../../api/client';
import { addTeamMember, createTeam, deleteTeam, listTeams, removeTeamMember } from '../../api/teams';
import type { TeamView } from '../../api/teams';
import { fmtDateTime } from '../../utils/datetime';

export function TeamsView() {
  const { message } = AntApp.useApp();
  const [items, setItems] = useState<TeamView[]>([]);
  const [loading, setLoading] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [createForm] = Form.useForm<{ slug: string; name: string }>();
  const [memberTarget, setMemberTarget] = useState<TeamView | null>(null);
  const [memberForm] = Form.useForm<{ username: string }>();

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await listTeams();
      setItems(res.items ?? []);
    } catch (e) {
      message.error(errMsg(e, '团队列表加载失败'));
    } finally {
      setLoading(false);
    }
  }, [message]);

  useEffect(() => {
    void load();
  }, [load]);

  const onCreate = async () => {
    const v = await createForm.validateFields();
    try {
      await createTeam(v.slug.trim(), v.name?.trim() ?? '');
      message.success('团队已创建');
      setCreateOpen(false);
      createForm.resetFields();
      await load();
    } catch (e) {
      message.error(errMsg(e, '创建失败'));
    }
  };

  const addMember = async (team: TeamView) => {
    setMemberTarget(team);
    memberForm.resetFields();
  };

  const submitMember = async () => {
    if (!memberTarget) return;
    const v = await memberForm.validateFields();
    try {
      await addTeamMember(memberTarget.slug, v.username.trim());
      message.success('成员已添加');
      setMemberTarget(null);
      await load();
    } catch (e) {
      message.error(errMsg(e, '添加失败'));
    }
  };

  const removeMember = async (team: TeamView, username: string) => {
    try {
      await removeTeamMember(team.slug, username);
      message.success('已移除');
      await load();
    } catch (e) {
      message.error(errMsg(e, '移除失败'));
    }
  };

  const del = async (team: TeamView) => {
    try {
      await deleteTeam(team.slug);
      message.success('已删除');
      await load();
    } catch (e) {
      message.error(errMsg(e, '删除失败'));
    }
  };

  const columns: ColumnsType<TeamView> = [
    { title: 'slug', dataIndex: 'slug', width: 160, render: (s: string) => <code>{s}</code> },
    { title: '名称', dataIndex: 'name', width: 160 },
    {
      title: '成员',
      dataIndex: 'members',
      render: (members: string[], row) => (
        <Space wrap size={4}>
          {(members ?? []).map((m) => (
            <Tag key={m} closable onClose={() => void removeMember(row, m)}>
              {m}
            </Tag>
          ))}
          <Button size="small" type="dashed" onClick={() => void addMember(row)}>
            + 成员
          </Button>
        </Space>
      ),
    },
    { title: '创建者', dataIndex: 'created_by', width: 120 },
    { title: '创建时间', dataIndex: 'created_at', width: 160, render: (t: string) => fmtDateTime(t) },
    {
      title: '操作',
      width: 100,
      render: (_, row) => (
        <Popconfirm
          title="删除团队？"
          description="有成员或在用资源会被拒绝"
          onConfirm={() => void del(row)}
        >
          <Button size="small" danger>
            删除
          </Button>
        </Popconfirm>
      ),
    },
  ];

  return (
    <div className="page">
      <Space style={{ marginBottom: 12 }}>
        <Button type="primary" onClick={() => setCreateOpen(true)}>
          新建团队
        </Button>
        <Button onClick={() => void load()}>刷新</Button>
      </Space>
      <Table<TeamView>
        rowKey="slug"
        columns={columns}
        dataSource={items}
        loading={loading}
        pagination={false}
        size="small"
      />
      <Modal
        title="新建团队"
        open={createOpen}
        onOk={() => void onCreate()}
        onCancel={() => setCreateOpen(false)}
        destroyOnClose
      >
        <Form form={createForm} layout="vertical">
          <Form.Item
            name="slug"
            rules={[
              { required: true, message: '请输入 slug' },
              { pattern: /^[a-z0-9][a-z0-9-]{1,31}$/, message: '小写字母数字连字符，2-32 位' },
            ]}
          >
            <Input placeholder="slug（资源引用键，创建后不可改）" />
          </Form.Item>
          <Form.Item name="name">
            <Input placeholder="名称（空=slug）" />
          </Form.Item>
        </Form>
      </Modal>
      <Modal
        title={`添加成员（${memberTarget?.slug ?? ''}）`}
        open={memberTarget != null}
        onOk={() => void submitMember()}
        onCancel={() => setMemberTarget(null)}
        destroyOnClose
      >
        <Form form={memberForm} layout="vertical">
          <Form.Item
            name="username"
            rules={[{ required: true, message: '请输入账号名' }]}
          >
            <Input placeholder="账号名（须为既有账号）" />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
