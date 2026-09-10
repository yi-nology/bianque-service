// MCP 工具底座管理页：server 清单（命令/enabled/工具列表/授予关系）+ 运行时启停。
// 启停语义：禁用=派发时工具不可见（Pool 进程保留，agentkit 无断连 API）；
// conf 层 enabled=false 是硬关，运行时不可启用（需改配置重启）。
import { App as AntApp, Alert, Card, Space, Spin, Switch, Tag, Tooltip, Typography } from 'antd';
import { useEffect, useState } from 'react';
import * as invApi from '../../api/inventory';
import type { McpServerView } from '../../types/api';

export function McpView() {
  const { message, modal } = AntApp.useApp();
  const [rows, setRows] = useState<McpServerView[]>([]);
  const [loading, setLoading] = useState(false);

  const fetchList = () => {
    setLoading(true);
    void invApi
      .listMcp()
      .then((r) => setRows(r.servers))
      .catch(() => message.error('MCP 清单加载失败'))
      .finally(() => setLoading(false));
  };

  useEffect(() => {
    fetchList();
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  // 运行时启停：disabled 由 conf 层禁用的卡片开关锁定（conf 是硬关）；运行时禁用走确认。
  const toggleServer = (r: McpServerView, enabled: boolean) => {
    const apply = () =>
      void invApi
        .setMcpEnabled(r.name, enabled)
        .then(() => {
          message.success(enabled ? `已启用 ${r.name}（工具即刻可见）` : `已禁用 ${r.name}（工具即刻不可见，进程保留）`);
          fetchList();
        })
        .catch((e) => message.error(e instanceof Error ? e.message : '操作失败'));
    if (!enabled) {
      modal.confirm({
        title: `禁用 MCP server「${r.name}」？`,
        content: '禁用后派发时该 server 工具即刻不可见，引用它的专家会话内如实降级告知；server 进程保留（零流量）。',
        okText: '禁用',
        okButtonProps: { danger: true },
        cancelText: '取消',
        onOk: apply,
      });
    } else {
      apply();
    }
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
                title={
                  <span style={{ fontSize: 13 }}>
                    {r.name}
                    <Tag color={r.enabled ? 'green' : 'default'} style={{ marginLeft: 8, marginRight: 0 }}>
                      {r.enabled ? '已启用' : r.overridden ? '运行时禁用' : '已禁用'}
                    </Tag>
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
                <Typography.Text style={{ fontSize: 11 }}>工具（{r.tools.length}）：</Typography.Text>
                <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4, margin: '4px 0' }}>
                  {r.tools.length ? (
                    r.tools.map((t) => (
                      <Tag key={t} style={{ marginRight: 0, fontSize: 11 }}>
                        {t}
                      </Tag>
                    ))
                  ) : (
                    <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                      {r.enabled ? '（列表不可得或为空）' : '（禁用状态不建连）'}
                    </Typography.Text>
                  )}
                </div>
                <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                  授予专家：{r.granted_by.length ? r.granted_by.join('、') : '（无）'}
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
