// 团队页（批次九十四 G2b admin 面；批次一百一十四团队长自治）：admin=全量名册管理
//（建团/改名/成员/删除）；非 admin=本队视图（myTeams→getTeam），团队长可改名/成员
// 增删/删空队（后端 requireTeamManager 裁决，前端按钮随角色显隐）。资源（会话/凭证）
// team 侧引用键=slug。
import { App as AntApp, Button, Card, Dropdown, Form, Input, Modal, Popconfirm, Select, Space, Table, Tag, Tooltip, Typography } from 'antd';
import { DownOutlined, SafetyCertificateOutlined, UserOutlined } from '@ant-design/icons';
import type { ColumnsType } from 'antd/es/table';
import { useState } from 'react';
import { errMsg } from '../../api/client';
import { addTeamMember, createTeam, deleteTeam, getTeam, listTeams, myTeams, removeTeamMember, setTeamMemberRole, transferOwnership, updateTeam } from '../../api/teams';
import { listUsers } from '../../api/auth';
import type { TeamView } from '../../api/teams';
import { useListResource } from '../../hooks/useListResource';
import { fmtDateTime } from '../../utils/datetime';
import { useAuthStore } from '../../store/authStore';
import { BianqueEmpty } from '../shared/BianqueEmpty';
import { TeamDetailDrawer } from './TeamDetailDrawer';

