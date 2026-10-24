// 链运行拓扑抽屉（可独立打开）：给定 slug + 会话 id，结构从模板表/包声明链双路寻址，
// 状态源 = sessionStore 事件账本（调用方须先 selectSession 让 SSE/回放流入）。
// 二轮（对标 ZCode）：迷你轨道灯（节点扁平序点列，点击定位画布节点）+ 节点点击详情
//（状态迁移时间线/耗时/approval_id 复制/agent 节点唯一定位时的本步结果摘要）。
//
// 两套模型：v2 树模型按 path 寻址（engine 的 path 与画布节点 id 同构）；v3 图模型按
// node_id 寻址（spec §5.7：v3 以 node_id 为准，path 字段仅作 v2 兼容保留）。
import { App as AntApp, Drawer, Empty, Space, Tag, Tooltip, Typography } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import { listChains, getChainDef } from '../../api/chains';
import { errMsg } from '../../api/client';
import { useSessionStore } from '../../store/sessionStore';
import { isGraphSpec, parseChainSpec } from '../../utils/chainGraph';
import type { ChainSpecVM } from '../../utils/chainGraph';
import { chainRunStates, flattenChainPaths } from '../../utils/chainRuntime';
import { graphRunSummary } from '../../utils/chainGraph/graphRun';
import type { ChainNodeRunState } from '../../utils/chainRuntime';
import type { WireEvent } from '../../types/domain';
import { CopyButton } from '../shared/CopyButton';
import { durationText, fmtClock } from '../../utils/datetime';
import { ChainCanvas, RUN_STATE_VISUAL } from './ChainCanvas';
import { PlanReportView } from '../timeline/PlanReportView';
import { useExpertOptions } from '../../hooks/useExpertNames';

// 图例：节点右上角状态点（与 ChainCanvas RUN_STATE_VISUAL 同色）。
export const CHAIN_TOPOLOGY_LEGEND: { color: string; label: string }[] = [
  { color: 'var(--fn-color-brand)', label: '执行中' },
  { color: '#3fb950', label: '成功/已批准' },
  { color: '#9254de', label: '等待审批' },
  { color: '#faad14', label: '被拦降级' },
  { color: '#ff4d4f', label: '失败/驳回/超时' },
  { color: '#8c8c8c', label: '未执行' },
];

// chain_node 事件负载（引擎 pubChainNode：chain/path/node_id/node_type/status + extra）。
interface ChainNodeEv {
  status: string;
  occurredAt: string;
  extra: Record<string, unknown>;
}

// 图模型运行态折叠：按 node_id 寻址（spec §5.7：v3 以 node_id 为准，path 仅 v2 兼容）。
// 缺 node_id 时回落 path——存量事件照样能点亮。
export function graphRunStates(events: WireEvent[]): Record<string, ChainNodeRunState> {
  const out: Record<string, ChainNodeRunState> = {};
  for (const ev of events) {
    if (ev.type !== 'chain_node') continue;
    const p = ev.payload ?? {};
    const nodeId = typeof p.node_id === 'string' && p.node_id ? p.node_id : null;
    const path = typeof p.path === 'string' ? p.path : null;
    const id = nodeId ?? path;
    const status = typeof p.status === 'string' ? p.status : null;
    if (!id || !status) continue;
    const st: ChainNodeRunState = { status: status as ChainNodeRunState['status'], at: ev.id };
    // ⭐ 同 chainRuntime.ts：保留任意分支标识（v3 图模型下是 case id）。
    if (typeof p.branch === 'string' && p.branch) st.branch = p.branch;
    if (typeof p.approval_id === 'string' && p.approval_id) st.approvalId = p.approval_id;
    const prev = out[id];
    if (!prev || prev.at <= ev.id) out[id] = st;
  }
  return out;
}

