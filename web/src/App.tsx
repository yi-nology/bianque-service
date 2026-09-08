// 扁鹊控制台主框架（PHASE3_PLAN WP-D1）：
// 会话列表 / 环节树 / SSE 进度 / 审批卡片（含 L4 短语输入框）/ 巡检报告渲染 / 多轮续跑。
import { useCallback, useEffect, useState } from 'react';
import {
  App as AntApp,
  Badge,
  Button,
  Card,
  Collapse,
  Empty,
  Form,
  Input,
  Layout,
  List,
  Modal,
  Select,
  Space,
  Tag,
  Typography,
} from 'antd';
import { PlusOutlined, ReloadOutlined, SendOutlined, SettingOutlined } from '@ant-design/icons';
import * as api from './api';
import type { ApprovalView, SessionDetail, SessionSummary } from './api';
import { useSessionEvents } from './useSessionEvents';
import { ChatFlowView, type ChainNode } from './components/ChatFlowView';

const { Sider, Content, Header } = Layout;
const { TextArea } = Input;

// 会话状态 → 展示色（与状态机词表同源）。
const sessionStatusColor: Record<string, string> = {
  created: 'default',
  running: 'processing',
  waiting_approval: 'warning',
  succeeded: 'success',
  failed: 'error',
  timed_out: 'error',
  cancelled: 'default',
};

// 收到这些事件后重拉会话详情（环节树/状态随之刷新）。
const refetchTypes = new Set([
  'step_started',
  'step_finished',
  'approval_decided',
  'approval_expired',
  'session_finished',
]);

function stepToNode(s: { agent_slug: string; step_type: string; status: string; error: string }): ChainNode {
  const status: ChainNode['status'] =
    s.status === 'succeeded' ? 'success' : s.status === 'failed' ? 'error' : 'pending';
  const desc = [`#${s.step_type}`, s.status, s.error].filter(Boolean).join(' · ');
  return { title: s.agent_slug || s.step_type, description: desc, status };
}

function riskTag(level: number) {
  const color = level >= 4 ? 'red' : level === 3 ? 'orange' : level === 2 ? 'gold' : 'blue';
  return (
    <Tag color={color}>
      L{level} {level >= 4 ? '高危' : level >= 3 ? '中危' : '低危'}
    </Tag>
  );
}

// ── 审批卡片：批准/驳回 + L4 双确认短语输入 ──

function ApprovalCard(props: { approval: ApprovalView; onUpdate: (a: ApprovalView) => void }) {
  const { approval: a, onUpdate } = props;
  const { message } = AntApp.useApp();
  const [phrase, setPhrase] = useState('');
  const [busy, setBusy] = useState(false);
  const l4 = a.risk_level >= 4;
  const pending = a.status === 'pending';

  const act = async (decision: 'approved' | 'rejected') => {
    setBusy(true);
    try {
      await api.decide(a.approval_id, decision, api.operator(), phrase);
      const fresh = await api.getApproval(a.approval_id);
      onUpdate(fresh);
      if (decision === 'approved' && fresh.status === 'pending') {
        message.info('L4 首次确认已受理：请再次点击批准并携带确认短语，完成二次确认');
      } else {
        setPhrase('');
        message.success(decision === 'approved' ? '已批准' : '已驳回');
      }
    } catch (e) {
      message.error(e instanceof Error ? e.message : '决策失败');
    } finally {
      setBusy(false);
    }
  };

  const statusView: Record<string, { color: 'warning' | 'success' | 'error' | 'default'; text: string }> = {
    pending: { color: 'warning', text: '待审批' },
    approved: { color: 'success', text: '已批准' },
    rejected: { color: 'error', text: '已驳回' },
    expired: { color: 'default', text: '已超时（deny by default）' },
    cancelled: { color: 'default', text: '已取消' },
  };
  const st = statusView[a.status] ?? { color: 'default' as const, text: a.status };

  return (
    <Card size="small" style={{ borderColor: pending ? '#d48806' : undefined }}>
      <Space direction="vertical" style={{ width: '100%' }} size={4}>
        <Space wrap>
          <Badge status={st.color as 'warning'} text={<b>{st.text}</b>} />
          {riskTag(a.risk_level)}
          <Tag>{a.request_type}</Tag>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {a.approval_id} · 截止 {new Date(a.expires_at).toLocaleTimeString()}
          </Typography.Text>
        </Space>
        {pending && l4 && (
          <Typography.Text type="warning" style={{ fontSize: 12 }}>
            L4 高危变更需双确认：请输入短语「确认执行 {a.request_type}」后批准，并再次批准完成二次确认
          </Typography.Text>
        )}
        {pending && (
          <Space.Compact style={{ width: '100%' }}>
            {l4 && (
              <Input
                placeholder={`确认执行 ${a.request_type}`}
                value={phrase}
                onChange={(e) => setPhrase(e.target.value)}
                style={{ maxWidth: 320 }}
              />
            )}
            <Button danger type="primary" loading={busy} onClick={() => act('approved')}>
              {l4 ? (a.l4_first_at ? '批准（第二次·需短语）' : '批准（第一次）') : '批准'}
            </Button>
            <Button loading={busy} onClick={() => act('rejected')}>
              驳回
            </Button>
          </Space.Compact>
        )}
        {!pending && a.decided_by && (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            决策人：{a.decided_by}
            {a.decision_note ? ` · 备注：${a.decision_note}` : ''}
          </Typography.Text>
        )}
        <Collapse
          size="small"
          items={[
            {
              key: 'plan',
              label: '方案详情（plan_report）',
              children: (
                <pre style={{ margin: 0, fontSize: 12, whiteSpace: 'pre-wrap' }}>
                  {JSON.stringify(a.plan_report ?? {}, null, 2)}
                </pre>
              ),
            },
          ]}
        />
      </Space>
    </Card>
  );
}

