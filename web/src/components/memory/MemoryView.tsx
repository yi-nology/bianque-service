// 记忆档案页（批次八十分层记忆平面，admin-only）：锚点聚合卡 + 事实卡表（状态过滤）
// + needs_review 裁决/作废/人工补录。召回与 memory_search 工具在服务端，本页是治理面。
import { App as AntApp, Button, Card, Col, Divider, Drawer, Flex, Form, Input, Modal, Popconfirm, Row, Select, Space, Table, Tabs, Tag, Typography } from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useCallback, useEffect, useRef, useState } from 'react';
import { errMsg } from '../../api/client';
import {
  createMemoryAtom,
  deprecateMemoryAtom,
  generateSubjectPage,
  getSubjectPage,
  listMemoryAtoms,
  listMemorySubjects,
  resolveMemoryAtom,
  saveSubjectNotes,
} from '../../api/memory';
import type { CreateMemoryAtomReq, MemoryAtomView, MemorySubjectView, MemorySubjectPageView } from '../../api/memory';
import { toTeamOptions, useTeamInfos } from '../../hooks/useTeamInfos';
import { useAssetNav } from '../../store/assetNavStore';
import Markdown from '../timeline/Markdown';
import { BianqueEmpty } from '../shared/BianqueEmpty';
import { fmtDateTime } from '../../utils/datetime';

const STATUS_TAG: Record<string, { color: string; label: string }> = {
  active: { color: 'green', label: '生效' },
  needs_review: { color: 'orange', label: '待裁决' },
  superseded: { color: 'purple', label: '已被更正' },
  deprecated: { color: 'default', label: '已作废' },
};

const IMPORTANCE_COLOR: Record<string, string> = { high: 'red', medium: 'gold', low: 'default' };
const IMPORTANCE_LABEL: Record<string, string> = { high: '高', medium: '中', low: '低' };

interface AddFormValues {
  subject_kind: string;
  subject: string;
  assertion: string;
  quote?: string;
  kind: string;
  importance: string;
  team_id?: string;
}

