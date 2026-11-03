// 凭证管理页（凭证平面，spec 2026-09-11 §11）：实例卡片（掩码视图/启停/测试/删除）
// + 按类型 schema 动态表单 + 审计轨迹。
// 语义提醒：凭证在 MCP server 进程启动时装载（staging-at-boot），修改需重启生效。
import { App as AntApp, Alert, Button, Card, Empty, Input, Modal, Segmented, Space, Spin, Switch, Table, Tabs, Tag, Tooltip, Typography } from 'antd';
import { fmtDateTime, fmtRelative } from '../../utils/datetime';
import { PlusOutlined, ReloadOutlined, SearchOutlined, SyncOutlined } from '@ant-design/icons';
import { Fragment, useEffect, useMemo, useState } from 'react';
import * as credApi from '../../api/credentials';
import type { AuditItemView, CredentialResyncView, CredentialTypeView, CredentialView } from '../../types/api';
import { useAuthStore } from '../../store/authStore';

// 配置中心领域分组标签（对应 defs yaml 的 category 字段；空=未分组归「其他」）。
const CATEGORY_LABEL: Record<string, string> = {
  hosts: '主机接入',
  kubernetes: 'Kubernetes',
  observability: '监控与数据源',
  knowledge: '知识库',
  collab: '协作与 IM',
  itsm: '工单',
  storage: '对象存储',
  generic: '通用服务',
  devops: '研发协作',
  ai: '模型端点', // 批次二百五十七：llm_api 自带端点凭证域
  other: '其他',
};
// 分组展示顺序（未列出的组按字母序缀在后面）。
const CATEGORY_ORDER = ['hosts', 'kubernetes', 'observability', 'knowledge', 'collab', 'itsm', 'storage', 'generic', 'devops', 'ai'];
const categoryRank = (c: string) => {
  const i = CATEGORY_ORDER.indexOf(c);
  return i === -1 ? CATEGORY_ORDER.length : i;
};
import { MaturityTag } from '../shared/MaturityTag';
import { CredentialFormModal } from './CredentialFormModal';
import { errMsg } from '../../api/client';
import { confirmOnDisable } from '../shared/confirmOnDisable';

// 生效时机提示（口径源：docs/CREDENTIALS_GUIDE.md §3.3「staging 与生效时机」+ §4
// 「即时生效」条 + internal/service/credential 的 restageAll 注释）：
//   - 写操作（创建/修改/启停/删除）**已自动重物化 staging**（写-后-剪）；
//   - ssh 类消费端每次建连重读 staging → **保存即生效，无需重启**；
//   - env 绑定具体实例路径型（kubeconfig）路径在进程启动时解析 → **仍需重启 MCP server**。
// 改动落库 ≠ 生效——此前控制台只报「已更新/已创建」，不说何时生效，运维无从判断
// 该不该重启（台账 §1.5「凭证保存后的生效说明」）。此处把口径**贴在动作发生的瞬间**。
const effectHint = (type?: string) =>
  type === 'ssh' ? 'ssh 类：保存即生效（消费端每次建连重读），无需重启' : '需重启 MCP server 后生效';

