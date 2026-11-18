// 详情抽屉（批597 前端第二步自 PluginsView 单文件迁出）：装配图 SVG + 组成分节 +
// 对账诊断分节 + 包用户配置分节（批598E）。Drawer/Section/AssemblyGraph 的 JSX 与
// 文案逐字沿用旧组件（装配图 SVG 零依赖、原样迁移，交互不变式之一）。
import { Drawer, Space, Tag, Typography } from 'antd';
import { useAssetNav } from '../../store/assetNavStore';
import type { PluginAdminView, PluginDiagnosticView, PluginView } from '../../types/api';
import { PluginUserConfigSection } from './PluginUserConfigSection';
import { PluginDiagnosticsPanel } from './PluginDiagnosticsPanel';

export function PluginDetailDrawer({
  detail,
  admin,
  diagnostics,
  onClose,
}: {
  detail: PluginView | null;
  // 管理登记视图（宿主按 detailName 从 store 的 plugins 解析）：带 user_config_schema
  // 时渲染配置分节（批598E；未声明 user_config 的包不下发该字段=零噪声）
  admin?: PluginAdminView | null;
  // 单包对账诊断（宿主按 detailName 从 store 的 plugins 解析）
  diagnostics: PluginDiagnosticView[];
  onClose: () => void;
}) {
  const navigate = useAssetNav((s) => s.navigate);
  return (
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
      onClose={onClose}
      width={480}
    >
      {detail && (
        <Space direction="vertical" size={12} style={{ width: '100%' }}>
          {detail.description && <Typography.Paragraph type="secondary">{detail.description}</Typography.Paragraph>}
          <Section title="装配图">
            <AssemblyGraph p={detail} />
          </Section>
          <PluginDiagnosticsPanel variant="section" diagnostics={diagnostics} title="诊断" />
          {/* 包用户配置（批598E）：管理视图带 schema 声明才渲染；config_incomplete 徽标
              已在诊断 chips（同码），此处不重复。key=name：切包重挂配置表单（拉取态与新初值）。 */}
          {admin?.user_config_schema?.length ? <PluginUserConfigSection key={admin.name} name={admin.name} /> : null}
          <Section title={`专家（${detail.experts.length}）`}>
            {detail.experts.map((slug) => (
              <Tag key={slug} color="blue" style={{ cursor: 'pointer' }} onClick={() => navigate('experts', slug)}>
                {slug}
              </Tag>
            ))}
          </Section>
          {(detail.chains?.length ?? 0) > 0 && (
            <Section title={`工作流（${detail.chains!.length}）`}>
              {detail.chains!.map((slug) => (
                <Tag key={slug} color="geekblue" style={{ cursor: 'pointer' }} onClick={() => navigate('workflows', slug)}>
                  {slug}
                </Tag>
              ))}
            </Section>
          )}
          <Section title={`技能（${detail.skills.length}）`}>
            {detail.skills.slice(0, 30).map((n) => (
              <Tag key={n} color="cyan" style={{ cursor: 'pointer' }} onClick={() => navigate('skills', n)}>
                {n}
              </Tag>
            ))}
            {detail.skills.length > 30 && <Typography.Text type="secondary">…共 {detail.skills.length} 个</Typography.Text>}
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
          {detail.changelog && (
            <Section title="变更记录">
              <Typography.Text code>{detail.dir}/{detail.changelog}</Typography.Text>
            </Section>
          )}
        </Space>
      )}
    </Drawer>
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

// ── 装配图（分层 SVG，零依赖）：插件包 → 组成四类 → 外部依赖（凭证前提/MCP 依赖按满足态着色）──

const CAT_NODES: Array<{ key: 'experts' | 'skills' | 'mcp_manifests' | 'credential_types'; label: string; color: string }> = [
  { key: 'experts', label: '专家', color: 'var(--fn-color-brand)' },
  { key: 'skills', label: '技能', color: '#13c2c2' },
  { key: 'mcp_manifests', label: 'MCP 契约', color: '#722ed1' },
  { key: 'credential_types', label: '凭证类型', color: '#eb2f96' },
];

function AssemblyGraph({ p }: { p: PluginView }) {
  const W = 440;
  const rootY = 26;
  const catY = 108;
  const extY = 214;
  const externals: Array<{ label: string; ok: boolean }> = [
    ...p.requires_credentials.map((r) => ({ label: `凭证 ${r.type}`, ok: r.satisfied })),
    ...p.depends_mcp.map((d) => ({ label: `MCP ${d.name}${d.min_version ? ` ≥${d.min_version}` : ''}`, ok: true })),
  ];
  const slotW = W / 4;
  const catCenters = CAT_NODES.map((_, i) => slotW * i + slotW / 2);
  const extSlots = externals.length === 0 ? [] : externals.map((_, i) => (W / externals.length) * i + W / externals.length / 2);
  return (
    <svg width="100%" viewBox={`0 0 ${W} ${externals.length > 0 ? 268 : 170}`} role="img" aria-label={`${p.name} 装配图`}>
      {catCenters.map((cx, i) => (
        <line key={i} x1={W / 2} y1={rootY + 22} x2={cx} y2={catY} stroke="#d9d9d9" strokeWidth={1.2} />
      ))}
      {externals.map((e, i) => (
        <line
          key={`e${i}`}
          x1={W / 2}
          y1={catY + 22}
          x2={extSlots[i]}
          y2={extY}
          stroke={e.ok ? '#b7eb8f' : '#ffa39e'}
          strokeWidth={1.4}
          strokeDasharray={e.ok ? undefined : '4 3'}
        />
      ))}
      <g>
        <rect x={W / 2 - 70} y={rootY} width={140} height={30} rx={6} fill="var(--fn-color-brand)" />
        <text x={W / 2} y={rootY + 20} textAnchor="middle" fill="#fff" fontSize={13} fontWeight={600}>
          {p.name}{p.version ? ` v${p.version}` : ''}
        </text>
      </g>
      {CAT_NODES.map((c, i) => {
        const count = p[c.key].length;
        return (
          <g key={c.key}>
            <rect x={catCenters[i] - 46} y={catY} width={92} height={26} rx={5} fill="#fff" stroke={c.color} strokeWidth={1.2} />
            <text x={catCenters[i]} y={catY + 17} textAnchor="middle" fill={count > 0 ? c.color : '#bfbfbf'} fontSize={12}>
              {c.label} {count}
            </text>
          </g>
        );
      })}
      {externals.map((e, i) => (
        <g key={`x${i}`}>
          <rect x={extSlots[i] - 62} y={extY} width={124} height={26} rx={5} fill="#fff" stroke={e.ok ? '#95de64' : '#ff7875'} strokeWidth={1.2} strokeDasharray={e.ok ? undefined : '4 3'} />
          <text x={extSlots[i]} y={extY + 17} textAnchor="middle" fill={e.ok ? '#389e0d' : '#cf1322'} fontSize={11}>
            {e.label}{e.ok ? '' : '（缺失）'}
          </text>
        </g>
      ))}
    </svg>
  );
}
