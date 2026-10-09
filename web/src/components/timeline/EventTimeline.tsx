// 时间线主视图：buildTimeline 产物 → antd Timeline 渲染分派；自动吸底 + 待审批定位。
// 视图切换：流式（默认，时间线）/ 树形（parent_step_id 真实拓扑嵌套）。
import { App as AntApp, Button, Segmented, Space, Timeline, Tooltip } from 'antd';
import { fmtClock } from '../../utils/datetime';
import type { TimelineItemProps } from 'antd';
import { ArrowDownOutlined, ArrowUpOutlined, CloseOutlined, DownOutlined, SearchOutlined } from '@ant-design/icons';
import { Empty, Typography } from 'antd';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { stepTone } from '../../theme';
import { useAutoScroll } from '../../hooks/useAutoScroll';
import { useThrottledValue } from '../../hooks/useThrottledValue';
import { useComposerDraftStore } from '../../store/composerDraftStore';
import { useChainDraftStore } from '../../store/chainDraftStore';
import { useAssetNav } from '../../store/assetNavStore';
import { useSessionStore } from '../../store/sessionStore';
import { liveReportText } from '../../store/sessionStore';
import { promoteDraftChain } from '../../api/chains';
import { injectInput } from '../../api/sessions';
import { errMsg } from '../../api/client';
import { parseChainSpec } from '../../utils/chainGraph';
import type { ChartSpecVM, ObservationVM, TimelineItem } from '../../types/domain';
import { collectChartsFromSteps, currentRoundSteps } from '../../utils/planReport';
import { buildRounds, buildTimeline, type RoundSegment } from '../../utils/timeline';
import { buildStepTree } from '../../utils/stepTree';
import { buildExecTimeline } from '../../utils/execTimeline';
import { ApprovalCard } from './ApprovalCard';
import { QuestionCard } from './QuestionCard';
import { AutomationSuggestCard } from './AutomationSuggestCard';
import { BianqueEmpty } from '../shared/BianqueEmpty';
import { BianquePulse } from '../shared/BianqueMark';
import { IntentRouteCard } from './IntentRouteCard';
import { LiveOutputStream } from './LiveOutputStream';
import { NoticeNode } from './NoticeNode';
import { PlanReportView } from './PlanReportView';
import { ReportCard } from './ReportCard';
import { SpecialistGroup } from './SpecialistGroup';
import { SpawnCard } from './SpawnCard';
import { TodoProgressPanel } from '../session/TodoProgressPanel';

// 实质节点词表（模块级：每次 render 重建 Set 曾是无谓分配）。
const SUBSTANTIVE = new Set(['intent', 'step', 'step-group', 'approval', 'report', 'spawn']);
import { StepNode } from './StepNode';
import { StepTree } from './StepTree';
import { ThoughtStream } from './ThoughtStream';
import { UserMessage } from './UserMessage';
import VerdictCard from './VerdictCard';
import { ArtifactCard } from './ArtifactCard';

// 时间线条目入场：新节点（实时推送或首次回放）挂载时淡入上移一次；
// 已渲染节点因 key 稳定不重挂、不会重播。
function fadeUp(node: React.ReactNode): React.ReactNode {
  return <div className="fade-up">{node}</div>;
}

// 跳转锚点键（批次一百五十二「诊断大脑」详情条目跳回时间线）：带 ev 的事件卡按事件
// id 定位，步骤卡按 step_id——大脑抽屉 onJump 经 data-jump 选择器定位滚动。
function jumpKeyOf(it: TimelineItem): string | undefined {
  if ('ev' in it && it.ev) return `ev-${it.ev.id}`;
  if (it.kind === 'step') return `step-${it.node.step.id}`;
  return undefined;
}


// 轮摘要行（折叠态触发器，对标 ZCode "Worked for Ns"）：耗时=轮首到收尾的墙钟差。
// 批次二百五十三密度行：耗时之外补「N 工具 · N 审批 · Nk tokens」——轮内 items 前端
// 派生（rounds.ts statsOf），折叠态一眼看清这轮干了什么量级，免展开清点。
function roundDurationLabel(seg: RoundSegment): string {
  if (!seg.startedAt || !seg.endedAt) return '';
  const ms = Date.parse(seg.endedAt) - Date.parse(seg.startedAt);
  if (!Number.isFinite(ms) || ms <= 0) return '';
  return ` · 耗时 ${Math.max(1, Math.round(ms / 1000))}s`;
}

function fmtTokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 1_000) return `${Math.round(n / 1_000)}k`;
  return String(n);
}

function roundStatsLabel(seg: RoundSegment): string {
  const st = seg.stats;
  if (!st) return '';
  const parts: string[] = [];
  if (st.tools > 0) parts.push(`${st.tools} 工具`);
  if (st.approvals > 0) parts.push(`${st.approvals} 审批`);
  if (st.tokens > 0) parts.push(`${fmtTokens(st.tokens)} tok`);
  return parts.length ? ` · ${parts.join(' · ')}` : '';
}

function roundSummaryItem(seg: RoundSegment, onExpand: () => void): TimelineItemProps {
  const label =
    seg.status === 'needs_review' ? '已完成本轮（待人工复核）' : seg.status === 'succeeded' ? '已完成本轮' : '本轮已收起';
  return {
    color: seg.status === 'needs_review' ? 'gold' : 'gray',
    children: (
      <div
        onClick={onExpand}
        style={{ cursor: 'pointer', fontSize: 12, color: 'var(--text-secondary)', userSelect: 'none' }}
      >
        <DownOutlined style={{ fontSize: 10, transform: 'rotate(-90deg)', marginRight: 8 }} />
        {label} · {seg.count} 项
        {roundDurationLabel(seg)}
        {roundStatsLabel(seg)}
        <Typography.Text type="secondary" style={{ fontSize: 11, marginLeft: 8 }}>
          点击展开
        </Typography.Text>
      </div>
    ),
  };
}

function roundCollapseItem(seg: RoundSegment, onCollapse: () => void): TimelineItemProps {
  return {
    color: 'gray',
    children: (
      <div
        onClick={onCollapse}
        style={{ cursor: 'pointer', fontSize: 12, color: 'var(--text-secondary)', userSelect: 'none' }}
      >
        <DownOutlined style={{ fontSize: 10, marginRight: 8 }} />
        收起本轮
      </div>
    ),
  };
}

function noticeColor(level: 'info' | 'warn' | 'error'): string {
  return level === 'error' ? 'red' : level === 'warn' ? 'gold' : 'blue';
}

// ── 诊断等待屏：会话已开跑但首个实质事件（意图路由/步骤）尚未到达的空窗期，
// 用品牌心电动画 + 轮换阶段文案 + 等待计时告诉用户"引擎在工作"，杜绝假死观感。
const DIAGNOSING_HINTS = [
  '正在分诊…',
  '意图路由中…',
  '正在编排诊断流程…',
  '专家即将就位，开始采集…',
];

function DiagnosingPane({ since }: { since: number }) {
  const [tick, setTick] = useState(0);
  useEffect(() => {
    const t = setInterval(() => setTick((n) => n + 1), 2200);
    return () => clearInterval(t);
  }, []);
  const elapsed = Math.max(0, Math.round((Date.now() - since) / 1000));
  return (
    <div className="fade-up" style={{ display: 'flex', flexDirection: 'column', alignItems: 'center', padding: '26px 0 10px' }}>
      <BianqueEmpty />
      <Typography.Text type="secondary" style={{ marginTop: 10, fontSize: 13 }}>
        {DIAGNOSING_HINTS[Math.floor(tick / 2) % DIAGNOSING_HINTS.length]}
      </Typography.Text>
      <Typography.Text type="secondary" className="mono" style={{ fontSize: 11, marginTop: 2 }}>
        已等待 {elapsed}s
      </Typography.Text>
    </div>
  );
}

// 等待屏节点（纯函数，不持状态——since 由调用方传入稳定基准，
// 计时/轮换状态在 DiagnosingPane 内部以真实组件身份渲染）。
function diagnosingItem(since: number): TimelineItemProps {
  return { color: 'blue', children: <DiagnosingPane since={since} /> };
}

// 观测 → 查找文本（step/step-group 同一映射；此前 lambda 两份逐字复制）。
function obsFindText(o: ObservationVM): string {
  return o.type === 'tool-call'
    ? `${o.tool} ${o.args}`
    : o.type === 'tool-result'
      ? o.output
      : o.type === 'execution'
        ? `${o.cmd} ${o.output}`
        : o.text ?? '';
}

