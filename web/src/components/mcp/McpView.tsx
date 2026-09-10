// MCP 工具底座管理页（只读 v1）：server 清单（命令/enabled/工具列表/授予关系）。
// 运行时启停不做（agentkit Pool 无断连 API）——启停仍走配置重启，页面明示。
import { App as AntApp, Alert, Card, Space, Spin, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import * as invApi from '../../api/inventory';
import type { McpServerView } from '../../types/api';

export function McpView() {
  const { message } = AntApp.useApp();
  const [rows, setRows] = useState<McpServerView[]>([]);
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    setLoading(true);
    void invApi
      .listMcp()
      .then((r) => setRows(r.servers))
      .catch(() => message.error('MCP 清单加载失败'))
      .finally(() => setLoading(false));
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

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
                      {r.enabled ? '已启用' : '已禁用'}
                    </Tag>
                  </span>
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
