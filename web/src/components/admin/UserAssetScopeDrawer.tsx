// 用户可用面天花板编辑器（批次六百二十六）：管理员按用户勾掉不允许的包/专家/MCP/技能。
//
// 只写 admin 层（黑名单）；用户的 self 层由用户自己在「我的插件」里收窄——两层互不
// 覆盖，有效可用 = 全局 ∧ 非 admin ∧ 非 self。开关不可操作的项：基座锁定/全局停用。
import { Alert, App as AntApp, Drawer, Empty, Space, Spin, Switch, Table, Tabs, Tag, Tooltip, Typography } from 'antd';
import { useEffect, useState } from 'react';
import type { AssetScopeItemView, AssetSurfaceView } from '../../types/api';
import * as api from '../../api/assetScope';
import { applyToggle, buildScopeSets } from '../../store/assetScopeStore';
import type { AssetScopeKind } from '../../store/assetScopeStore';

const KIND_LABEL: Record<AssetScopeKind, string> = {
  packs: '包',
  experts: '专家',
  mcps: 'MCP',
  skills: '技能',
};

const KINDS: readonly AssetScopeKind[] = ['packs', 'experts', 'mcps', 'skills'];

// adminBlocked 天花板开关不可操作的原因（与 self 面不同：不把"用户自己关掉"算阻塞）。
function adminBlocked(surface: AssetSurfaceView | null, it: AssetScopeItemView): string | null {
  if (it.locked) return '平台骨架/基座锁定，不可禁用';
  if (!it.global_enabled) return '全局已停用（无需再禁）';
  if (!surface) return null;
  if (it.kind !== 'pack' && it.pack) {
    const pack = (surface.packs ?? []).find((p) => p.key === it.pack);
    if (pack && !pack.effective_enabled) return `归属包 ${it.pack} 已对用户不可用`;
  }
  return null;
}

export function UserAssetScopeDrawer({
  username,
  onClose,
}: {
  username: string | null;
  onClose: () => void;
}) {
  const { message } = AntApp.useApp();
  const [surface, setSurface] = useState<AssetSurfaceView | null>(null);
  const [loading, setLoading] = useState(false);
  const [tab, setTab] = useState<AssetScopeKind>('experts');
  const [busy, setBusy] = useState<string | null>(null);

  useEffect(() => {
    if (!username) {
      setSurface(null);
      return;
    }
    setLoading(true);
    setSurface(null);
    void api
      .getUserAssetSurface(username)
      .then(setSurface)
      .catch((e) => message.error(e instanceof Error ? e.message : '可用面加载失败'))
      .finally(() => setLoading(false));
  }, [username, message]);

  // save 一次整层替换（admin 层）：在已重建的直接禁用集上翻一项。
  const save = (kind: AssetScopeKind, key: string, enabled: boolean) => {
    if (!username || !surface) return;
    setBusy(`${kind}:${key}`);
    void api
      .setUserAssetScope(username, applyToggle(buildScopeSets(surface, 'admin'), kind, key, enabled))
      .then((saved) => {
        setSurface(saved);
        message.success(enabled ? '已允许（用户下一轮生效）' : '已禁用（用户下一轮生效）');
      })
      .catch((e) => message.error(e instanceof Error ? e.message : '保存失败'))
      .finally(() => setBusy(null));
  };

  const toggle = (kind: AssetScopeKind, it: AssetScopeItemView, enabled: boolean) => {
    save(kind, it.key, enabled);
  };

  const columnsFor = (kind: AssetScopeKind) => [
      {
        title: '名称',
        dataIndex: 'label',
        render: (_: unknown, it: AssetScopeItemView) => (
          <Space size={6} wrap>
            <Typography.Text style={{ fontSize: 13 }}>{it.label}</Typography.Text>
            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
              {it.key}
            </Typography.Text>
            {it.pack && <Tag style={{ marginRight: 0, fontSize: 11 }}>{it.pack}</Tag>}
            {it.self_disabled && <Tag color="red">用户自己已关闭</Tag>}
          </Space>
        ),
      },
      {
        title: '状态',
        dataIndex: 'state',
        width: 220,
        render: (_: unknown, it: AssetScopeItemView) => (
          <Space size={4} wrap>
            {it.locked && <Tag color="default">基座锁定</Tag>}
            {!it.global_enabled && <Tag color="default">全局已停用</Tag>}
            {it.admin_denied && <Tag color="orange">管理员已禁用</Tag>}
            {it.effective_enabled && <Tag color="green">可用</Tag>}
          </Space>
        ),
      },
      {
        title: '允许使用',
        dataIndex: 'allowed',
        width: 100,
        render: (_: unknown, it: AssetScopeItemView) => {
          const blocked = adminBlocked(surface, it);
          const isLoading = busy === `${kind}:${it.key}`;
          return (
            <Tooltip title={blocked ?? (it.admin_denied ? '当前已禁用（点击允许）' : '当前已允许（点击禁用）')}>
              <span>
                <Switch
                  size="small"
                  checked={!it.admin_denied}
                  disabled={!!blocked || isLoading}
                  loading={isLoading}
                  onChange={(v) => toggle(kind, it, v)}
                />
              </span>
            </Tooltip>
          );
        },
      },
    ];

  if (!username) return null;

  return (
    <Drawer
      open={!!username}
      onClose={onClose}
      width={760}
      title={`可用面 · ${username}`}
      destroyOnClose
    >
      <Alert
        type="warning"
        showIcon
        style={{ marginBottom: 12 }}
        message="这里设的是天花板：勾掉的项该用户在任何页面都不可用，用户自己也不能重新打开。用户还能在自己的「我的插件」里继续收窄。"
      />
      <Spin spinning={loading}>
        {!surface ? (
          <Empty description="加载中…" />
        ) : (
          <Tabs
            activeKey={tab}
            onChange={(k) => setTab(k as AssetScopeKind)}
            items={KINDS.map((kind) => {
              const list = surface[kind] ?? [];
              return {
                key: kind,
                label: `${KIND_LABEL[kind]}（${list.length}）`,
                children:
                  list.length === 0 ? (
                    <Empty description={`暂无${KIND_LABEL[kind]}`} />
                  ) : (
                    <Table<AssetScopeItemView>
                      rowKey="key"
                      size="small"
                      pagination={false}
                      columns={columnsFor(kind)}
                      dataSource={list}
                    />
                  ),
              };
            })}
          />
        )}
      </Spin>
    </Drawer>
  );
}