// 深链解析（批次二百二十一）：两种形态——
//   #/memory?subject=<kind>:<subject>            （直访形态；会话页画像入口写入）
//   #/settings?tab=memory&subject=<kind>:<subject>（assetNav 翻译后落地形态：memory 属
//    设置组，hash 会被翻译为 settings?tab，subject 经翻译层透传保留）
// subject 值可含冒号（IPv6），按首个冒号切分；kind 限 host|cluster（与后端画像锚点
// 校验一致，global 无画像语义）。纯函数导出供测试。
export function parseSubjectDeepLink(hash: string): { subject_kind: 'host' | 'cluster'; subject: string } | null {
  const m = hash.match(/^#\/(?:memory|settings\?tab=memory)[?&]subject=([^&]+)$/);
  if (!m) return null;
  const idx = m[1].indexOf(':');
  if (idx <= 0) return null;
  const kind = decodeURIComponent(m[1].slice(0, idx));
  const subject = decodeURIComponent(m[1].slice(idx + 1));
  if ((kind !== 'host' && kind !== 'cluster') || !subject.trim()) return null;
  return { subject_kind: kind, subject };
}

export function MemoryView() {
  const { message, modal } = AntApp.useApp();
  const [subjects, setSubjects] = useState<MemorySubjectView[]>([]);
  const [items, setItems] = useState<MemoryAtomView[]>([]);
  const [total, setTotal] = useState(0);
  const [loading, setLoading] = useState(false);
  const [statusTab, setStatusTab] = useState('active');
  const [subjectFilter, setSubjectFilter] = useState<{ subject_kind?: string; subject?: string }>({});
  const [page, setPage] = useState(1);
  const [addOpen, setAddOpen] = useState(false);
  const [form] = Form.useForm<AddFormValues>();
  // 补录挂团（批次一百六十八）：admin=全量名册；空=全局经验（可见性 global∪本队）。
  const teamOptions = toTeamOptions(useTeamInfos(true));
  // 患者画像抽屉（批次八十一）：锚点卡「画像」入口打开；内容=画像 markdown+人工备注。
  const [pageSubject, setPageSubject] = useState<MemorySubjectView | null>(null);
  const [profile, setProfile] = useState<MemorySubjectPageView | null>(null);
  const [pageLoading, setPageLoading] = useState(false);
  const [notesDraft, setNotesDraft] = useState('');
  const [pageBusy, setPageBusy] = useState(false);

  const openPage = async (s2: MemorySubjectView) => {
    setPageSubject(s2);
    setPageLoading(true);
    try {
      const res = await getSubjectPage(s2.subject_kind, s2.subject);
      setProfile(res);
      setNotesDraft(res.user_notes ?? '');
      // 锚点聚合补拉：深链入口只有 kind+subject（无卡数），统一在此找回真实聚合
      // 供抽屉头部「N 条生效事实卡」；聚合接口失败不打扰（卡数显示为 0 的瑕疵可忍）。
      try {
        const list = await listMemorySubjects();
        const fresh = (list.items ?? []).find(
          (x) => x.subject_kind === s2.subject_kind && x.subject === s2.subject,
        );
        if (fresh) setPageSubject(fresh);
      } catch {
        /* 聚合是元信息增益面 */
      }
    } catch (e) {
      message.error(errMsg(e, '画像加载失败'));
      setProfile(null);
    } finally {
      setPageLoading(false);
    }
  };
  const regenPage = async () => {
    if (!pageSubject) return;
    setPageBusy(true);
    try {
      const res = await generateSubjectPage(pageSubject.subject_kind, pageSubject.subject);
      setProfile(res);
      message.success(res.mock ? '已生成（mock 占位画像）' : '画像已更新');
      // 同步锚点聚合卡与抽屉头部的生效卡数（生成不改变卡数，但 dirty 清零后描述同源）。
      const list = await listMemorySubjects();
      setSubjects(list.items ?? []);
      const fresh = (list.items ?? []).find(
        (x) => x.subject_kind === pageSubject.subject_kind && x.subject === pageSubject.subject,
      );
      if (fresh) setPageSubject(fresh);
    } catch (e) {
      message.error(errMsg(e, '画像生成失败（需该锚点存在生效事实卡）'));
    } finally {
      setPageBusy(false);
    }
  };
  const saveNotes = async () => {
    if (!pageSubject) return;
    setPageBusy(true);
    try {
      await saveSubjectNotes(pageSubject.subject_kind, pageSubject.subject, notesDraft);
      message.success('备注已保存');
      const res = await getSubjectPage(pageSubject.subject_kind, pageSubject.subject);
      setProfile(res);
    } catch (e) {
      message.error(errMsg(e, '备注保存失败'));
    } finally {
      setPageBusy(false);
    }
  };
  // 备注未保存防丢（二百一十九）：有改动时关闭抽屉先确认，4000 字手滑全丢不再发生。
  const closePage = () => {
    const saved = profile?.user_notes ?? '';
    if (notesDraft === saved) {
      setPageSubject(null);
      return;
    }
    modal.confirm({
      title: '备注尚未保存',
      content: '关闭后将丢失未保存的备注修改。',
      okText: '丢弃并关闭',
      cancelText: '返回编辑',
      onOk: () => setPageSubject(null),
    });
  };

  const loadSubjects = useCallback(async () => {
    try {
      const res = await listMemorySubjects();
      setSubjects(res.items ?? []);
    } catch {
      setSubjects([]); // 聚合卡失败不阻塞主表
    }
  }, []);

  // 过滤切换竞态守卫（评审 P1）：迟到回包按序号丢弃，防旧 Tab 数据渲染在新 Tab 下。
  const reqSeq = useRef(0);
  const load = useCallback(
    async (p = page) => {
      const seq = ++reqSeq.current;
      setLoading(true);
      try {
        const res = await listMemoryAtoms({ status: statusTab === 'all' ? undefined : statusTab, page: p, size: 50, ...subjectFilter });
        if (seq !== reqSeq.current) return; // 已被更新的过滤请求取代
        setItems(res.items ?? []);
        setTotal(res.total ?? 0);
      } catch (e) {
        setItems([]);
        message.error(errMsg(e, '记忆档案加载失败'));
      } finally {
        setLoading(false);
      }
    },
    [statusTab, subjectFilter, page, message],
  );

  useEffect(() => {
    void load(1);
    setPage(1);
    void loadSubjects();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [statusTab, subjectFilter]);

  // 深链消费（批次二百二十一）：两条通道——
  // ① SPA 显式通道（追加二）：会话页「画像」按钮经 assetNav.subjectPagePending 递锚点，
  //    此处消费即清——与挂载时序/hash 翻译解耦（真机实测 hash 通道 SPA 点击竞态）。
  // ② URL 通道：#/memory?subject=… 直访或 #/settings?tab=memory&subject=…（assetNav
  //    翻译后形态），挂载+hashchange 双消费，服务刷新/外链（冷启动 mount 消费已实弹
  //    验证）；消费后 replaceState 参数级抹 subject（保留 tab 等其余 query）。
  const subjectPending = useAssetNav((s) => s.subjectPagePending);
  useEffect(() => {
    if (!subjectPending) return;
    const { subject_kind, subject } = subjectPending;
    useAssetNav.getState().consumeSubjectPage();
    void openPage({ subject_kind, subject, active: 0, needs_review: 0, total: 0, updated_at: '' });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [subjectPending]);
  useEffect(() => {
    const open = () => {
      const link = parseSubjectDeepLink(window.location.hash);
      if (!link) return;
      const [base, q = ''] = window.location.hash.split('?');
      const params = new URLSearchParams(q);
      params.delete('subject');
      const rest = params.toString();
      history.replaceState(null, '', `${window.location.pathname}${base}${rest ? `?${rest}` : ''}`);
      void openPage({ subject_kind: link.subject_kind, subject: link.subject, active: 0, needs_review: 0, total: 0, updated_at: '' });
    };
    open();
    window.addEventListener('hashchange', open);
    return () => window.removeEventListener('hashchange', open);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const act = async (fn: () => Promise<unknown>, ok: string) => {
    try {
      await fn();
      message.success(ok);
      await load();
      await loadSubjects();
    } catch (e) {
      message.error(errMsg(e, '操作失败'));
    }
  };

  const submitAdd = async () => {
    const values = await form.validateFields();
    try {
      // CreateMemoryAtomReq 全键形状：quote 空=无引用；kind/importance 空走服务端缺省档；
      // team_id 空=全局（非空=本队经验，admin 或本队成员可写）。
      const body: CreateMemoryAtomReq = {
        subject_kind: values.subject_kind,
        subject: values.subject,
        assertion: values.assertion,
        quote: values.quote ?? '',
        kind: values.kind ?? 'fact',
        importance: values.importance ?? 'medium',
        team_id: values.team_id ?? '',
      };
      const res = await createMemoryAtom(body);
      message.success(res.created ? `已收录事实卡 #${res.id}` : `同签名已存在（#${res.id}），幂等命中`);
      setAddOpen(false);
      form.resetFields();
      await load();
      await loadSubjects();
    } catch (e) {
      message.error(errMsg(e, '收录失败'));
    }
  };

  // 待裁决全局积压（锚点聚合的总和）：常驻 Tab 标签，治理面一眼看到待办量。
  const pendingTotal = subjects.reduce((n, s) => n + (s.needs_review ?? 0), 0);

  const columns: ColumnsType<MemoryAtomView> = [
    { title: '#', dataIndex: 'id', width: 60 },
    {
      title: '锚点',
      width: 170,
      render: (_, r) => (
        <Space size={4}>
          <Tag>{r.subject_kind === 'cluster' ? '集群' : '主机'}</Tag>
          <span>{r.subject || '—'}</span>
        </Space>
      ),
    },
    {
      // 列宽契约（批次四百七十二）：弹性列必须有显式 width，否则窄容器里被压成 0 宽。
      title: '事实 / 决策',
      width: 300,
      ellipsis: true,
      render: (_, r) => (
        <>
          <div>{r.assertion}</div>
          {r.quote ? <div style={{ color: 'var(--text-secondary)', fontSize: 12 }}>「{r.quote}」</div> : null}
        </>
      ),
    },
    {
      title: '类别',
      width: 90,
      render: (_, r) => (
        <Tag color={IMPORTANCE_COLOR[r.importance]}>
          {r.kind === 'decision' ? '决策' : r.kind === 'preference' ? '偏好' : '事实'}·
          {IMPORTANCE_LABEL[r.importance] ?? r.importance}
        </Tag>
      ),
    },
    {
      title: '状态',
      dataIndex: 'status',
      width: 100,
      render: (s: string, r) => {
        const t = STATUS_TAG[s] ?? { color: 'default', label: s };
        return (
          <span>
            <Tag color={t.color}>{t.label}</Tag>
            {r.superseded_by ? <span style={{ fontSize: 12 }}>→ #{r.superseded_by}</span> : null}
          </span>
        );
      },
    },
    {
      title: '溯源',
      width: 150,
      ellipsis: true,
      render: (_, r) =>
        r.source_case_id ? (
          <span>
            {r.created_by === 'user' ? '人工' : '蒸馏'} · {r.source_case_id}
          </span>
        ) : (
          '人工'
        ),
    },
    { title: '召回', dataIndex: 'hits', width: 60 },
    { title: '更新', dataIndex: 'updated_at', width: 150, render: (v: string) => fmtDateTime(v) },
    {
      title: '操作',
      width: 170,
      render: (_, r) => (
        <Space size={4}>
          {r.status === 'needs_review' ? (
            <>
              <Popconfirm title="确认为生效事实？" onConfirm={() => void act(() => resolveMemoryAtom(r.id, 'confirm'), '已确认')}>
                <Button size="small" type="primary" ghost>
                  确认
                </Button>
              </Popconfirm>
              <Popconfirm title="驳回该条？" onConfirm={() => void act(() => resolveMemoryAtom(r.id, 'reject'), '已驳回')}>
                <Button size="small" danger ghost>
                  驳回
                </Button>
              </Popconfirm>
            </>
          ) : null}
          {r.status === 'active' || r.status === 'needs_review' ? (
            <Popconfirm title="作废后不再参与召回，确认？" onConfirm={() => void act(() => deprecateMemoryAtom(r.id), '已作废')}>
              <Button size="small" danger ghost>
                作废
              </Button>
            </Popconfirm>
          ) : null}
        </Space>
      ),
    },
  ];

  return (
    <div className="page">
      <Flex justify="space-between" align="center" style={{ marginBottom: 12 }}>
        <Button type="primary" onClick={() => setAddOpen(true)}>
          补录事实
        </Button>
        <Button onClick={() => void load()}>刷新</Button>
      </Flex>

      <Row gutter={[12, 12]} style={{ marginBottom: 12 }}>
        {subjects.map((s) => (
          <Col key={`${s.subject_kind}:${s.subject}`}>
            <Card
              size="small"
              hoverable
              onClick={() =>
                setSubjectFilter((prev) =>
                  prev.subject === s.subject && prev.subject_kind === s.subject_kind
                    ? {}
                    : { subject_kind: s.subject_kind, subject: s.subject },
                )
              }
              style={{ minWidth: 200 }}
            >
              <Card.Meta
                title={
                  <span>
                    <Tag>{s.subject_kind === 'cluster' ? '集群' : s.subject_kind === 'global' ? '全局' : '主机'}</Tag>
                    {s.subject || '（全局）'}
                    {/* 画像入口只对 host|cluster 开放（后端同款约束；全局经验无主机病史语义，
                      此前 global 卡点了必报「锚点限 host|cluster」）。 */}
                    {s.subject_kind !== 'global' && (
                      <Button
                        size="small"
                        type="link"
                        style={{ padding: 0, marginLeft: 8, fontSize: 12 }}
                        onClick={(ev) => {
                          ev.stopPropagation();
                          void openPage(s);
                        }}
                      >
                        画像
                      </Button>
                    )}
                  </span>
                }
                description={`生效 ${s.active} · 待裁决 ${s.needs_review} · 共 ${s.total}`}
              />
            </Card>
          </Col>
        ))}
      </Row>

      {subjectFilter.subject ? (
        <div style={{ marginBottom: 8 }}>
          已按锚点筛选：
          <Tag closable color="blue" onClose={() => setSubjectFilter({})} style={{ marginLeft: 4 }}>
            {subjectFilter.subject_kind === 'cluster' ? '集群' : '主机'} {subjectFilter.subject}
          </Tag>
        </div>
      ) : null}

      <Tabs
        activeKey={statusTab}
        onChange={setStatusTab}
        items={[
          { key: 'active', label: '生效' },
          { key: 'needs_review', label: pendingTotal > 0 ? `待裁决 ${pendingTotal}` : '待裁决' },
          { key: 'superseded', label: '版本链' },
          { key: 'deprecated', label: '已作废' },
          { key: 'all', label: '全部' },
        ]}
      />
      <Table
        size="small"
        rowKey="id"
        loading={loading}
        columns={columns}
        dataSource={items}
        scroll={{ x: 900 }}
        pagination={{ current: page, pageSize: 50, total, showSizeChanger: false, onChange: (p) => { setPage(p); void load(p); } }}
        locale={{
          emptyText: (
            <div className="bq-table-empty">
              <BianqueEmpty size="compact" />
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                暂无记忆——会话成功终稿蒸馏与人工补录在此沉淀
              </Typography.Text>
            </div>
          ),
        }}
      />

      <Modal
        title="补录事实卡"
        open={addOpen}
        okText="收录"
        onOk={() => void submitAdd()}
        onCancel={() => setAddOpen(false)}
        destroyOnClose
      >
        <Form form={form} layout="vertical" initialValues={{ subject_kind: 'host', kind: 'fact', importance: 'medium' }}>
          <Row gutter={12}>
            <Col flex="110px">
              <Form.Item name="subject_kind" label="锚点类型" rules={[{ required: true }]}>
                <Select
                  options={[
                    { value: 'host', label: '主机' },
                    { value: 'cluster', label: '集群' },
                  ]}
                />
              </Form.Item>
            </Col>
            <Col flex="auto">
              <Form.Item name="subject" label="锚点（主机名 / IP / 集群名）" rules={[{ required: true, message: '锚点必填' }]}>
                <Input placeholder="例如 node-1" />
              </Form.Item>
            </Col>
          </Row>
          <Form.Item name="assertion" label="事实 / 决策（一句话）" rules={[{ required: true, message: '断言必填' }]}>
            <Input.TextArea rows={2} placeholder="例如：该主机 /dev/sdb 已于 2026-09-28 更换为 NVMe 盘" />
          </Form.Item>
          <Form.Item name="quote" label="原文引用（可选）">
            <Input.TextArea rows={2} placeholder="粘贴会话中的原文片段便于回溯，可留空" />
          </Form.Item>
          <Row gutter={12}>
            <Col span={12}>
              <Form.Item name="kind" label="类别">
                <Select
                  options={[
                    { value: 'fact', label: '事实' },
                    { value: 'decision', label: '决策' },
                    { value: 'preference', label: '偏好' },
                  ]}
                />
              </Form.Item>
            </Col>
            <Col span={12}>
              <Form.Item name="importance" label="重要性">
                <Select
                  options={[
                    { value: 'high', label: '高（优先召回）' },
                    { value: 'medium', label: '中' },
                    { value: 'low', label: '低' },
                  ]}
                />
              </Form.Item>
            </Col>
          </Row>
          <Form.Item name="team_id" label="所属团队" extra="留空=全局经验（读写不受队限）；选团队=本队经验（本队成员可召回，需为该队成员或管理员）">
            <Select allowClear placeholder="全局（缺省）" options={teamOptions} />
          </Form.Item>
        </Form>
      </Modal>

      <Drawer
        title={
          <Space>
            <span>患者画像</span>
            {pageSubject && (
              <Tag>{pageSubject.subject_kind === 'cluster' ? '集群' : '主机'} {pageSubject.subject}</Tag>
            )}
            {profile?.dirty && <Tag color="orange">事实卡已更新，画像待重生成</Tag>}
            {profile?.mock && <Tag color="default">mock 占位</Tag>}
          </Space>
        }
        width={520}
        open={!!pageSubject}
        onClose={closePage}
        destroyOnClose
      >
        {pageLoading ? (
          <Typography.Text type="secondary">加载中…</Typography.Text>
        ) : (
          <>
            {profile && profile.content ? (
              <div className="markdown-body" style={{ marginBottom: 16 }}>
                <Markdown text={profile.content} />
              </div>
            ) : (
              <Typography.Text type="secondary">尚未生成画像（需该锚点存在生效事实卡）。</Typography.Text>
            )}
            <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginBottom: 8 }}>
              {pageSubject?.active ?? 0} 条生效事实卡{profile?.generated_at ? ` · 生成于 ${fmtDateTime(profile.generated_at)}` : ''}
            </Typography.Text>
            <Space style={{ marginBottom: 8 }}>
              <Button
                size="small"
                type={profile?.dirty ? 'primary' : 'default'}
                ghost={!profile?.dirty}
                loading={pageBusy}
                onClick={() => void regenPage()}
              >
                {profile?.content ? (profile?.dirty ? '事实卡已变，重新生成' : '重新生成') : '生成画像'}
              </Button>
            </Space>
            <Divider style={{ margin: '12px 0' }} />
            <Typography.Text strong style={{ display: 'block', marginBottom: 4 }}>
              我的备注（生成不覆写）
            </Typography.Text>
            <Input.TextArea
              rows={4}
              value={notesDraft}
              onChange={(e) => setNotesDraft(e.target.value)}
              placeholder="人工补充的长期备注（如联系人、变更窗口约定）"
            />
            <Button
              size="small"
              style={{ marginTop: 8 }}
              loading={pageBusy}
              disabled={notesDraft === (profile?.user_notes ?? '')}
              onClick={() => void saveNotes()}
            >
              保存备注
            </Button>
          </>
        )}
      </Drawer>
    </div>
  );
}
