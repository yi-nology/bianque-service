// 时间线主视图：buildTimeline 产物 → antd Timeline 渲染分派；自动吸底 + 待审批定位。
// 视图切换：流式（默认，时间线）/ 树形（parent_step_id 真实拓扑嵌套）。
import { App as AntApp, Button, Segmented, Space, Timeline, Tooltip } from 'antd';
import { fmtClock } from '../../utils/datetime';
import { lsGetString, lsSetString } from '../../utils/localStorage';
import type { TimelineItemProps } from 'antd';
import { ArrowDownOutlined, ArrowUpOutlined, CloseOutlined, DownOutlined, SearchOutlined } from '@ant-design/icons';
import { Empty, Typography } from 'antd';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { stepTone } from '../../theme';
import { useAutoScroll } from '../../hooks/useAutoScroll';
import { useHotkeys } from '../../hooks/useHotkeys';
import { useThrottledValue } from '../../hooks/useThrottledValue';
import { useComposerDraftStore } from '../../store/composerDraftStore';
import { useChainDraftStore } from '../../store/chainDraftStore';
import { useAssetNav } from '../../store/assetNavStore';
import { useSessionStore } from '../../store/sessionStore';
import { useAuthStore } from '../../store/authStore';
import type { DeltaBucket } from '../../store/sessionStore';
import { liveReportText } from '../../store/sessionStore';
import { nlDraftChain, promoteDraftChain } from '../../api/chains';
import { injectInput } from '../../api/sessions';
import { errMsg } from '../../api/client';
import { parseChainSpec } from '../../utils/chainGraph';
import type { ChartSpecVM, TimelineItem, WireEvent } from '../../types/domain';
import type { StepView } from '../../types/api/sessions';
import { collectChartsFromSteps, currentRoundSteps } from '../../utils/planReport';
import { buildExecTimeline } from '../../utils/execTimeline';
import { buildRounds, buildTimeline, findTextOf, type RoundSegment } from '../../utils/timeline';
import { buildStepTree, buildTreeFind, treeContextOf } from '../../utils/stepTree';
import { buildThoughtStream } from '../../utils/thoughtStream';
import { useExpertNames } from '../../hooks/useExpertNames';
import { ApprovalCard } from './ApprovalCard';
import { QuestionCard } from './QuestionCard';
import { AutomationSuggestCard } from './AutomationSuggestCard';
import { BianqueEmpty } from '../shared/BianqueEmpty';
import { BianquePulse, BianqueMark } from '../shared/BianqueMark';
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
// 时间线视图偏好键（跨会话持久，值 ∈ stream|tree|thoughts）
const VIEW_PREF_KEY = 'bq.timeline.view';
// 选择器未订阅时的稳定空值（引用相等 → zustand 不触发重渲染）
const EMPTY_DELTAS: Record<string, DeltaBucket> = {};
import { ErrorPanel, ErrorPanelActions } from '../shared/ErrorPanel';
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
// 并行组卡没有成员独立卡，锚点挂在组卡上（取首个成员 id）：按成员 step_id 跳转时
// 落到组卡总比静默失败强（大脑抽屉与思维流联动同吃这一条）。
function jumpKeyOf(it: TimelineItem): string | undefined {
  if ('ev' in it && it.ev) return `ev-${it.ev.id}`;
  if (it.kind === 'step') return `step-${it.node.step.id}`;
  if (it.kind === 'step-group' && it.steps.length > 0) return `step-${it.steps[0].step.id}`;
  return undefined;
}

// ── octop 对标：消息行角色（chatMessages.partial.less:205-327 三栏栅格）──
// user 行：气泡右对齐（justify-self:end）+ 用户头像在第 3 列；
// engine 行：引擎内容占第 2 列 + 扁鹊头像在第 1 列。
// 目标续跑是系统合成消息（紫色虚线卡），语义属引擎侧——走 engine 行（头像在左）。
type RowRole = 'user' | 'engine';

function roleOfItem(item: TimelineItem): RowRole {
  if (item.kind === 'user-msg') return item.goalContinuation === undefined ? 'user' : 'engine';
  return 'engine';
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
      <div className="round-fold-head" onClick={onExpand} role="button" tabIndex={0}
        onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); onExpand(); } }}
      >
        <DownOutlined className="round-fold-chevron" />
        {label} · {seg.count} 项
        {roundDurationLabel(seg)}
        {roundStatsLabel(seg)}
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

