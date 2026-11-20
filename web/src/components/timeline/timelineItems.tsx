// 时间线**条目渲染分派**簇（从 EventTimeline.tsx 拆出，批次四百零四）。
//
// # 为什么拆
//
// EventTimeline 同时承担了三件事：①把时间线数据项映射成可渲染节点 ②渲染等待/生成
// 指示 ③装配三视图与会话内查找。①本身就有 14 个 case、约 150 行，与②③耦合后
// 单文件 1100 行 ⇒ 每加一个卡面都要在「装配」文件里翻。
//
// # 拆法按**语义簇**而非按行数
//
// 本簇 = 「一个时间线数据项 ⇒ 一个渲染节点」的映射，及其锚点/角色/轮摘要构建器。
// 它们彼此调用频繁（toTimelineItem 用 fadeUp；轮摘要用 roundDurationLabel）⇒
// **必须同簇**——按行数切会把簇内边变成簇外边（批次三百五十一的教训）。
//
// 本文件**只做渲染分派**，不持有任何状态。
import { Typography } from 'antd';
import type { TimelineItemProps } from 'antd';
import { DownOutlined } from '@ant-design/icons';
import { fmtClock } from '../../utils/datetime';
import { parsePlanReport, rawText } from '../../utils/planReport';
import { stepTone } from '../../theme';
import { useComposerDraftStore } from '../../store/composerDraftStore';
import type { ChartSpecVM, TimelineItem, WireEvent } from '../../types/domain';
import type { StepView } from '../../types/api/sessions';
import type { RoundSegment } from '../../runtime/projections/rounds';
import { ApprovalCard } from './ApprovalCard';
import { QuestionCard } from './QuestionCard';
import { AutomationSuggestCard } from './AutomationSuggestCard';
import { IntentRouteCard } from './IntentRouteCard';
import { NoticeNode } from './NoticeNode';
import { PlanReportView } from './PlanReportView';
import { ReportCard } from './ReportCard';
import { SpecialistGroup } from './SpecialistGroup';
import { SpawnCard } from './SpawnCard';
import { StepNode } from './StepNode';
import { UserMessage } from './UserMessage';
import VerdictCard from './VerdictCard';
import { ArtifactCard } from './ArtifactCard';

// 时间线条目入场：新节点（实时推送或首次回放）挂载时淡入上移一次；
// 已渲染节点因 key 稳定不重挂、不会重播。
export function fadeUp(node: React.ReactNode): React.ReactNode {
  return <div className="fade-up">{node}</div>;
}

// 跳转锚点键（批次一百五十二「诊断大脑」详情条目跳回时间线）：带 ev 的事件卡按事件
// id 定位，步骤卡按 step_id——大脑抽屉 onJump 经 data-jump 选择器定位滚动。
// 并行组卡没有成员独立卡，锚点挂在组卡上（取首个成员 id）：按成员 step_id 跳转时
// 落到组卡总比静默失败强（大脑抽屉与思维流联动同吃这一条）。
export function jumpKeyOf(it: TimelineItem): string | undefined {
  if ('ev' in it && it.ev) return `ev-${it.ev.id}`;
  if (it.kind === 'step') return `step-${it.node.step.id}`;
  if (it.kind === 'step-group' && it.steps.length > 0) return `step-${it.steps[0].step.id}`;
  return undefined;
}

// ── octop 对标：消息行角色（chatMessages.partial.less:205-327 三栏栅格）──
// user 行：气泡右对齐（justify-self:end）+ 用户头像在第 3 列；
// engine 行：引擎内容占第 2 列 + 扁鹊头像在第 1 列。
// 目标续跑是系统合成消息（紫色虚线卡），语义属引擎侧——走 engine 行（头像在左）。
export type RowRole = 'user' | 'engine';

export function roleOfItem(item: TimelineItem): RowRole {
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

export function roundSummaryItem(seg: RoundSegment, onExpand: () => void): TimelineItemProps {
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

export function roundCollapseItem(seg: RoundSegment, onCollapse: () => void): TimelineItemProps {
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

// 条目渲染选项（批次六百一十九）：superseded=该历史轮结论已被后续对话取代。
// 只对 round-report 有意义——置灰 + 「已废弃」标记，但**仍然渲染**（结论不因新一轮
// 对话而消失，只是降级为历史留档）。
export interface TimelineItemOptions {
  superseded?: boolean;
}

// 历史轮结论卡（round-report）：最新一轮=正常色；被后续对话取代=置灰+废弃标记。
// 注：折叠轮组也必须外露这一张（只藏过程步骤）——「滚进摘要=结论消失」是原缺陷。
// 批次628：已废弃卡默认收成「标题 + 两行结论摘要」（原生 details，无 React 状态），
// 实测单张 1239px（图表占 ~1050px），4 轮会话里 75% 时间线是滚过去的废弃图表。
function planPreviewOf(raw: string): string {
  const p = parsePlanReport(raw);
  const text = p ? [p.conclusion, p.summary].filter(Boolean).join(' · ') : rawText(raw);
  return (text || '').replace(/\s+/g, ' ').trim();
}

function RoundReportCard({ raw, superseded }: { raw: string; superseded: boolean }) {
  if (!superseded) {
    return (
      <div className="round-report">
        <div className="round-report-head">
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            本轮结论
          </Typography.Text>
        </div>
        <div className="round-report-body">
          <PlanReportView raw={raw} />
        </div>
      </div>
    );
  }
  return (
    <details className="round-report round-report--superseded">
      <summary className="round-report-head round-report-summary">
        <DownOutlined className="round-report-chevron" />
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          本轮结论
        </Typography.Text>
        <span className="round-report-tag" title="后续对话已开始，此结论仅作历史留档">
          已废弃 · 已被后续对话取代
        </span>
        <span className="round-report-hint">
          <span className="round-report-hint-open">展开全文</span>
          <span className="round-report-hint-close">收起</span>
        </span>
        <span className="round-report-preview">{planPreviewOf(raw)}</span>
      </summary>
      <div className="round-report-body round-report-body--superseded">
        <PlanReportView raw={raw} />
      </div>
    </details>
  );
}

export function toTimelineItem(
  item: TimelineItem,
  verdicts?: { agent: string; stance: string; reason?: string }[],
  charts?: ChartSpecVM[],
  readonly = false,
  opts?: TimelineItemOptions,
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
            sessionCreator={item.sessionCreator}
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
      // 批次六百一十九：被后续对话取代的旧结论**保留但降级**（置灰 + 已废弃标记）——
      // 用户令「第一次结论不应该消失，应该还在，只是被置灰标记废弃」。
      return {
        color: opts?.superseded ? 'gray' : 'green',
        children: fadeUp(<RoundReportCard raw={item.raw} superseded={!!opts?.superseded} />),
      };
  }
}

// 失败原因抽取（octop 错误框的正文位）：三级降级——①倒扫事件找 level=error 的说明文本
// ②退到失败环节的 error 字段 ③通用文案（宁可粗也不空：空正文=看不出出了什么事）。
export function failureReasonOf(events: WireEvent[], steps: StepView[]): string {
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
