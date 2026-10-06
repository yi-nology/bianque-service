// 工作流编排面（批次一百七十二由诊断链页原地演化，spec 2026-09-18-chain-v2-workflow §9）：
// 自定义工作流列表（启停/触发徽标/运行/记录/编辑/删除）+ 画布编辑器（DAG 拓扑 + 属性面板 +
// YAML 直编 + 客户端预检/服务端校验）+ 触发弹窗（目标主机必填提示防 execute 静默落本机）
// + 触发器抽屉（定时触发/告警路由收拢）+ 运行记录（失败可重跑，admin 有评测回归入口）。
// 语义提醒：工作流可派发不可路由——触发只有手动 run / 定时触发器(entry=chain) / 告警路由。
import { App as AntApp, Button, Collapse, Drawer, Input, Modal, Popconfirm, Space, Switch, Table, Tag, Tooltip, Typography } from 'antd';
import { ApartmentOutlined, CaretRightOutlined, ClockCircleOutlined, ExperimentOutlined, HistoryOutlined, PlusOutlined, RedoOutlined, ReloadOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { useCallback, useEffect, useState } from 'react';
import * as chainsApi from '../../api/chains';
import * as autoApi from '../../api/automations';
import type { AutomationView, ChainAlertRouteView, ChainRunView, ChainTemplateView } from '../../types/api';
import { useAssetNav } from '../../store/assetNavStore';
import { useSessionStore } from '../../store/sessionStore';
import { useChainDraftStore } from '../../store/chainDraftStore';
import { useAuthStore } from '../../store/authStore';
import type { ChainSpecVM } from '../../utils/chainGraph';
import { collectWorkflowTriggers } from '../../utils/workflowTriggers';
import { parseChainSpec } from '../../utils/chainGraph';
import { CHAIN_ROUTE_STATUS } from '../../utils/vocab';
import { BianqueEmpty } from '../shared/BianqueEmpty';
import { SessionStatusTag } from '../shared/StatusTag';
import { errMsg } from '../../api/client';
import { fmtDateTime } from '../../utils/datetime';
import { formatTokens } from '../../utils/usage';
import { useListResource } from '../../hooks/useListResource';
import { ChainDagEditor } from './ChainDagEditor';
import { ChainTopologyDrawer } from './ChainTopologyDrawer';
import { ChainTriggersDrawer } from './ChainTriggersDrawer';
import { BuiltinFlowsStrip } from '../workflows/BuiltinFlowsStrip';
import { switchWorkflowTab } from '../workflows/workflowTab';

// 包声明工作流只读标记：created_by="pack:<包名>"（服务端 List 合并包链时打上）。
// 定义在包文件里——启停归包级插件启停，编辑/删除无意义；运行/记录照常。
const isPackChain = (t: ChainTemplateView): boolean => (t.created_by ?? '').startsWith('pack:');

// 失败/中断的运行可重跑（同链新会话，非会话级 rewind——与 checkpoint 边界一致）。
const RERUNNABLE = new Set(['failed', 'cancelled', 'timed_out']);

function AlertRoutesOverview({ routes }: { routes: ChainAlertRouteView[] }) {
  if (routes.length === 0) return null;
  const troubled = routes.some((r) => r.status === 'missing' || r.status === 'disabled');
  return (
    <Collapse
      size="small"
      ghost
      items={[
        {
          key: 'routes',
          label: (
            <Typography.Text style={{ fontSize: 12 }}>
              {troubled && '⚠️ '}告警 → 工作流路由总览（<b>{routes.length}</b> 条，自上而下首条命中生效）
              <Typography.Text type="secondary" style={{ fontSize: 11, marginLeft: 8 }}>
                管理：设置 → 事件源；conf 种子规则启动时同步入库
              </Typography.Text>
            </Typography.Text>
          ),
          children: routes.map((r, i) => {
            const st = CHAIN_ROUTE_STATUS[r.status] ?? { color: 'default', label: r.status };
            const cond = [
              r.severity && `档位 ${r.severity}`,
              r.source && `源 ${r.source}`,
              ...Object.entries(r.labels ?? {}).map(([k, v]) => `${k}=${v}`),
            ].filter(Boolean).join(' · ') || '任意告警';
            return (
              <Typography.Text key={i} style={{ fontSize: 12, display: 'block' }} className="mono">
                {i + 1}. {cond} → {r.chain} <Tag color={st.color} style={{ marginInlineEnd: 0, fontSize: 11, lineHeight: '16px' }}>{st.label}</Tag>
              </Typography.Text>
            );
          }),
        },
      ]}
    />
  );
}

export function ChainsView() {
  const { message, modal } = AntApp.useApp();
  const [formOpen, setFormOpen] = useState(false);
  const [editing, setEditing] = useState<ChainTemplateView | null>(null);
  const [runFor, setRunFor] = useState<ChainTemplateView | null>(null);
  const [runInput, setRunInput] = useState('');
  const [runHost, setRunHost] = useState('');
  const [runsFor, setRunsFor] = useState<ChainTemplateView | null>(null);
  const [runs, setRuns] = useState<ChainRunView[]>([]);
  const [runsLoading, setRunsLoading] = useState(false);
  // 运行历史「拓扑」直达：selectSession 让该会话事件流经 store（SSE+回放），抽屉实况渲染。
  // 不切页——工作流页保持挂载，抽屉关掉可继续看记录或「打开」进时间线。
  const [topoFor, setTopoFor] = useState<{ slug: string; sessionId: string } | null>(null);
  const [triggersFor, setTriggersFor] = useState<ChainTemplateView | null>(null);
  const selectSession = useSessionStore((s) => s.selectSession);
  const openSession = useAssetNav((s) => s.openSession);
  const navigate = useAssetNav((s) => s.navigate);
  const isAdmin = useAuthStore((s) => s.role) === 'admin';

  const { rows, loading, refetch: fetchList } = useListResource<ChainTemplateView>(
    async () => (await chainsApi.listChains()).chains ?? [],
    '工作流清单加载失败',
  );

  // 触发器徽标数据源：定时触发规则 + 告警路由（增强数据，拉取失败静默归空不当门禁）。
  const [schedules, setSchedules] = useState<AutomationView[]>([]);
  const [alertRoutes, setAlertRoutes] = useState<ChainAlertRouteView[]>([]);
  const refetchTriggers = useCallback(() => {
    void autoApi.listAutomations().then((r) => setSchedules(r.automations ?? [])).catch(() => {});
    void chainsApi.getChainAlertRoutes().then((r) => setAlertRoutes(r.routes ?? [])).catch(() => {});
  }, []);
  useEffect(() => {
    refetchTriggers();
  }, [refetchTriggers]);

  // 自然语言创建（批次一百七十九）：一句话→LLM 产 YAML→服务端 ValidateSpec→画布预填
  // 人工审阅（解析失败/校验 issues 全回显）。草稿不落库，保存仍走 Create 全量清单。
  const [nlOpen, setNlOpen] = useState(false);
  const [nlText, setNlText] = useState('');
  const [nlLoading, setNlLoading] = useState(false);
  const nlCreate = () => {
    const trimmed = nlText.trim();
    if (!trimmed) {
      message.warning('先描述要编排的工作流');
      return;
    }
    setNlLoading(true);
    void chainsApi
      .nlDraftChain(trimmed)
      .then((r) => {
        if (!r.ok) {
          modal.error({ title: r.message || '生成的草稿未过校验', content: (r.issues ?? []).join('\n') || undefined, width: 520 });
          return;
        }
        try {
          setInitialSpec(parseChainSpec(r.spec_yaml));
        } catch {
          message.error('草稿解析失败，请重试或改用画布新建');
          return;
        }
        setEditing(null);
        setFormOpen(true);
        setNlOpen(false);
        setNlText('');
        message.success('已生成草稿，请在画布里审阅修改后保存');
      })
      .catch((e) => message.error(errMsg(e, '生成失败')))
      .finally(() => setNlLoading(false));
  };

  // 专家页「生成操作流程链」草稿（P3）：视图条件渲染（切走即卸载），挂载时一次性
  // 取走——有草稿即开编辑器预填；无草稿零行为。编辑器关闭清 initial，防陈旧草稿
  // 污染后续「新建」。
  const [initialSpec, setInitialSpec] = useState<ChainSpecVM | null>(null);
  useEffect(() => {
    const d = useChainDraftStore.getState().takeDraft();
    if (d) {
      setEditing(null);
      setInitialSpec(d.spec);
      setFormOpen(true);
    }
  }, []);

  const openCreate = () => {
    setEditing(null);
    setInitialSpec(null);
    setFormOpen(true);
  };

  const openEdit = (t: ChainTemplateView) => {
    setEditing(t);
    setFormOpen(true);
  };

  // 运行记录（entry=chain 会话，slug=pinned_expert 查询键）。
  const openRuns = (t: ChainTemplateView) => {
    setRunsFor(t);
    setRunsLoading(true);
    void chainsApi
      .getChainRuns(t.slug)
      .then((r) => setRuns(r.runs ?? []))
      .catch((e) => message.error(errMsg(e, '运行记录加载失败')))
      .finally(() => setRunsLoading(false));
  };

  const toggle = async (t: ChainTemplateView, enabled: boolean): Promise<void> => {
    try {
      await chainsApi.setChainEnabled(t.id, enabled);
      message.success(enabled ? `已启用（引擎视图已并入）` : '已停用（引擎视图已摘除）');
      fetchList();
    } catch (e) {
      message.error(errMsg(e, '启停失败'));
      fetchList();
    }
  };

  const remove = async (t: ChainTemplateView): Promise<void> => {
    try {
      await chainsApi.deleteChain(t.id);
      message.success('已删除');
      fetchList();
    } catch (e) {
      message.error(errMsg(e, '删除失败（启用中或被定时任务绑定时不可删）'));
    }
  };

  const run = async (): Promise<void> => {
    if (!runFor || !runInput.trim()) {
      message.warning('请输入触发输入');
      return;
    }
    try {
      const r = await chainsApi.runChain(runFor.id, runInput, runHost.trim());
      message.success('已触发，正在打开会话时间线');
      setRunFor(null);
      setRunInput('');
      void selectSession(r.session_id);
    } catch (e) {
      message.error(errMsg(e, '触发失败'));
    }
  };

  return (
    <div style={{ padding: 16, overflowY: 'auto', flex: 1 }}>
      <Space direction="vertical" size={12} style={{ width: '100%' }}>
        <Space>
          <Button icon={<ReloadOutlined />} onClick={fetchList}>
            刷新
          </Button>
          <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
            新建工作流
          </Button>
          <Button onClick={() => setNlOpen(true)}>
            自然语言创建
          </Button>
          {isAdmin && (
            <Button icon={<ExperimentOutlined />} onClick={() => navigate('evals')}>
              评测回归
            </Button>
          )}
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            自定义工作流：可派发不可路由；触发 = 手动运行 / 定时触发器 / 告警路由
          </Typography.Text>
        </Space>
        <AlertRoutesOverview routes={alertRoutes} />
        <BuiltinFlowsStrip automations={schedules} onOpenSchedules={() => switchWorkflowTab('schedules')} />
        <Table<ChainTemplateView>
          rowKey="id"
          size="small"
          loading={loading}
          locale={{ emptyText: <BianqueEmpty /> }}
          dataSource={rows}
          pagination={false}
          columns={[
            {
              title: '启停',
              width: 70,
              render: (_, t) =>
                isPackChain(t) ? (
                  <Tag color="blue" style={{ marginInlineEnd: 0, fontSize: 11, lineHeight: '16px' }}>
                    包链
                  </Tag>
                ) : (
                  <Switch size="small" checked={t.enabled} onChange={(v) => void toggle(t, v)} />
                ),
            },
            {
              title: '工作流',
              render: (_, t) => (
                <Space direction="vertical" size={0}>
                  <b>{t.name}</b>
                  <Typography.Text type="secondary" code style={{ fontSize: 12 }}>
                    {t.slug}
                  </Typography.Text>
                  {t.description && (
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {t.description}
                    </Typography.Text>
                  )}
                </Space>
              ),
            },
            { title: '节点', width: 70, render: (_, t) => <Tag>{t.node_count}</Tag> },
            {
              title: '触发',
              width: 150,
              render: (_, t) => {
                const { schedules: sch, alertRoutes: rt } = collectWorkflowTriggers(t.slug, schedules, alertRoutes);
                const activeSchedules = sch.filter((a) => a.enabled).length;
                const activeRoutes = rt.filter((r) => r.status === 'enabled' || r.status === 'pack').length;
                return (
                  <Button
                    size="small"
                    type="text"
                    style={{ padding: '0 4px', height: 22 }}
                    onClick={() => setTriggersFor(t)}
                  >
                    <Space size={4}>
                      <Tooltip title={`定时触发 ${activeSchedules}/${sch.length} 启用`}>
                        <Tag icon={<ClockCircleOutlined />} color={activeSchedules > 0 ? 'blue' : 'default'} style={{ marginInlineEnd: 0, fontSize: 11, lineHeight: '16px' }}>
                          {sch.length}
                        </Tag>
                      </Tooltip>
                      <Tooltip title={`告警路由 ${activeRoutes}/${rt.length} 启用`}>
                        <Tag icon={<ThunderboltOutlined />} color={activeRoutes > 0 ? 'geekblue' : 'default'} style={{ marginInlineEnd: 0, fontSize: 11, lineHeight: '16px' }}>
                          {rt.length}
                        </Tag>
                      </Tooltip>
                    </Space>
                  </Button>
                );
              },
            },
            {
              title: '来源',
              width: 110,
              dataIndex: 'created_by',
              render: (v: string) =>
                v?.startsWith('pack:') ? (
                  <Tag color="geekblue" style={{ marginInlineEnd: 0 }}>{v.slice(5)}</Tag>
                ) : (
                  v
                ),
            },
            {
              title: '操作',
              width: 300,
              render: (_, t) => (
                <Space size={4}>
                  <Button
                    size="small"
                    type="primary"
                    ghost
                    icon={<CaretRightOutlined />}
                    disabled={!t.enabled}
                    onClick={() => setRunFor(t)}
                  >
                    运行
                  </Button>
                  <Button size="small" icon={<HistoryOutlined />} onClick={() => openRuns(t)}>
                    记录
                  </Button>
                  {!isPackChain(t) && (
                    <>
                      <Button size="small" onClick={() => openEdit(t)}>
                        编辑
                      </Button>
                      <Popconfirm title="确认删除该工作流？" onConfirm={() => void remove(t)}>
                        <Button size="small" danger>
                          删除
                        </Button>
                      </Popconfirm>
                    </>
                  )}
                </Space>
              ),
            },
          ]}
        />
      </Space>

      <Modal
        title="自然语言创建工作流"
        open={nlOpen}
        onCancel={() => setNlOpen(false)}
        footer={[
          <Button key="cancel" onClick={() => setNlOpen(false)}>取消</Button>,
          <Button key="gen" type="primary" loading={nlLoading} onClick={nlCreate}>生成草稿</Button>,
        ]}
        width={560}
      >
        <Space direction="vertical" size={8} style={{ width: '100%' }}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            例：先做内存分析，发现泄漏就通知我，最后生成一份处置建议——生成后进入画布预填，人工审阅修改后才保存。
          </Typography.Text>
          <Input.TextArea
            rows={4}
            value={nlText}
            onChange={(e) => setNlText(e.target.value)}
            maxLength={1000}
            showCount
            placeholder="描述这条工作流的编排步骤与顺序"
          />
        </Space>
      </Modal>

      <ChainDagEditor
        open={formOpen}
        creating={!editing}
        chain={editing}
        initialSpec={initialSpec}
        onClose={() => {
          setFormOpen(false);
          setInitialSpec(null);
        }}
        onSaved={fetchList}
      />

      {triggersFor && (
        <ChainTriggersDrawer
          chain={triggersFor}
          triggers={collectWorkflowTriggers(triggersFor.slug, schedules, alertRoutes)}
          open
          onClose={() => setTriggersFor(null)}
          onChanged={refetchTriggers}
        />
      )}

      <Drawer
        title={`运行记录：${runsFor?.slug ?? ''}`}
        width={640}
        open={!!runsFor}
        destroyOnClose
        onClose={() => setRunsFor(null)}
      >
        <Table<ChainRunView>
          rowKey="session_id"
          size="small"
          loading={runsLoading}
          locale={{ emptyText: '这条工作流还没有触发记录' }}
          dataSource={runs}
          pagination={false}
          columns={[
            {
              title: '状态',
              width: 90,
              render: (_, r) => <SessionStatusTag status={r.status} />,
            },
            {
              title: '会话',
              render: (_, r) => (
                <Space direction="vertical" size={0}>
                  <Typography.Text style={{ fontSize: 13, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', maxWidth: 300 }}>
                    {r.title || r.case_id}
                  </Typography.Text>
                  <Typography.Text type="secondary" className="mono" style={{ fontSize: 11 }}>
                    {r.host || '本机'} · {fmtDateTime(r.updated_at)}
                  </Typography.Text>
                </Space>
              ),
            },
            {
              title: '用量',
              width: 130,
              render: (_, r) =>
                r.llm_calls > 0 ? (
                  <Tooltip title={`${r.llm_calls} 次 LLM 调用`}>
                    <Typography.Text className="mono" type="secondary" style={{ fontSize: 11 }}>
                      ⚡ {formatTokens(r.prompt_tokens + r.completion_tokens)} tok
                      {r.cost_usd > 0 && ` · ≈$${r.cost_usd < 0.01 ? r.cost_usd.toFixed(4) : r.cost_usd.toFixed(2)}`}
                    </Typography.Text>
                  </Tooltip>
                ) : null,
            },
            {
              title: '',
              width: 150,
              render: (_, r) => (
                <Space size={4}>
                  <Button
                    size="small"
                    type="link"
                    style={{ padding: 0 }}
                    icon={<ApartmentOutlined />}
                    onClick={() => {
                      selectSession(r.session_id);
                      setTopoFor({ slug: runsFor?.slug ?? '', sessionId: r.session_id });
                    }}
                  >
                    拓扑
                  </Button>
                  <Button
                    size="small"
                    type="link"
                    style={{ padding: 0 }}
                    onClick={() => {
                      setRunsFor(null);
                      openSession(r.session_id);
                    }}
                  >
                    打开
                  </Button>
                  {RERUNNABLE.has(r.status) && runsFor && (
                    <Tooltip title="以同链新建会话重跑（原会话保留可追溯）">
                      <Button
                        size="small"
                        type="link"
                        style={{ padding: 0 }}
                        icon={<RedoOutlined />}
                        onClick={() => {
                          setRunHost(r.host ?? '');
                          setRunInput('');
                          setRunFor(runsFor);
                        }}
                      >
                        重跑
                      </Button>
                    </Tooltip>
                  )}
                </Space>
              ),
            },
          ]}
        />
      </Drawer>

      <ChainTopologyDrawer
        open={!!topoFor}
        slug={topoFor?.slug ?? ''}
        sessionId={topoFor?.sessionId ?? ''}
        onClose={() => setTopoFor(null)}
      />

      <Drawer
        title={`运行工作流：${runFor?.slug ?? ''}`}
        width={480}
        open={!!runFor}
        destroyOnClose
        onClose={() => setRunFor(null)}
      >
        <Space direction="vertical" style={{ width: '100%' }} size={12}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            以 entry=chain 创建会话（与报障同一治理链：P0 红线/审计门/审批闸门全程生效）。
          </Typography.Text>
          <div>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>目标主机</Typography.Text>
            <Input
              value={runHost}
              onChange={(e) => setRunHost(e.target.value)}
              placeholder="主机名 / IP / ~/.ssh/config 别名；空=本机"
              style={{ marginTop: 4 }}
            />
            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
              含 execute/approval 处置节点的工作流必须指定目标主机（防命令静默落在服务本机）。
            </Typography.Text>
          </div>
          <div>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>触发输入</Typography.Text>
            <Input.TextArea
              rows={5}
              value={runInput}
              onChange={(e) => setRunInput(e.target.value)}
              placeholder="触发输入，如：检查 /data 分盘 IO 异常"
              style={{ marginTop: 4 }}
            />
          </div>
          <Button type="primary" block onClick={() => void run()}>
            触发
          </Button>
        </Space>
      </Drawer>
    </div>
  );
}
