// 插件清单视图（批597 前端第二步自 PluginsView 单文件迁出，JSX 与文案逐字沿用）：
// 页级对账诊断 banner + 搜索 + 计数 + 卡片网格（PluginCard）+ 空态 + 详情抽屉。
// 数据单源 = pluginManagementStore（清单/组成双视图、搜索词、详情名、启停中包名）；
// 操作 = usePluginOperations（本组件注入进卡片回调）；升级动作上抛壳接安装 Modal。
import { useEffect, useMemo } from 'react';
import { Alert, App as AntApp, Empty, Input, Spin, Typography } from 'antd';
import { SearchOutlined } from '@ant-design/icons';
import { usePluginManagementStore, selectVisiblePlugins } from '../../store/pluginManagementStore';
import type { PluginView } from '../../types/api';
import { PluginCard } from './PluginCard';
import type { PluginCardOps } from './PluginCard';
import { PluginDetailDrawer } from './PluginDetailDrawer';
import { PluginDiagnosticsPanel } from './PluginDiagnosticsPanel';
import { usePluginOperations } from './usePluginOperations';
import { useAssetScopeStore } from '../../store/assetScopeStore';

export function PluginListView({ onUpgrade }: { onUpgrade: (name: string) => void }) {
  const { message } = AntApp.useApp();
  const plugins = usePluginManagementStore((s) => s.plugins);
  const components = usePluginManagementStore((s) => s.components);
  const loading = usePluginManagementStore((s) => s.loading);
  const fetchError = usePluginManagementStore((s) => s.fetchError);
  const searchQuery = usePluginManagementStore((s) => s.searchQuery);
  const setSearchQuery = usePluginManagementStore((s) => s.setSearchQuery);
  const detailName = usePluginManagementStore((s) => s.detailName);
  const setDetailName = usePluginManagementStore((s) => s.setDetailName);

  const ops = usePluginOperations();
  // 用户可用面（批次六百二十六）：插件卡片的「对我启用」开关数据源。
  const loadScope = useAssetScopeStore((s) => s.load);
  useEffect(() => {
    void loadScope();
  }, [loadScope]);

  // 组成详情按包名索引（卡片 meta 行与详情抽屉共用；旧组件 composeByName 同款 useMemo）。
  const composeByName = useMemo(() => {
    const m = new Map<string, PluginView>();
    for (const p of components) m.set(p.name, p);
    return m;
  }, [components]);

  // 搜索过滤单源 = store 的 selectVisiblePlugins（zustand v5 不能直接当 selector——
  // 每次返回新数组；选原片后经 getState() 在 useMemo 里算，与 banner 同款手法）。
  const visible = useMemo(() => selectVisiblePlugins(usePluginManagementStore.getState()), [plugins, searchQuery]);

  const q = searchQuery.trim().toLowerCase();

  // 详情打开：组成视图在位才开抽屉；目录漂移（登记在册、experts/ 无此包）如实提示。
  const openDetail = (name: string) => {
    if (composeByName.get(name)) setDetailName(name);
    else message.info(`${name}：登记在册但目录漂移（experts/ 无此包）`);
  };

  const cardOps: PluginCardOps = {
    onOpenDetail: openDetail,
    onToggle: (name, next) => void ops.toggle(name, next),
    onUpgrade,
    onRollback: ops.rollback,
    onUninstall: ops.uninstall,
  };

  const detailComp = detailName ? composeByName.get(detailName) ?? null : null;
  const detailAdmin = detailName ? plugins.find((p) => p.name === detailName) ?? null : null;
  const detailDiagnostics = detailAdmin?.diagnostics ?? [];

  return (
    <div style={{ flex: 1, overflowY: 'auto', padding: '4px 44px 28px' }}>
      {/* 拉取失败如实显形（store 不弹 UI、由组件层显形——静默吞会把故障伪装成空清单） */}
      {fetchError && (
        <Alert type="error" showIcon style={{ marginBottom: 16 }} message={fetchError} />
      )}

      {/* 页级对账诊断横幅（有 warning 诊断才出现；数据来自 store 摘要 selector） */}
      <PluginDiagnosticsPanel variant="banner" />

      {/* 搜索 + 计数 */}
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 16, marginBottom: 16 }}>
        <Input
          allowClear
          prefix={<SearchOutlined style={{ color: 'var(--text-secondary)' }} />}
          placeholder="搜索插件：名称 / 描述 / 专家 / 技能"
          value={searchQuery}
          onChange={(e) => setSearchQuery(e.target.value)}
          style={{ maxWidth: 560 }}
        />
        <Typography.Text type="secondary" style={{ flexShrink: 0 }}>
          {visible.length}/{plugins.length} 个插件
        </Typography.Text>
      </div>

      {/* 已安装卡片网格（单列表；点图标/标题开详情抽屉） */}
      <Spin spinning={loading}>
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(430px, 1fr))', gap: 12 }}>
          {visible.map((p) => (
            <PluginCard key={p.name} p={p} comp={composeByName.get(p.name)} ops={cardOps} />
          ))}
          {visible.length === 0 && !loading && (
            <div style={{ gridColumn: '1 / -1', display: 'grid', placeItems: 'center', padding: 40 }}>
              <Empty description={q ? `没有匹配「${q}」的插件` : '暂无已安装插件'} />
            </div>
          )}
        </div>
      </Spin>

      {/* 详情抽屉（装配图 + 组成分节 + 对账诊断分节 + 包用户配置分节）；detailName 存
          store，切 Tab 卸载本组件即收抽屉、切回按 store 复原——与旧组件局部 state 持有
          同款行为。 */}
      <PluginDetailDrawer
        detail={detailComp}
        admin={detailAdmin}
        diagnostics={detailDiagnostics}
        onClose={() => setDetailName(null)}
      />
    </div>
  );
}
