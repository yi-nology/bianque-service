// 插件市场入口壳（批597 前端第二步瘦壳化；批次九十二 UI 收敛的三 Tab 结构不变）：
// 标题 + Tabs（插件/技能资产/MCP 服务）+ 右侧动作（重载/安装 bundle）。清单与操作
// 全部下沉 store（pluginManagementStore）与子组件（PluginListView/Card/Drawer/
// InstallModal/DiagnosticsPanel + usePluginOperations）；壳只持安装 Modal 的打开态与
// 升级目标（纯 UI 态）。导出名 PluginsView 不变（routes/App/SettingsView 三注册面零改动）。
import { Button, Space, Tabs, Typography } from 'antd';
import { ReloadOutlined, UploadOutlined } from '@ant-design/icons';
import { useEffect, useState } from 'react';
import { usePluginManagementStore } from '../../store/pluginManagementStore';
import type { PluginHubTab } from '../../store/pluginManagementStore';
import { PluginInstallModal } from './PluginInstallModal';
import type { InstallSubmitParams } from './PluginInstallModal';
import { PluginListView } from './PluginListView';
import { MarketListView } from './MarketListView';
import { usePluginOperations } from './usePluginOperations';
import { SkillsView } from '../skills/SkillsView';
import { McpView } from '../mcp/McpView';

export function PluginsView() {
  const ops = usePluginOperations();
  const hub = usePluginManagementStore((s) => s.activeTab);
  const setHub = usePluginManagementStore((s) => s.setActiveTab);
  // 插件 Tab 双视图分段（批598 A）：market=市场目录视图（MarketListView 内含分段控制）
  const marketView = usePluginManagementStore((s) => s.marketView);
  // 安装 Modal 打开态 + 升级目标（null=安装 bundle）：纯 UI 态，壳内 useState。
  const [installOpen, setInstallOpen] = useState(false);
  const [upgradeName, setUpgradeName] = useState<string | null>(null);

  // 清单/组成双视图拉取（挂载一次；操作后的重拉由 store.runOperation 收口）。
  useEffect(() => {
    void usePluginManagementStore.getState().fetchAll();
  }, []);

  const closeInstall = () => {
    setInstallOpen(false);
    setUpgradeName(null);
  };

  // Modal 确认 → hook 走披露闭环；成功才收口关弹窗（失败/披露中保持打开，同旧行为）。
  const handleInstallOk = async (params: InstallSubmitParams) => {
    const r = await ops.installOrUpgrade({
      name: upgradeName,
      path: params.path,
      file: params.file,
      allowMissingDeps: params.allowMissingDeps,
    });
    if (r.ok) closeInstall();
  };

  return (
    <div style={{ flex: 1, display: 'flex', flexDirection: 'column', minHeight: 0 }}>
      {/* 头部：扩展中心标题（插件市场/技能资产/MCP 服务三 Tab，常驻可切）+ 右侧动作 */}
      <div style={{ padding: '28px 44px 0', display: 'flex', justifyContent: 'space-between', alignItems: 'flex-start' }}>
        <div>
          <Typography.Title level={3} style={{ margin: 0 }}>
            插件市场
          </Typography.Title>
          <Typography.Text type="secondary">用插件为扁鹊扩展专家、技能与 MCP 能力；技能与 MCP 服务在此统一管理</Typography.Text>
        </div>
        <Space size={8}>
          <Button icon={<ReloadOutlined />} onClick={() => ops.reload()} title="重载全部领域包" />
          <Button
            icon={<UploadOutlined />}
            onClick={() => {
              setUpgradeName(null);
              setInstallOpen(true);
            }}
          >
            安装 bundle
          </Button>
        </Space>
      </div>
      <Tabs
        activeKey={hub}
        onChange={(k) => setHub(k as PluginHubTab)}
        items={[
          { key: 'plugins', label: '插件' },
          { key: 'skills', label: '技能资产' },
          { key: 'mcp', label: 'MCP 服务' },
        ]}
        size="large"
        style={{ padding: '0 44px', marginTop: 8, marginBottom: 8 }}
      />
      <div style={{ flex: 1, minHeight: 0, display: 'flex', flexDirection: 'column' }}>
        {hub === 'skills' ? (
          <SkillsView />
        ) : hub === 'mcp' ? (
          <McpView />
        ) : marketView === 'market' ? (
          // 市场视图（分段控制在 MarketListView 内；切回「已安装」即换回清单视图）
          <MarketListView />
        ) : (
          <PluginListView
            // 卡片「升级…」菜单：开壳的安装 Modal 并锚定升级目标
            onUpgrade={(name) => {
              setUpgradeName(name);
              setInstallOpen(true);
            }}
          />
        )}
      </div>
      <PluginInstallModal open={installOpen} upgradeName={upgradeName} onClose={closeInstall} onOk={handleInstallOk} />
    </div>
  );
}
