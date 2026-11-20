// 工作流运行 Tab（批次一百七十四挂账清偿）：跨工作流统一运行视图。
// 主表=全工作流 entry=chain 会话（getChainRuns 空 slug 全局语义，覆盖手动/定时/告警全部
// 触发来源）；下方「定时触发簿记」段=跨规则最近异常拍（skipped/failed——到点但没建成
// 会话的触发在这里显形，团队作用域服务端裁定）。挂账语义见批一百七十二收尾注记。
import { App as AntApp, Button, Checkbox, Empty, Segmented, Select, Space, Spin, Table, Tag, Tooltip, Typography } from 'antd';
import { ApartmentOutlined, HistoryOutlined, ReloadOutlined } from '@ant-design/icons';
import { useCallback, useEffect, useMemo, useState } from 'react';
import * as chainsApi from '../../api/chains';
import * as autoApi from '../../api/automations';
import type { AutomationRunView, AutomationView, ChainRunView } from '../../types/api';
import { useAssetNav } from '../../store/assetNavStore';
import { SessionStatusTag } from '../shared/StatusTag';
import { BianqueEmpty } from '../shared/BianqueEmpty';
import { errMsg } from '../../api/client';
import { fmtDateTime } from '../../utils/datetime';
import { formatTokens } from '../../utils/usage';
import { RUN_STATUS_TAG } from '../../utils/vocab';
import { sourceTagOf } from '../../utils/workflowTriggers';
import { ChainTopologyDrawer } from '../chains/ChainTopologyDrawer';

// 簿记异常态（触发失败/重叠跳过——没建成会话的拍；run_pending 是进行中不算异常）。
const BOOKKEEPING_ABNORMAL = new Set(['skipped_overlap', 'failed_enqueue']);

// filterChainRuns 主表筛选（纯，批618）：状态 + 工作流双维；'' 表示不筛。
export function filterChainRuns(runs: ChainRunView[], status: 'all' | 'failed', chain: string): ChainRunView[] {
  return runs.filter(
    (r) => (status === 'all' || r.status === 'failed') && (chain === '' || r.pinned_expert === chain),
  );
}

// chainOptionsOf 工作流筛选项（纯）：从运行行提取去重排序的 pinned_expert。
export function chainOptionsOf(runs: ChainRunView[]): { value: string; label: string }[] {
  const set = new Set<string>();
  for (const r of runs) if (r.pinned_expert) set.add(r.pinned_expert);
  return [...set].sort().map((v) => ({ value: v, label: v }));
}

