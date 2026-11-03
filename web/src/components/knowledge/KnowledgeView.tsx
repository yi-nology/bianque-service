// 知识页（K2→批次二百三十四行业对标升级）：行业主流（Dify/FastGPT/RAGFlow）知识库页
// 的第一公民是「文档为中心的管理面」，此前本页只有检索一个功能。本版三面：
// ①状态显形（后端形态/语料构成/飞轮治理——替代硬编码「TF-IDF 检索」文案，生产 hybrid
//   形态下文案失实在案）；
// ②召回测试（检索 playground，topK 可调+heading 出处+分值口径提示）；
// ③文档管理（清单/详情+切块只读预览/新建/删除；切块与索引侧同源状态机 agentkit
//   ChunkPreview，预览与实际索引不分叉）。写面 admin 限定（后端 requireAdmin 同源）。
import { App as AntApp, Alert, Button, Card, Collapse, Drawer, Empty, Input, List, Modal, Segmented, Select, Space, Table, Tag, Typography, Upload } from 'antd';
import { CloudUploadOutlined, FileTextOutlined, PlusOutlined, ReloadOutlined, SearchOutlined } from '@ant-design/icons';
import { useEffect, useState } from 'react';
import {
  createKnowledgeDoc,
  deleteKnowledgeDoc,
  getKnowledgeDoc,
  getKnowledgeStatus,
  listKnowledgeDocs,
  promoteKnowledgeDoc,
  searchKnowledge,
  type KnowledgeDocContentView,
  type KnowledgeDocView,
  type KnowledgeSearchView,
  type KnowledgeStatusView,
} from '../../api/knowledge';
import { useAuthStore } from '../../store/authStore';
import { errMsg } from '../../api/client';
import { fmtDateTime } from '../../utils/datetime';
import { BianqueEmpty } from '../shared/BianqueEmpty';
import { toTeamOptions, useTeamInfos } from '../../hooks/useTeamInfos';
import { usePageHeaderStore } from '../../store/pageHeaderStore';
import Markdown from '../timeline/Markdown';
import { KnowledgeInsightsView } from './KnowledgeInsightsView';
import { KnowledgeGroupsView } from './KnowledgeGroupsView';

// 后端形态徽标（与 run_knowledge.go boot 日志口径同源；disabled 红）
const BACKEND_META: Record<string, { label: string; color: string }> = {
  hybrid: { label: 'hybrid 检索（milvus 向量 + TF-IDF 词料，RRF 融合）', color: 'geekblue' },
  milvus: { label: '向量检索（milvus）', color: 'purple' },
  local: { label: 'TF-IDF 检索（local，零依赖）', color: 'default' },
  disabled: { label: '知识库未启用', color: 'red' },
};

const fmtSize = (n: number) => (n < 1024 ? `${n} B` : `${(n / 1024).toFixed(1)} KB`);

// 标题行槽的 owner 令牌（本视图独占；换视图时旧 owner 的清理不碰新 owner 的内容）。
const KNOWLEDGE_HEADER_OWNER = 'knowledge';

