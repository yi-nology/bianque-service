// 邀请码管理页（admin-only）：生成一次性注册码 / 列表 / 作废。数据面 /api/v1/invites。
import { App as AntApp, Button, Popconfirm, Space, Table, Tag } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { errMsg } from '../../api/client';
import { createInvite, listInvites, revokeInvite } from '../../api/auth';
import type { InviteCodeView } from '../../api/auth';
import { useListResource } from '../../hooks/useListResource';
import { fmtDateTime } from '../../utils/datetime';

export function InvitesView() {
  const { message, modal } = AntApp.useApp();
  // 装载走 useListResource 单源（2026-10-04 收敛：401 静默口径随 hook 对齐）。
  const { rows: items, loading, refetch: load } = useListResource<InviteCodeView>(
    async () => (await listInvites()).items ?? [],
    '邀请码列表加载失败',
  );

  const gen = async () => {
    try {
      const inv = await createInvite();
      await load();
      modal.success({
        title: '邀请码已生成',
        content: <code style={{ fontSize: 16, userSelect: 'all' }}>{inv.code}</code>,
        okText: '已复制备用',
      });
    } catch (e) {
      message.error(errMsg(e, '生成失败'));
    }
  };

  const revoke = async (code: string) => {
    try {
      await revokeInvite(code);
      message.success('已作废');
      await load();
    } catch (e) {
      message.error(errMsg(e, '作废失败'));
    }
  };

  const columns: ColumnsType<InviteCodeView> = [
    {
      // 列宽契约（批次四百七十二）：邀请码是本表的**主内容列**（长字符串），
      // 无 width ⇒ 窄容器里被压到 29px（实弹：表头竖排）。
      title: '邀请码',
      dataIndex: 'code',
      width: 240,
      ellipsis: true,
      render: (v: string) => <code style={{ userSelect: 'all' }}>{v}</code>,
    },
    { title: '创建者', dataIndex: 'created_by', width: 120 },
    {
      title: '状态',
      width: 110,
      render: (_, r) =>
        r.revoked_at ? <Tag color="default">已作废</Tag> : r.used_by ? <Tag color="blue">已用·{r.used_by}</Tag> : <Tag color="green">可使用</Tag>,
    },
    { title: '使用时间', dataIndex: 'used_at', width: 180, render: (v: string) => fmtDateTime(v, '—') },
    { title: '创建时间', dataIndex: 'created_at', width: 180, render: (v: string) => fmtDateTime(v, '—') },
    {
      title: '操作',
      width: 90,
      render: (_, r) =>
        !r.used_by && !r.revoked_at ? (
          <Popconfirm title="作废后不可恢复，确认？" onConfirm={() => void revoke(r.code)}>
            <a>作废</a>
          </Popconfirm>
        ) : null,
    },
  ];

  return (
    <div className="page">
      <Space style={{ marginBottom: 12 }}>
        <Button type="primary" onClick={() => void gen()}>
          生成邀请码
        </Button>
        <span style={{ color: 'var(--text-tertiary, #999)', fontSize: 12 }}>一个码注册一位用户；注册即不受匿名限额约束</span>
      </Space>
      <Table
        size="small"
        rowKey="code"
        loading={loading}
        columns={columns}
        dataSource={items}
        pagination={false}
        // 列宽下限（批次四百七十二）：窄屏横向滚动，而不是把某列压成 0 宽。
        scroll={{ x: 920 }}
      />
    </div>
  );
}
