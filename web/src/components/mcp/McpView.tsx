// MCP 工具底座管理页：server 清单（命令/enabled/工具列表/授予关系）+ 运行时启停。
// 启停语义：禁用=派发时工具不可见（Pool 进程保留，agentkit 无断连 API）；
// conf 层 enabled=false 是硬关，运行时不可启用（需改配置重启）。
// 完整版规划 Phase E：契约面（tool_manifest 声明 vs 授权差集，未声明灰色 Tag）+
// 血缘「跳转对侧」（授予专家 / 技能依赖可点跳页高亮）。
// 批次五十六 B 状态面（对标 ZCode /mcp status）：连接态徽标（探活失败错误内联）+
// 传输/目录工具数 + 工具标签按注解风险级着色（readOnly→low/destructive→high）。
// 批次一百八十七治理面：包声明 server 激活位 + 凭证绑定覆盖——热生效（池重建+Resync），
// 无需改 conf 重启；激活=开洞走 Popconfirm 确认（治理红线），不走 NL 草稿。
import { useEffect, useState } from 'react';
import { App as AntApp, Alert, Button, Card, Modal, Popconfirm, Select, Space, Spin, Switch, Tag, Tooltip, Typography } from 'antd';

import * as invApi from '../../api/inventory';
import { listCredentials } from '../../api/credentials';
import type { McpProbeView, McpServerView } from '../../types/api';
import { useAssetNav } from '../../store/assetNavStore';
import { useAssetFocus } from '../../hooks/useAssetFocus';
import { errMsg } from '../../api/client';
import { confirmOnDisable } from '../shared/confirmOnDisable';
import { useListResource } from '../../hooks/useListResource';
import { LineageDrawer } from '../lineage/LineageDrawer';
import { useAuthStore } from '../../store/authStore';
import { itemBlocked, useAssetScopeStore } from '../../store/assetScopeStore';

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
  // 用户可用面（批次六百二十六）：每张卡片的「对我启用」开关数据源。
  const role = useAuthStore((s) => s.role);
  const surface = useAssetScopeStore((s) => s.surface);
  const itemOf = useAssetScopeStore((s) => s.itemOf);
  const setSelf = useAssetScopeStore((s) => s.setSelf);
  const loadScope = useAssetScopeStore((s) => s.load);
  useEffect(() => {
    void loadScope();
  }, [loadScope]);
  const navigate = useAssetNav((s) => s.navigate);
  const focused = useAssetFocus();

  const { rows, loading, refetch: fetchList } = useListResource<McpServerView>(
    async () => (await invApi.listMcp()).servers,
    'MCP 清单加载失败',
  );

  // 治理写面（批次一百八十七）：激活位/凭证绑定热生效。激活=开洞：Popconfirm 显式
  // 确认后才调 governance 端点（文案写明影响面），不走 NL 草稿。
  const govern = (
    r: McpServerView,
    patch: { activated?: boolean; credentials?: string[]; clear_credentials?: boolean },
    okMsg: string,
  ) => {
    void invApi
      .setMcpGovernance(r.name, patch)
      .then(() => {
        message.success(okMsg);
        fetchList();
      })
      .catch((e) => message.error(errMsg(e, '操作失败')));
  };

  // 凭证绑定弹层：选项=类型通配（type:*）+ 各启用实例（type:name），来自凭证名册。
  const [credRow, setCredRow] = useState<McpServerView | null>(null);
  const [credSel, setCredSel] = useState<string[]>([]);
  const [credOpts, setCredOpts] = useState<{ label: string; value: string }[]>([]);
  // 血缘抽屉（批次三百二十三）：焦点 server 名非空 = 打开装配血缘子图。
  const [lineageFocus, setLineageFocus] = useState<string | null>(null);

  // 主动探测（批次三百二十四，对标 octop probe 调试闭环）：真实建连+目录明细。
  // 探测成功后 refetch 清单——真实建连顺带刷新了惰性探针的连接态。
  const [probing, setProbing] = useState<string | null>(null);
  const [probeRes, setProbeRes] = useState<Record<string, McpProbeView>>({});
  const probe = (r: McpServerView) => {
    setProbing(r.name);
    invApi
      .probeMcp(r.name)
      .then((v) => {
        setProbeRes((m) => ({ ...m, [r.name]: v }));
        fetchList();
      })
      .catch((e) => message.error(errMsg(e, '探测失败')))
      .finally(() => setProbing(null));
  };
  const openCredModal = (r: McpServerView) => {
    setCredRow(r);
    setCredSel(r.credentials ?? []);
    setCredOpts([]);
    void listCredentials()
      .then((v) => {
        const byType = new Map<string, string[]>();
        for (const c of v.credentials) {
          if (!c.enabled) continue;
          const list = byType.get(c.type) ?? [];
          list.push(c.name);
          byType.set(c.type, list);
        }
        setCredOpts(
          [...byType.entries()].flatMap(([t, names]) => [
            { label: `${t}:*（该类型全部启用实例）`, value: `${t}:*` },
            ...names.map((n) => ({ label: `${t}:${n}`, value: `${t}:${n}` })),
          ]),
        );
      })
      .catch((e) => message.error(errMsg(e, '凭证名册加载失败')));
  };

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
          message="MCP server 定义在 etc/config-*.yaml 的 mcp.servers 与包声明（文件管定义）；运行时启停与包 server 激活/凭证绑定走治理面即时生效。专家经 agent.yaml 的 tools.server 授予使用。"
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
                    {/* 治理面（批次一百八十七）：包声明溯源 + 激活态 + 绑定覆盖标记 */}
                    {!!r.from_pack && (
                      <Tooltip title="包声明 server：定义随包（升级不丢），激活/凭证绑定走治理面热生效">
                        <Tag color="purple" style={{ marginLeft: 6, marginRight: 0, fontSize: 11 }}>包 {r.from_pack}</Tag>
                      </Tooltip>
                    )}
                    {!!r.from_pack && !r.pack_activated && (
                      <Tooltip title="装包≠开洞：激活后才进入 MCP 池">
                        <Tag style={{ marginLeft: 6, marginRight: 0, fontSize: 11 }}>未激活</Tag>
                      </Tooltip>
                    )}
                    {r.creds_overridden && (
                      <Tooltip title="凭证绑定被 DB 覆盖中（跟随定义可清除）">
                        <Tag color="cyan" style={{ marginLeft: 6, marginRight: 0, fontSize: 11 }}>绑定已覆盖</Tag>
                      </Tooltip>
                    )}
                  </span>
                }
                extra={
                  <Space size={4}>
                    {/* 对我启用（用户可用面）：只做减法；管理员禁用/全局停用不可操作 */}
                    {(() => {
                      const it = itemOf('mcps', r.name);
                      if (!it) return null;
                      const blocked = itemBlocked(surface, it);
                      return (
                        <Tooltip title={blocked ?? (it.self_disabled ? '我的可用面：已关闭（点击启用）' : '我的可用面：已启用（点击关闭）')}>
                          <span>
                            <Switch
                              size="small"
                              checked={!it.self_disabled}
                              disabled={!!blocked}
                              onChange={(v) => void setSelf('mcps', r.name, v)}
                            />
                          </span>
                        </Tooltip>
                      );
                    })()}
                    {/* 血缘（批次三百二十三）：谁被授予、谁依赖——焦点子图 1/2 跳 */}
                    <Tooltip title="装配血缘：哪些专家授予了该 server、哪些技能依赖它（1/2 跳焦点子图）">
                      <Button size="small" style={{ height: 20, fontSize: 11, padding: '0 8px' }} onClick={() => setLineageFocus(r.name)}>
                        血缘
                      </Button>
                    </Tooltip>
                    {/* 治理面（批次一百八十七）：包声明 server 激活/停用——激活=开洞须确认 */}
                    {!!r.from_pack && (r.pack_activated ? (
                      <Popconfirm
                        title={`停用激活「${r.name}」？`}
                        description="停用后该 server 退出池装配，工具面即刻消失（定义保留，可再激活）。"
                        okText="停用激活"
                        onConfirm={() => govern(r, { activated: false }, `已停用激活 ${r.name}`)}
                      >
                        <Button size="small" style={{ height: 20, fontSize: 11, padding: '0 8px' }}>停用激活</Button>
                      </Popconfirm>
                    ) : (
                      <Popconfirm
                        title={`激活「${r.name}」？`}
                        description="激活=开洞：该 server 将进入 MCP 池，工具面立即对已授权专家可见（热生效，无需重启）。"
                        okText="确认激活"
                        onConfirm={() => govern(r, { activated: true }, `已激活 ${r.name}（热生效）`)}
                      >
                        <Button type="primary" size="small" style={{ height: 20, fontSize: 11, padding: '0 8px' }}>激活</Button>
                      </Popconfirm>
                    ))}
                    <Tooltip
                      title={
                        role !== 'admin'
                          ? '全局运行时启停（仅管理员可改；上方开关是你的个人可用面）'
                          : r.enabled
                            ? '启用中（点击禁用）'
                            : r.overridden
                              ? '运行时已禁用（点击启用）'
                              : '配置层禁用——请改 etc 配置后重启'
                      }
                    >
                      <Switch
                        size="small"
                        checked={r.enabled}
                        disabled={(!r.enabled && !r.overridden) || role !== 'admin'}
                        onChange={(v) => toggleServer(r, v)}
                      />
                    </Tooltip>
                  </Space>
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
                  <Tooltip title="主动探测：真实建连并列举工具目录（描述/风险级/输入 schema）；stdio 慢启 server 可能需 10~20s">
                    <Button size="small" style={{ height: 20, fontSize: 11, padding: '0 8px' }}
                      loading={probing === r.name} onClick={() => probe(r)}>
                      探测
                    </Button>
                  </Tooltip>
                </div>
                {probeRes[r.name] && <ProbePanel pr={probeRes[r.name]} />}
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
                  凭证绑定：
                  {r.credentials?.length ? (
                    <span>{r.credentials.join('、')}</span>
                  ) : (
                    <span>（未绑定——安全默认，装包不引凭证）</span>
                  )}
                  <Button type="link" size="small" style={{ padding: '0 0 0 6px', fontSize: 11, height: 'auto' }}
                    onClick={() => openCredModal(r)}>
                    绑定
                  </Button>
                  {r.creds_overridden && (
                    <Button type="link" size="small" style={{ padding: 0, fontSize: 11, height: 'auto' }}
                      onClick={() => govern(r, { clear_credentials: true }, `已清除 ${r.name} 绑定覆盖（回定义）`)}>
                      清除覆盖
                    </Button>
                  )}
                </Typography.Text>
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
        {/* 凭证绑定弹层（批次一百八十七）：整体替换覆盖；清除走卡片上的「清除覆盖」（回定义） */}
        <Modal
          title={credRow ? `绑定凭证 → ${credRow.name}` : '绑定凭证'}
          open={!!credRow}
          onCancel={() => setCredRow(null)}
          onOk={() => {
            if (!credRow) return;
            const r = credRow;
            setCredRow(null);
            govern(r, { credentials: credSel }, `已更新 ${r.name} 凭证绑定（热生效）`);
          }}
          okText="保存绑定"
          width={480}
        >
          <Typography.Paragraph type="secondary" style={{ fontSize: 12 }}>
            引用形态 <code>type:*</code>=该类型全部启用实例，<code>type:name</code>=指定实例；
            保存即重物化凭证并热换 MCP 池。仅 stdio 传输支持凭证引用（HTTP 走 headers $ENV）。
          </Typography.Paragraph>
          <Select
            mode="multiple"
            style={{ width: '100%' }}
            placeholder="选择凭证类型通配或实例（可空=不注入任何凭证）"
            value={credSel}
            onChange={setCredSel}
            options={credOpts}
            optionFilterProp="label"
          />
        </Modal>
        <LineageDrawer focus={lineageFocus} onClose={() => setLineageFocus(null)} />
      </Space>
    </div>
  );
}