function NodeDetail({ spec, path, slug, sessionId }: { spec: ChainSpecVM; path: string; slug: string; sessionId: string }) {
  const events = useSessionStore((s) => s.events);
  const steps = useSessionStore((s) => s.steps);
  const graphMode = isGraphSpec(spec);
  const node = graphMode
    ? (spec.nodes ?? []).find((n) => n.id === path)
    : flattenChainPaths(spec).find((n) => n.path === path);
  // 图模型按 node_id 匹配事件（v3 以 node_id 为准）；树模型按 path。
  const evs = useMemo<ChainNodeEv[]>(
    () =>
      events
        .filter((e) => {
          if (e.type !== 'chain_node') return false;
          const p = e.payload ?? {};
          return graphMode ? p.node_id === path : p.path === path;
        })
        .map((e) => ({
          status: typeof e.payload?.status === 'string' ? e.payload.status : '',
          occurredAt: e.occurred_at,
          extra: (e.payload ?? {}) as Record<string, unknown>,
        })),
    [events, path, graphMode],
  );
  const childEvs = useMemo(
    () =>
      events.filter((e) => {
        if (e.type !== 'chain_node') return false;
        const p = e.payload ?? {};
        const v = graphMode ? p.node_id : p.path;
        return typeof v === 'string' && v.startsWith(path + '/');
      }),
    [events, path, graphMode],
  );
  if (!node) return null;
  const last = evs[evs.length - 1];
  const dur =
    evs.length >= 2
      ? durationText(evs[0].occurredAt, evs[evs.length - 1].occurredAt)
      : null;
  // agent 节点唯一定位环节（AgentSlug 恰好只出现一次——并行同名专家无法唯一定位则不展示
  // 报告摘要，避免张冠李戴）→ 本步结果摘要
  const nodeType = graphMode ? (node as { type: string }).type : (node as { type: string }).type;
  const nodeLabel = graphMode
    ? ((spec.nodes ?? []).find((n) => n.id === path)?.agent ?? '')
    : (node as { label: string }).label;
  const matched = nodeType === 'agent' ? steps.filter((st) => st.agent_slug === nodeLabel) : [];
  const step = matched.length === 1 ? matched[0] : undefined;
  const approvalID = evs.map((e) => (typeof e.extra.approval_id === 'string' ? e.extra.approval_id : undefined)).find(Boolean);
  const nodeTitle = graphMode ? ((spec.nodes ?? []).find((n) => n.id === path)?.title || nodeLabel || path) : (node as { label: string }).label;

  return (
    <div style={{ borderTop: '1px solid var(--border)', marginTop: 8, paddingTop: 8 }}>
      <Space size={6} wrap>
        <Tag style={{ margin: 0 }}>{nodeType}</Tag>
        <b style={{ fontSize: 13 }}>{nodeTitle}</b>
        {last && (
          <Tag style={{ margin: 0 }} color={RUN_STATE_VISUAL[last.status]?.color}>
            {RUN_STATE_VISUAL[last.status]?.label ?? last.status}
          </Tag>
        )}
        {dur && (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            耗时 {dur}
          </Typography.Text>
        )}
        {childEvs.length > 0 && (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            子节点留痕 {childEvs.length} 条
          </Typography.Text>
        )}
        <Typography.Text type="secondary" className="mono" style={{ fontSize: 10 }}>
          {path}
        </Typography.Text>
      </Space>
      {evs.length > 0 && (
        <div style={{ marginTop: 6, display: 'flex', flexDirection: 'column', gap: 2 }}>
          {evs.map((e, i) => (
            <Typography.Text key={i} type="secondary" style={{ fontSize: 11 }}>
              <span className="mono">{fmtClock(e.occurredAt)}</span>{' '}
              {RUN_STATE_VISUAL[e.status]?.label ?? e.status}
              {typeof e.extra.reason === 'string' && ` · ${e.extra.reason}`}
              {typeof e.extra.error === 'string' && ` · ${e.extra.error}`}
            </Typography.Text>
          ))}
        </div>
      )}
      {approvalID && (
        <div style={{ marginTop: 6 }}>
          <CopyButton text={approvalID} tip="复制审批单号，到「审批」页粘贴检索">
            审批单 {approvalID}
          </CopyButton>
        </div>
      )}
      {step?.report && (
        <div style={{ marginTop: 8 }}>
          <Typography.Text type="secondary" style={{ fontSize: 11 }}>
            本步结果（{step.agent_slug}）
          </Typography.Text>
          <PlanReportView raw={step.report} />
        </div>
      )}
      <Typography.Text type="secondary" style={{ fontSize: 10, display: 'block', marginTop: 4 }}>
        会话 {sessionId.slice(0, 12)}… · {slug}
      </Typography.Text>
    </div>
  );
}