export function TeamsView() {
  const { message } = AntApp.useApp();
  const isAdmin = useAuthStore((s) => s.role) === 'admin';
  // 装载走 useListResource 单源（apiFn 闭包角色分支；hook 经 ref 恒取最新闭包，
  // 登录态/角色变化后的 refetch 自动换道）。2026-10-04 收敛。
  const { rows: items, loading, refetch: load } = useListResource<TeamView>(
    async () => {
      if (isAdmin) return (await listTeams()).items ?? [];
      // 本队视图：myTeams slugs → getTeam 逐个取详情（成员/团队长平铺）。
      const mine = await myTeams();
      const rows = await Promise.all((mine.slugs ?? []).map((slug) => getTeam(slug).catch(() => null)));
      return rows.filter((r): r is TeamView => r != null);
    },
    '团队列表加载失败',
  );
  const [createOpen, setCreateOpen] = useState(false);
  const [renameTarget, setRenameTarget] = useState<TeamView | null>(null);
  const [renameForm] = Form.useForm<{ name: string; instruction?: string }>();
  const [createForm] = Form.useForm<{ slug: string; name: string }>();
  const [memberTarget, setMemberTarget] = useState<TeamView | null>(null);
  const [memberForm] = Form.useForm<{ username: string; role: 'member' | 'admin' }>();
  const [userOptions, setUserOptions] = useState<{ label: string; value: string }[]>([]);
  const [transferTarget, setTransferTarget] = useState<TeamView | null>(null);
  const [transferForm] = Form.useForm<{ username: string }>();
  const [detailTarget, setDetailTarget] = useState<TeamView | null>(null);

  const onCreate = async () => {
    const v = await createForm.validateFields();
    try {
      const created = await createTeam(v.slug.trim(), v.name?.trim() ?? '');
      message.success('团队已创建');
      setCreateOpen(false);
      createForm.resetFields();
      await load();
      // 建团即开详情引导（批次二百四十八追加三）：拉人/写人设/挂资产的下一步一眼可见
      if (created) {
        setDetailTarget(created);
      }
    } catch (e) {
      message.error(errMsg(e, '创建失败'));
    }
  };

  const addMember = async (team: TeamView) => {
    setMemberTarget(team);
    memberForm.resetFields();
    // 用户名册候选（批次二百四十九，admin 面）：过滤已在队/团队长/创建者——重复加
    // 在选择器里就消失，不再靠提交后 409 学经验。非 admin 保守持用户名输入（不做
    // 用户枚举，隐私边界）。
    if (isAdmin) {
      await loadMemberOptions(team, '');
    }
  };

  // loadMemberOptions 成员候选（**服务端搜索**，批次四百四十二）。
  //
  // ⚠️ 名册端点现在**服务端分页**（万级账号全量返回撑不住）⇒ 选择器的搜索必须是
  // **服务端**的：客户端过滤只能看已加载的一页 ⇒ 用户搜不在本页的账号就搜不到。
  // ⇒ Select 关掉客户端过滤（filterOption=false），改由 onSearch 回服务端查。
  const loadMemberOptions = async (team: TeamView, keyword: string) => {
    try {
      const u = await listUsers(false, keyword, 0, 200);
      const taken = new Set([...(team.members ?? []), ...(team.owners ?? []), team.created_by]);
      setUserOptions(
        (u.users ?? [])
          .filter((x) => !taken.has(x.username))
          .map((x) => ({ label: `${x.username}（${x.role === 'admin' ? '管理员' : '成员'}）`, value: x.username })),
      );
    } catch {
      setUserOptions([]);
    }
  };

  const submitMember = async () => {
    if (!memberTarget) return;
    const v = await memberForm.validateFields();
    try {
      await addTeamMember(memberTarget.slug, v.username.trim(), v.role ?? 'member');
      message.success(v.role === 'admin' ? `已添加 ${v.username.trim()}（团队管理员）` : '成员已添加');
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

  const submitRename = async () => {
    if (!renameTarget) return;
    const v = await renameForm.validateFields();
    try {
      await updateTeam(renameTarget.slug, v.name.trim(), v.instruction ?? '');
      message.success('已保存团队设置');
      setRenameTarget(null);
      await load();
    } catch (e) {
      message.error(errMsg(e, '改名失败'));
    }
  };

  const submitTransfer = async () => {
    if (!transferTarget) return;
    const v = await transferForm.validateFields();
    try {
      await transferOwnership(transferTarget.slug, v.username.trim());
      message.success(`所有权已转让给 ${v.username.trim()}`);
      setTransferTarget(null);
      await load();
    } catch (e) {
      message.error(errMsg(e, '转让失败'));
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
    {
      title: '名称',
      dataIndex: 'name',
      width: 220,
      render: (v: string, row) => (
        <div>
          <div>{v || row.slug}</div>
          {row.instruction && (
            <Typography.Text type="secondary" style={{ fontSize: 11 }} ellipsis={{ tooltip: row.instruction }}>
              人设：{row.instruction}
            </Typography.Text>
          )}
        </div>
      ),
    },
    {
      // 列宽契约（批次四百七十二）：成员列是本表的**主内容列之一**，无 width ⇒
      // 窄容器里被压到 29px（实弹：表头「成员」竖排两字）。
      title: '成员',
      dataIndex: 'members',
      width: 260,
      render: (members: string[], row) => {
        const owners = new Set(row.owners ?? [row.created_by]);
        // 逐人角色（批次二百四十五角色细化）：member_rows 单源，缺省 member；
        // ★=团队长（金）◆=团队管理员（蓝，可管本队成员）。角色变更入口=全局 admin
        // 或本队团队长（后端 requireTeamManager 同档），owner 行不出现。
        const roles = new Map((row.member_rows ?? []).map((r) => [r.username, r.role]));
        const me = useAuthStore.getState().identity;
        const myRole = me ? (owners.has(me) ? 'owner' : roles.get(me) ?? '') : '';
        // 成员管理面（批次二百四十七对齐后端守卫）：owner/团队 admin/全局 admin；
        // 角色变更仍 owner 档（requireTeamManager 同口径）。
        const canManageMembers = isAdmin || myRole === 'owner' || myRole === 'admin';
        const canChangeRole = isAdmin || myRole === 'owner';
        const roleOf = (m: string) => (owners.has(m) ? 'owner' : roles.get(m) ?? 'member');
        // 展示面=owner ∪ 成员行并集（批次二百四十八）：建团者不入成员表，纯成员行渲染
        // 让「我自己建的队连我都不在」被读成空洞页。
        const visible = [...new Set([...owners, ...(members ?? [])])];
        return (
          <Space wrap size={4}>
            {visible.map((m) => {
              const role = roleOf(m);
              const tag = (
                <Tag key={m} closable={canManageMembers && !owners.has(m)} onClose={() => void removeMember(row, m)}
                  color={role === 'owner' ? 'gold' : role === 'admin' ? 'blue' : undefined}
                  style={role !== 'member' ? undefined : undefined}
                >
                  {role === 'owner' ? `★ ${m}` : role === 'admin' ? `◆ ${m}` : m}
                </Tag>
              );
              if (!canChangeRole || role === 'owner') return tag;
              return (
                <Dropdown key={m} trigger={['click']} menu={{
                  items: [
                    role === 'admin'
                      ? { key: 'member', icon: <UserOutlined />, label: '设为普通成员' }
                      : { key: 'admin', icon: <SafetyCertificateOutlined />, label: '设为团队管理员' },
                  ],
                  onClick: ({ key }) => {
                    void setTeamMemberRole(row.slug, m, key as 'admin' | 'member')
                      .then(() => { message.success(`已更新 ${m} 的角色`); void load(); })
                      .catch((e) => message.error(errMsg(e, '角色变更失败')));
                  },
                }}>
                  <a onClick={(e) => e.preventDefault()} style={{ display: 'inline-flex', alignItems: 'center', gap: 2 }}>
                    {tag}
                    <DownOutlined style={{ fontSize: 9, color: 'var(--text-secondary)' }} />
                  </a>
                </Dropdown>
              );
            })}
            {canManageMembers && (
              <Button size="small" type="dashed" onClick={() => void addMember(row)}>
                + 成员
              </Button>
            )}
          </Space>
        );
      },
    },
    { title: '创建者', dataIndex: 'created_by', width: 120 },
    { title: '创建时间', dataIndex: 'created_at', width: 160, render: (t: string) => fmtDateTime(t) },
    {
      title: '操作',
      width: 140,
      render: (_, row) => (
        <Space size={4}>
          <Button size="small" type="link" style={{ padding: 0 }} onClick={() => setDetailTarget(row)}>
            详情
          </Button>
          <Button
            size="small"
            onClick={() => {
              setRenameTarget(row);
              renameForm.setFieldsValue({ name: row.name, instruction: row.instruction ?? '' });
            }}
          >
            设置
          </Button>
          <Tooltip title="所有权转让：新主人须既有成员；原团队长降为成员">
            <Button size="small" onClick={() => {
              setTransferTarget(row);
              transferForm.resetFields();
            }}>
              转让
            </Button>
          </Tooltip>
          <Popconfirm
            title="删除团队？"
            description="有成员或在用资源会被拒绝"
            onConfirm={() => void del(row)}
          >
            <Button size="small" danger>
              删除
            </Button>
          </Popconfirm>
        </Space>
      ),
    },
  ];

  return (
    <div className="page">
      <Space style={{ marginBottom: 12 }}>
        {/* 建团登录即可（后端批次一百一十四 requireLogin）——按钮此前错挂 isAdmin 门，
            非 admin 无队时整页空表无任何入口（用户实报「看不到团队」根因，批次二百四十八） */}
        <Button type="primary" onClick={() => setCreateOpen(true)}>
          新建团队
        </Button>
        <Button onClick={() => void load()}>刷新</Button>
        {!isAdmin && (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            本队视图：★ 团队长 · ◆ 团队管理员
          </Typography.Text>
        )}
      </Space>
      {!isAdmin && items.length === 0 && !loading ? (
        <Card>
          <div style={{ textAlign: 'center', padding: '28px 0' }}>
            <BianqueEmpty />
            <Typography.Paragraph type="secondary" style={{ maxWidth: 460, margin: '12px auto 16px' }}>
              你还没有加入任何团队。创建一个，把会话（挂团共享只读）、凭证与知识库（团队档）、
              自动化与告警入口（挂团产出落团）、用量报表（团队切片）挂进来，与队友联动。
            </Typography.Paragraph>
            <Button type="primary" onClick={() => setCreateOpen(true)}>
              创建第一个团队
            </Button>
          </div>
        </Card>
      ) : (
        <Table<TeamView>
          rowKey="slug"
          columns={columns}
          dataSource={items}
          loading={loading}
          pagination={false}
          size="small"
          // 列宽下限（批次四百七十二）：窄屏横向滚动，而不是把某列压成 0 宽。
          scroll={{ x: 900 }}
        />
      )}
      <TeamDetailDrawer team={detailTarget} open={detailTarget != null} onClose={() => setDetailTarget(null)} />
      <Modal
        title="新建团队"
        open={createOpen}
        onOk={() => void onCreate()}
        onCancel={() => setCreateOpen(false)}
        destroyOnClose
      >
        <Form form={createForm} layout="vertical">
          <Typography.Paragraph type="secondary" style={{ fontSize: 12, marginTop: -4 }}>
            建团后你是团队长：在成员列拉人，会话/凭证/知识库/自动化均可挂到本队与队友共享（点列表「详情」看联动面）。
          </Typography.Paragraph>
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
        title={`转让所有权（${transferTarget?.slug ?? ''}）`}
        open={transferTarget != null}
        onOk={() => void submitTransfer()}
        onCancel={() => setTransferTarget(null)}
        destroyOnClose
      >
        <Form form={transferForm} layout="vertical">
          <Form.Item name="username" rules={[{ required: true, message: '请输入新主人账号' }]} extra="新主人须为既有成员；原团队长降为成员（可见性连续）">
            <Input placeholder="新主人账号名" />
          </Form.Item>
        </Form>
      </Modal>
      <Modal
        title={`团队设置（${renameTarget?.slug ?? ''}）`}
        open={renameTarget != null}
        onOk={() => void submitRename()}
        onCancel={() => setRenameTarget(null)}
        destroyOnClose
      >
        <Form form={renameForm} layout="vertical">
          <Form.Item name="name" label="名称" rules={[{ required: true, message: '请输入名称' }]}>
            <Input placeholder="团队名称" />
          </Form.Item>
          <Form.Item
            name="instruction"
            label="团队人设"
            tooltip="注入本队每个会话的每个 LLM 环节（会话级「灵魂设定」可覆盖）；改动全队即时生效"
          >
            <Input.TextArea
              rows={4}
              maxLength={2000}
              showCount
              placeholder="例：本队负责华东区 K8s 集群；答复面向 SRE 值班同学；产线操作必须先给回滚方案。"
            />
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
            label="账号"
            rules={[{ required: true, message: '请选择或输入账号名' }]}
            extra={isAdmin ? '候选=全平台账号（已在本队的自动过滤）' : '须为既有账号；团队成员管理不可枚举用户，向管理员确认账号名'}
          >
            {isAdmin ? (
              <Select
                showSearch
                placeholder="搜索并选择账号"
                options={userOptions}
                filterOption={false}
                onSearch={(kw) => {
                  if (memberTarget) void loadMemberOptions(memberTarget, kw.trim());
                }}
                notFoundContent="无候选账号（都已在队或平台无其他账号）"
              />
            ) : (
              <Input placeholder="账号名（须为既有账号）" />
            )}
          </Form.Item>
          <Form.Item
            name="role"
            label="角色"
            initialValue="member"
            tooltip="团队管理员：可管理本队成员；角色后续可随时改。提拔管理员需团队长或平台管理员"
          >
            <Select
              options={[
                { value: 'member', label: '普通成员' },
                ...(isAdmin || (memberTarget && (memberTarget.owners ?? []).includes(useAuthStore.getState().identity))
                  ? [{ value: 'admin', label: '团队管理员' }]
                  : []),
              ]}
            />
          </Form.Item>
        </Form>
      </Modal>
    </div>
  );
}