// prettySchema JSON schema 原文美化（解析失败原样返回——展示面不丢信息）。
function prettySchema(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return raw;
  }
}

// ProbePanel 探测结果面板（批次三百二十四，对标 octop「探测成功就地展开工具清单」，
// 比 octop 多一层：输入 schema 折叠可读——serverkit 时代起 schema 只在服务端自证，
// 控制台首次可见）。状态+耗时+错误分类/授权入口 + 工具明细（描述/风险级/schema）。
function ProbePanel({ pr }: { pr: McpProbeView }) {
  const meta = STATUS_META[pr.status];
  return (
    <div
      style={{
        border: '1px solid var(--fn-border-tertiary, #f0f0f0)',
        borderRadius: 8,
        padding: '6px 8px',
        marginBottom: 6,
        background: 'var(--fn-bg-quaternary, rgba(0,0,0,0.02))',
      }}
    >
      <Space size={6} wrap>
        <Typography.Text strong style={{ fontSize: 11 }}>探测结果</Typography.Text>
        {meta && (
          <Tag color={meta.color} style={{ marginRight: 0, fontSize: 11 }}>
            {meta.text}
            {pr.status === 'failed' && pr.failure_kind ? `·${pr.failure_kind}` : ''}
          </Tag>
        )}
        <Typography.Text type="secondary" style={{ fontSize: 11 }}>
          {pr.elapsed_ms}ms · 目录 {pr.tool_count} 工具
        </Typography.Text>
        {pr.status === 'authorization_required' && pr.auth_url && (
          <Button type="primary" size="small" style={{ height: 18, fontSize: 11, padding: '0 6px' }}
            onClick={() => window.open(pr.auth_url, '_blank', 'noopener')}>
            去授权
          </Button>
        )}
      </Space>
      {pr.status === 'failed' && pr.last_error && (
        <Typography.Text type="danger" style={{ fontSize: 11, display: 'block', marginTop: 2 }}>
          {pr.last_error}
        </Typography.Text>
      )}
      {pr.tools.map((t) => (
        <div key={t.name} style={{ fontSize: 11, marginTop: 4 }}>
          <Space size={4}>
            <Typography.Text code style={{ fontSize: 11 }}>{t.name}</Typography.Text>
            {t.risk && (
              <Tag color={RISK_COLOR[t.risk]} style={{ marginRight: 0, fontSize: 10, lineHeight: '16px' }}>
                {t.risk}
              </Tag>
            )}
          </Space>
          {t.description && (
            <Typography.Text type="secondary" style={{ fontSize: 11, display: 'block' }}>
              {t.description}
            </Typography.Text>
          )}
          {t.input_schema && (
            <details style={{ marginTop: 2 }}>
              <summary style={{ fontSize: 10, color: 'var(--fn-text-quaternary, #999)', cursor: 'pointer' }}>
                输入 schema
              </summary>
              <pre
                style={{
                  fontSize: 10, margin: '2px 0 0', padding: 6,
                  background: 'var(--fn-bg-container, #fff)', borderRadius: 6,
                  maxHeight: 160, overflow: 'auto', whiteSpace: 'pre-wrap',
                }}
              >
                {prettySchema(t.input_schema)}
              </pre>
            </details>
          )}
        </div>
      ))}
    </div>
  );
}