// ── 主框架 ──

export default function App() {
  const { message } = AntApp.useApp();
  const [sessions, setSessions] = useState<SessionSummary[]>([]);
  const [selected, setSelected] = useState<string | null>(null);
  const [detail, setDetail] = useState<SessionDetail | null>(null);
  const [approvals, setApprovals] = useState<Record<string, ApprovalView>>({});
  const [report, setReport] = useState<string | null>(null);
  const [authOpen, setAuthOpen] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [draft, setDraft] = useState('');
  const [create] = Form.useForm();

  const { events, connected } = useSessionEvents(selected);

  const handleErr = useCallback(
    (e: unknown) => {
      if (e instanceof api.ApiError && e.status === 401) setAuthOpen(true);
      else message.error(e instanceof Error ? e.message : '请求失败');
    },
    [message],
  );

  const loadSessions = useCallback(() => {
    api.listSessions().then((r) => setSessions(r.sessions)).catch(handleErr);
  }, [handleErr]);

  const openSession = useCallback(
    (id: string) => {
      setSelected(id);
      setDetail(null);
      setApprovals({});
      setReport(null);
      api.getSession(id).then(setDetail).catch(handleErr);
    },
    [handleErr],
  );

  useEffect(() => {
    loadSessions();
    // IM 卡片决策回链：/console#approval=<id> 深链直达对应会话。
    const m = window.location.hash.match(/approval=([A-Za-z0-9_-]+)/);
    if (m) {
      api.getApproval(m[1]).then((a) => {
        if (a.session_id) openSession(a.session_id);
      }).catch(handleErr);
      history.replaceState(null, '', window.location.pathname);
    }
    const t = setInterval(loadSessions, 10_000); // 多操作者场景：列表轻量轮询
    return () => clearInterval(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loadSessions]);

  // SSE 事件驱动：审批建卡/刷新 + 会话详情重拉。
  useEffect(() => {
    if (!selected || events.length === 0) return;
    for (const ev of events) {
      const aid = ev.payload?.approval_id as string | undefined;
      if (!aid) continue;
      if (ev.type === 'approval_requested' || ev.type === 'approval_decided' || ev.type === 'approval_expired') {
        api.getApproval(aid).then((a) => setApprovals((prev) => ({ ...prev, [aid]: a }))).catch(() => {});
      }
    }
    if (refetchTypes.has(events[events.length - 1].type)) {
      api.getSession(selected).then(setDetail).catch(() => {});
    }
  }, [events, selected]);

  // 报告：succeeded 后拉渲染版 Markdown（GET /cases/:id/report）。
  useEffect(() => {
    if (detail?.session.status === 'succeeded' && detail.session.case_id && report === null) {
      api.getCaseReport(detail.session.case_id).then(setReport).catch(() => setReport(''));
    }
  }, [detail, report]);

  const submitDraft = async () => {
    if (!selected || !draft.trim()) return;
    try {
      await api.injectInput(selected, draft.trim());
      setDraft('');
      message.success('已注入，等待编排');
    } catch (e) {
      handleErr(e);
    }
  };

  const sess = detail?.session;
  const chainNodes = (detail?.steps ?? []).map(stepToNode);  const pendingApprovals = Object.values(approvals).filter((a) => a.status === 'pending');
  const settledApprovals = Object.values(approvals).filter((a) => a.status !== 'pending');

  return (
    <Layout style={{ height: '100vh' }}>
      <Header
        style={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          background: 'rgba(255,255,255,0.04)',
          padding: '0 16px',
        }}
      >
        <Space>
          <b>扁鹊 · 麒麟智能运维</b>
          <Badge
            status={connected ? 'processing' : 'error'}
            text={connected ? 'SSE 已连接' : 'SSE 未连接'}
            style={{ fontSize: 12 }}
          />
        </Space>
        <Space>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            操作者：{api.operator()}
          </Typography.Text>
          <Button size="small" icon={<SettingOutlined />} onClick={() => setAuthOpen(true)}>
            鉴权
          </Button>
        </Space>
      </Header>
      <Layout>
        <Sider width={300} style={{ background: 'rgba(255,255,255,0.02)', overflowY: 'auto' }}>
          <div style={{ padding: 12 }}>
            <Space style={{ width: '100%', justifyContent: 'space-between', marginBottom: 8 }}>
              <b>会话</b>
              <Space size={4}>
                <Button size="small" icon={<ReloadOutlined />} onClick={loadSessions} />
                <Button size="small" type="primary" icon={<PlusOutlined />} onClick={() => setCreateOpen(true)}>
                  新建
                </Button>
              </Space>
            </Space>
            <List
              size="small"
              dataSource={sessions}
              renderItem={(s) => (
                <List.Item
                  onClick={() => openSession(s.session_id)}
                  style={{
                    cursor: 'pointer',
                    padding: '6px 8px',
                    borderRadius: 6,
                    background: s.session_id === selected ? 'rgba(91,143,246,0.15)' : undefined,
                  }}
                >
                  <div style={{ width: '100%' }}>
                    <div style={{ fontSize: 13, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
                      {s.title || s.case_id}
                    </div>
                    <Space size={6}>
                      <Tag color={sessionStatusColor[s.status] ?? 'default'} style={{ marginRight: 0 }}>
                        {s.status}
                      </Tag>
                      <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                        {s.case_id}
                      </Typography.Text>
                    </Space>
                  </div>
                </List.Item>
              )}
            />
          </div>
        </Sider>
        <Content style={{ display: 'flex', flexDirection: 'column', overflow: 'hidden' }}>
          {!sess ? (
            <div style={{ flex: 1, display: 'grid', placeItems: 'center' }}>
              <Empty description="左侧选择会话，或新建报障/巡检" />
            </div>
          ) : (
            <>
              <div style={{ padding: '10px 16px', borderBottom: '1px solid #2c3245' }}>
                <Space wrap>
                  <Tag color={sessionStatusColor[sess.status] ?? 'default'}>{sess.status}</Tag>
                  <b>{sess.title || sess.case_id}</b>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {sess.case_id} · 入口 {sess.entry} · 主机 {sess.host || '—'}
                  </Typography.Text>
                </Space>
              </div>
              <div className="chat-scroll">
                {pendingApprovals.length > 0 && (
                  <Space direction="vertical" style={{ width: '100%', marginBottom: 12 }}>
                    {pendingApprovals.map((a) => (
                      <ApprovalCard
                        key={a.approval_id}
                        approval={a}
                        onUpdate={(fresh) => setApprovals((prev) => ({ ...prev, [fresh.approval_id]: fresh }))}
                      />
                    ))}
                  </Space>
                )}
                <ChatFlowView chainNodes={chainNodes} sessionStatus={sess.status} reportMarkdown={report} />
                {settledApprovals.length > 0 && (
                  <Collapse
                    size="small"
                    style={{ marginTop: 12 }}
                    items={[
                      {
                        key: 'settled',
                        label: `历史审批（${settledApprovals.length}）`,
                        children: (
                          <Space direction="vertical" style={{ width: '100%' }}>
                            {settledApprovals.map((a) => (
                              <ApprovalCard
                                key={a.approval_id}
                                approval={a}
                                onUpdate={(fresh) => setApprovals((prev) => ({ ...prev, [fresh.approval_id]: fresh }))}
                              />
                            ))}
                          </Space>
                        ),
                      },
                    ]}
                  />
                )}
              </div>
              <div style={{ padding: 12, borderTop: '1px solid #2c3245' }}>
                <Space.Compact style={{ width: '100%' }}>
                  <TextArea
                    rows={1}
                    autoSize
                    placeholder="补充信息 / 多轮续跑（终态会话可重新触发）"
                    value={draft}
                    onChange={(e) => setDraft(e.target.value)}
                    onPressEnter={(e) => {
                      if (!e.shiftKey) {
                        e.preventDefault();
                        void submitDraft();
                      }
                    }}
                  />
                  <Button type="primary" icon={<SendOutlined />} onClick={() => void submitDraft()} />
                </Space.Compact>
              </div>
            </>
          )}
        </Content>
      </Layout>

      {/* 鉴权设置：JWT + 操作者（D2） */}
      <Modal
        title="鉴权设置"
        open={authOpen}
        onCancel={() => setAuthOpen(false)}
        onOk={() => {
          setAuthOpen(false);
          loadSessions();
        }}
        okText="保存并关闭"
        cancelText="取消"
      >
        <Space direction="vertical" style={{ width: '100%' }}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            Token 获取：`bianque -mint {'<user>'}`（开发便利）；生产由 passport 签发。留空 = 匿名（服务端关闭鉴权时可用）。
          </Typography.Text>
          <TextArea
            rows={3}
            placeholder="粘贴 JWT（localStorage: bianque_token）"
            defaultValue={api.token()}
            onChange={(e) => localStorage.setItem('bianque_token', e.target.value.trim())}
          />
          <Input
            placeholder="操作者显示名（localStorage: bianque_operator）"
            defaultValue={api.operator() === 'interactive-user' ? '' : api.operator()}
            onChange={(e) => localStorage.setItem('bianque_operator', e.target.value.trim())}
          />
        </Space>
      </Modal>

      {/* 新建会话：报障/巡检/查询入口 */}
      <Modal
        title="新建会话"
        open={createOpen}
        onCancel={() => setCreateOpen(false)}
        onOk={() => {
          create
            .validateFields()
            .then((v) => api.createSession(v.input, v.host ?? '', v.entry))
            .then((r) => {
              setCreateOpen(false);
              create.resetFields();
              loadSessions();
              openSession(r.session_id);
              message.success('会话已创建，等待编排');
            })
            .catch((e) => {
              if (e instanceof api.ApiError) handleErr(e);
              // 表单校验错误留在表单上
            });
        }}
        okText="创建"
        cancelText="取消"
      >
        <Form form={create} layout="vertical" initialValues={{ entry: 'incident' }}>
          <Form.Item name="entry" label="入口" rules={[{ required: true }]}>
            <Select
              options={[
                { value: 'incident', label: '报障（incident）' },
                { value: 'patrol', label: '巡检（patrol）' },
                { value: 'query', label: '查询（query）' },
              ]}
            />
          </Form.Item>
          <Form.Item name="host" label="目标主机（可选）">
            <Input placeholder="hostgroup / IP / 主机名" />
          </Form.Item>
          <Form.Item
            name="input"
            label="问题描述"
            rules={[{ required: true, message: '请描述故障现象或巡检诉求' }]}
          >
            <TextArea rows={4} placeholder="例：web-3 机器 load 飙高，SSH 变慢，请排查" />
          </Form.Item>
        </Form>
      </Modal>
    </Layout>
  );
}
