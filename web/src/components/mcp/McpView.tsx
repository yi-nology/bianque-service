// MCP 工具底座管理页：server 清单（命令/enabled/工具列表/授予关系）+ 运行时启停。
// 启停语义：禁用=派发时工具不可见（Pool 进程保留，agentkit 无断连 API）；
// conf 层 enabled=false 是硬关，运行时不可启用（需改配置重启）。
// 完整版规划 Phase E：契约面（tool_manifest 声明 vs 授权差集，未声明灰色 Tag）+
// 血缘「跳转对侧」（授予专家 / 技能依赖可点跳页高亮）。
// 批次五十六 B 状态面（对标 ZCode /mcp status）：连接态徽标（探活失败错误内联）+
// 传输/目录工具数 + 工具标签按注解风险级着色（readOnly→low/destructive→high）。
import { App as AntApp, Alert, Button, Card, Space, Spin, Switch, Tag, Tooltip, Typography } from 'antd';

import * as invApi from '../../api/inventory';
import type { McpServerView } from '../../types/api';
import { useAssetNav } from '../../store/assetNavStore';
import { useAssetFocus } from '../../hooks/useAssetFocus';
import { errMsg } from '../../api/client';
import { confirmOnDisable } from '../shared/confirmOnDisable';
import { useListResource } from '../../hooks/useListResource';

// 连接态徽标（status 由后端探针惰性推导；unknown=懒建连未首次使用，非故障；
// authorization_required=OAuth server 401 等待管理员授权）。
const STATUS_META: Record<string, { color: string; text: string }> = {
  connected: { color: 'green', text: '已连接' },
  failed: { color: 'red', text: '探活失败' },
  disabled: { color: 'default', text: '运行时禁用' },
  off: { color: 'default', text: '配置关闭' },
  unknown: { color: 'orange', text: '未连接' },
  authorization_required: { color: 'volcano', text: '需要授权' },
};

// 工具注解风险级 → 标签色（无注解/未知=默认色，保守不标绿）。
const RISK_COLOR: Record<string, string | undefined> = { low: 'green', medium: 'orange', high: 'red' };