// 生成指示槽（octop .generatingSlot，chatMessages.partial.less:615-637）：固定高度
// 36px 的**底部**指示条——「有内容/无内容」切换不引起布局跳动（octop 特意做固定高度）。
//
// ⚠️ 扁鹊特色保留：octop 此处是**通用三点脉冲**，扁鹊一律用**心电跳**（我们的标识）——
// 对标是抹平形态，不是抹平标识。
// 空态（一条内容都还没有）仍走上面那张大等待屏（插画 + 轮换话术），那是扁鹊自己的面。
function GeneratingSlot({ since }: { since: number }) {
  const [, setTick] = useState(0);
  useEffect(() => {
    const t = setInterval(() => setTick((n) => n + 1), 1000);
    return () => clearInterval(t);
  }, []);
  const elapsed = Math.max(0, Math.round((Date.now() - since) / 1000));
  return (
    <div className="chat-generating-slot" role="status">
      <BianquePulse size={24} height={12} />
      <span className="chat-generating-text">正在诊断…</span>
      <span className="chat-generating-elapsed mono">{elapsed}s</span>
    </div>
  );
}

// 观测 → 查找文本 / 会话内查找的条目文本提取：已拆到 utils/timeline/findText（流式与
// 树形共用同一套映射，见该文件头注），此处只 import 使用。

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

// 失败原因抽取（octop 错误框的正文位）：三级降级——①倒扫事件找 level=error 的说明文本
// ②退到失败环节的 error 字段 ③通用文案（宁可粗也不空：空正文=看不出出了什么事）。
function failureReasonOf(events: WireEvent[], steps: StepView[]): string {
  for (let i = events.length - 1; i >= 0; i--) {
    const ev = events[i];
    if (ev.level !== 'error') continue;
    const p = ev.payload ?? {};
    for (const k of ['text', 'message', 'reason', 'error', 'detail', 'summary']) {
      const v = p[k];
      if (typeof v === 'string' && v.trim()) return v.trim();
    }
  }
  for (let i = steps.length - 1; i >= 0; i--) {
    const s = steps[i];
    if (s.status === 'failed' && s.error?.trim()) return `${s.agent_slug} · ${s.error.trim()}`;
  }
  return '会话以失败终态结束，未取到具体失败原因。';
}

