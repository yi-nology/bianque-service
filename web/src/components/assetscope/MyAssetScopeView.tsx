// 我的插件（批次六百二十六）：按用户启停插件（包/专家/MCP/技能）的聚合配置页。
//
// 与资产页内嵌开关共用 assetScopeStore（单一数据源）：这里关掉，专家卡片/插件卡/
// MCP 卡/技能表上的开关同步变灰绿。语义只做减法——管理员全局停用与你账号的天花板
// 都在这里以标签如实展示，开关不可操作（不能越权打开）。
import { Alert, App as AntApp, Button, Empty, Space, Spin, Switch, Table, Tabs, Tag, Tooltip, Typography } from 'antd';
import { ReloadOutlined } from '@ant-design/icons';
import { useEffect, useState } from 'react';
import type { AssetScopeItemView, AssetSurfaceView } from '../../types/api';
import { setMyAssetScope } from '../../api/assetScope';
import { applyBulk } from '../../store/assetScopeStore';
import {
  ASSET_SCOPE_KINDS,
  buildScopeSets,
  itemBlocked,
  useAssetScopeStore,
} from '../../store/assetScopeStore';
import type { AssetScopeKind } from '../../store/assetScopeStore';

const KIND_LABEL: Record<AssetScopeKind, string> = {
  packs: '包',
  experts: '专家',
  mcps: 'MCP',
  skills: '技能',
};

// 组内「全部启用/全部关闭」的动作候选：可操作的项（无阻塞原因）。
function operable(items: AssetScopeItemView[], surface: AssetSurfaceView | null): AssetScopeItemView[] {
  return items.filter((it) => itemBlocked(surface, it) === null);
}

export function MyAssetScopeView() {
  const { message } = AntApp.useApp();
  const { surface, loading, load, setSelf } = useAssetScopeStore();
  const [tab, setTab] = useState<AssetScopeKind>('experts');
  const [busy, setBusy] = useState<string | null>(null);

  useEffect(() => {
    void load();
  }, [load]);

  const toggle = (kind: AssetScopeKind, it: AssetScopeItemView, enabled: boolean) => {
    setBusy(`${kind}:${it.key}`);
    void setSelf(kind, it.key, enabled)
      .then((ok) => {
        if (!ok) message.error('保存失败：请稍后重试（可用面服务不可达）');
      })
      .finally(() => setBusy(null));
  };

  // 组级批量：对可操作项逐个写会触发 N 次整层替换（且每次都覆盖前一次）——
  // 因此批量走一次构造：把目标组内可操作项的 self_disabled 统一置为目标值后单次提交。
  const bulk = (kind: AssetScopeKind, enabled: boolean) => {
    if (!surface) return;
    const ops = operable(surface[kind] ?? [], surface).map((it) => it.key);
    const sets = applyBulk(buildScopeSets(surface, 'self'), kind, ops, enabled);
    setBusy(`bulk:${kind}`);
    void setMyAssetScope(sets)
      .then((saved) => {
        useAssetScopeStore.setState({ surface: saved });
        message.success(enabled ? `已启用全部可用的${KIND_LABEL[kind]}` : `已关闭全部可关闭的${KIND_LABEL[kind]}`);
      })
      .catch(() => message.error('批量保存失败：请稍后重试'))
      .finally(() => setBusy(null));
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
          </Space>
        ),
      },
      {
        title: '状态',
        dataIndex: 'state',
        width: 260,
        render: (_: unknown, it: AssetScopeItemView) => {
          const blocked = itemBlocked(surface, it);
          return (
            <Space size={4} wrap>
              {it.locked && <Tag color="default">基座锁定</Tag>}
              {!it.global_enabled && <Tag color="default">全局已停用</Tag>}
              {it.admin_denied && <Tag color="orange">管理员已禁用</Tag>}
              {it.self_disabled && <Tag color="red">我关闭了</Tag>}
              {!blocked && it.effective_enabled && <Tag color="green">可用</Tag>}
              {!blocked && !it.effective_enabled && <Tag color="default">不可用</Tag>}
              {blocked && (
                <Tooltip title={blocked}>
                  <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                    {blocked}
                  </Typography.Text>
                </Tooltip>
              )}
            </Space>
          );
        },
      },
      {
        title: '对我启用',
        dataIndex: 'enabled',
        width: 100,
        render: (_: unknown, it: AssetScopeItemView) => {
          const blocked = itemBlocked(surface, it);
          const loading = busy === `${kind}:${it.key}`;
          return (
            <Tooltip title={blocked ?? (it.self_disabled ? '当前已关闭（点击启用）' : '当前已启用（点击关闭）')}>
              <span>
                <Switch
                  size="small"
                  checked={!it.self_disabled}
                  disabled={!!blocked || loading}
                  loading={loading}
                  onChange={(v) => toggle(kind, it, v)}
                />
              </span>
            </Tooltip>
          );
        },
      },
    ];

  const items = (kind: AssetScopeKind) => surface?.[kind] ?? [];

  return (
    <div>
      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 12 }}
        message="这里只做减法：你关掉的插件只对你自己生效。管理员全局停用或对你的账号设了天花板的项不能在这里打开。"
        description="用途：定向测试某个领域的专家/技能/MCP 时，关掉其它干扰项。修改后下一轮对话生效，机器身份（定时任务/告警）不受影响。"
      />
      <Spin spinning={loading}>
        {!surface ? (
          <Empty description="可用面尚未加载（登录后可见）" />
        ) : (
          <Tabs
            activeKey={tab}
            onChange={(k) => setTab(k as AssetScopeKind)}
            tabBarExtraContent={
              <Space>
                <Button size="small" icon={<ReloadOutlined />} onClick={() => void load()}>
                  刷新
                </Button>
                <Button size="small" onClick={() => bulk(tab, true)} loading={busy === `bulk:${tab}`}>
                  全部启用
                </Button>
                <Button size="small" danger onClick={() => bulk(tab, false)} loading={busy === `bulk:${tab}`}>
                  全部关闭
                </Button>
              </Space>
            }
            items={ASSET_SCOPE_KINDS.map((kind) => {
              const list = items(kind);
              const enabledCount = list.filter((it) => it.effective_enabled).length;
              return {
                key: kind,
                label: `${KIND_LABEL[kind]}（${enabledCount}/${list.length}）`,
                children: list.length === 0 ? (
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
    </div>
  );
}