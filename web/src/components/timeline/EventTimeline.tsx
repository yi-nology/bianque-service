// 时间线主视图：buildTimeline 产物 → antd Timeline 渲染分派；自动吸底 + 待审批定位。
// 视图切换：流式（默认，时间线）/ 树形（parent_step_id 真实拓扑嵌套）。
import { Button, Segmented, Timeline } from 'antd';
import { fmtClock } from '../../utils/datetime';
import type { TimelineItemProps } from 'antd';
import { DownOutlined } from '@ant-design/icons';
import { Empty, Typography } from 'antd';
import { useEffect, useMemo, useRef, useState } from 'react';
import { stepTone } from '../../theme';
import { useAutoScroll } from '../../hooks/useAutoScroll';
import { useThrottledValue } from '../../hooks/useThrottledValue';
import { useComposerDraftStore } from '../../store/composerDraftStore';
import { useSessionStore } from '../../store/sessionStore';
import type { TimelineItem } from '../../types/domain';
import { buildRounds, buildTimeline, type RoundSegment } from '../../utils/timeline';
import { entryPlain } from '../../utils/vocab';
import { buildStepTree } from '../../utils/stepTree';
import { ApprovalCard } from './ApprovalCard';
import { AutomationSuggestCard } from './AutomationSuggestCard';
import { BianqueEmpty } from '../shared/BianqueEmpty';
import { BianquePulse } from '../shared/BianqueMark';
import { IntentRouteCard } from './IntentRouteCard';
import { NoticeNode } from './NoticeNode';
import { ReportCard } from './ReportCard';
import { SpecialistGroup } from './SpecialistGroup';
import { StepNode } from './StepNode';
import { StepTree } from './StepTree';
import { ThoughtStream } from './ThoughtStream';
import { UserMessage } from './UserMessage';
import VerdictCard from './VerdictCard';

// 时间线条目入场：新节点（实时推送或首次回放）挂载时淡入上移一次；
// 已渲染节点因 key 稳定不重挂、不会重播。
function fadeUp(node: React.ReactNode): React.ReactNode {
  return <div className="fade-up">{node}</div>;
}


// 轮摘要行（折叠态触发器，对标 ZCode "Worked for Ns"）：耗时=轮首到收尾的墙钟差。
function roundDurationLabel(seg: RoundSegment): string {
  if (!seg.startedAt || !seg.endedAt) return '';
  const ms = Date.parse(seg.endedAt) - Date.parse(seg.startedAt);
  if (!Number.isFinite(ms) || ms <= 0) return '';
  return ` · 耗时 ${Math.max(1, Math.round(ms / 1000))}s`;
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

function toTimelineItem(
  item: TimelineItem,
  verdicts?: { agent: string; stance: string; reason?: string }[],
): TimelineItemProps {
  switch (item.kind) {
    case 'session-start':
      return {
        color: 'gray',
        children: fadeUp(
          <span style={{ fontSize: 12 }}>
            会话起点 · 入口 {entryPlain(item.entry, '—')} · 主机 {item.host || '—'}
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
              slots={item.slots}
              options={item.options}
              onAnswer={(answer) => useComposerDraftStore.getState().setDraft(answer)}
              trace={item.trace}
            />
            <span className="mono" style={{ fontSize: 11, color: 'var(--text-secondary)' }}>{fmtClock(item.ev.occurred_at)}</span>
          </>,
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
              <ApprovalCard approval={item.approval} />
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
    case 'report':
      return { color: 'green', children: fadeUp(<ReportCard markdown={item.markdown} verdicts={verdicts} />) };
  }
}

export function EventTimeline() {
  const session = useSessionStore((s) => s.session);
  const steps = useSessionStore((s) => s.steps);
  const events = useSessionStore((s) => s.events);
  const approvals = useSessionStore((s) => s.approvals);
  const report = useSessionStore((s) => s.report);
  const awaitingReply = useSessionStore((s) => s.awaitingReply);
  const [view, setView] = useState<'stream' | 'tree' | 'thoughts'>('stream');

  // buildTimeline 对全量 events 重建（安全审查遗留项 O(n²) 收口）：流式期 100ms 节流采样，
  // 重建频率 ≤10 次/秒；trailing 保证终态事件（报告/needs_review）最终必达。
  const throttledEvents = useThrottledValue(events, 100);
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
  const SUBSTANTIVE = new Set(['intent', 'step', 'step-group', 'approval', 'report']);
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
  const pendingReport: TimelineItemProps | null =
    session?.status === 'succeeded' && report === null
      ? {
          color: 'gray',
          children: (
            <span style={{ fontSize: 12, display: 'inline-flex', alignItems: 'center', gap: 8 }}>
              <BianquePulse />
              正在生成处理报告…
            </span>
          ),
        }
      : null;

  // 等待响应指示：终态追问已发出（awaitingReply）但状态尚未翻转为 created/running 的
  // 空窗（SSE 重连最长 8s+）——时间线尾部的心电跳动提示「输入已被接收」；状态一翻转
  // 即由诊断等待屏接管，本轮 session_created 到达时彻底解除。
  const awaitingTail: TimelineItemProps | null =
    awaitingReply && session !== null && ['succeeded', 'failed', 'cancelled'].includes(session.status)
      ? {
          color: 'blue',
          children: (
            <div className="fade-up">
              <span style={{ fontSize: 12, display: 'inline-flex', alignItems: 'center', gap: 8, color: '#1677ff' }}>
                <BianquePulse />
                已接收你的输入，正在唤醒新一轮编排…
              </span>
            </div>
          ),
        }
      : null;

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
      <div ref={scrollRef} className="chat-scroll">
      <div className="chat-wrap">
        <div style={{ display: 'flex', justifyContent: 'flex-end', padding: '4px 8px', position: 'sticky', top: 0, zIndex: 2 }}>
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
        </div>
        {view === 'tree' ? (
          items.length === 0 && treeRoots.length === 0 ? (
            <Empty description="暂无环节：等待编排推进或 SSE 回放" style={{ marginTop: 48 }} />
          ) : (
            <>
              <StepTree roots={treeRoots} />
              {session?.status === 'succeeded' && report && <ReportCard markdown={report} verdicts={verdicts} />}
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
          <Timeline
            items={(() => {
              const out: TimelineItemProps[] = [];
              for (const seg of rounds) {
                if (seg.kind === 'item' && seg.item) {
                  out.push(toTimelineItem(seg.item, verdicts));
                  continue;
                }
                const forceOpen = seg.status === 'live' || seg.status === 'failed' || seg.status === 'interrupted';
                if (!forceOpen && !roundExpanded[seg.key]) {
                  out.push(roundSummaryItem(seg, () => setRoundExpanded((m) => ({ ...m, [seg.key]: true }))));
                  continue;
                }
                for (const it of seg.items ?? []) out.push(toTimelineItem(it, verdicts));
                if (seg.collapsible) {
                  out.push(roundCollapseItem(seg, () => setRoundExpanded((m) => ({ ...m, [seg.key]: false }))));
                }
              }
              return out
                .concat(awaitingTail ? [awaitingTail] : [])
                .concat(diagnosingNode ? [diagnosingNode] : [])
                .concat(pendingReport ? [pendingReport] : []);
            })()}
          />
        )}
      </div>
      </div>
    </div>
  );
}