export function WorkflowRunsTab() {
  const { message } = AntApp.useApp();
  const openSession = useAssetNav((s) => s.openSession);
  const [runs, setRuns] = useState<ChainRunView[]>([]);
  const [automations, setAutomations] = useState<AutomationView[]>([]);
  const [bookkeeping, setBookkeeping] = useState<AutomationRunView[]>([]);
  const [loading, setLoading] = useState(true);
  const [statusFilter, setStatusFilter] = useState<'all' | 'failed'>('all');
  // 按工作流筛选（批618）：'' = 全部；选项从运行行提取（无需额外取数）。
  const [chainFilter, setChainFilter] = useState('');
  // 运行中自动刷新（批618）：只在本页有 running 行时每 12s 静默刷新（不闪 loading）。
  const [autoRefresh, setAutoRefresh] = useState(true);
  const [topoFor, setTopoFor] = useState<{ slug: string; sessionId: string } | null>(null);

  const load = useCallback(
    (silent = false) => {
      if (!silent) setLoading(true);
      void Promise.all([
        chainsApi.getChainRuns('', 50),
        autoApi.listAutomations().catch(() => ({ automations: [] as AutomationView[] })),
        autoApi.listAutomationRuns('', 50).catch(() => ({ runs: [] as AutomationRunView[] })),
      ])
        .then(([r, a, b]) => {
          setRuns(r.runs ?? []);
          setAutomations(a.automations ?? []);
          setBookkeeping(b.runs ?? []);
        })
        .catch((e) => message.error(errMsg(e, '运行记录加载失败')))
        .finally(() => {
          if (!silent) setLoading(false);
        });
    },
    [message],
  );
  const refetch = useCallback(() => load(false), [load]);
  const silentRefetch = useCallback(() => load(true), [load]);

  useEffect(() => {
    refetch();
  }, [refetch]);

  // 轻轮询：有 running 行且开关开时才起 interval（空转页面不打扰后端）。
  const hasRunning = runs.some((r) => r.status === 'running');
  useEffect(() => {
    if (!autoRefresh || !hasRunning) return;
    const t = setInterval(() => silentRefetch(), 12000);
    return () => clearInterval(t);
  }, [autoRefresh, hasRunning, silentRefetch]);

  const titleOf = useMemo(() => {
    const m = new Map(automations.map((a) => [a.id, a.title]));
    return (id: string) => m.get(id) ?? id;
  }, [automations]);

  const abnormal = bookkeeping.filter((r) => BOOKKEEPING_ABNORMAL.has(r.status));
  const chainOptions = useMemo(() => chainOptionsOf(runs), [runs]);
  const filtered = filterChainRuns(runs, statusFilter, chainFilter);

  return (
    <div style={{ padding: 16, overflowY: 'auto', flex: 1 }}>
      <Space direction="vertical" size={12} style={{ width: '100%' }}>
        <Space direction="vertical" size={6} style={{ width: '100%' }}>
          <Space wrap>
          <Button icon={<ReloadOutlined />} onClick={refetch}>
            刷新
          </Button>
          <Segmented
            size="small"
            value={statusFilter}
            onChange={(v) => setStatusFilter(v as typeof statusFilter)}
            options={[
              { label: `全部 ${runs.length}`, value: 'all' },
              { label: `失败 ${runs.filter((r) => r.status === 'failed').length}`, value: 'failed' },
            ]}
          />
          <Select
            size="small"
            style={{ width: 240 }}
            allowClear
            showSearch
            placeholder="全部工作流"
            value={chainFilter || undefined}
            options={chainOptions}
            onChange={(v) => setChainFilter(v ?? '')}
          />
          <Checkbox
            checked={autoRefresh}
            onChange={(e) => setAutoRefresh(e.target.checked)}
            style={{ whiteSpace: 'nowrap' }}
          >
            运行中自动刷新
          </Checkbox>
          </Space>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            全部工作流的运行（含手动 / 定时 / 告警路由触发），新→旧最多 50 条；有运行中的行时自动刷新
          </Typography.Text>
        </Space>
        <Spin spinning={loading}>
          <Table<ChainRunView>
            rowKey="session_id"
            size="small"
            locale={{
              emptyText: (
                <div className="bq-table-empty">
                  <BianqueEmpty size="compact" />
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    还没有运行记录——手动运行 / 定时触发 / 告警路由触发的工作流会话会出现在这里
                  </Typography.Text>
                </div>
              ),
            }}
            dataSource={filtered}
            pagination={{ pageSize: 10 }}
            columns={[
              { title: '状态', width: 90, render: (_, r) => <SessionStatusTag status={r.status} /> },
              {
                title: '工作流',
                width: 220,
                render: (_, r) => (
                  <Typography.Text code className="mono" style={{ fontSize: 12 }}>
                    {r.pinned_expert || '-'}
                  </Typography.Text>
                ),
              },
              {
                title: '来源',
                width: 80,
                render: (_, r) => {
                  const t = sourceTagOf(r.source);
                  if (!t.label) return null;
                  const tip = t.kind === 'automation' && t.ref ? `定时任务：${titleOf(t.ref)}` : t.ref ? `操作者：${t.ref}` : '';
                  return (
                    <Tooltip title={tip}>
                      <Tag color={t.color} style={{ marginInlineEnd: 0, fontSize: 11, lineHeight: '16px' }}>{t.label}</Tag>
                    </Tooltip>
                  );
                },
              },
              {
                title: '会话',
                render: (_, r) => (
                  <Space direction="vertical" size={0}>
                    <Typography.Text style={{ fontSize: 13, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', maxWidth: 320 }}>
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
                width: 140,
                render: (_, r) => (
                  <Space size={4}>
                    {r.pinned_expert && (
                      <Button
                        size="small"
                        type="link"
                        style={{ padding: 0 }}
                        icon={<ApartmentOutlined />}
                        onClick={() => setTopoFor({ slug: r.pinned_expert, sessionId: r.session_id })}
                      >
                        拓扑
                      </Button>
                    )}
                    <Button size="small" type="link" style={{ padding: 0 }} onClick={() => openSession(r.session_id)}>
                      打开
                    </Button>
                  </Space>
                ),
              },
            ]}
          />
        </Spin>

        {abnormal.length > 0 && (
          <div>
            <Space size={6} style={{ marginBottom: 6 }}>
              <HistoryOutlined />
              <b>定时触发簿记</b>
              <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                到点但未建成会话的拍（重叠跳过 / 触发失败）——正常拍在各规则的「历史」里
              </Typography.Text>
            </Space>
            <Table<AutomationRunView>
              rowKey="id"
              size="small"
              locale={{ emptyText: <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} /> }}
              dataSource={abnormal}
              pagination={false}
              columns={[
                { title: '规则', render: (_, r) => <Typography.Text style={{ fontSize: 12 }}>{titleOf(r.automation_id)}</Typography.Text> },
                {
                  title: '状态',
                  width: 110,
                  render: (_, r) => {
                    const m = RUN_STATUS_TAG[r.status];
                    return m ? <Tag color={m.color}>{m.label}</Tag> : <Tag>{r.status}</Tag>;
                  },
                },
                { title: '时间', width: 165, dataIndex: 'created_at', render: (v: string) => fmtDateTime(v) },
                { title: '说明', dataIndex: 'error', ellipsis: true, render: (v: string) => v || '-' },
              ]}
            />
          </div>
        )}
      </Space>

      <ChainTopologyDrawer
        open={!!topoFor}
        slug={topoFor?.slug ?? ''}
        sessionId={topoFor?.sessionId ?? ''}
        onClose={() => setTopoFor(null)}
      />
    </div>
  );
}