export function ChainTopologyDrawer({ open, slug, sessionId, onClose }: {
  open: boolean;
  slug: string;
  sessionId: string;
  onClose: () => void;
}) {
  const { message } = AntApp.useApp();
  const [spec, setSpec] = useState<ChainSpecVM | null>(null);
  const [missing, setMissing] = useState(false);
  const [selected, setSelected] = useState<string | null>(null);
  const events = useSessionStore((s) => s.events);
  const expertNames = useExpertOptions().bySlug;

  const states = useMemo(() => (spec && isGraphSpec(spec) ? graphRunStates(events) : chainRunStates(events)), [events, spec]);
  // ⭐ 图级事件概览（批次四百二十二）：图开始/结束（含 aborted 原因）、**变量未解析**
  // （模板写错的唯一显式信号）、节点重试。此前这三类事件前端零消费 ⇒ 用户看不到。
  const runSummary = useMemo(() => graphRunSummary(events), [events]);
  const rail = useMemo(() => {
    if (!spec) return [];
    if (isGraphSpec(spec)) {
      // 图模型轨道灯 = 图节点（锚点是 node_id，与事件/续跑同口径）
      return (spec.nodes ?? []).map((n) => ({
        path: n.id,
        type: n.type,
        label: n.title || n.agent || n.tool || n.id,
      }));
    }
    return flattenChainPaths(spec);
  }, [spec]);

  // 打开时按 slug 寻结构：自定义链走模板表；包声明链（system-patrol/fault-diagnosis 等
  // 固定在 experts 资产）走 /chains/def 只读面。两处都没有 → 提示模板缺失。
  useEffect(() => {
    if (!open || !slug) return;
    setMissing(false);
    setSpec(null);
    setSelected(null);
    void listChains()
      .then((r) => {
        const t = (r.chains ?? []).find((c) => c.slug === slug);
        if (t) {
          setSpec(parseChainSpec(t.spec_yaml));
          return null;
        }
        return getChainDef(slug).then((d) => {
          if (d.spec_yaml) setSpec(parseChainSpec(d.spec_yaml));
          else setMissing(true);
        });
      })
      .catch((e) => message.error(errMsg(e, '链结构加载失败')));
  }, [open, slug, message]);

  return (
    <Drawer
      title={`链运行拓扑：${slug}`}
      width={Math.min(1080, window.innerWidth - 48)}
      open={open}
      destroyOnClose
      onClose={onClose}
    >
      {missing ? (
        <Typography.Text type="secondary">
          未找到该链的结构定义：自定义链可能已被删除，包声明链需在 experts 资产的 chain.yaml 中存在。
        </Typography.Text>
      ) : spec ? (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 8, height: '100%' }}>
          {/* 迷你轨道灯（对标 ZCode RunRail）：扁平节点点列，点击定位画布节点 */}
          <div className="topo-rail">
            {rail.map((n) => {
              const st = states[n.path];
              const visual = st ? RUN_STATE_VISUAL[st.status] : undefined;
              const running = st?.status === 'running';
              return (
                <Tooltip key={n.path} title={`${n.path} · ${n.label}${visual ? ` · ${visual.label}` : ''}`}>
                  <button
                    type="button"
                    className={`topo-rail-dot${running ? ' pulse' : ''}${selected === n.path ? ' sel' : ''}`}
                    style={{ background: visual?.color ?? 'transparent', borderColor: visual?.color ?? 'var(--border)' }}
                    onClick={() => setSelected(n.path)}
                    aria-label={`定位节点 ${n.label}`}
                  />
                </Tooltip>
              );
            })}
          </div>
          {/* 图级运行概览（批次四百二十二）：图开始/结束 + 变量未解析 + 重试 */}
          {runSummary.started || runSummary.completed || runSummary.unresolved.length > 0 || runSummary.retried.length > 0 ? (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
              <Space size={4} wrap>
                {runSummary.started ? (
                  <Tag color="blue" style={{ margin: 0 }}>
                    图开始 · {runSummary.started.nodeCount} 节点 / {runSummary.started.edgeCount} 边
                  </Tag>
                ) : null}
                {runSummary.completed ? (
                  <Tag color={runSummary.completed.aborted ? 'red' : 'green'} style={{ margin: 0 }}>
                    {runSummary.completed.aborted
                      ? `图被中止：${runSummary.completed.aborted}`
                      : `图完成 · 执行 ${runSummary.completed.executed} / 跳过 ${runSummary.completed.skipped} · ${runSummary.completed.waves} 层`}
                  </Tag>
                ) : null}
              </Space>
              {/* ⚠️ 变量未解析：模板写错的唯一显式信号（不静默空串）——点击定位节点 */}
              {runSummary.unresolved.length > 0 ? (
                <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4, alignItems: 'center' }}>
                  <Typography.Text type="warning" style={{ fontSize: 12 }}>
                    ⚠ 以下节点引用了未解析的变量（下游拿到空串）：
                  </Typography.Text>
                  {runSummary.unresolved.map((u) => (
                    <Tag
                      key={u.nodeId}
                      color="orange"
                      style={{ margin: 0, cursor: 'pointer' }}
                      onClick={() => setSelected(u.nodeId)}
                    >
                      {u.nodeId}：{u.vars.join('、')}
                    </Tag>
                  ))}
                </div>
              ) : null}
              {runSummary.retried.length > 0 ? (
                <div style={{ display: 'flex', flexWrap: 'wrap', gap: 4, alignItems: 'center' }}>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    重试过（瞬态错误）：
                  </Typography.Text>
                  {runSummary.retried.map((r, i) => (
                    <Tag
                      key={`${r.nodeId}-${i}`}
                      color="gold"
                      style={{ margin: 0, cursor: 'pointer' }}
                      onClick={() => setSelected(r.nodeId)}
                    >
                      {r.nodeId} 第 {r.attempt}/{r.maxAttempts} 次
                    </Tag>
                  ))}
                </div>
              ) : null}
            </div>
          ) : null}
          <ChainCanvas
            spec={spec}
            expertNames={expertNames}
            states={states}
            selected={selected}
            onSelect={setSelected}
            fitKey={`${slug}:${sessionId}`}
            emptyHint="这条链没有定义任何步骤"
          />
          {selected && <NodeDetail spec={spec} path={selected} slug={slug} sessionId={sessionId} />}
          <Space size={4} wrap>
            {CHAIN_TOPOLOGY_LEGEND.map((l) => (
              <Tag key={l.label} style={{ margin: 0 }} color={l.color}>
                {l.label}
              </Tag>
            ))}
            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
              点击节点/轨道灯看运行详情；状态点为节点最新执行状态，未命中分支整体置灰。
              {Object.keys(states).length === 0 && ' 本会话链节点留痕加载中或无留痕（非链节点编排仅展示结构）。'}
            </Typography.Text>
          </Space>
        </div>
      ) : (
        <Empty description="加载链模板…" style={{ marginTop: 48 }} />
      )}
    </Drawer>
  );
}