// 会话内查找的条目文本提取（批次四十二）：按 kind 取主要人话字段。无 default——
// 新增 TimelineItem kind 而漏登记时此处编译期报错（杜绝 ⌘F 查找静默缺席）。
function findTextOf(it: TimelineItem): string {
  switch (it.kind) {
    case 'user-msg':
      return it.text;
    case 'session-start':
      return `${it.continued ? '续跑起点' : '会话起点'} ${it.entry} ${it.host} ${it.cluster ?? ''}`;
    case 'intent':
      return `${it.target} ${it.reason} ${it.question} ${it.track ?? ''}`;
    case 'spawn':
      return `${it.target} ${it.detail} ${it.status ?? ''}`;
    case 'step':
      return [
        it.node.step.agent_slug,
        it.node.confidence ?? '',
        ...it.node.observations.map(obsFindText),
      ].join(' ');
    case 'step-group':
      return [
        it.title,
        ...it.steps.map((n) => n.step.agent_slug),
        ...it.observations.map(obsFindText),
      ].join(' ');
    case 'notice':
      return it.text;
    case 'verdict':
      return `${it.confidence} ${JSON.stringify(it.stances)}`;
    case 'approval':
      return `${it.approval.request_type} ${it.approval.status}`;
    case 'automation-suggest':
      return `${it.draft.title} ${it.draft.input}`;
    case 'artifact':
      return `${it.title} v${it.seq}`;
    case 'round-report':
      return it.raw;
    case 'report':
      return it.markdown;
  }
}

function toTimelineItem(
  item: TimelineItem,
  verdicts?: { agent: string; stance: string; reason?: string }[],
  charts?: ChartSpecVM[],
  readonly = false,
): TimelineItemProps {
  switch (item.kind) {
    case 'session-start':
      return {
        color: 'gray',
        children: fadeUp(
          <span style={{ fontSize: 12 }}>
            {/* 意图驱动创建后 entry 多为缺省 incident（真实类型由意图路由决定），不再展示
                「入口」标签——目标（集群优先）如实展示。续跑复活（取消后注入输入开新 case）
                的 session_created 正名「续跑起点」，不再冒充会话起点（二百一十五）。 */}
            {item.continued ? '续跑起点' : '会话起点'} · {item.cluster ? `集群 ${item.cluster}` : `主机 ${item.host || '待确认'}`}
            <span className="mono" style={{ marginLeft: 8, color: 'var(--text-secondary)' }}>{fmtClock(item.ev.occurred_at)}</span>
          </span>,
        ),
      };
    case 'intent':
      return {
        color: 'blue',
        children: fadeUp(
          <>
            <IntentRouteCard
              target={item.target}
              priority={item.priority}
              source={item.source}
              reason={item.reason}
              question={item.question}
              autonomy={item.autonomy}
              slots={item.slots}
              options={item.options}
              guide={item.guide}
              onAnswer={(answer) => useComposerDraftStore.getState().setDraft(answer)}
              trace={item.trace}
              track={item.track}
            />
            <span className="mono" style={{ fontSize: 11, color: 'var(--text-secondary)' }}>{fmtClock(item.ev.occurred_at)}</span>
          </>,
        ),
      };
    case 'spawn':
      // 派工进行式卡（批次二百四十一 R4 笼子四）：spawn_started→进行中，
      // spawn_finished 按 spawn_id 收口成/败/超时+耗时。
      return {
        color: 'cyan',
        children: fadeUp(
          <>
            <SpawnCard
              caller={item.caller}
              target={item.target}
              mode={item.mode}
              detail={item.detail}
              host={item.host}
              cluster={item.cluster}
              running={item.running}
              status={item.status}
              latencyMs={item.latencyMs}
              error={item.error}
            />
            <span className="mono" style={{ fontSize: 11, color: 'var(--text-secondary)' }}>{fmtClock(item.ev.occurred_at)}</span>
          </>
        ),
      };
    case 'step-group':
      return {
        color: 'blue',
        children: fadeUp(<SpecialistGroup title={item.title} steps={item.steps} observations={item.observations} />),
      };
    case 'step':
      return { color: stepTone(item.node.step.status).preset, children: fadeUp(<StepNode node={item.node} />) };
    case 'approval':
      return {
        color:
          item.approval.status === 'pending'
            ? 'gold'
            : item.approval.status === 'approved'
              ? 'green'
              : 'red',
        children: (
          <div data-pending-approval={item.approval.status === 'pending' || undefined}>
            <div className="fade-up">
              {item.approval.request_type === 'ask_user' ? (
                // ask_user 提问卡（批次二百五十一）：同审批管道、request_type 分族换卡
                // 面——折叠保护/定位闪烁走 data-pending-approval 单源不受分族影响。
                <QuestionCard approval={item.approval} readonly={readonly} />
              ) : (
                <ApprovalCard approval={item.approval} readonly={readonly} />
              )}
            </div>
          </div>
        ),
      };
    case 'user-msg':
      return {
        color: 'blue',
        children: fadeUp(
          <UserMessage
            text={item.text}
            queued={item.queued}
            consumed={item.consumed}
            takeover={item.takeover}
            dropped={item.dropped}
            removed={item.removed}
            goalContinuation={item.goalContinuation}
            readonly={readonly}
            ev={item.ev}
          />,
        ),
      };
    case 'notice':
      return {
        color: noticeColor(item.level),
        children: fadeUp(<NoticeNode level={item.level} text={item.text} subtle={item.subtle} />),
      };
    case 'automation-suggest':
      return {
        color: 'purple',
        children: fadeUp(
          <AutomationSuggestCard draft={item.draft} sessionId={item.ev.session_id} />
        ),
      };
    case 'verdict':
      return { color: 'cyan', children: fadeUp(<VerdictCard node={item} />) };
    case 'artifact':
      return { color: 'gold', children: fadeUp(<ArtifactCard item={item} />) };
    case 'report':
      return { color: 'green', children: fadeUp(<ReportCard markdown={item.markdown} verdicts={verdicts} charts={charts} />) };
    case 'round-report':
      // 历史轮结论卡（sess-1007-fqw8ks8r 实弹）：上一轮结论以环节报告形态常驻轮组内，
      // 新一轮开始不再「一输入结论就没」；最新轮由尾部 report 项覆盖不重复出卡。
      return {
        color: 'green',
        children: fadeUp(
          <div>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              本轮结论
            </Typography.Text>
            <PlanReportView raw={item.raw} />
          </div>,
        ),
      };
  }
}