export function KnowledgeView() {
  const { message, modal } = AntApp.useApp();
  const role = useAuthStore((s) => s.role);
  const isAdmin = role === 'admin';
  // 团队档（批次二百三十九）：admin 可选任意团队或全局；非 admin 本队列表（写面
  // 后端限本队团队长，普通成员创建团队档会被 403 明示）
  const teams = useTeamInfos(true);
  const canWrite = isAdmin || teams.length > 0;

  // 状态显形面
  const [status, setStatus] = useState<KnowledgeStatusView | null>(null);
  const [tab, setTab] = useState<'recall' | 'docs' | 'insights' | 'groups'>('recall');
  // 文档管理面内的视图切换：清单（逐篇）/ 按组聚合（治理台，批次四百四十九 A2）
  const [docsView, setDocsView] = useState<'list' | 'groups'>('list');
  // Tab 切换器发布到**页面标题行右侧**（octop PageShell 的 pathTabs 槽）——此前它长在
  // 内容区里（检索卡下方），与工作流页同款改造。
  const publish = usePageHeaderStore((s) => s.publish);
  const clear = usePageHeaderStore((s) => s.clear);

  // 召回测试面
  const [q, setQ] = useState('');
  const [topK, setTopK] = useState(8);
  // 检索路选择（批三百一十五 R10 对拍）：同题双路取样比 Top3 重合度——mode_used
  // 回显实有路（请求 vector 但向量面缺席=回退实有路，标签不冒充）。
  const [mode, setMode] = useState<string>('hybrid');
  const [data, setData] = useState<KnowledgeSearchView | null>(null);
  const [searching, setSearching] = useState(false);

  // 文档管理面
  const [docs, setDocs] = useState<KnowledgeDocView[]>([]);
  const [docsLoading, setDocsLoading] = useState(false);
  const [docsTotal, setDocsTotal] = useState(0);
  const [page, setPage] = useState(1);
  // 每页条数固定（批次四百四十九：服务端分页；页大小可调会再增一个交互位，此处不必要）
  const pageSize = 20;
  const [filter, setFilter] = useState('');
  const [detail, setDetail] = useState<KnowledgeDocContentView | null>(null);
  const [detailOpen, setDetailOpen] = useState(false);
  // 新建弹窗
  const [createOpen, setCreateOpen] = useState(false);
  const [newName, setNewName] = useState('');
  const [newContent, setNewContent] = useState('');
  const [newTeam, setNewTeam] = useState('');
  const [submitting, setSubmitting] = useState(false);
  // 案例提升为手册（批次四百四十九 A3）：详情抽屉里的提升弹窗
  const [promoteOpen, setPromoteOpen] = useState(false);
  const [promoteName, setPromoteName] = useState('');
  const [promoteContent, setPromoteContent] = useState('');
  const [promoteDeleteSrc, setPromoteDeleteSrc] = useState(false);
  const [promoting, setPromoting] = useState(false);
  // 当前详情文档对应的源案例路径（提升面用）
  const [promoteSource, setPromoteSource] = useState('');

  const refreshStatus = () => {
    void getKnowledgeStatus().then(setStatus).catch(() => undefined);
  };
  // 文档清单走**服务端分页 + 服务端过滤**（批次四百四十九）：生产 5998 篇时
  // 全量直返 5.5s/1.4MB ⇒ 浏览器渲染 5998 行直接崩页。
  const refreshDocs = () => {
    setDocsLoading(true);
    void listKnowledgeDocs(page, pageSize, filter.trim())
      .then((r) => {
        setDocs(r.docs ?? []);
        setDocsTotal(r.total ?? 0);
      })
      .catch(() => message.error('文档清单加载失败'))
      .finally(() => setDocsLoading(false));
  };
  // Tab 切换器发布到**页面标题行右侧**（octop PageShell 的 pathTabs 槽）——此前它长在
  // 内容区里（检索卡下方），与工作流页同款改造。放在 docs 声明之后（标签里的文档数
  // 取自 docs.length）。
  useEffect(() => {
    publish(
      KNOWLEDGE_HEADER_OWNER,
      <Segmented
        size="small"
        value={tab}
        onChange={(v) => setTab(v as 'recall' | 'docs' | 'insights' | 'groups')}
        options={[
          { label: '召回测试', value: 'recall' },
          { label: `文档管理 ${docsTotal > 0 ? `(${docsTotal})` : ''}`, value: 'docs' },
          { label: '检索观测', value: 'insights' },
          { label: '知识组', value: 'groups' },
        ]}
      />,
    );
    return () => clear(KNOWLEDGE_HEADER_OWNER);
  }, [tab, docsTotal, publish, clear]);
  useEffect(() => {
    refreshStatus();
    refreshDocs();
    // 首屏同时拉一次检索元信息（空 q=仅 enabled/total_docs）——与旧版同语义。
    // role 进依赖：匿名 401 → 登录成功后本组件不重挂载，必须随身份变化重拉，
    // 否则登录后仍显示「知识库未启用」（真机视检在案）。
    void searchKnowledge('')
      .then(setData)
      .catch(() => undefined);
  }, [role]); // eslint-disable-line react-hooks/exhaustive-deps

  // 过滤词/页码变化 ⇒ 重新拉当页（服务端过滤+分页；批次四百四十九）。
  // 过滤词做 300ms 去抖（打字即请求会打满 5998 篇扫描）。
  useEffect(() => {
    if (tab !== 'docs') return;
    const t = setTimeout(() => refreshDocs(), filter.trim() ? 300 : 0);
    return () => clearTimeout(t);
  }, [page, pageSize, filter, tab]); // eslint-disable-line react-hooks/exhaustive-deps

  const runSearch = (query: string, k: number, m: string = mode) => {
    if (!query.trim()) return;
    setSearching(true);
    void searchKnowledge(query, k, m)
      .then(setData)
      .catch((e) => message.error(errMsg(e, '检索失败')))
      .finally(() => setSearching(false));
  };

  const openDetail = (path: string) => {
    void getKnowledgeDoc(path)
      .then((v) => {
        setDetail(v);
        setDetailOpen(true);
      })
      .catch((e) => message.error(errMsg(e, '文档加载失败')));
  };

  const doCreate = async () => {
    if (!newName.trim() || !newContent.trim()) {
      message.warning('名称与内容都要有');
      return;
    }
    setSubmitting(true);
    try {
      await createKnowledgeDoc(newName.trim(), newContent, isAdmin ? newTeam : (newTeam || teams[0]?.slug || ''));
      message.success('已创建并进索引');
      setCreateOpen(false);
      setNewName('');
      setNewContent('');
      setNewTeam('');
      refreshStatus();
      refreshDocs();
    } catch (e) {
      message.error(errMsg(e, '创建失败'));
    } finally {
      setSubmitting(false);
    }
  };

  const doDelete = (d: KnowledgeDocView) => {
    modal.confirm({
      title: `删除文档「${d.name}」？`,
      content: '将从知识目录删除并同步移除向量面索引；不可恢复。',
      okButtonProps: { danger: true },
      okText: '删除',
      onOk: async () => {
        try {
          const r = await deleteKnowledgeDoc(d.path);
          message.success(r.vector_removed ? '已删除（向量面同步移除）' : '已删除');
          refreshStatus();
          refreshDocs();
        } catch (e) {
          message.error(errMsg(e, '删除失败'));
        }
      },
    });
  };

  // 文档已由**服务端**过滤+分页（批次四百四十九）⇒ 前端不再本地过滤。
  const visibleDocs = docs;
  const backend = BACKEND_META[status?.backend ?? ''] ?? BACKEND_META.local;

  // 「提升为手册」（批次四百四十九 A3）：案例内容预填进弹窗（可编辑）→ 落
  // knowledge 根成手册。预填内容由服务端剥脚手架（case 详情正文）——前端只负责
  // 展示与可编辑，不自己剥（脚手架口径单源在后端）。
  const openPromote = (path: string, content: string) => {
    setPromoteSource(path);
    setPromoteName('');
    setPromoteContent(content);
    setPromoteDeleteSrc(false);
    setPromoteOpen(true);
  };

  const doPromote = async () => {
    if (!promoteName.trim()) {
      message.warning('给手册起个名字');
      return;
    }
    setPromoting(true);
    try {
      const r = await promoteKnowledgeDoc(promoteSource, promoteName.trim(), promoteContent, promoteDeleteSrc);
      message.success(`已提升为手册「${r.path}」`);
      setPromoteOpen(false);
      setDetailOpen(false);
      refreshStatus();
      refreshDocs();
    } catch (e) {
      message.error(errMsg(e, '提升失败'));
    } finally {
      setPromoting(false);
    }
  };

  // 零命中补料（批次四百四十九 A1）：query 预填进新建弹窗当素材。
  const prefillCreate = (query: string) => {
    setTab('docs');
    setDocsView('list');
    setCreateOpen(true);
    setNewName('');
    setNewContent(`# ${query}\n\n> 来源：检索零命中（${query}）\n\n`);
    setNewTeam('');
  };

  return (
    <div className="page">
      {/* 状态显形面：后端形态/语料构成/飞轮治理（对标 Dify 知识库设置概要） */}
      <Card size="small">
        <Space wrap size={16} align="center">
          <Tag color={backend.color}>{status?.enabled ? backend.label : '知识库未启用'}</Tag>
          {status?.enabled && (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              文档 {status.total_docs} 篇（案例 {status.cases_docs} · 手册 {status.manual_docs}）· 知识组 {status.group_count}
              {status.flywheel_cap > 0 ? `（飞轮同组上限 ${status.flywheel_cap}）` : ''}
              {status.embedding_model ? ` · ${status.embedding_model}${status.embedding_dim ? `/${status.embedding_dim}d` : ''}` : ''}
            </Typography.Text>
          )}
        </Space>
        {status && !status.enabled && (
          <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginTop: 8 }}>
            配置 etc/config-*.yaml 的 knowledge.dir 后重启即启用；会话成功后自动归档为知识案例。
          </Typography.Text>
        )}
      </Card>

      {tab === 'recall' && (
        <>
          <Card size="small">
            <Space.Compact style={{ width: '100%' }}>
              <Input
                size="large"
                placeholder="检索运维知识、历史案例处理经验…（回车检索）"
                prefix={<SearchOutlined />}
                value={q}
                onChange={(e) => setQ(e.target.value)}
                onPressEnter={() => runSearch(q, topK)}
                allowClear
              />
              <Button size="large" type="primary" loading={searching} onClick={() => runSearch(q, topK)}>
                检索
              </Button>
            </Space.Compact>
            <Space style={{ marginTop: 8 }} align="center">
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                检索路
              </Typography.Text>
              <Segmented
                size="small"
                value={mode}
                onChange={(v) => {
                  const m = v as string;
                  setMode(m);
                  if (q.trim()) runSearch(q, topK, m);
                }}
                options={[
                  { label: 'hybrid', value: 'hybrid' },
                  { label: 'vector', value: 'vector' },
                  { label: 'keyword', value: 'keyword' },
                ]}
              />
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                命中数
              </Typography.Text>
              <Segmented
                size="small"
                value={topK}
                onChange={(v) => {
                  setTopK(v as number);
                  if (q.trim()) runSearch(q, v as number);
                }}
                options={[8, 16, 32].map((n) => ({ label: n, value: n }))}
              />
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                分值为后端内部口径（hybrid=RRF 融合分），跨后端不可横比
              </Typography.Text>
            </Space>
          </Card>

          {data && !data.enabled && (
            <Alert type="info" showIcon style={{ marginTop: 12 }} message="知识库未启用" description="配置 etc/config-*.yaml 的 knowledge.dir 后重启即启用。" />
          )}

          <Card
            size="small"
            title={
              q
                ? `「${q}」命中 ${data?.hits.length ?? 0} 条`
                : '输入检索词开始'
            }
            extra={
              data?.mode_used ? (
                <Tag>{`实有路 ${data.mode_used}${data.mode_used !== mode ? '（请求路缺席已回退）' : ''}`}</Tag>
              ) : undefined
            }
            style={{ marginTop: 12 }}
          >
            {!q ? (
              // 空态紧凑化 + 补引导文案（批次四百六十九）：此前是「插画 + 上下 24px
              // 留白」的大号空态（实弹：空态区高 300px，比一条命中结果还高），
              // 且**没有任何文字** ⇒ 用户不知道要做什么。⇒ 紧凑插画 + 明确引导。
              <div className="bq-table-empty">
                <BianqueEmpty size="compact" />
                <Typography.Text type="secondary">
                  输入检索词开始——支持自然语言提问，检索范围含知识文档与历史案例
                </Typography.Text>
              </div>
            ) : (data?.hits.length ?? 0) === 0 ? (
              <Typography.Text type="secondary">{searching ? '检索中…' : '无命中——换个说法或检查知识库内容。'}</Typography.Text>
            ) : (
              <List
                dataSource={data?.hits ?? []}
                renderItem={(h) => (
                  <List.Item
                    style={{ cursor: 'pointer' }}
                    onClick={() => openDetail(h.doc)}
                  >
                    <div style={{ width: '100%' }}>
                      <div style={{ display: 'flex', alignItems: 'center', gap: 8, flexWrap: 'wrap' }}>
                        <Typography.Text strong className="mono" style={{ fontSize: 13 }}>
                          {h.doc}
                        </Typography.Text>
                        {h.heading && <Tag color="blue">{h.heading}</Tag>}
                        {/* 4 位小数：hybrid RRF 融合分与 TF-IDF 分都是小数量级，3 位会截成 0.000（视检在案） */}
                        <Tag style={{ marginLeft: 'auto' }}>{h.score.toFixed(4)}</Tag>
                      </div>
                      <Typography.Paragraph type="secondary" style={{ marginTop: 4, marginBottom: 0, fontSize: 12, whiteSpace: 'pre-wrap' }}>
                        {h.snippet}
                      </Typography.Paragraph>
                    </div>
                  </List.Item>
                )}
              />
            )}
          </Card>
        </>
      )}

      {tab === 'docs' && docsView === 'groups' && <KnowledgeGroupsView canWrite={canWrite} />}

      {tab === 'docs' && docsView === 'list' && (
        <Card
          size="small"
          title={`文档清单（案例 ${status?.cases_docs ?? 0} · 手册 ${status?.manual_docs ?? 0}）`}
          extra={
            <Space>
              <Segmented
                size="small"
                value={docsView}
                onChange={(v) => setDocsView(v as 'list' | 'groups')}
                options={[
                  { label: '逐篇清单', value: 'list' },
                  { label: '按组聚合', value: 'groups' },
                ]}
              />
              <Input
                size="small"
                allowClear
                prefix={<SearchOutlined />}
                placeholder="过滤名称/标题/组"
                style={{ width: 200 }}
                value={filter}
                // 过滤走服务端 ⇒ 改词回第 1 页（否则可能停在不存在的页码上）
                onChange={(e) => {
                  setFilter(e.target.value);
                  setPage(1);
                }}
              />
              <Button size="small" icon={<ReloadOutlined />} onClick={refreshDocs} />
              {canWrite && (
                <Button size="small" type="primary" icon={<PlusOutlined />} onClick={() => setCreateOpen(true)}>
                  新建
                </Button>
              )}
            </Space>
          }
        >
          {status && !status.enabled ? (
            <Empty description="知识库未启用" />
          ) : (
            <Table<KnowledgeDocView>
              size="small"
              rowKey="path"
              loading={docsLoading}
              dataSource={visibleDocs}
              pagination={{
                current: page,
                pageSize,
                total: docsTotal,
                showSizeChanger: false,
                showTotal: (n) => `共 ${n} 篇`,
                onChange: (p) => setPage(p),
              }}
              columns={[
                {
                  title: '标题',
                  dataIndex: 'title',
                  ellipsis: true,
                  render: (v: string, d) => (
                    <a onClick={() => openDetail(d.path)}>{v || d.name}</a>
                  ),
                },
                { title: '文档', dataIndex: 'name', width: 220, ellipsis: true, className: 'mono' },
                {
                  title: '作用域',
                  dataIndex: 'team_slug',
                  width: 110,
                  render: (v: string) => (v ? <Tag color="purple">团队 {v}</Tag> : <Tag>全局</Tag>),
                },
                {
                  title: '来源',
                  dataIndex: 'source',
                  width: 80,
                  render: (v: string) => (v === 'cases' ? <Tag color="cyan">飞轮案例</Tag> : <Tag>手册</Tag>),
                },
                {
                  title: '知识组',
                  dataIndex: 'group',
                  width: 160,
                  ellipsis: true,
                  render: (v: string) => (v ? <Typography.Text type="secondary" style={{ fontSize: 12 }}>{v}</Typography.Text> : '-'),
                },
                { title: '大小', dataIndex: 'size_bytes', width: 90, render: (v: number) => fmtSize(v) },
                {
                  title: '更新',
                  dataIndex: 'updated_at',
                  width: 150,
                  render: (v: number) => <Typography.Text type="secondary" style={{ fontSize: 12 }}>{fmtDateTime(new Date(v * 1000).toISOString())}</Typography.Text>,
                },
                {
                  title: '操作',
                  key: 'ops',
                  width: 190,
                  render: (_, d) =>
                    isAdmin || (d.team_slug && teams.some((t) => t.slug === d.team_slug)) ? (
                      <Space size={0}>
                        <Button size="small" type="link" onClick={() => openDetail(d.path)}>
                          查看
                        </Button>
                        {/* 提升为手册（批次四百四十九 A3）：只对飞轮案例开放——手册提升手册无意义 */}
                        {d.source === 'cases' && (
                          <Button
                            size="small"
                            type="link"
                            icon={<FileTextOutlined />}
                            onClick={() => openPromote(d.path, d.title)}
                          >
                            提升
                          </Button>
                        )}
                        <Button size="small" type="link" danger onClick={() => doDelete(d)}>
                          删除
                        </Button>
                      </Space>
                    ) : null,
                },
              ]}
            />
          )}
        </Card>
      )}

      {tab === 'insights' && <KnowledgeInsightsView onCreateDoc={prefillCreate} />}

      {tab === 'groups' && <KnowledgeGroupsView canWrite={canWrite} />}

      {/* 文档详情：内容预览+切块只读预览（切块与索引侧同源，预览=实际检索单元） */}
      <Drawer
        title={detail ? `${detail.name}（${detail.chunk_count} 块）` : ''}
        width="min(720px, 90vw)"
        open={detailOpen}
        onClose={() => setDetailOpen(false)}
        destroyOnClose
      >
        {detail && (
          <>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              切块=markdown 标题状态机（与索引同源）；检索以块为单位召回。
            </Typography.Text>
            <Collapse
              ghost
              size="small"
              style={{ marginTop: 8 }}
              items={[
                {
                  key: 'chunks',
                  label: `切块预览（${detail.chunk_count} 块）`,
                  children: detail.chunks.length > 0 ? (
                    <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
                      {detail.chunks.map((c, i) => (
                        <Card key={i} size="small" type="inner" title={`块 ${i + 1}`} style={{ fontSize: 12 }}>
                          <Typography.Paragraph style={{ whiteSpace: 'pre-wrap', marginBottom: 0, fontSize: 12 }}>
                            {c}
                          </Typography.Paragraph>
                        </Card>
                      ))}
                    </div>
                  ) : (
                    <Typography.Text type="secondary">空文档</Typography.Text>
                  ),
                },
                {
                  key: 'content',
                  label: '全文',
                  children: <Markdown text={detail.content} />,
                },
              ]}
              defaultActiveKey={['chunks']}
            />
          </>
        )}
      </Drawer>

      {/* 提升为手册（批次四百四十九 A3）：案例内容预填（可编辑）→ 落 knowledge 根成手册。
          正文留空时服务端取案例正文并剥掉会话脚手架——脚手架口径单源在后端。 */}
      <Modal
        title="提升为手册"
        open={promoteOpen}
        onCancel={() => setPromoteOpen(false)}
        onOk={() => void doPromote()}
        confirmLoading={promoting}
        okText="提升"
        width={640}
      >
        <Space direction="vertical" style={{ width: '100%' }} size={12}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            飞轮案例是给 agent 检索的原料（含会话脚手架），手册是给人读的成品。
            提升后落 knowledge 根，可继续编辑；同名手册不会被覆盖。
          </Typography.Text>
          <Input
            placeholder="手册名（缺省补 .md）"
            value={promoteName}
            onChange={(e) => setPromoteName(e.target.value)}
          />
          <Input.TextArea
            rows={10}
            placeholder="手册正文（留空=自动取案例正文并剥掉会话脚手架）"
            value={promoteContent}
            onChange={(e) => setPromoteContent(e.target.value)}
          />
          <label style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 12 }}>
            <input
              type="checkbox"
              checked={promoteDeleteSrc}
              onChange={(e) => setPromoteDeleteSrc(e.target.checked)}
            />
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              同时删除源案例（手册已成型，案例可清理）
            </Typography.Text>
          </label>
        </Space>
      </Modal>

      {/* 新建：粘贴文本或选本地 .md（前端读文本直传，同 JSON 端点） */}
      <Modal
        title="新建知识文档"
        open={createOpen}
        onCancel={() => setCreateOpen(false)}
        onOk={() => void doCreate()}
        confirmLoading={submitting}
        okText="创建"
        width={640}
      >
        <Space direction="vertical" style={{ width: '100%' }} size={12}>
          <Space.Compact style={{ width: '100%' }}>
            <Input
              placeholder="文档名（缺省补 .md）"
              value={newName}
              onChange={(e) => setNewName(e.target.value)}
            />
            <Select
              style={{ minWidth: 180 }}
              placeholder="作用域"
              value={isAdmin ? newTeam : newTeam || teams[0]?.slug || ''}
              onChange={(v) => setNewTeam(v)}
              options={[
                ...(isAdmin ? [{ label: '全局（knowledge 根）', value: '' }] : []),
                ...toTeamOptions(teams).map((o) => ({ ...o, label: `团队 ${o.label}` })),
              ]}
            />
          </Space.Compact>
          <Upload
            accept=".md,.markdown,text/markdown"
            maxCount={1}
            showUploadList={false}
            beforeUpload={async (file) => {
              try {
                const text = await file.text();
                setNewContent(text);
                if (!newName.trim()) setNewName(file.name);
                message.info(`已读入 ${file.name}（${fmtSize(file.size)}），确认后创建`);
              } catch {
                message.error('文件读取失败');
              }
              return false; // 阻断自动上传：内容走 JSON 端点
            }}
          >
            <Button icon={<CloudUploadOutlined />}>选本地 .md 文件读入</Button>
          </Upload>
          <Input.TextArea
            rows={12}
            placeholder="粘贴 markdown 内容…"
            value={newContent}
            onChange={(e) => setNewContent(e.target.value)}
          />
        </Space>
      </Modal>
    </div>
  );
}
