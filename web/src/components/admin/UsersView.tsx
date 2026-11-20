// 用户管理页（批次二百七十一，admin-only；消费批267 SetRole + 批268 GDPR 双面）。
// 名册数据源 listUsers(true)（**含停用账号**——账号生命周期闭环：看得见才能恢复）；
// 角色变更守卫链在服务层（不可改自己/最后一个
// admin 不可降级），前端只做禁用态与确认框。导出=浏览器下载 bundle JSON；删除=
// 级联硬删+匿名化保留（豁免面 audit/approval 不删——Popconfirm 文案明示）。
import { Button, Dropdown, Input, Popconfirm, Space, Table, Tag, App as AntApp } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { DeleteOutlined, DownloadOutlined, MoreOutlined } from '@ant-design/icons';
import { useEffect, useState } from 'react';
import { errMsg } from '../../api/client';
import { eraseUserData, exportUserData, listUsers, setUserEnabled, setUserRole } from '../../api/auth';
import type { UserSummaryView } from '../../types/api';
import { useAuthStore } from '../../store/authStore';
import { UserAssetScopeDrawer } from './UserAssetScopeDrawer';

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
  // modal 用于「删除个人数据」的二次确认（收进「更多」菜单后 Popconfirm 不再包按钮）。
  const { message, modal } = AntApp.useApp();
  const me = useAuthStore((s) => s.identity);
  const [users, setUsers] = useState<UserSummaryView[]>([]);
  const [total, setTotal] = useState(0);
  const [keyword, setKeyword] = useState('');
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(50);
  const [loading, setLoading] = useState(false);
  const [busy, setBusy] = useState('');
  // 可用面天花板编辑器（批次六百二十六）：目标用户名非空=抽屉打开。
  const [scopeUser, setScopeUser] = useState<string | null>(null);

  // load 拉名册（**服务端分页 + 关键字过滤**，批次四百四十二：账号目录是企业级
  // 规模面——万级账号一次性全量返回在内存/传输/渲染三处都撑不住）。
  const load = async (kw = keyword, pg = page, ps = pageSize) => {
    setLoading(true);
    try {
      // include_disabled=true：管理台要看得见停用账号（否则无从恢复启用）。
      const res = await listUsers(true, kw, pg, ps);
      setUsers(res.users ?? []);
      setTotal(res.total ?? (res.users ?? []).length);
    } catch (e) {
      setUsers([]);
      setTotal(0);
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

  const doEnableToggle = async (username: string, enabled: boolean) => {
    setBusy(username);
    try {
      await setUserEnabled(username, enabled);
      message.success(
        enabled
          ? `${username} 已恢复启用（重新登录即可使用）`
          : `${username} 已停用（其存量登录态即刻失效，无需等待令牌过期）`,
      );
      await load();
    } catch (e) {
      message.error(errMsg(e, enabled ? '启用失败' : '停用失败'));
    } finally {
      setBusy('');
    }
  };

  const columns: ColumnsType<UserSummaryView> = [
    // 列宽契约（批次四百七十二）：主内容列必须有显式 width——否则 rc-table 切 fixed
    // 布局时它被分到 **0 宽**（实弹：用户名列宽 0，表头文字挤成竖排）。
    { title: '用户名', dataIndex: 'username', width: 200, ellipsis: true },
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
      // 批次四百三十八：停用态进名册（账号生命周期闭环——看不到被停用的账号就无从恢复）。
      title: '状态',
      dataIndex: 'disabled',
      width: 90,
      render: (disabled: boolean) =>
        disabled ? <Tag color="default">已停用</Tag> : <Tag color="green">正常</Tag>,
    },
    {
      title: '最近登录',
      dataIndex: 'last_login_at',
      width: 180,
      render: (v: string) => (
        <span style={{ color: 'var(--ant-color-text-tertiary, #999)', fontSize: 12 }}>
          {v ? new Date(v).toLocaleString() : '从未登录'}
        </span>
      ),
    },
    {
      title: '操作',
      // 操作列瘦身（批次四百七十二）：此前 400px 宽 + 4 个平铺按钮，把主内容列
      // （用户名）挤成 0 宽（实弹）。⇒ ① 收到 180px；② 次要操作（导出数据/删除）
      // 收进「更多」菜单——主操作（变更角色/停用）常驻，破坏性操作与主操作分离
      // （平铺时「删除」紧邻「停用」，误删风险面）。
      width: 180,
      render: (_, r) => {
        const isSelf = r.username === me;
        const busyThis = busy === r.username;
        return (
          <Space size={4}>
            <Dropdown
              disabled={isSelf || busyThis}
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
            {r.disabled ? (
              <Button
                size="small"
                loading={busyThis}
                disabled={isSelf}
                onClick={() => void doEnableToggle(r.username, true)}
              >
                恢复启用
              </Button>
            ) : (
              <Popconfirm
                title={`停用 ${r.username}？`}
                description="停用后该账号立即无法登录，其已签发的登录态即刻失效；可在名册中恢复启用。"
                okText="停用"
                okButtonProps={{ danger: true }}
                cancelText="取消"
                disabled={busyThis}
                onConfirm={() => void doEnableToggle(r.username, false)}
              >
                <Button size="small" danger disabled={isSelf || busyThis}>
                  停用
                </Button>
              </Popconfirm>
            )}
            <Dropdown
              trigger={['click']}
              menu={{
                items: [
                  {
                    key: 'scope',
                    label: '插件可用面…',
                  },
                  {
                    key: 'export',
                    label: '导出数据',
                    icon: <DownloadOutlined />,
                    disabled: busyThis,
                  },
                  {
                    key: 'erase',
                    label: '删除个人数据',
                    icon: <DeleteOutlined />,
                    danger: true,
                    disabled: busyThis,
                  },
                ],
                onClick: ({ key, domEvent }) => {
                  if (key === 'scope') {
                    setScopeUser(r.username);
                    return;
                  }
                  if (key === 'export') {
                    void doExport(r.username);
                    return;
                  }
                  // ⚠️ 删除是破坏性操作：收进菜单后 Popconfirm 不再包着按钮
                  //   ⇒ 必须在这里补回二次确认（否则单击即删）。
                  domEvent.stopPropagation();
                  modal.confirm({
                    title: `删除 ${r.username} 的全部个人数据？`,
                    content:
                      '会话/事件/反馈等级联硬删，账号匿名化保留；审计与审批决策记录依法留存不删。不可撤销。',
                    okText: '删除',
                    okButtonProps: { danger: true },
                    cancelText: '取消',
                    onOk: () => doErase(r.username),
                  });
                },
              }}
            >
              <Button size="small" icon={<MoreOutlined />} aria-label={`${r.username} 的更多操作`} />
            </Dropdown>
          </Space>
        );
      },
    },
  ];

  return (
    <div className="page">
      <Space style={{ marginBottom: 12 }} wrap>
        <Button onClick={() => void load()}>刷新</Button>
        <Input.Search
          allowClear
          placeholder="按用户名搜索"
          style={{ width: 240 }}
          defaultValue={keyword}
          onSearch={(v) => {
            const kw = v.trim();
            setKeyword(kw);
            setPage(1);
            void load(kw, 1, pageSize);
          }}
        />
        <span style={{ color: 'var(--ant-color-text-tertiary, #999)', fontSize: 12 }}>
          角色变更生效于目标用户下次登录；停用即刻使该账号的登录态失效，账号行仍留在名册中可恢复。
        </span>
      </Space>
      <UserAssetScopeDrawer username={scopeUser} onClose={() => setScopeUser(null)} />
      <Table
        size="small"
        rowKey="username"
        loading={loading}
        columns={columns}
        dataSource={users}
        // 列宽下限（批次四百七十二）：窄屏横向滚动，而不是把某列压成 0 宽。
        scroll={{ x: 830 }}
        pagination={{
          current: page,
          pageSize,
          total,
          showSizeChanger: true,
          pageSizeOptions: [20, 50, 100, 200],
          onChange: (pg, ps) => {
            setPage(pg);
            setPageSize(ps);
            void load(keyword, pg, ps);
          },
        }}
      />
    </div>
  );
}