export function EventTimeline({ readonly = false }: { readonly?: boolean }) {
  const { message } = AntApp.useApp();
  const navigate = useAssetNav((s) => s.navigate);
  const session = useSessionStore((s) => s.session);
  const steps = useSessionStore((s) => s.steps);
  const events = useSessionStore((s) => s.events);
  const approvals = useSessionStore((s) => s.approvals);
  const report = useSessionStore((s) => s.report);
  const reportDeltas = useSessionStore((s) => s.reportDeltas);
  const awaitingReply = useSessionStore((s) => s.awaitingReply);
  const [view, setView] = useState<'stream' | 'tree' | 'thoughts'>('stream');

  // 会话沉淀入口（批次二百零三）：终报卡上给「沉淀为工作流」。前端只做粗筛（成功收口
  // 的 incident 会话+非只读视图），资格窄口径（机器身份/模板来源）服务端判定并回显原因。
  const [promoting, setPromoting] = useState(false);
  const promotable = !readonly && session?.status === 'succeeded' && session?.entry === 'incident';
  const onPromote = useCallback(() => {
    const sid = session?.session_id;
    if (!sid) return;
    setPromoting(true);
    promoteDraftChain(sid)
      .then((r) => {
        if (!r.ok) {
          message.warning(r.issues?.length ? r.issues.join('；') : r.message || '该会话暂不可沉淀为工作流');
          return;
        }
        const spec = parseChainSpec(r.spec_yaml);
        spec.description = r.description; // 建议描述不入 YAML（画布表单列），随 VM 预填
        useChainDraftStore.getState().setDraft({ spec, sourceExpert: '会话沉淀' });
        message.success(r.message || '草稿已生成，请在画布修剪后保存');
        navigate('workflows');
      })
      .catch((e) => message.error(errMsg(e, '沉淀失败')))
      .finally(() => setPromoting(false));
  }, [session?.session_id, message, navigate]);

  // 通用执行交接（批次二百零七）：通用顾问评估报告的「按建议发起审批」——注入确认话
  // 术（与引擎构式同源），确定性进唯一治理管线（方案→审批→受审执行）。粗筛=最新终报
  // 会话有通用顾问环节；底稿在场校验在引擎（无底稿回落顾问追问，不炸会话）。
  // plan 档执行出口（批次二百五十）：plan 档获批=仅认可不执行收尾（finalizePlanOnly），
  // 终报即方案底稿——发「按计划执行」构式，引擎先切回 confirm 再进治理管线（服务端原子
  // 切换，客户端不双写：先切档后发话会令交接判据失效）。
  const [handoffLoading, setHandoffLoading] = useState(false);
  const adviceReady = !readonly && session?.status === 'succeeded' && steps.some((n) => n.agent_slug === 'platform/generalist');
  const planHandoff = !readonly && session?.policy_mode === 'plan' && session?.status === 'succeeded' && !adviceReady;
  const handoffReady = adviceReady || planHandoff;
  const onAdviceHandoff = useCallback(() => {
    const sid = session?.session_id;
    if (!sid) return;
    setHandoffLoading(true);
    injectInput(sid, planHandoff
      ? '按计划执行：已认可该方案，请转入执行并提交审批'
      : '按建议执行：请基于上述评估产出可执行方案并提交审批')
      .then(() => message.success(planHandoff
        ? '已确认，本会话切回执行档并进治理审批管线（方案→风险评估→审批→执行），进展见时间线'
        : '已确认，进入治理审批管线（方案→风险评估→审批→执行），进展见时间线'))
      .catch((e) => message.error(errMsg(e, '交接失败')))
      .finally(() => setHandoffLoading(false));
  }, [session?.session_id, planHandoff, message]);

  // buildTimeline 对全量 events 重建（安全审查遗留项 O(n²) 收口）：流式期 100ms 节流采样，
  // 重建频率 ≤10 次/秒；trailing 保证终态事件（报告/needs_review）最终必达。
  const throttledEvents = useThrottledValue(events, 100);
  // 关键图表聚合（报告内图表体验）：终态报告卡是纯 Markdown，各环节 plan_report 的
  // charts 只在本步结果里——汇总到报告卡免钻步骤。steps 变化（终态落齐）时重算；
  // 图表按轮归属（批次一百五十七追加，多轮实测）：中间轮报告卡不再挂历史轮图表。
  // 执行时间线（批次二百六十）：本轮步骤簿记确定性派生，恒排首位——先看「怎么走的」
  // 再看数据图；不足 2 步不生成（快问快答零噪声）。
  const reportCharts = useMemo(() => {
    const roundSteps = currentRoundSteps(steps, throttledEvents);
    const collected = collectChartsFromSteps(roundSteps);
    const exec = buildExecTimeline(roundSteps);
    return exec ? [exec, ...collected] : collected;
  }, [steps, throttledEvents]);
  // 实况报告增量（SSE 真打字机）：delta 流进行中拼出实况 markdown；权威报告一旦
  // 到达（REST 拉取）即以权威为准（revealed 缓存保证同文秒出无重播）。
  const liveMarkdown = useMemo(
    () => (report === null ? liveReportText(reportDeltas) : null),
    [report, reportDeltas],
  );
  const items = useMemo(
    () => (session ? buildTimeline(session, steps, throttledEvents, approvals, report) : []),
    [session, steps, throttledEvents, approvals, report],
  );
  // 轮级折叠（批次四十一，对标 ZCode ConversationTurnGroup）：已收尾轮次的工作明细
  // 默认收成一行摘要（成功/待复核可展开，异常轮强制展开，进行中恒展开）。
  const finishedEvents = useMemo(
    () => throttledEvents.filter((e) => e.type === 'session_finished'),
    [throttledEvents],
  );
  const rounds = useMemo(() => buildRounds(items, finishedEvents), [items, finishedEvents]);
  const [roundExpanded, setRoundExpanded] = useState<Record<string, boolean>>({});
  // 会话内查找（批次四十二，对标 ZCode TaskFindDialog）：⌘F 唤起非模态查找条，
  // 对时间线全部条目文本做多词 AND 子串匹配，Enter/Shift+Enter 循环定位。
  const [findOpen, setFindOpen] = useState(false);
  const [findQuery, setFindQuery] = useState('');
  const [findCursor, setFindCursor] = useState(0);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'f') {
        e.preventDefault();
        setFindOpen(true);
        setFindCursor(0);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);
  // 报告卡裁决区块数据：最后一个带 stances 的合议卡（verdict_judged 留痕）→ 彩色徽章。
  const verdicts = useMemo(() => {
    for (let i = items.length - 1; i >= 0; i--) {
      const it = items[i];
      if (it.kind === 'verdict' && it.stances.length > 0) return it.stances;
    }
    return undefined;
  }, [items]);
  const treeRoots = useMemo(
    () => (view === 'tree' ? buildStepTree(steps, throttledEvents) : []),
    [view, steps, throttledEvents],
  );
  const { ref: scrollRef, pinned, stickToBottom } = useAutoScroll<HTMLDivElement>(
    view === 'stream' ? items : treeRoots,
  );

  // 打开待审批会话：首个待审批卡就绪后自动滚到它并高亮一次（不用到底部翻找）
  const sessionId = session?.session_id ?? null;
  const hasPendingApproval = items.some((i) => i.kind === 'approval' && i.approval.status === 'pending');
  const locatedRef = useRef<string | null>(null);
  useEffect(() => {
    if (!sessionId || session?.status !== 'waiting_approval') return;
    if (locatedRef.current === sessionId || !hasPendingApproval) return;
    const t = setTimeout(() => {
      const el = scrollRef.current?.querySelector('[data-pending-approval]');
      if (!el) return;
      locatedRef.current = sessionId;
      el.scrollIntoView({ block: 'center', behavior: 'smooth' });
      el.classList.add('approval-flash');
      setTimeout(() => el.classList.remove('approval-flash'), 1600);
    }, 300);
    return () => clearTimeout(t);
  }, [sessionId, session?.status, hasPendingApproval, scrollRef]);

  // 诊断等待屏：会话推进中但「本轮」尚无实质节点（意图路由/步骤/审批/报告——
  // 会话起点与"用户输入"回显不算）→ 插入心电动画节点告知引擎在工作。
  // 多轮续跑时按轮次边界判断：只看最后一个会话起点/用户消息之后的节点，
  // 否则上一轮的意图/步骤会永久压住等待屏（续跑轮意图分类 10s+ 全程干等）。
  const kinds = items.map((i) => i.kind);
  const roundBoundary = Math.max(kinds.lastIndexOf('session-start'), kinds.lastIndexOf('user-msg'));
  const roundTail = roundBoundary < 0 ? items : items.slice(roundBoundary + 1);
  const diagnosing =
    session && (session.status === 'running' || session.status === 'created') &&
    !roundTail.some((i) => SUBSTANTIVE.has(i.kind));
  // 计时基准：会话起点事件时间（稳定，不随重渲染漂移）。
  const waitingSince = useMemo(() => {
    const first = items.find((i) => i.kind === 'session-start');
    if (first) {
      const t = new Date(first.ev.occurred_at).getTime();
      if (!Number.isNaN(t)) return t;
    }
    return Date.now();
  }, [items]);
  const diagnosingNode: TimelineItemProps | null = diagnosing ? diagnosingItem(waitingSince) : null;

  // 报告占位节点放行尾：succeeded 但报告未拉到时不突兀
  const pendingReport = useMemo((): TimelineItemProps | null => {
    if (!(session?.status === 'succeeded' && report === null)) return null;
    return {
          color: 'gray',
          children: (
            <span style={{ fontSize: 12, display: 'inline-flex', alignItems: 'center', gap: 8 }}>
              <BianquePulse />
              正在生成处理报告…
            </span>
          ),
    };
  }, [session?.status, report]);

  // 等待响应指示：终态追问已发出（awaitingReply）但状态尚未翻转为 created/running 的
  // 空窗（SSE 重连最长 8s+）——时间线尾部的心电跳动提示「输入已被接收」；状态一翻转
  // 即由诊断等待屏接管，本轮 session_created 到达时彻底解除。
  const awaitingTail = useMemo((): TimelineItemProps | null => {
    if (!(awaitingReply && session !== null && ['succeeded', 'failed', 'cancelled'].includes(session.status))) {
      return null;
    }
    return {
      color: 'blue',
      children: (
        <div className="fade-up">
          <span style={{ fontSize: 12, display: 'inline-flex', alignItems: 'center', gap: 8, color: '#1677ff' }}>
            <BianquePulse />
            已接收你的输入，正在唤醒新一轮编排…
          </span>
        </div>
      ),
    };
  }, [awaitingReply, session]);

  // 扁平渲染列表（批次四十二）：每项挂 data-find 锚点 + 平行查找文本，供 ⌘F 会话内查找；
  // 一百五十二起同 div 兼挂 data-jump 锚点（诊断大脑详情条目跳回定位）。
  const flat = useMemo(() => {
    const props: TimelineItemProps[] = [];
    const texts: string[] = [];
    const push = (p: TimelineItemProps, text: string, jump?: string) => {
      const idx = props.length;
      texts.push(text);
      props.push({ ...p, children: <div data-find={idx} data-jump={jump}>{p.children}</div> });
    };
    for (const seg of rounds) {
      if (seg.kind === 'item' && seg.item) {
        push(toTimelineItem(seg.item, verdicts, reportCharts, readonly), findTextOf(seg.item), jumpKeyOf(seg.item));
        continue;
      }
      // live/failed/interrupted 恒展开；含待审批卡的组由 buildRounds 置 collapsible=false
      //（二百一十一防御纵深）——此处必须同步认 !collapsible，否则摘要行仍会把审批卡
      // 整组替换掉，待审批自动定位选择器落空。
      const forceOpen = !seg.collapsible || seg.status === 'failed' || seg.status === 'interrupted';
      if (!forceOpen && !roundExpanded[seg.key]) {
        props.push(roundSummaryItem(seg, () => setRoundExpanded((m) => ({ ...m, [seg.key]: true }))));
        texts.push('');
        continue;
      }
      for (const it of seg.items ?? []) push(toTimelineItem(it, verdicts, reportCharts, readonly), findTextOf(it), jumpKeyOf(it));
      if (seg.collapsible) {
        const collapseProps = roundCollapseItem(seg, () => setRoundExpanded((m) => ({ ...m, [seg.key]: false })));
        props.push(collapseProps);
        texts.push('');
      }
    }
    // 实况报告卡（SSE 真打字机）：delta 流到达即开卡，边收边渲染；权威报告到达后
    // 本卡消失、由 buildTimeline 的 report 项接管（同文 revealed 缓存秒出，无跳变）。
    if (liveMarkdown) {
      push(
        {
          color: 'green',
          children: fadeUp(
            <ReportCard markdown={liveMarkdown} sessionID={session?.session_id} verdicts={verdicts} charts={reportCharts} />,
          ),
        },
        liveMarkdown,
      );
    }
    if (awaitingTail) push(awaitingTail, '');
    if (diagnosingNode) push(diagnosingNode, '');
    if (pendingReport && !liveMarkdown) push(pendingReport, report ?? '');
    return { props, texts };
  }, [rounds, verdicts, roundExpanded, awaitingTail, diagnosingNode, pendingReport, report, liveMarkdown, reportCharts, session?.session_id, readonly]);

  // 查找匹配（多词 AND）+ 循环定位（对标 ZCode TaskFindDialog 的 1/N 计数与 Enter 循环）
  const findMatches = useMemo(() => {
    const q = findQuery.trim().toLowerCase();
    if (!q) return [] as number[];
    const words = q.split(/\s+/);
    const idx: number[] = [];
    flat.texts.forEach((t, i) => {
      const hay = t.toLowerCase();
      if (words.every((w) => hay.includes(w))) idx.push(i);
    });
    return idx;
  }, [flat, findQuery]);

  const scrollToMatch = useCallback(
    (idx: number) => {
    const el = scrollRef.current?.querySelector(`[data-find="${idx}"]`);
    if (!el) return;
    el.scrollIntoView({ block: 'center', behavior: 'smooth' });
    el.classList.add('find-flash');
    setTimeout(() => el.classList.remove('find-flash'), 1200);
    },
    [scrollRef],
  );
  useEffect(() => {
    const idx = findMatches[findCursor];
    if (idx === undefined) return;
    const raf = requestAnimationFrame(() => scrollToMatch(idx));
    return () => cancelAnimationFrame(raf);
  }, [findCursor, findMatches, scrollToMatch]);

  const findStep = (dir: 1 | -1) => {
    if (findMatches.length === 0) return;
    const next = (findCursor + dir + findMatches.length) % findMatches.length;
    setFindCursor(next);
  };

  return (
    <div style={{ flex: 1, minHeight: 0, display: 'flex', flexDirection: 'column', position: 'relative' }}>
      {/* 回到底部悬浮钮（批次三十七，对标 ZCode ConversationTimeline）：用户上翻脱离
          跟随权后出现，点击恢复吸底——流式推送不再把人从历史位置拽走 */}
      {!pinned && (
        <Button
          type="primary"
          shape="circle"
          icon={<DownOutlined />}
          onClick={stickToBottom}
          aria-label="回到底部"
          style={{ position: 'absolute', right: 24, bottom: 16, zIndex: 5, boxShadow: 'var(--shadow, 0 4px 12px rgba(0,0,0,0.15))' }}
        />
      )}
      {findOpen && (
        <div
          style={{
            position: 'absolute', top: 40, right: 16, zIndex: 6,
            display: 'flex', alignItems: 'center', gap: 4, padding: '4px 6px',
            background: 'var(--chart-bg)', border: '1px solid var(--border)',
            borderRadius: 8, boxShadow: '0 4px 12px rgba(0,0,0,0.12)',
          }}
        >
          <SearchOutlined style={{ color: 'var(--text-secondary)', fontSize: 12 }} />
          <input
            autoFocus
            value={findQuery}
            onChange={(e) => {
              setFindQuery(e.target.value);
              setFindCursor(0);
            }}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault();
                findStep(e.shiftKey ? -1 : 1);
              } else if (e.key === 'Escape') {
                setFindOpen(false);
              }
            }}
            placeholder="会话内查找…"
            style={{ width: 180, fontSize: 12, border: 'none', outline: 'none', background: 'transparent', color: 'var(--text-strong)' }}
          />
          <span className="mono" style={{ fontSize: 11, color: 'var(--text-secondary)', whiteSpace: 'nowrap' }}>
            {findQuery.trim() ? (findMatches.length ? `${findCursor + 1}/${findMatches.length}` : '无匹配') : ''}
          </span>
          <Button size="small" type="text" icon={<ArrowUpOutlined />} disabled={!findMatches.length} onClick={() => findStep(-1)} aria-label="上一处" />
          <Button size="small" type="text" icon={<ArrowDownOutlined />} disabled={!findMatches.length} onClick={() => findStep(1)} aria-label="下一处" />
          <Button size="small" type="text" icon={<CloseOutlined />} onClick={() => setFindOpen(false)} aria-label="关闭查找" />
        </div>
      )}
      {/* 执行进程浮层（右上角常驻可折叠）：会话任务清单进度，todo_updated 事件驱动 */}
      <TodoProgressPanel />
      <div ref={scrollRef} className="chat-scroll">
      <div className="chat-wrap">
        <div className="timeline-switcher">
          <Space size={4}>
            <Segmented
              size="small"
              value={view}
              onChange={(v) => setView(v as 'stream' | 'tree' | 'thoughts')}
              options={[
                { label: '流式', value: 'stream' },
                { label: '树形', value: 'tree' },
                { label: '思维流', value: 'thoughts' },
              ]}
            />
            <Tooltip title="会话内查找（⌘F）">
              <Button size="small" type="text" icon={<SearchOutlined />} onClick={() => setFindOpen(true)} aria-label="会话内查找" />
            </Tooltip>
          </Space>
        </div>
        {view === 'tree' ? (
          items.length === 0 && treeRoots.length === 0 ? (
            <Empty description="暂无环节：等待编排推进或 SSE 回放" style={{ marginTop: 48 }} />
          ) : (
            <>
              <StepTree roots={treeRoots} />
              {/* 活输出已内嵌运行环节卡片（StepTree 按 step 归属过滤），不再树尾重复挂载 */}
              {session?.status === 'succeeded' && report && <ReportCard sessionID={session?.session_id} markdown={report} verdicts={verdicts} charts={reportCharts} promotable={promotable} promoting={promoting} onPromote={onPromote} adviceHandoff={handoffReady} handoffLabel={planHandoff ? '按计划执行' : undefined} handoffLoading={handoffLoading} onAdviceHandoff={onAdviceHandoff} />}
              {(!report || session?.status !== 'succeeded') && liveMarkdown && (
                <ReportCard sessionID={session?.session_id} markdown={liveMarkdown} verdicts={verdicts} charts={reportCharts} />
              )}
            </>
          )
        ) : view === 'thoughts' ? (
          <ThoughtStream />
        ) : items.length === 0 ? (
          diagnosing ? (
            <Timeline items={[diagnosingItem(waitingSince)]} />
          ) : (
            <Empty description="暂无事件：等待引擎推进或 SSE 回放" style={{ marginTop: 48 }} />
          )
        ) : (
          <Timeline items={flat.props} />
        )}
        <LiveOutputStream />
      </div>
      </div>
    </div>
  );
}