export function McpView() {
  const { message, modal } = AntApp.useApp();
  const navigate = useAssetNav((s) => s.navigate);
  const focused = useAssetFocus();

  const { rows, loading, refetch: fetchList } = useListResource<McpServerView>(
    async () => (await invApi.listMcp()).servers,
    'MCP 清单加载失败',
  );

  // 运行时启停：disabled 由 conf 层禁用的卡片开关锁定（conf 是硬关）；运行时禁用走确认。
  const toggleServer = (r: McpServerView, enabled: boolean) => {
    const apply = () =>
      void invApi
        .setMcpEnabled(r.name, enabled)
        .then(() => {
          message.success(enabled ? `已启用 ${r.name}（工具即刻可见）` : `已禁用 ${r.name}（工具即刻不可见，进程保留）`);
          fetchList();
        })
        .catch((e) => message.error(errMsg(e, '操作失败')));
    confirmOnDisable(modal, enabled, {
      title: `禁用 MCP server「${r.name}」？`,
      content: '禁用后派发时该 server 工具即刻不可见，引用它的专家会话内如实降级告知；server 进程保留（零流量）。',
      okText: '禁用',
    }, apply);
  };

  return (
    <div style={{ flex: 1, overflowY: 'auto', padding: '12px 16px' }}>
      <Space direction="vertical" size={10} style={{ width: '100%' }}>
        <Alert
          type="info"
          showIcon
          message="MCP server 定义在 etc/config-*.yaml 的 mcp.servers（文件管定义）；启停修改配置后重启生效。专家经 agent.yaml 的 tools.server 授予使用。"
        />
        <Spin spinning={loading}>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(360px, 1fr))', gap: 8 }}>
            {rows.map((r) => (
              <Card
                key={r.name}
                size="small"
                data-asset-name={r.name}
                className={r.name === focused ? 'asset-focus' : undefined}
                title={
                  <span style={{ fontSize: 13 }}>
                    {r.name}
                    <Tag color={r.enabled ? 'green' : 'default'} style={{ marginLeft: 8, marginRight: 0 }}>
                      {r.enabled ? '已启用' : r.overridden ? '运行时禁用' : '已禁用'}
                    </Tag>
                    {r.manifest_version ? (
                      <Tooltip title={`tool_manifest 契约版本（声明面 ${r.declared_tools?.length ?? 0} 工具）——人工维护的契约记录，非运行时探测`}>
                        <Tag color="gold" style={{ marginLeft: 6, marginRight: 0, fontSize: 11 }}>契约 v{r.manifest_version}</Tag>
                      </Tooltip>
                    ) : (
                      <Tooltip title="无 tool_manifest 清单（可选声明）；工具列=授予关系推导">
                        <Tag style={{ marginLeft: 6, marginRight: 0, fontSize: 11 }}>无清单</Tag>
                      </Tooltip>
                    )}
                  </span>
                }
                extra={
                  <Tooltip title={r.enabled ? '启用中（点击禁用）' : r.overridden ? '运行时已禁用（点击启用）' : '配置层禁用——请改 etc 配置后重启'}>
                    <Switch
                      size="small"
                      checked={r.enabled}
                      disabled={!r.enabled && !r.overridden}
                      onChange={(v) => toggleServer(r, v)}
                    />
                  </Tooltip>
                }
              >
                <Typography.Text type="secondary" style={{ fontSize: 11, display: 'block', marginBottom: 6 }}>
                  {r.command || '（未配置命令）'}
                </Typography.Text>
                {/* 状态面（批次五十六 B）：连接态徽标 + 传输 + 目录工具数；探活失败错误内联 */}
                <div style={{ display: 'flex', alignItems: 'center', gap: 4, flexWrap: 'wrap', marginBottom: 6 }}>
                  {r.status && (
                    <Tooltip title={r.last_error ? `最近探活错误：${r.last_error}` : r.status === 'unknown' ? '尚未被任何诊断调用触发过（懒建连），首次使用自动连接' : `传输 ${r.transport ?? '—'}`}>
                      <Tag color={STATUS_META[r.status]?.color ?? 'default'} style={{ marginRight: 0, fontSize: 11 }}>
                        {STATUS_META[r.status]?.text ?? r.status}
                        {r.status === 'failed' && r.failure_kind ? `·${r.failure_kind}` : ''}
                      </Tag>
                    </Tooltip>
                  )}
                  <Tag style={{ marginRight: 0, fontSize: 11 }}>{r.transport === 'http' ? 'HTTP' : 'stdio'}</Tag>
                  {!!r.tool_count && <Tag style={{ marginRight: 0, fontSize: 11 }}>目录 {r.tool_count} 工具</Tag>}
                  {/* OAuth（批次五十六 C）：授权单在途 → 「去授权」按钮（新窗跳 IdP，回调自动完成） */}
                  {r.status === 'authorization_required' && r.auth_url && (
                    <Button type="primary" size="small" style={{ height: 20, fontSize: 11, padding: '0 8px' }}
                      onClick={() => window.open(r.auth_url, '_blank', 'noopener')}>
                      去授权
                    </Button>
                  )}
                </div>
                {r.status === 'failed' && !!r.last_error && (
                  <Typography.Text type="danger" style={{ fontSize: 11, display: 'block', marginBottom: 6 }}>
                    {r.last_error}
                  </Typography.Text>
                )}
                {r.has_auth && r.status !== 'authorization_required' && (
                  <Typography.Text type="secondary" style={{ fontSize: 11, display: 'block', marginBottom: 6 }}>
                    OAuth2 授权（授权码+PKCE，token 密封落库自动续期）
                  </Typography.Text>
                )}
                <Typography.Text style={{ fontSize: 11 }}>工具（{r.tools.length}）：</Typography.Text>
                <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4, margin: '4px 0' }}>
                  {r.tools.length ? (
                    r.tools.map((t) => {
                      // 有清单时：显式授予但清单未声明 → 灰色虚线 Tag（契约差集）；
                      // 注解风险级 → 标签色（批次五十六 A 注解消费的可见面）。
                      const risk = r.tool_risks?.find((x) => x.name === t)?.level;
                      const riskColor = RISK_COLOR[risk ?? ''];
                      return t === '(全部工具)' ? (
                        <Tag key={t} style={{ marginRight: 0, fontSize: 11 }}>{t}</Tag>
                      ) : r.undeclared_tools?.includes(t) ? (
                        <Tooltip key={t} title="显式授予但 tool_manifest 未声明（授权面 ⊄ 契约面）——请更新清单或授予">
                          <Tag color="default" style={{ marginRight: 0, fontSize: 11, borderStyle: 'dashed' }}>⚠ {t}</Tag>
                        </Tooltip>
                      ) : (
                        <Tooltip key={t} title={risk ? `注解风险级 ${risk}` : '无注解（第三方工具缺省按非只读对待）'}>
                          <Tag color={riskColor} style={{ marginRight: 0, fontSize: 11 }}>{t}</Tag>
                        </Tooltip>
                      );
                    })
                  ) : (
                    <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                      {r.enabled ? '（列表不可得或为空）' : '（禁用状态不建连）'}
                    </Typography.Text>
                  )}
                </div>
                <Typography.Text type="secondary" style={{ fontSize: 11, display: 'block' }}>
                  授予专家：
                  {r.granted_by.length ? (
                    <Space size={4} wrap style={{ display: 'inline-flex' }}>
                      {r.granted_by.map((slug) => (
                        <Button key={slug} type="link" size="small" style={{ padding: 0, fontSize: 11, height: 'auto' }}
                          onClick={() => navigate('experts', slug)}>
                          {slug}
                        </Button>
                      ))}
                    </Space>
                  ) : '（无）'}
                </Typography.Text>
                <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                  技能依赖：
                  {r.used_by_skills?.length ? (
                    <Space size={4} wrap style={{ display: 'inline-flex' }}>
                      {r.used_by_skills.map((sn) => (
                        <Button key={sn} type="link" size="small" style={{ padding: 0, fontSize: 11, height: 'auto' }}
                          onClick={() => navigate('skills', sn)}>
                          ⚡{sn}
                        </Button>
                      ))}
                    </Space>
                  ) : '（无 requires_mcp 声明）'}
                </Typography.Text>
              </Card>
            ))}
            {!loading && rows.length === 0 && (
              <Typography.Text type="secondary">未配置任何 MCP server（etc/config-*.yaml 的 mcp.servers）。</Typography.Text>
            )}
          </div>
        </Spin>
      </Space>
    </div>
  );
}
