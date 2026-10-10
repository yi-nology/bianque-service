// 用户管理页（批次二百七十一，admin-only；消费批267 SetRole + 批268 GDPR 双面）。
// 名册数据源 listUsers（停用账号不回）；角色变更守卫链在服务层（不可改自己/最后一个
// admin 不可降级），前端只做禁用态与确认框。导出=浏览器下载 bundle JSON；删除=
// 级联硬删+匿名化保留（豁免面 audit/approval 不删——Popconfirm 文案明示）。
import { Button, Dropdown, Popconfirm, Space, Table, Tag, App as AntApp } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useEffect, useState } from 'react';
import { errMsg } from '../../api/client';
import { eraseUserData, exportUserData, listUsers, setUserRole } from '../../api/auth';
import type { UserSummaryView } from '../../types/api';
import { useAuthStore } from '../../store/authStore';

const ROLE_META: Record<string, { label: string; color: string }> = {
  admin: { label: '管理员', color: 'red' },
  user: { label: '用户', color: 'blue' },
  viewer: { label: '只读', color: 'green' },
};

// downloadBundle 导出 bundle 落盘（overview.ts downloadCSV 同款 Blob 通道；JSON 无 BOM）。
function downloadBundle(username: string, bundle: string) {
  const blob = new Blob([bundle], { type: 'application/json;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = `bianque-userdata-${username}-${new Date().toISOString().slice(0, 10)}.json`;
  a.click();
  URL.revokeObjectURL(url);
}

export function UsersView() {
  const { message } = AntApp.useApp();
  const me = useAuthStore((s) => s.identity);
  const [users, setUsers] = useState<UserSummaryView[]>([]);
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState('');

  const load = async () => {
    setLoading(true);
    try {
      const res = await listUsers();
      setUsers(res.users ?? []);
    } catch (e) {
      setUsers([]);
      message.error(errMsg(e, '用户名册加载失败'));
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const changeRole = async (username: string, role: string) => {
    setBusy(username);
    try {
      await setUserRole(username, role);
      message.success(`${username} 角色已变更为 ${ROLE_META[role]?.label ?? role}（其下次登录生效）`);
      await load();
    } catch (e) {
      message.error(errMsg(e, '角色变更失败'));
    } finally {
      setBusy('');
    }
  };

  const doExport = async (username: string) => {
    setBusy(username);
    try {
      const res = await exportUserData(username);
      downloadBundle(username, res.bundle ?? '{}');
      message.success(`${username} 数据导出已下载（操作已入审计链）`);
    } catch (e) {
      message.error(errMsg(e, '导出失败'));
    } finally {
      setBusy('');
    }
  };

  const doErase = async (username: string) => {
    setBusy(username);
    try {
      const res = await eraseUserData(username);
      message.success(`已删除 ${username}（${res.total_rows} 行；账号匿名化为 ${res.anonymized_as}，审计留痕保留）`);
      await load();
    } catch (e) {
      message.error(errMsg(e, '删除失败'));
    } finally {
      setBusy('');
    }
  };

  const columns: ColumnsType<UserSummaryView> = [
    { title: '用户名', dataIndex: 'username', ellipsis: true },
    {
      title: '全局角色',
      dataIndex: 'role',
      width: 120,
      render: (v: string) => {
        const m = ROLE_META[v] ?? { label: v, color: 'default' };
        return <Tag color={m.color}>{m.label}</Tag>;
      },
    },
    {
      title: '操作',
      width: 320,
      render: (_, r) => {
        const isSelf = r.username === me;
        return (
          <Space>
            <Dropdown
              disabled={isSelf || busy === r.username}
              menu={{
                items: ['admin', 'user', 'viewer']
                  .filter((role) => role !== r.role)
                  .map((role) => ({ key: role, label: `设为${ROLE_META[role].label}` })),
                onClick: ({ key }) => void changeRole(r.username, key),
              }}
            >
              <Button size="small" disabled={isSelf}>
                {isSelf ? '角色（本人不可改）' : '变更角色'}
              </Button>
            </Dropdown>
            <Button size="small" loading={busy === r.username} onClick={() => void doExport(r.username)}>
              导出数据
            </Button>
            <Popconfirm
              title={`删除 ${r.username} 的全部个人数据？`}
              description="会话/事件/反馈等级联硬删，账号匿名化保留；审计与审批决策记录依法留存不删。不可撤销。"
              okText="删除"
              okButtonProps={{ danger: true }}
              cancelText="取消"
              disabled={busy === r.username}
              onConfirm={() => void doErase(r.username)}
            >
              <Button size="small" danger disabled={busy === r.username}>
                删除
              </Button>
            </Popconfirm>
          </Space>
        );
      },
    },
  ];

  return (
    <div className="page">
      <Space style={{ marginBottom: 12 }}>
        <Button onClick={() => void load()}>刷新</Button>
        <span style={{ color: 'var(--ant-color-text-tertiary, #999)', fontSize: 12 }}>
          角色变更生效于目标用户下次登录；停用账号不在名册。
        </span>
      </Space>
      <Table size="small" rowKey="username" loading={loading} columns={columns} dataSource={users} pagination={{ pageSize: 50, showSizeChanger: false }} />
    </div>
  );
}