export function CredentialsView() {
  const { message, modal } = AntApp.useApp();
  // 重物化是 admin-only（后端 requireAdmin 强制）——非 admin 不给入口，避免点了吃 403。
  const isAdmin = useAuthStore((s) => s.role) === 'admin';
  const [rows, setRows] = useState<CredentialView[]>([]);
  const [types, setTypes] = useState<CredentialTypeView[]>([]);
  const [audit, setAudit] = useState<AuditItemView[]>([]);
  const [loading, setLoading] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  // 表单会话：选择类型（新建第一步）或编辑目标
  const [pickOpen, setPickOpen] = useState(false);
  const [formType, setFormType] = useState<CredentialTypeView | null>(null);
  const [editing, setEditing] = useState<CredentialView | undefined>(undefined);
  // NL 草稿预填（批次一百八十三）：只含非敏感字段，secret 在表单粘贴
  const [prefill, setPrefill] = useState<{ name?: string; fields?: Record<string, string>; labels?: string[]; scope?: string } | undefined>(undefined);
  // 用一句话创建（批次一百八十三，同 chains/automations nl-draft 形态：草稿不落库，表单确认后才保存）
  const [nlText, setNlText] = useState('');
  const [nlLoading, setNlLoading] = useState(false);
  const [nlIssues, setNlIssues] = useState<string[] | null>(null);
  // 配置中心分组筛选（领域分组；全部=不过滤）+ 名称搜索
  const [catFilter, setCatFilter] = useState<string>('all');
  const [search, setSearch] = useState('');
  // 重物化（resync）结果态：逐 server 的 staged/skipped 由后端如实返回。
  const [resyncing, setResyncing] = useState(false);
  const [resyncOpen, setResyncOpen] = useState(false);
  const [resyncRows, setResyncRows] = useState<CredentialResyncView[]>([]);

  const categoryOf = (r: CredentialView) => types.find((t) => t.name === r.type)?.category || 'other';
  const kw = search.trim().toLowerCase();
  const visibleRows = rows
    .filter((r) => catFilter === 'all' || categoryOf(r) === catFilter)
    .filter((r) => !kw || r.name.toLowerCase().includes(kw));
  // 分组筛选项：按类型注册表派生（组内 0 实例也显示，保持新建入口可发现），带实例计数
  const catOptions = [
    { label: `全部 ${rows.length}`, value: 'all' },
    ...[...new Set(types.map((t) => t.category || 'other'))]
      .sort((a, b) => categoryRank(a) - categoryRank(b))
      .map((c) => ({
        label: `${CATEGORY_LABEL[c] ?? c} ${rows.filter((r) => categoryOf(r) === c).length}`,
        value: c,
      })),
  ];
  // 新建弹窗按同口径分组展示类型
  const typeGroups = useMemo(() => {
    const groups = new Map<string, CredentialTypeView[]>();
    for (const t of types) {
      const c = t.category || 'other';
      if (!groups.has(c)) groups.set(c, []);
      groups.get(c)!.push(t);
    }
    return [...groups.entries()].sort((a, b) => categoryRank(a[0]) - categoryRank(b[0]));
  }, [types]);

  const fetchList = () => {
    setLoading(true);
    void Promise.all([credApi.listCredentials(), credApi.listCredentialTypes()])
      .then(([r, t]) => {
        setRows(r.credentials ?? []);
        setTypes(t.types ?? []);
      })
      .catch(() => message.error('凭证清单加载失败'))
      .finally(() => setLoading(false));
  };

  const fetchAudit = () => {
    void credApi
      .listAudit('credential_', 50)
      .then((r) => setAudit(r.items ?? []))
      .catch(() => message.error('审计轨迹加载失败'));
  };

  useEffect(() => {
    fetchList();
    fetchAudit();
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  // 深链预填（批次一百八十六）：#/credentials?nl=<话术>&type=<类型名>——对话接入引导卡
  // 直达本页。nl 只填「用一句话创建」输入框不自动生成（确认权在用户）；hash query 不清
  // （刷新/分享回链同效）。
  useEffect(() => {
    const m = window.location.hash.match(/\?(.*)$/);
    if (!m) return;
    const params = new URLSearchParams(m[1]);
    const nl = params.get('nl')?.trim();
    if (!nl) return;
    setNlText(nl);
    const typ = params.get('type');
    void Promise.resolve().then(() =>
      message.info(typ ? `已带上对话里的话术（目标类型 ${typ}），点「生成草稿」继续` : '已带上对话里的话术，点「生成草稿」继续'),
    );
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  const typeOf = (name: string) => types.find((t) => t.name === name);

  const submitForm = (values: { name: string; fields: Record<string, string>; labels: string[]; scope: string; team_id: string }) => {
    if (!formType) return;
    setSubmitting(true);
    const done = () => {
      setSubmitting(false);
      setFormType(null);
      setEditing(undefined);
      setPrefill(undefined);
      fetchList();
      fetchAudit();
    };
    const req = editing
      ? credApi.updateCredential(editing.name, values.fields, values.labels, values.scope, values.team_id)
      : credApi.createCredential({ name: values.name, type: formType.name, fields: values.fields, labels: values.labels, scope: values.scope, team_id: values.team_id });
    void req
      .then(() => {
        // 改动落库 ≠ 生效：把「何时生效」贴在保存动作上（台账 §1.5）。
        // 类型口径取本次落库的那个（编辑看原类型，新建看表单选的类型）。
        const tName = editing ? editing.type : formType.name;
        message.success(
          `${editing ? '已更新' : '已创建'} ${values.name}（${effectHint(tName)}）`,
        );
        done();
      })
      .catch((e) => {
        setSubmitting(false);
        message.error(errMsg(e, '保存失败'));
      });
  };

  const toggle = (r: CredentialView, enabled: boolean) => {
    const apply = () =>
      void credApi
        .setCredentialEnabled(r.name, enabled)
        .then(() => {
          // 启停同样受「装载发生在进程启动时」约束——此前只有禁用分支说了这件事，
          // 启用分支不说 = 用户以为启用了就已经生效（不对称即误导）。
          message.success(
            enabled ? `已启用 ${r.name}（${effectHint(r.type)}）` : `已禁用 ${r.name}（${effectHint(r.type)}）`,
          );
          fetchList();
          fetchAudit();
        })
        .catch((e) => message.error(errMsg(e, '操作失败')));
    const staged = r.staged_servers ?? [];
    confirmOnDisable(modal, enabled, {
      title: `禁用凭证「${r.name}」？`,
      content: staged.length > 0 ? `当前已装载于 ${staged.join('、')}；禁用后下次启动不再装载。` : '禁用后下次启动不再装载。',
      okText: '禁用',
    }, apply);
  };

  // 重物化（resync）：**手动**重物化 staging。注意写操作（创建/修改/启停/删除）已各自
  // restage 过一次——本入口用于 staging 漂移、上次物化失败重试、或显式重刷全部绑定 server。
  // 判据全在后端（restageAll 逐 server 返回 staged/skipped）——界面只如实转述，
  // 不自行推断「哪个生效了」：env 路径绑定型（kubeconfig）即使重物化也要进程重启，
  // 这件事只有后端知道。
  const runResync = () => {
    setResyncing(true);
    void credApi
      .resyncCredentials()
      .then((r) => {
        const servers = r.servers ?? [];
        setResyncRows(servers);
        setResyncOpen(true);
        const staged = servers.reduce((n, s) => n + (s.staged?.length ?? 0), 0);
        const skipped = servers.reduce((n, s) => n + (s.skipped?.length ?? 0), 0);
        if (skipped > 0) message.warning(`重物化完成：${staged} 项生效，${skipped} 项未生效（见明细）`);
        else message.success(`重物化完成：${staged} 项已生效（kubeconfig 等路径绑定型仍需重启 MCP server）`);
        fetchList();
        fetchAudit();
      })
      .catch((e) => message.error(errMsg(e, '重物化失败')))
      .finally(() => setResyncing(false));
  };

  const runTest = (r: CredentialView) => {
    void credApi
      .testCredential(r.name)
      .then((res) => {
        if (!res.supported) message.info('该类型暂不支持自动测试');
        else if (res.skipped) message.info('该实例不适用此测试（如 mode=local）');
        else if (res.ok) message.success(`连通正常（${res.latency_ms}ms）`);
        else message.warning(`未连通：${res.reason ?? '未知原因'}`);
        fetchList();
        fetchAudit();
      })
      .catch((e) => message.error(errMsg(e, '测试失败')));
  };

  // OAuth2 动态授权（批次一百九十七 R8）：类型=oauth2 的实例发起授权码流（新窗跳 IdP，
  // 回调自动关闭页）；token 密封落库，授权态=masked.access_token 有无（零 regen 形态）。
  const authorize = (r: CredentialView) => {
    void credApi
      .oauthAuthorize(r.name)
      .then((res) => {
        message.info('已打开授权窗口；完成后回本页刷新查看 token 状态');
        window.open(res.auth_url, '_blank', 'noopener');
        fetchAudit();
      })
      .catch((e) => message.error(errMsg(e, '发起授权失败')));
  };

  const remove = (r: CredentialView) => {
    const staged = r.staged_servers ?? [];
    modal.confirm({
      title: `删除凭证「${r.name}」？`,
      content:
        staged.length > 0
          ? `注意：当前已装载于 ${staged.join('、')}（运行中进程不受影响，重启后失效）。此操作不可恢复。`
          : '此操作不可恢复（密文随之销毁）。',
      okText: '删除',
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: () =>
        void credApi
          .deleteCredential(r.name)
          .then(() => {
            message.success(`已删除 ${r.name}`);
            fetchList();
            fetchAudit();
          })
          .catch((e) => message.error(errMsg(e, '删除失败'))),
    });
  };

  const openEdit = (r: CredentialView) => {
    const t = typeOf(r.type);
    if (!t) {
      message.error('凭证类型未注册');
      return;
    }
    setFormType(t);
    setEditing(r);
    setPrefill(undefined);
  };

  // 用一句话创建（批次一百八十三）：LLM 产草稿→类型名册命中后回填新建表单（人工确认，
  // secret 类在表单粘贴）；issues 内联回显可改话术重试。
  const nlFill = (text: string) => {
    const t = text.trim();
    if (!t || nlLoading) return;
    setNlLoading(true);
    setNlIssues(null);
    void credApi
      .nlDraftCredential(t)
      .then((d) => {
        setNlLoading(false);
        if (!d.ok) {
          setNlIssues(d.issues ?? ['未能生成草稿']);
          return;
        }
        const ty = types.find((x) => x.name === d.type);
        if (!ty) {
          setNlIssues([`生成的类型 ${d.type} 不在当前类型名册，请刷新页面重试`]);
          return;
        }
        if (d.message) message.info(d.message);
        setPickOpen(false);
        setEditing(undefined);
        setPrefill({ name: d.name, fields: d.fields ?? {}, labels: d.labels ?? [], scope: d.scope || 'global' });
        setFormType(ty);
      })
      .catch((e) => {
        setNlLoading(false);
        setNlIssues([errMsg(e, '生成失败')]);
      });
  };

  const auditColumns = [
    { title: '时间', dataIndex: 'created_at', width: 180, render: (v: string) => fmtDateTime(v) },
    { title: '事件', dataIndex: 'type', width: 170, render: (v: string) => <Tag>{v}</Tag> },
    // 列宽契约（批次四百七十二）：弹性列必须有显式 width，否则窄容器里被压成 0 宽。
    { title: '详情', dataIndex: 'payload', width: 320, ellipsis: true, render: (v: string) => <Typography.Text style={{ fontSize: 12 }}>{v}</Typography.Text> },
  ];

  return (
    <div style={{ flex: 1, overflowY: 'auto', padding: '12px 16px' }}>
      <Space direction="vertical" size={10} style={{ width: '100%' }}>
        <Alert
          type="info"
          showIcon
          message="配置中心（集成平面）：凭据/连接/服务类集成配置，密文字段加密存储（AES-256-GCM）、任何接口不回传明文；凭证写操作会立即重物化 staging——ssh 类消费端每次建连重读，保存即生效、无需重启；kubeconfig 等路径绑定型需重启 MCP server。SSH 实例名须与目标机别名一致。"
        />
        {/* 用一句话创建（批次一百八十三，与工作流/定时任务侧 nl-draft 同构统一：
            草稿不落库，回填新建表单人工确认后才保存；token 类密钥永远在表单里粘贴，
            不进对话文本。类型覆盖=注册表名册全量（含包分发热装），接新系统零改动。 */}
        <div>
          <Space size={8} align="baseline" wrap>
            <Typography.Text strong style={{ fontSize: 12 }}>
              用一句话创建
            </Typography.Text>
            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
              可跳过——生成草稿回填新建表单后可修改，人工确认后才保存；token 等密钥请在表单里粘贴，不要写进描述
            </Typography.Text>
          </Space>
          <Input.Search
            style={{ marginTop: 4, maxWidth: 640, display: 'block' }}
            enterButton={nlLoading ? '生成中…' : '生成草稿'}
            disabled={nlLoading}
            value={nlText}
            onChange={(e) => setNlText(e.target.value)}
            onSearch={() => void nlFill(nlText)}
            maxLength={1000}
            placeholder="例：帮我配置生产 GitLab 的访问凭证，或者内网 Grafana 的 API Key"
          />
          {nlIssues && (
            <Alert
              type="error"
              showIcon
              closable
              onClose={() => setNlIssues(null)}
              style={{ marginTop: 6, maxWidth: 640 }}
              message="未能生成草稿"
              description={
                <ul style={{ margin: 0, paddingLeft: 18 }}>
                  {nlIssues.map((iss, k) => (
                    <li key={k}>{iss}</li>
                  ))}
                </ul>
              }
            />
          )}
        </div>
        <Space>
          <Button
            type="primary"
            icon={<PlusOutlined />}
            disabled={types.length === 0}
            onClick={() => { setPickOpen(true); setPrefill(undefined); }}
          >
            新建凭证
          </Button>
          <Button icon={<ReloadOutlined />} onClick={() => { fetchList(); fetchAudit(); }}>
            刷新
          </Button>
          {isAdmin && (
            <Tooltip title="手动重物化 staging：保存/启停时已自动物化过一次，此处用于 staging 漂移、上次物化失败重试，或显式重刷全部绑定 server（逐 server 返回已生效/未生效）。ssh 类消费端每次建连重读，kubeconfig 等路径绑定型仍需重启 MCP server。">
              <Button icon={<SyncOutlined />} loading={resyncing} onClick={runResync}>
                重物化
              </Button>
            </Tooltip>
          )}
          <Segmented value={catFilter} onChange={(v) => setCatFilter(v as string)} options={catOptions} />
          <Input
            allowClear
            prefix={<SearchOutlined />}
            placeholder="按名称搜索"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            style={{ width: 200 }}
          />
        </Space>
        <Spin spinning={loading}>
          <Tabs
            items={[
              {
                key: 'instances',
                label: `实例（${visibleRows.length}${catFilter === 'all' ? '' : ' / ' + rows.length}）`,
                children: (
                  <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(360px, 1fr))', gap: 8 }}>
                    {visibleRows.map((r) => {
                      const t = typeOf(r.type);
                      const staged = r.staged_servers ?? [];
                       return (
                        // 标题只留名称+类型：分类/成熟度标签下行放——头行右侧还有开关+三按钮，
                        // 全挤一行会被 antd 标题 nowrap 拦腰截断（stable 只剩 stabl，实弹在案）
                        <Card
                          key={r.name}
                          size="small"
                          title={
                            <Space size={6}>
                              <b>{r.name}</b>
                              <Tag color="blue">{r.type}</Tag>
                              {r.type === 'oauth2' && (
                                r.masked?.access_token
                                  ? <Tag color="green" style={{ marginRight: 0 }}>已授权</Tag>
                                  : <Tag style={{ marginRight: 0 }}>未授权</Tag>
                              )}
                            </Space>
                          }
                          extra={
                            <Space size={4}>
                              <Switch size="small" checked={r.enabled} onChange={(v) => toggle(r, v)} />
                              {t?.testable && (
                                <Button size="small" type="link" onClick={() => runTest(r)}>
                                  测试
                                </Button>
                              )}
                              {r.type === 'oauth2' && (
                                <Button size="small" type="link" onClick={() => authorize(r)}>
                                  {r.masked?.access_token ? '重新授权' : '去授权'}
                                </Button>
                              )}
                              <Button size="small" type="link" onClick={() => openEdit(r)}>
                                编辑
                              </Button>
                              <Button size="small" type="link" danger onClick={() => remove(r)}>
                                删除
                              </Button>
                            </Space>
                          }
                        >
                          <Space direction="vertical" size={2} style={{ width: '100%' }}>
                            {r.type === 'oauth2' && r.masked?.expires_at && (
                              <div style={{ fontSize: 11, marginBottom: 4 }}>
                                <Typography.Text type="secondary">
                                  Token 到期：{fmtRelative(r.masked.expires_at)}
                                  {new Date(r.masked.expires_at).getTime() < Date.now() && (
                                    <Typography.Text type="danger">（已过期，等待自动续期或重新授权）</Typography.Text>
                                  )}
                                </Typography.Text>
                              </div>
                            )}
                            {Object.entries(r.masked).map(([k, v]) => (
                              <Typography.Text key={k} style={{ fontSize: 12 }} type="secondary">
                                {k}: <Typography.Text code>{v}</Typography.Text>
                              </Typography.Text>
                            ))}
                            <Space size={6} wrap>
                              <Tag>{CATEGORY_LABEL[categoryOf(r)] ?? categoryOf(r)}</Tag>
                              {t && <MaturityTag maturity={t.maturity} />}
                              <TestTag ok={r.last_test_ok} has={r.has_last_test} reason={r.last_test_reason} />
                              {staged.length > 0 && <Tag color="green">已装载: {staged.join('、')}</Tag>}
                              {(r.used_by_packs ?? []).map((pk) => (
                                <Tag key={pk} color="purple" title="该包 requires_credentials 引用此凭证类型">
                                  包引用: {pk}
                                </Tag>
                              ))}
                              {(r.labels ?? []).map((l) => (
                                <Tag key={l}>{l}</Tag>
                              ))}
                            </Space>
                            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                              更新于 {fmtDateTime(r.updated_at)}
                            </Typography.Text>
                          </Space>
                        </Card>
                      );
                    })}
                    {rows.length > 0 && visibleRows.length === 0 && (
                      <div style={{ gridColumn: '1 / -1', display: 'grid', placeItems: 'center', padding: 32 }}>
                        <Empty description="没有匹配的凭证——试试切换分组或清空搜索" />
                      </div>
                    )}
                    {rows.length === 0 && !loading && <BianqueCredEmpty />}
                  </div>
                ),
              },
              {
                key: 'audit',
                label: '审计轨迹',
                children: (
                  <Table<AuditItemView>
                    scroll={{ x: 850 }}
                    size="small"
                    rowKey="id"
                    columns={auditColumns}
                    dataSource={audit}
                    pagination={{ pageSize: 10 }}
                  />
                ),
              },
            ]}
          />
        </Spin>
      </Space>

      <Modal
        title="选择凭证类型"
        open={pickOpen}
        footer={null}
        onCancel={() => setPickOpen(false)}
      >
        <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
          {typeGroups.map(([cat, ts]) => (
            <Fragment key={cat}>
              <Typography.Text type="secondary" strong style={{ fontSize: 12 }}>
                {CATEGORY_LABEL[cat] ?? cat}（{ts.length}）
              </Typography.Text>
              {ts.map((t) => (
                <Card
                  key={t.name}
                  size="small"
                  hoverable
                  onClick={() => {
                    setPickOpen(false);
                    setFormType(t);
                    setEditing(undefined);
                  }}
                  title={
                    <Space size={6}>
                      <b>{t.title}</b>
                      <Tag color="blue">{t.name}</Tag>
                      <MaturityTag maturity={t.maturity} />
                    </Space>
                  }
                >
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    字段：{t.fields.map((f) => f.title).join('、')}
                    {t.testable ? '；支持连通性测试' : ''}
                  </Typography.Text>
                </Card>
              ))}
            </Fragment>
          ))}
        </div>
      </Modal>

      {formType && (
        <CredentialFormModal
          open
          type={formType}
          initial={editing}
          prefill={prefill}
          refOptions={rows.filter((r) => r.enabled)}
          submitting={submitting}
          onOk={submitForm}
          onCancel={() => {
            setFormType(null);
            setEditing(undefined);
            setPrefill(undefined);
          }}
        />
      )}

      {/* 重物化结果（逐 server）：判据全在后端返回——界面不自行推断哪个生效了。 */}
      <Modal
        title="重物化结果"
        open={resyncOpen}
        footer={null}
        onCancel={() => setResyncOpen(false)}
        width={720}
      >
        {resyncRows.length === 0 ? (
          <Typography.Text type="secondary">无已绑定 server 的凭证——没有可重物化的 staging 面。</Typography.Text>
        ) : (
          <Table<CredentialResyncView>
            size="small"
            rowKey="server"
            pagination={false}
            scroll={{ x: 820 }}
            dataSource={resyncRows}
            columns={[
              { title: 'Server', dataIndex: 'server', width: 180 },
              {
                // 列宽契约（批次四百七十二）：无 width 列在窄容器里会被压成 0 宽。
                title: '绑定凭证',
                dataIndex: 'refs',
                width: 200,
                render: (v: string[]) => (v?.length ? v.join('、') : '—'),
              },
              {
                title: '已生效',
                dataIndex: 'staged',
                width: 160,
                render: (v: string[]) => (v?.length ? v.join('、') : '—'),
              },
              {
                title: '未生效',
                dataIndex: 'skipped',
                render: (v: string[]) =>
                  v?.length ? (
                    <Space size={4} wrap>
                      {v.map((s) => (
                        <Tag key={s} color="orange" title={s}>
                          {s}
                        </Tag>
                      ))}
                    </Space>
                  ) : (
                    '—'
                  ),
              },
            ]}
          />
        )}
        <Typography.Text type="secondary" style={{ fontSize: 11 }}>
          「已生效」= staging 已重物化，ssh 类消费端下次建连即读到新值；kubeconfig 等路径绑定型新增实例仍需重启 MCP server。
        </Typography.Text>
      </Modal>
    </div>
  );
}

function TestTag({ ok, has, reason }: { ok?: boolean; has?: boolean; reason?: string }) {
  if (!has) return <Tag>未测试</Tag>;
  if (reason && reason.includes('前置字段未填')) return <Tag title={reason}>不适用</Tag>;
  return (
    <Tag color={ok ? 'green' : 'red'} title={reason}>
      {ok ? '连通正常' : '未连通'}
    </Tag>
  );
}

function BianqueCredEmpty() {
  return (
    <div style={{ gridColumn: '1 / -1', display: 'grid', placeItems: 'center', padding: 48 }}>
      <Empty description="还没有凭证——先在上方新建一条 SSH 凭证接入目标机" />
    </div>
  );
}
