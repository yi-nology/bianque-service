// 插件卡片（批597 前端第二步自 PluginsView 单文件迁出，JSX 与文案逐字沿用）：
// Tile 图标/标签组/启停 Switch/「…」菜单/tool_surface/缺凭证 + 对账诊断 chips。
// 操作回调经 props 注入（ops），本组件不 import api、不弹 message/modal——确认弹窗与
// 反馈在 usePluginOperations；启停防双击用 store 的 togglingPluginName（core 保护不变）。
import { Button, Card, Dropdown, Space, Switch, Tag, Typography } from 'antd';
import { EllipsisOutlined } from '@ant-design/icons';
import { usePluginManagementStore } from '../../store/pluginManagementStore';
import type { PluginAdminView, PluginView } from '../../types/api';
import { Tile } from '../shared/Tile';
import { PluginDiagnosticsPanel } from './PluginDiagnosticsPanel';

// 卡片操作面（宿主=PluginListView 注入；upgrade 由壳接安装 Modal，其余接 usePluginOperations）。
export interface PluginCardOps {
  onOpenDetail: (name: string) => void;
  onToggle: (name: string, next: boolean) => void;
  onUpgrade: (name: string) => void;
  onRollback: (name: string) => void;
  onUninstall: (name: string) => void;
}

export function PluginCard({ p, comp, ops }: { p: PluginAdminView; comp: PluginView | undefined; ops: PluginCardOps }) {
  // 启停 in-flight 的包名（store 全局态）：对应 Switch 禁用防双击；core 保护语义不变。
  const toggling = usePluginManagementStore((s) => s.togglingPluginName);
  const missingCreds = comp?.requires_credentials.filter((r) => !r.satisfied) ?? [];
  const meta = comp
    ? [
        `${comp.experts.length} 专家`,
        `${comp.skills.length} 技能`,
        (comp.chains?.length ?? 0) > 0 ? `${comp.chains!.length} 链` : '',
        `${comp.mcp_manifests.length} MCP 契约`,
      ].filter(Boolean).join(' · ')
    : '';
  const openDetail = () => ops.onOpenDetail(p.name);
  return (
    <Card size="small" styles={{ body: { padding: '14px 16px' } }}>
      <div style={{ display: 'flex', gap: 12 }}>
        <div onClick={openDetail} style={{ cursor: 'pointer', flexShrink: 0 }} title="查看装配详情">
          <Tile name={p.name} />
        </div>
        <div style={{ flex: 1, minWidth: 0 }}>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 8 }}>
            <Space size={6} style={{ minWidth: 0 }}>
              <b style={{ cursor: 'pointer' }} onClick={openDetail}>{p.name}</b>
              {p.version && <Typography.Text type="secondary">v{p.version}</Typography.Text>}
              <Tag color={p.source === 'core' ? 'gold' : 'purple'} style={{ marginRight: 0 }}>{p.source}</Tag>
              {p.disabled && <Tag color="warning" style={{ marginRight: 0 }}>已禁用</Tag>}
              {!p.dir_present && <Tag color="red" style={{ marginRight: 0 }}>目录漂移</Tag>}
              {p.derived_from && <Tag color="geekblue" style={{ marginRight: 0 }}>自 {p.derived_from.pack} v{p.derived_from.version} 派生 · {p.derived_from.expert}</Tag>}
              {p.derived_stale && <Tag color="orange" style={{ marginRight: 0 }}>源包已更新，建议重派生</Tag>}
            </Space>
            <Space size={4}>
              <Switch
                size="small"
                checked={!p.disabled}
                disabled={p.source === 'core' || toggling === p.name}
                onChange={(next) => ops.onToggle(p.name, next)}
              />
              {p.source === 'market' && (
                <Dropdown
                  menu={{
                    items: [
                      { key: 'upgrade', label: '升级…' },
                      { key: 'rollback', label: '回滚到上一版本' },
                      { key: 'uninstall', label: '卸载', danger: true },
                    ],
                    onClick: ({ key }) => {
                      if (key === 'upgrade') {
                        ops.onUpgrade(p.name);
                      } else if (key === 'rollback') {
                        ops.onRollback(p.name);
                      } else {
                        ops.onUninstall(p.name);
                      }
                    },
                  }}
                >
                  <Button size="small" icon={<EllipsisOutlined />} />
                </Dropdown>
              )}
            </Space>
          </div>
          <Typography.Paragraph type="secondary" ellipsis={{ rows: 2 }} style={{ marginBottom: 8, marginTop: 6, minHeight: 40 }}>
            {comp?.description || p.description || '（无描述）'}
          </Typography.Paragraph>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {meta}
            {p.origin ? (meta ? ' · ' : '') + p.origin : ''}
            {p.fingerprint ? (meta || p.origin ? ' · ' : '') + '指纹 ' + p.fingerprint.slice(0, 12) : ''}
          </Typography.Text>
          {/* 包级工具授权面（批次四百四十三，供应链透明面）：「装这个包 = 放开了
              这些工具」的如实呈现——per-expert 的最小权限 lint 看单个专家，
              这里看**包整体**放开了什么（尤其变更面工具）。 */}
          {p.tool_surface && p.tool_surface.grants > 0 && (
            <div style={{ marginTop: 6 }}>
              <Tag color={p.tool_surface.destructive?.length ? 'orange' : 'default'} style={{ marginRight: 0 }}>
                工具面 {p.tool_surface.servers?.length ?? 0} server / {p.tool_surface.grants} 授权
                {p.tool_surface.destructive?.length
                  ? ` / ${p.tool_surface.destructive.length} 变更面`
                  : ''}
              </Tag>
              {p.tool_surface.destructive?.slice(0, 3).map((d) => (
                <Tag key={d} color="red" style={{ marginRight: 0 }}>{d}</Tag>
              ))}
            </div>
          )}
          {missingCreds.length > 0 && (
            <div style={{ marginTop: 6 }}>
              {missingCreds.map((r) => (
                <Tag key={r.type} color="red">缺凭证 {r.type}</Tag>
              ))}
            </div>
          )}
          {/* 对账诊断（批597）：warning=需人工（orange），informational=已自愈观测 */}
          <PluginDiagnosticsPanel variant="chips" diagnostics={p.diagnostics} />
        </div>
      </div>
    </Card>
  );
}
