// 插件总览页（插件化可视化）：以「领域包=插件」为中心的组成聚合视图——
// 装了什么、由什么组成、依赖是否满足。只读；装/卸插件 = experts/ 目录放/删包 + 重载。
import { App as AntApp, Alert, Button, Card, Drawer, Empty, Space, Spin, Tag, Typography } from 'antd';
import { ReloadOutlined } from '@ant-design/icons';
import { useEffect, useState } from 'react';
import * as pluginsApi from '../../api/plugins';
import { reloadExperts } from '../../api/experts';
import { useAssetNav } from '../../store/assetNavStore';
import type { PluginView } from '../../types/api';

export function PluginsView() {
  const { message, modal } = AntApp.useApp();
  const navigate = useAssetNav((s) => s.navigate);
  const [rows, setRows] = useState<PluginView[]>([]);
  const [loading, setLoading] = useState(false);
  const [detail, setDetail] = useState<PluginView | null>(null);

  const fetchList = () => {
    setLoading(true);
    void pluginsApi
      .listPlugins()
      .then((r) => setRows(r.plugins))
      .catch(() => message.error('插件清单加载失败'))
      .finally(() => setLoading(false));
  };

  useEffect(() => {
    fetchList();
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  const doReload = () => {
    modal.confirm({
      title: '重载全部领域包？',
      content: '重扫 experts/ 目录 → 全量校验 → 原子热替换；校验失败旧视图继续服务。凭证 pack 类型与前提警告一并刷新。',
      okText: '重载',
      cancelText: '取消',
      onOk: () =>
        void reloadExperts()
          .then(() => {
            message.success('重载完成');
            fetchList();
          })
          .catch((e) => message.error(e instanceof Error ? e.message : '重载失败')),
    });
  };

  const totals = rows.reduce(
    (acc, p) => ({
      experts: acc.experts + p.experts.length,
      skills: acc.skills + p.skills.length,
      mcp: acc.mcp + p.mcp_manifests.length,
      credTypes: acc.credTypes + p.credential_types.length,
    }),
    { experts: 0, skills: 0, mcp: 0, credTypes: 0 },
  );

  return (
    <div style={{ flex: 1, overflowY: 'auto', padding: '12px 16px' }}>
      <Space direction="vertical" size={10} style={{ width: '100%' }}>
        <Alert
          type="info"
          showIcon
          message="插件 = experts/ 下的领域包（专家+技能+MCP 契约+凭证类型的可分发组合）。本页只读展示组成与依赖满足态；安装/卸载 = 目录放包/删包后点「重载」。"
        />
        <Space>
          <Button icon={<ReloadOutlined />} onClick={doReload}>
            重载插件
          </Button>
          <Typography.Text type="secondary">
            {rows.length} 个插件 · {totals.experts} 专家 · {totals.skills} 技能 · {totals.mcp} MCP 契约 ·{' '}
            {totals.credTypes} 凭证类型
          </Typography.Text>
        </Space>
        <Spin spinning={loading}>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(380px, 1fr))', gap: 8 }}>
            {rows.map((p) => {
              const unmet = p.requires_credentials.filter((r) => !r.satisfied);
              return (
                <Card
                  key={p.dir}
                  size="small"
                  hoverable
                  onClick={() => setDetail(p)}
                  title={
                    <Space size={6}>
                      <b>{p.name}</b>
                      {p.version && <Tag>v{p.version}</Tag>}
                      <Tag color="geekblue">契约 v{p.api_version}</Tag>
                      {unmet.length > 0 && <Tag color="red">{unmet.length} 项前提缺失</Tag>}
                    </Space>
                  }
                >
                  <Space direction="vertical" size={4} style={{ width: '100%' }}>
                    {p.description && (
                      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                        {p.description}
                      </Typography.Text>
                    )}
                    <Space size={4} wrap>
                      <Tag color="blue">专家 {p.experts.length}</Tag>
                      <Tag color="cyan">技能 {p.skills.length}</Tag>
                      <Tag color="purple">MCP 契约 {p.mcp_manifests.length}</Tag>
                      <Tag color="magenta">凭证类型 {p.credential_types.length}</Tag>
                    </Space>
                    <Space size={4} wrap>
                      {p.requires_credentials.map((r) => (
                        <Tag key={r.type} color={r.satisfied ? 'green' : 'red'}>
                          {r.satisfied ? '✓' : '✗'} 凭证 {r.type}
                        </Tag>
                      ))}
                      {p.depends_mcp.map((d) => (
                        <Tag key={d.name} color="orange">
                          MCP {d.name}
                          {d.min_version ? ` ≥${d.min_version}` : ''}
                        </Tag>
                      ))}
                    </Space>
                  </Space>
                </Card>
              );
            })}
            {rows.length === 0 && !loading && (
              <div style={{ gridColumn: '1 / -1', display: 'grid', placeItems: 'center', padding: 48 }}>
                <Empty description="暂无插件——把领域包放进 experts/ 目录后重载" />
              </div>
            )}
          </div>
        </Spin>
      </Space>

      <Drawer
        title={
          detail && (
            <Space size={6}>
              <b>{detail.name}</b>
              {detail.version && <Tag>v{detail.version}</Tag>}
              <Tag color="geekblue">契约 v{detail.api_version}</Tag>
            </Space>
          )
        }
        open={detail !== null}
        onClose={() => setDetail(null)}
        width={480}
      >
        {detail && (
          <Space direction="vertical" size={12} style={{ width: '100%' }}>
            {detail.description && <Typography.Paragraph type="secondary">{detail.description}</Typography.Paragraph>}
            <Section title={`专家（${detail.experts.length}）`}>
              {detail.experts.map((slug) => (
                <Tag key={slug} color="blue" style={{ cursor: 'pointer' }} onClick={() => navigate('experts', slug)}>
                  {slug}
                </Tag>
              ))}
            </Section>
            <Section title={`技能（${detail.skills.length}）`}>
              {detail.skills.map((n) => (
                <Tag key={n} color="cyan" style={{ cursor: 'pointer' }} onClick={() => navigate('skills', n)}>
                  {n}
                </Tag>
              ))}
            </Section>
            <Section title={`MCP 契约（${detail.mcp_manifests.length}）`}>
              {detail.mcp_manifests.map((s) => (
                <Tag key={s} color="purple" style={{ cursor: 'pointer' }} onClick={() => navigate('mcp', s)}>
                  {s}
                </Tag>
              ))}
            </Section>
            <Section title={`凭证类型（${detail.credential_types.length}）`}>
              {detail.credential_types.map((n) => (
                <Tag key={n} color="magenta" style={{ cursor: 'pointer' }} onClick={() => navigate('credentials')}>
                  {n}
                </Tag>
              ))}
            </Section>
            {(detail.depends_skills.length > 0 || detail.depends_mcp.length > 0) && (
              <Section title="环境依赖">
                {detail.depends_skills.map((n) => (
                  <Tag key={n}>技能 {n}</Tag>
                ))}
                {detail.depends_mcp.map((d) => (
                  <Tag key={d.name} color="orange">
                    MCP {d.name}
                    {d.min_version ? ` ≥${d.min_version}` : ''}
                  </Tag>
                ))}
              </Section>
            )}
            {(detail.provides_skills.length > 0 || detail.provides_experts.length > 0) && (
              <Section title="能力产出">
                {detail.provides_skills.map((n) => (
                  <Tag key={n} color="green">
                    技能 {n}
                  </Tag>
                ))}
                {detail.provides_experts.map((n) => (
                  <Tag key={n} color="green">
                    专家 {n}
                  </Tag>
                ))}
              </Section>
            )}
            {detail.changelog && (
              <Section title="变更记录">
                <Typography.Text code>{detail.dir}/{detail.changelog}</Typography.Text>
              </Section>
            )}
          </Space>
        )}
      </Drawer>
    </div>
  );
}

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div>
      <Typography.Text strong style={{ display: 'block', marginBottom: 4 }}>
        {title}
      </Typography.Text>
      <Space size={4} wrap>
        {children}
      </Space>
    </div>
  );
}