export function EventTimeline({ readonly = false }: { readonly?: boolean }) {
  const { message } = AntApp.useApp();
  const navigate = useAssetNav((s) => s.navigate);
  const session = useSessionStore((s) => s.session);
  const steps = useSessionStore((s) => s.steps);
  const events = useSessionStore((s) => s.events);
  // 用户头像槽取当前身份首字母（octop msgUserAvatar：头像独立成列，不塞进气泡内）
  const identity = useAuthStore((s) => s.identity);
  const approvals = useSessionStore((s) => s.approvals);
  const report = useSessionStore((s) => s.report);
  const reportDeltas = useSessionStore((s) => s.reportDeltas);
  const awaitingReply = useSessionStore((s) => s.awaitingReply);
  const [view, setView] = useState<'stream' | 'tree' | 'thoughts'>(() => {
    // 视图偏好持久化（跨会话，同 reportView 跨会话偏好先例）：切一次记一次，重挂载/
    // 换会话/刷新沿用——每次都弹回流式，用树形复盘的人得反复重切。
    const v = lsGetString(VIEW_PREF_KEY);
    return v === 'tree' || v === 'thoughts' ? v : 'stream';
  });
  const changeView = useCallback((v: 'stream' | 'tree' | 'thoughts') => {
    setView(v);
    lsSetString(VIEW_PREF_KEY, v);
  }, []);

  // 失败环节（供失败终态错误框的「定位失败环节」动作）：终态失败会话里最后一个失败环节。
  const failedStepId = useMemo(() => {
    if (session?.status !== 'failed') return null;
    for (let i = steps.length - 1; i >= 0; i--) {
      const s = steps[i];
      if (s.status === 'failed' || s.status === 'rejected' || s.status === 'expired') return s.id;
    }
    return null;
  }, [session?.status, steps]);

  // 草稿入口语义三分（批三百零四分流）：「沉淀为工作流」=环节序列确定性抽取（诊断
  // 会话的走法）；「生成工作流草稿」=评估报告改法建议→nl-draft 预填（通用顾问评估会话
  // /plan 档方案会话的走法——三棱镜步骤≠可复用链，对它们环节序列沉淀是错语义，两草稿
  // 入口并存必打架）；「按建议发起审批」=本次就执行（治理管线，非草稿）。
  const generalistSession = steps.some((n) => n.agent_slug === 'platform/generalist');
  const planSession = session?.policy_mode === 'plan' && session?.status === 'succeeded';
  // 会话沉淀入口（批次二百零三）：终报卡上给「沉淀为工作流」。前端只做粗筛（成功收口
  // 的 incident 会话+非只读视图），资格窄口径（机器身份/模板来源）服务端判定并回显原因。
  const [promoting, setPromoting] = useState(false);
  const promotable =
    !readonly && session?.status === 'succeeded' && session?.entry === 'incident' && !generalistSession && !planSession;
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

  // 生成工作流草稿（批三百零四，R7「交接」件）：评估报告改法建议→nl-draft 笼子
  // （LLM 起草+ValidateSpec 全量校验不落库+自修轮）→DAG 编辑器人工修剪确认→回流
  // 确定性轨。素材=服务端终报机读面直读（数据不是指令定界在服务端 prompt）。
  const [drafting, setDrafting] = useState(false);
  const draftable = !readonly && session?.status === 'succeeded' && (generalistSession || planSession);
  const onDraft = useCallback(() => {
    const sid = session?.session_id;
    if (!sid) return;
    setDrafting(true);
    nlDraftChain('', sid)
      .then((r) => {
        if (!r.ok) {
          message.warning(r.issues?.length ? r.issues.join('；') : r.message || '该会话暂不可生成工作流草稿');
          return;
        }
        const spec = parseChainSpec(r.spec_yaml);
        useChainDraftStore.getState().setDraft({ spec, sourceExpert: '评估建议固化' });
        message.success(r.message || '草稿已生成，请在画布修剪后保存');
        navigate('workflows');
      })
      .catch((e) => message.error(errMsg(e, '草稿生成失败')))
      .finally(() => setDrafting(false));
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
  // 快捷键走 useHotkeys 注册中心（批二百九十九追一收编，WIP 清场后）；skipInputs=
  // false——查找条在输入框聚焦时也应能唤起（CommandPalette ⌘K 同款）。
  const [findOpen, setFindOpen] = useState(false);
  const [findQuery, setFindQuery] = useState('');
  const [findCursor, setFindCursor] = useState(0);
  useHotkeys({
    id: 'EventTimeline',
    keys: ['Mod+f'],
    desc: '会话内查找',
    skipInputs: false,
    handler: (e: KeyboardEvent) => {
      e.preventDefault();
      setFindOpen(true);
      setFindCursor(0);
    },
  });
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
  // 树形上下文头（对话/治理四类，待响应卡置顶）：树画拓扑，头给「问了什么、卡在哪」
  const treeContext = useMemo(() => (view === 'tree' ? treeContextOf(items) : []), [view, items]);
  // 树形回填并行组标题：step-group（专家会诊/巡检采集…）是流式视角的合成节点，树里
  // 只剩父环节的 children——按成员 id 反查组名，StepTree 在子树顶补回这层语义。
  const treeGroupTitle = useMemo(() => {
    if (view !== 'tree') return undefined;
    const byStep = new Map<number, string>();
    for (const it of items) {
      if (it.kind !== 'step-group') continue;
      for (const s of it.steps) byStep.set(s.step.id, it.title);
    }
    return byStep.size > 0 ? (stepId: number) => byStep.get(stepId) : undefined;
  }, [view, items]);
  const { ref: scrollRef, pinned, stickToBottom } = useAutoScroll<HTMLDivElement>(
    view === 'stream' ? items : treeRoots,
  );

  // 「加载更早」（批二百九十三追一）：store 千条窗之前被裁的段按页补回，按钮只在
  // 有缺段（eventsDropped>0）且未补到会话起点时露出。点击时视口锚定——上方补页内容
  // 长高，按高度差回拨 scrollTop 保住阅读位置（吸底跟随由 useAutoScroll 自管：点击
  // 时必已上翻，pinned=false 不会被拉底）。
  const eventsDropped = useSessionStore((s) => s.eventsDropped);
  const earlierLoading = useSessionStore((s) => s.earlierLoading);
  const earlierExhausted = useSessionStore((s) => s.earlierExhausted);
  const loadEarlier = useSessionStore((s) => s.loadEarlier);
  const onLoadEarlier = () => {
    const el = scrollRef.current;
    const prevH = el?.scrollHeight ?? 0;
    const prevTop = el?.scrollTop ?? 0;
    void loadEarlier().then(() => {
      requestAnimationFrame(() => {
        if (el) el.scrollTop = prevTop + (el.scrollHeight - prevH);
      });
    });
  };

  // 会话状态经 ref 供落点判定（刻意不进 deps：状态翻转不该重算落点——succeeded 那刻
  // 若重算，正看尾部的用户会被拽回顶部）。
  const statusRef = useRef(session?.status);
  statusRef.current = session?.status;

  // 视图切换落点：流式=跟着最新（吸底）；树形/思维流在**终态会话**从头读——两者是
  // 文档态，落在尾部直接看到终报，树根与首轮思考全被甩出视口。**运行中仍吸底**：
  // 切过去就是看实时进展的，落顶会顺带把跟随权关掉（scrollTop=0 → pinned=false →
  // useAutoScroll 的 stick 不再接管），此后新环节/新思考永远进不了视口。
  // waiting_approval 不算运行态：待响应卡在树形上下文头里置顶，落顶即所见。
  useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    const st = statusRef.current;
    const running = st === 'running' || st === 'created';
    if (view === 'stream' || running) {
      stickToBottom();
      return;
    }
    el.scrollTop = 0;
  }, [view, scrollRef, stickToBottom]);

  // 思维流 → 时间线联动：看到一段思考想知道当时在跑什么。两步：先把该步骤所在轮
  // 展开（收起轮里根本没有 data-jump 锚点，直接切视图会白滚动），再切流式滚动定位。
  // 并行组成员没有独立卡，锚点挂在组卡上（jumpKeyOf 同源），此处把成员 id 换成组锚 id。
  const jumpToStep = useCallback(
    (stepId: number) => {
      const group = items.find((i) => i.kind === 'step-group' && i.steps.some((s) => s.step.id === stepId));
      const anchor = group && group.kind === 'step-group' ? group.steps[0].step.id : stepId;
      const seg = rounds.find((s) =>
        (s.items ?? []).some(
          (i) =>
            (i.kind === 'step' && i.node.step.id === stepId) ||
            (i.kind === 'step-group' && i.steps.some((g) => g.step.id === stepId)),
        ),
      );
      if (seg && !roundExpanded[seg.key]) setRoundExpanded((m) => ({ ...m, [seg.key]: true }));
      changeView('stream');
      const sel = `[data-jump="step-${anchor}"]`;
      // 状态提交 + 轮展开渲染后锚点才在 DOM：双 rAF 起步，未就绪再补几帧
      const tryJump = (n: number) => {
        const el = scrollRef.current?.querySelector(sel);
        if (el) {
          el.scrollIntoView({ block: 'center', behavior: 'smooth' });
          el.classList.add('find-flash');
          setTimeout(() => el.classList.remove('find-flash'), 1200);
          return;
        }
        if (n < 6) requestAnimationFrame(() => tryJump(n + 1));
      };
      requestAnimationFrame(() => requestAnimationFrame(() => tryJump(0)));
    },
    [items, rounds, roundExpanded, changeView, scrollRef],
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
  // 会话在跑（不管本轮有没有实质内容）⇒ 底部常驻生成指示槽（octop generatingSlot）。
  const sessionRunning = !!session && (session.status === 'running' || session.status === 'created');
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
          <span style={{ fontSize: 12, display: 'inline-flex', alignItems: 'center', gap: 8, color: 'var(--fn-color-brand)' }}>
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
    const roles: RowRole[] = [];
    // 头像只在**一个助手回合的首行**出现（octop assistantTurn:223-232 + MessageBubble.tsx:103
    // 「Hide when the turn already shows one on the process row」）——回合内后续的过程卡
    // 不重复挂头像，否则一轮下来 5 个同款葫芦排成一列（实弹截图）。
    //
    // ⚠️ 回合的边界是**用户输入**，不是 round 段：buildRounds 把「意图/派工/会诊/报告」
    // 各自切成独立段（实弹：一次提问产出 4 段）⇒ 按段判会变成每段一个头像 ⇒ 等于没做。
    // ⇒ 判据：遇到用户行即开新回合，回合内第一行引擎内容带头像，其余不带。
    const avatars: boolean[] = [];
    let turnAvatarUsed = false;
    const push = (
      p: TimelineItemProps,
      text: string,
      jump?: string,
      role: RowRole = 'engine',
      avatar = true,
    ) => {
      const idx = props.length;
      texts.push(text);
      roles.push(role);
      avatars.push(role === 'user' ? false : avatar);
      props.push({ ...p, children: <div data-find={idx} data-jump={jump}>{p.children}</div> });
    };
    // 回合内引擎行的头像闸：首行放行，之后关掉。
    const engineRow = (avatar: boolean) => {
      const show = !turnAvatarUsed && avatar;
      turnAvatarUsed = true;
      return show;
    };
    for (const seg of rounds) {
      if (seg.kind === 'item' && seg.item) {
        const role = roleOfItem(seg.item);
        if (role === 'user') turnAvatarUsed = false; // 新回合从用户输入开始
        push(
          toTimelineItem(seg.item, verdicts, reportCharts, readonly),
          findTextOf(seg.item),
          jumpKeyOf(seg.item),
          role,
          role === 'user' ? false : engineRow(true),
        );
        continue;
      }
      // live/failed/interrupted 恒展开；含待审批卡的组由 buildRounds 置 collapsible=false
      //（二百一十一防御纵深）——此处必须同步认 !collapsible，否则摘要行仍会把审批卡
      // 整组替换掉，待审批自动定位选择器落空。
      const forceOpen = !seg.collapsible || seg.status === 'failed' || seg.status === 'interrupted';
      if (!forceOpen && !roundExpanded[seg.key]) {
        props.push(roundSummaryItem(seg, () => setRoundExpanded((m) => ({ ...m, [seg.key]: true }))));
        texts.push('');
        roles.push('engine');
        avatars.push(engineRow(true)); // 折叠态整轮只剩这一行 ⇒ 回合头像归它
        continue;
      }
      for (const it of seg.items ?? []) {
        const role = roleOfItem(it);
        push(
          toTimelineItem(it, verdicts, reportCharts, readonly),
          findTextOf(it),
          jumpKeyOf(it),
          role,
          role === 'user' ? false : engineRow(true),
        );
      }
      if (seg.collapsible) {
        const collapseProps = roundCollapseItem(seg, () => setRoundExpanded((m) => ({ ...m, [seg.key]: false })));
        props.push(collapseProps);
        texts.push('');
        roles.push('engine');
        avatars.push(false); // 收尾行不重复头像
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
        undefined,
        'engine',
        engineRow(true),
      );
    }
    if (awaitingTail) push(awaitingTail, '', undefined, 'engine', false);
    if (diagnosingNode) push(diagnosingNode, '', undefined, 'engine', false);
    if (pendingReport && !liveMarkdown) push(pendingReport, report ?? '', undefined, 'engine', engineRow(true));
    return { props, texts, roles, avatars };
  }, [rounds, verdicts, roundExpanded, awaitingTail, diagnosingNode, pendingReport, report, liveMarkdown, reportCharts, session?.session_id, readonly]);

  // ── ⌘F 三视图文本源与锚点（批次四十二在流式打底，本轮补齐树形/思维流）──
  // 索引与渲染严格同序：树=上下文头 → 树深优先 → 尾部报告；思维流=未过滤顺序（agent
  // 过滤只改渲染，索引按卡 key 反查，避免过滤后错位）。只查当前视图可见内容——
  // 跨视图跳转是另一回事（思维流卡有 data-jump 联动回时间线）。
  const nameOf = useExpertNames();
  // 分片桶只在「思维流 + 查找条打开」时订阅：否则每个 reasoning_delta 帧都会让整条
  // 时间线跟着重渲染（未订阅时返回模块级常量，选择器引用相等 → 不触发）。
  const wantThoughtFind = view === 'thoughts' && findOpen;
  const findDeltas = useSessionStore((s) => (wantThoughtFind ? s.deltas : EMPTY_DELTAS));

  const treeFind = useMemo(() => {
    if (view !== 'tree') return null;
    // 尾部报告卡（与渲染同条件）：终报/实况报告二选一，互斥见下方两处渲染分支
    const tail =
      session?.status === 'succeeded' && report
        ? report
        : (!report || session?.status !== 'succeeded') && liveMarkdown
          ? liveMarkdown
          : undefined;
    return buildTreeFind(treeContext, treeRoots, tail);
  }, [view, treeContext, treeRoots, session?.status, report, liveMarkdown]);

  const thoughtFind = useMemo(() => {
    if (!wantThoughtFind) return null;
    const list = buildThoughtStream(events, steps, findDeltas);
    const idxByKey = new Map<string, number>();
    const texts = list.map((it, i) => {
      idxByKey.set(it.key, i);
      return `${nameOf(it.agent)}${it.iteration !== undefined ? ` · 第 ${it.iteration} 轮` : ''} ${it.text}`;
    });
    return { texts, idxByKey };
  }, [wantThoughtFind, events, steps, findDeltas, nameOf]);

  // memo 包一层：条件三元每次 render 造新数组会让 findMatches 的依赖恒变（每次都重算）
  const findTexts = useMemo(
    () => (view === 'tree' ? treeFind?.texts ?? [] : view === 'thoughts' ? thoughtFind?.texts ?? [] : flat.texts),
    [view, treeFind, thoughtFind, flat.texts],
  );
  // 切视图=整批匹配集换血：游标回零，否则 3/7 的游标会停在新集合之外
  useEffect(() => {
    setFindCursor(0);
  }, [view]);

  // 查找匹配（多词 AND）+ 循环定位（对标 ZCode TaskFindDialog 的 1/N 计数与 Enter 循环）
  const findMatches = useMemo(() => {
    const q = findQuery.trim().toLowerCase();
    if (!q) return [] as number[];
    const words = q.split(/\s+/);
    const idx: number[] = [];
    findTexts.forEach((t, i) => {
      const hay = t.toLowerCase();
      if (words.every((w) => hay.includes(w))) idx.push(i);
    });
    return idx;
  }, [findTexts, findQuery]);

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
        /* octop 对标：居中毛玻璃药丸（带文案），此前是右下角圆形钮。 */
        <Button className="back-to-bottom" onClick={stickToBottom} aria-label="回到底部">
          <DownOutlined />
          <span>回到底部</span>
        </Button>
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
      <div ref={scrollRef} className="chat-scroll">
      <div className="chat-wrap">
        <div className="timeline-switcher">
          {/* 执行进程胶囊占切换条左端（todo_updated 驱动）：收起态零遮挡——旧的右上
              绝对定位浮层盖住首条用户气泡与思维流首卡时钟，三视图通病 */}
          <div className="timeline-switcher-left">
            <TodoProgressPanel />
          </div>
          <Space size={4}>
            <Segmented
              size="small"
              value={view}
              onChange={(v) => changeView(v as 'stream' | 'tree' | 'thoughts')}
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
        {eventsDropped > 0 && !earlierExhausted && (
          <div style={{ display: 'flex', justifyContent: 'center', padding: '2px 0 6px' }}>
            <Button size="small" type="text" loading={earlierLoading} onClick={onLoadEarlier}>
              加载更早（约 {eventsDropped} 条不在窗内）
            </Button>
          </div>
        )}
        {view === 'tree' ? (
          items.length === 0 && treeRoots.length === 0 && !diagnosing ? (
            <Empty description="暂无环节：等待编排推进或 SSE 回放" style={{ marginTop: 48 }} />
          ) : (
            <>
              {/* 上下文头：用户提问/意图路由/审批与派工（待响应卡置顶）——树画拓扑，
                  头给「问了什么、卡在哪」；纯观测类（通知/裁决/产物）留在流式视图 */}
              {treeContext.length > 0 && (
                <Timeline
                  items={treeContext.map((it, j) => {
                    const p = toTimelineItem(it, verdicts, reportCharts, readonly);
                    // 复用流式的条目包装：data-find=⌘F 锚点（序与 treeFind.texts 同步），
                    // data-jump=诊断大脑详情跳回定位；节点圆点与尾巴已被 .chat-wrap CSS
                    // 隐去，Timeline 只用来吃行间距
                    return {
                      ...p,
                      children: (
                        <div data-find={treeFind ? j : undefined} data-jump={jumpKeyOf(it)}>
                          {p.children}
                        </div>
                      ),
                    };
                  })}
                />
              )}
              {treeRoots.length > 0 ? (
                <StepTree roots={treeRoots} groupTitleOf={treeGroupTitle} findIndexOf={treeFind?.stepIdx} />
              ) : diagnosing ? (
                // 引擎在编排但本轮尚无环节：三视图共用同一张等待屏，切过去不再是一句冷 Empty
                <Timeline items={[diagnosingItem(waitingSince)]} />
              ) : (
                <Empty description="暂无环节：等待编排推进或详情回包" style={{ marginTop: 48 }} />
              )}
              {/* 活输出已内嵌运行环节卡片（StepTree 按 step 归属过滤），不再树尾重复挂载 */}
              {session?.status === 'succeeded' && report && (
                <div data-find={treeFind && treeFind.tailIdx >= 0 ? treeFind.tailIdx : undefined}>
                  <ReportCard sessionID={session?.session_id} markdown={report} verdicts={verdicts} charts={reportCharts} promotable={promotable} promoting={promoting} onPromote={onPromote} draftable={draftable} drafting={drafting} onDraft={onDraft} adviceHandoff={handoffReady} handoffLabel={planHandoff ? '按计划执行' : undefined} handoffLoading={handoffLoading} onAdviceHandoff={onAdviceHandoff} />
                </div>
              )}
              {(!report || session?.status !== 'succeeded') && liveMarkdown && (
                <div data-find={treeFind && treeFind.tailIdx >= 0 ? treeFind.tailIdx : undefined}>
                  <ReportCard sessionID={session?.session_id} markdown={liveMarkdown} verdicts={verdicts} charts={reportCharts} />
                </div>
              )}
            </>
          )
        ) : view === 'thoughts' ? (
          <ThoughtStream
            fallback={diagnosing ? <Timeline items={[diagnosingItem(waitingSince)]} /> : undefined}
            findIndexOf={thoughtFind?.idxByKey}
            onJumpTo={jumpToStep}
          />
        ) : items.length === 0 ? (
          diagnosing ? (
            <div className="chat-msg-row chat-msg-row--engine">
              <div className="chat-msg-avatar" aria-hidden>
                <BianqueMark size={20} plain />
              </div>
              <div className="chat-msg-body">{diagnosingItem(waitingSince).children}</div>
            </div>
          ) : (
            <Empty description="暂无事件：等待引擎推进或 SSE 回放" style={{ marginTop: 48 }} />
          )
        ) : (
          /* octop 对标：消息流改为三栏栅格行（头像槽 | 文本轨 | 头像槽）。
             原 antd Timeline 的点线脊柱已在 .chat-wrap CSS 里隐去——保留它只是为拿行间距，
             现在行距由 .chat-msg-row 的 margin-bottom 承担，栅格得自己排。 */
          <div className="chat-msg-list">
            {flat.props.map((p, i) => {
              const role = flat.roles[i] ?? 'engine';
              const showAvatar = flat.avatars[i] !== false;
              return (
                <div key={i} className={`chat-msg-row chat-msg-row--${role}`}>
                  {role === 'user' ? (
                    <>
                      <div className="chat-msg-body">{p.children}</div>
                      <div className="chat-msg-avatar chat-msg-avatar--user" aria-hidden title={identity}>
                        {(identity || '?').slice(0, 1).toUpperCase()}
                      </div>
                    </>
                  ) : (
                    <>
                      {showAvatar && (
                        <div className="chat-msg-avatar" aria-hidden>
                          <BianqueMark size={20} plain />
                        </div>
                      )}
                      <div className="chat-msg-body">{p.children}</div>
                    </>
                  )}
                </div>
              );
            })}
          </div>
        )}
        {/* 生成指示槽（octop generatingSlot）：有内容且会话在跑时，底部常驻一条
            固定高度指示；空态走上面那张大等待屏。 */}
        {sessionRunning && items.length > 0 && <GeneratingSlot since={waitingSince} />}
        {/* 失败终态独立成框（octop errorMessageBox）：此前失败只混在时间线里，
            与「会话加载失败」等其它失败面形态各异 ⇒ 运维看失败没有统一心智模型。 */}
        {session?.status === 'failed' && (
          <div className="chat-msg-row chat-msg-row--engine">
            <div className="chat-msg-avatar" aria-hidden>
              <BianqueMark size={20} plain />
            </div>
            <div className="chat-msg-body">
              <ErrorPanel
                title="本会话以失败终态结束"
                detail={failureReasonOf(events, steps)}
                tags={[
                  { key: 'status', value: 'failed' },
                  { key: 'case_id', value: session.case_id },
                ]}
                actions={
                  failedStepId ? (
                    <ErrorPanelActions onRetry={() => jumpToStep(failedStepId)} retryLabel="定位失败环节" />
                  ) : undefined
                }
              />
            </div>
          </div>
        )}
        <LiveOutputStream />
      </div>
      </div>
    </div>
  );
}
