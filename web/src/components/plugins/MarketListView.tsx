// 市场目录视图（批598 A，对标 ZCode PluginStorePage 商店视图）：分段控制（已安装 |
// 市场）+ 市场搜索 + 卡片网格。数据单源 = pluginManagementStore 市场切片（fetchMarket
// 失败落 marketFetchError 由本组件 Alert 显形，不弹 toast）；安装/升级动作经 usePlugin
// Operations 的 marketInstall/marketUpgrade（批599 C 激活 stale 卡升级按钮，披露闭环
// 同款）。已安装视图不动（PluginListView，批597 产物）。
import { useEffect, useMemo } from 'react';
import { Alert, Button, Card, Empty, Input, Segmented, Space, Spin, Tag, Typography } from 'antd';
import { SearchOutlined } from '@ant-design/icons';
import {
  usePluginManagementStore,
  selectMarketVisible,
} from '../../store/pluginManagementStore';
import type { MarketEntryView } from '../../types/api';
import { Tile } from '../shared/Tile';
import { usePluginOperations } from './usePluginOperations';

export function MarketListView() {
  const marketEntries = usePluginManagementStore((s) => s.marketEntries);
  const marketLoading = usePluginManagementStore((s) => s.marketLoading);
  const marketFetchError = usePluginManagementStore((s) => s.marketFetchError);
  const marketView = usePluginManagementStore((s) => s.marketView);
  const setMarketView = usePluginManagementStore((s) => s.setMarketView);
  const marketQuery = usePluginManagementStore((s) => s.marketQuery);
  const setMarketQuery = usePluginManagementStore((s) => s.setMarketQuery);

  const ops = usePluginOperations();

  // 进市场视图即拉目录（管理页低频 + 服务端 per-request 取件无缓存 ⇒ 每次进视图
  // 重拉顺带刷新 installed/可升级徽标，不做陈旧缓存）。
  useEffect(() => {
    void usePluginManagementStore.getState().fetchMarket();
  }, []);

  // 搜索过滤单源 = store 的 selectMarketVisible（zustand v5 派生数组不进 selector，
  // 选原片后 useMemo 计算——PluginListView 同款手法）。
  const visible = useMemo(
    () => selectMarketVisible(usePluginManagementStore.getState()),
    [marketEntries, marketQuery],
  );

  const q = marketQuery.trim().toLowerCase();

  return (
    <div style={{ flex: 1, overflowY: 'auto', padding: '4px 44px 28px' }}>
      {/* 分段控制（已安装 | 市场）：切「已安装」由壳的条件渲染换回 PluginListView */}
      <div style={{ marginBottom: 16 }}>
        <Segmented
          value={marketView}
          onChange={(v) => setMarketView(v as 'installed' | 'market')}
          options={[
            { label: '已安装', value: 'installed' },
            { label: '市场', value: 'market' },
          ]}
        />
      </div>

      {/* hub 不可达/目录取件失败：页内 Alert 如实显形（不弹 toast、不伪装空目录） */}
      {marketFetchError && (
        <Alert type="warning" showIcon style={{ marginBottom: 16 }} message={`市场目录不可达：${marketFetchError}`} />
      )}

      {/* 市场搜索 + 计数 */}
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 16, marginBottom: 16 }}>
        <Input
          allowClear
          prefix={<SearchOutlined style={{ color: 'var(--text-secondary)' }} />}
          placeholder="搜索市场插件：名称 / 描述 / 专家"
          value={marketQuery}
          onChange={(e) => setMarketQuery(e.target.value)}
          style={{ maxWidth: 560 }}
        />
        <Typography.Text type="secondary" style={{ flexShrink: 0 }}>
          {visible.length}/{marketEntries.length} 个市场包
        </Typography.Text>
      </div>

      {/* 市场卡片网格 */}
      <Spin spinning={marketLoading}>
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(430px, 1fr))', gap: 12 }}>
          {visible.map((e) => (
            <MarketCard
              key={e.name}
              entry={e}
              onInstall={() => void ops.marketInstall(e.name)}
              onUpgrade={() => void ops.marketUpgrade(e.name)}
            />
          ))}
          {visible.length === 0 && !marketLoading && (
            <div style={{ gridColumn: '1 / -1', display: 'grid', placeItems: 'center', padding: 40 }}>
              <Empty description={q ? `没有匹配「${q}」的市场包` : '市场暂无可用包'} />
            </div>
          )}
        </div>
      </Spin>
    </div>
  );
}

// MarketCard 市场卡片：Tile 图标+名称+版本+描述（ellipsis 2 行）+ 徽标行（experts/
// skills/changes 计数、自带链、已安装、可升级）+ 右下安装/升级按钮。
// 按钮三态（批599 C 起全部有着落）：未装=「安装」（走披露闭环）；已装且同版=「已安装」
// disabled（已装恒如此，市场重装无意义）；已装且 version_stale=可点「升级」——走
// usePluginOperations.marketUpgrade（市场在线升级端点，披露闭环同款；同版本重升=
// 原位替换，旧版进 _trash 可回滚）。
function MarketCard({ entry, onInstall, onUpgrade }: { entry: MarketEntryView; onInstall: () => void; onUpgrade: () => void }) {
  const stale = entry.installed && entry.version_stale === true;
  return (
    <Card size="small" styles={{ body: { padding: '14px 16px' } }}>
      <div style={{ display: 'flex', gap: 12 }}>
        <div style={{ flexShrink: 0 }}>
          <Tile name={entry.name} />
        </div>
        <div style={{ flex: 1, minWidth: 0 }}>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
            <Space size={6} style={{ minWidth: 0 }}>
              <b>{entry.name}</b>
              {entry.version && <Typography.Text type="secondary">v{entry.version}</Typography.Text>}
              {entry.chain && <Tag color="geekblue" style={{ marginRight: 0 }}>自带链</Tag>}
            </Space>
          </div>
          <Typography.Paragraph type="secondary" ellipsis={{ rows: 2 }} style={{ marginBottom: 8, marginTop: 6, minHeight: 40 }}>
            {entry.description || '（无描述）'}
          </Typography.Paragraph>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'flex-end', gap: 8 }}>
            <Space size={4} wrap>
              <Tag style={{ marginRight: 0 }}>{entry.experts.length} 专家</Tag>
              <Tag style={{ marginRight: 0 }}>{entry.skills} 技能</Tag>
              {entry.changes > 0 && <Tag style={{ marginRight: 0 }}>{entry.changes} 变更</Tag>}
              {(entry.requires_credentials ?? []).map((c) => (
                <Tag key={c} color="magenta" style={{ marginRight: 0 }}>需凭证 {c}</Tag>
              ))}
              {(entry.user_config ?? 0) > 0 && (
                <Tag color="cyan" style={{ marginRight: 0 }}>可配置 {entry.user_config} 项</Tag>
              )}
              {entry.installed && (
                <Tag color="default" style={{ marginRight: 0 }}>
                  已安装{entry.installed_version ? ` v${entry.installed_version}` : ''}
                </Tag>
              )}
              {stale && (
                <Tag color="orange" style={{ marginRight: 0 }}>
                  可升级 → v{entry.version}
                </Tag>
              )}
            </Space>
            {stale ? (
              <Button size="small" onClick={onUpgrade} title={`升级到 v${entry.version}（市场在线升级；旧版可回滚）`}>
                升级
              </Button>
            ) : (
              <Button size="small" type="primary" disabled={entry.installed} onClick={onInstall}>
                {entry.installed ? '已安装' : '安装'}
              </Button>
            )}
          </div>
        </div>
      </div>
    </Card>
  );
}
