// 链模板页（spec 2026-09-18-chain-v2-workflow §9）：自定义诊断链管理——列表（启停/运行/
// 记录/编辑/删除）+ 画布编辑器（DAG 拓扑 + 属性面板 + YAML 直编 + 客户端预检/服务端校验）
// + 触发弹窗（目标主机必填提示防 execute 静默落本机）。
// 语义提醒：链可派发不可路由——触发只有手动 run / automation entry=chain / 告警 labels.chain。
import { App as AntApp, Alert, Button, Drawer, Input, Popconfirm, Space, Switch, Table, Tag, Tooltip, Typography } from 'antd';
import { ApartmentOutlined, CaretRightOutlined, HistoryOutlined, PlusOutlined, ReloadOutlined } from '@ant-design/icons';
import { useEffect, useState } from 'react';
import * as chainsApi from '../../api/chains';
import type { ChainAlertRouteView, ChainRunView, ChainTemplateView } from '../../types/api';
import { useAssetNav } from '../../store/assetNavStore';
import { useSessionStore } from '../../store/sessionStore';
import { useChainDraftStore } from '../../store/chainDraftStore';
import type { ChainSpecVM } from '../../utils/chainGraph';
import { BianqueEmpty } from '../shared/BianqueEmpty';
import { SessionStatusTag } from '../shared/StatusTag';
import { errMsg } from '../../api/client';
import { fmtDateTime } from '../../utils/datetime';
import { formatTokens } from '../../utils/usage';
import { useListResource } from '../../hooks/useListResource';
import { ChainDagEditor } from './ChainDagEditor';
import { ChainTopologyDrawer } from './ChainTopologyDrawer';

// 告警→链路由规则状态 → 展示（管理面一期只读：规则在服务端 conf，修改重启生效）。
const ROUTE_STATUS: Record<string, { color: string; label: string }> = {
  enabled: { color: 'green', label: '启用模板' },
  pack: { color: 'blue', label: '包链' },
  disabled: { color: 'gold', label: '模板停用·回落' },
  missing: { color: 'red', label: '链缺失·回落' },
};

function AlertRoutesPanel() {
  const { rows } = useListResource<ChainAlertRouteView>(
    async () => (await chainsApi.getChainAlertRoutes()).routes ?? [],
    '告警路由规则加载失败',
  );
  if (rows.length === 0) return null;
  return (
    <Alert
      type={rows.some((r) => r.status === 'missing' || r.status === 'disabled') ? 'warning' : 'info'}
      showIcon
      style={{ padding: '6px 12px' }}
      message={
        <Space direction="vertical" size={2} style={{ width: '100%' }}>
          <Typography.Text style={{ fontSize: 12 }}>
            告警 → 诊断链路由（<b>{rows.length}</b> 条，自上而下首条命中生效）——规则由服务端 conf 配置（alert.chain_routes），修改后重启生效
          </Typography.Text>
          {rows.map((r, i) => {
            const st = ROUTE_STATUS[r.status] ?? { color: 'default', label: r.status };
            const cond = [
              r.severity && `档位 ${r.severity}`,
              r.source && `源 ${r.source}`,
              ...Object.entries(r.labels ?? {}).map(([k, v]) => `${k}=${v}`),
            ].filter(Boolean).join(' · ') || '任意告警';
            return (
              <Typography.Text key={i} style={{ fontSize: 12 }} className="mono">
                {i + 1}. {cond} → {r.chain} <Tag color={st.color} style={{ marginInlineEnd: 0, fontSize: 11, lineHeight: '16px' }}>{st.label}</Tag>
              </Typography.Text>
            );
          })}
        </Space>
      }
    />
  );
}

// 包声明链只读标记：created_by="pack:<包名>"（服务端 List 合并包链时打上）。
// 定义在包文件里——启停归包级插件启停，编辑/删除无意义；运行/记录照常。
const isPackChain = (t: ChainTemplateView): boolean => (t.created_by ?? '').startsWith('pack:');

export function ChainsView() {
  const { message } = AntApp.useApp();
  const [formOpen, setFormOpen] = useState(false);
  const [editing, setEditing] = useState<ChainTemplateView | null>(null);
  const [runFor, setRunFor] = useState<ChainTemplateView | null>(null);
  const [runInput, setRunInput] = useState('');
  const [runHost, setRunHost] = useState('');
  const [runsFor, setRunsFor] = useState<ChainTemplateView | null>(null);
  const [runs, setRuns] = useState<ChainRunView[]>([]);
  const [runsLoading, setRunsLoading] = useState(false);
  // 运行历史「拓扑」直达：selectSession 让该会话事件流经 store（SSE+回放），抽屉实况渲染。
  // 不切页——链页保持挂载，抽屉关掉可继续看记录或「打开」进时间线。
  const [topoFor, setTopoFor] = useState<{ slug: string; sessionId: string } | null>(null);
  const selectSession = useSessionStore((s) => s.selectSession);
  const openSession = useAssetNav((s) => s.openSession);

  const { rows, loading, refetch: fetchList } = useListResource<ChainTemplateView>(
    async () => (await chainsApi.listChains()).chains ?? [],
    '链模板清单加载失败',
  );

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

  // 链运行历史（entry=chain 会话，slug=pinned_expert 查询键）。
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
            新建链模板
          </Button>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            自定义诊断链：可派发不可路由；触发 = 手动运行 / 定时任务 entry=chain / 告警 labels.chain
          </Typography.Text>
        </Space>
        <Alert
          type="info"
          showIcon
          message="节点七类：agent（专家）/ tool（只读 MCP 工具）/ condition（确定性分支）/ approval（人工闸门）/ notify（通知）/ execute（预置处置）/ parallel（并行）"
          style={{ padding: '4px 12px' }}
        />
        <AlertRoutesPanel />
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
              title: '链',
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
                      <Popconfirm title="确认删除该链模板？" onConfirm={() => void remove(t)}>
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
          locale={{ emptyText: '这条链还没有触发记录' }}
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
              width: 110,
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
        title={`运行链：${runFor?.slug ?? ''}`}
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
              含 execute/approval 处置节点的链必须指定目标主机（防命令静默落在服务本机）。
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
