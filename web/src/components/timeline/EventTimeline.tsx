// 时间线主视图：buildTimeline 产物 → antd Timeline 渲染分派；自动吸底 + 待审批定位。
import { Timeline } from 'antd';
import type { TimelineItemProps } from 'antd';
import { Empty, Spin, Typography } from 'antd';
import { useEffect, useMemo, useRef } from 'react';
import { stepTone } from '../../theme';
import { useAutoScroll } from '../../hooks/useAutoScroll';
import { useSessionStore } from '../../store/sessionStore';
import type { TimelineItem, WireEvent } from '../../types/domain';
import { buildTimeline } from '../../utils/timeline';
import { ApprovalCard } from './ApprovalCard';
import { IntentRouteCard } from './IntentRouteCard';
import { NoticeNode } from './NoticeNode';
import { PlanReportView } from './PlanReportView';
import { ReportCard } from './ReportCard';
import { SpecialistGroup } from './SpecialistGroup';
import { StepNode } from './StepNode';

function timeOf(ev: WireEvent): string {
  const d = new Date(ev.occurred_at);
  return Number.isNaN(d.getTime()) ? '' : d.toLocaleTimeString();
}

function noticeColor(level: 'info' | 'warn' | 'error'): string {
  return level === 'error' ? 'red' : level === 'warn' ? 'gold' : 'blue';
}

function toTimelineItem(item: TimelineItem): TimelineItemProps {
  switch (item.kind) {
    case 'session-start':
      return {
        color: 'gray',
        children: (
          <span style={{ fontSize: 12 }}>
            会话起点 · 入口 {item.entry || '—'} · 主机 {item.host || '—'}
            <span className="mono" style={{ marginLeft: 8, color: '#8c8c8c' }}>{timeOf(item.ev)}</span>
          </span>
        ),
      };
    case 'intent':
      return {
        color: 'blue',
        children: (
          <>
            <IntentRouteCard
              target={item.target}
              priority={item.priority}
              source={item.source}
              reason={item.reason}
              question={item.question}
            />
            <span className="mono" style={{ fontSize: 11, color: '#8c8c8c' }}>{timeOf(item.ev)}</span>
          </>
        ),
      };
    case 'step-group':
      return {
        color: 'blue',
        children: <SpecialistGroup title={item.title} steps={item.steps} observations={item.observations} />,
      };
    case 'step':
      return { color: stepTone(item.node.step.status).preset, children: <StepNode node={item.node} /> };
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
            <ApprovalCard approval={item.approval} />
          </div>
        ),
      };
    case 'notice':
      return {
        color: noticeColor(item.level),
        children: <NoticeNode level={item.level} text={item.text} subtle={item.subtle} />,
      };
    case 'report':
      return { color: 'green', children: <ReportCard markdown={item.markdown} /> };
  }
}

export function EventTimeline() {
  const session = useSessionStore((s) => s.session);
  const steps = useSessionStore((s) => s.steps);
  const events = useSessionStore((s) => s.events);
  const approvals = useSessionStore((s) => s.approvals);
  const report = useSessionStore((s) => s.report);

  const items = useMemo(
    () => (session ? buildTimeline(session, steps, events, approvals, report) : []),
    [session, steps, events, approvals, report],
  );
  const scrollRef = useAutoScroll<HTMLDivElement>(items);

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

  // 报告占位节点放行尾：succeeded 但报告未拉到时不突兀
  const pendingReport: TimelineItemProps | null =
    session?.status === 'succeeded' && report === null
      ? {
          color: 'gray',
          children: (
            <span style={{ fontSize: 12 }}>
              <Spin size="small" style={{ marginRight: 8 }} />
              正在生成处理报告…
            </span>
          ),
        }
      : null;

  return (
    <div ref={scrollRef} className="chat-scroll">
      {items.length === 0 ? (
        session?.status === 'running' ? (
          <div style={{ marginTop: 72, textAlign: 'center' }}>
            <Spin />
            <div style={{ marginTop: 12 }}>
              <Typography.Text type="secondary">引擎编排中，等待事件…</Typography.Text>
            </div>
          </div>
        ) : (
          <Empty description="暂无事件：等待引擎推进或 SSE 回放" style={{ marginTop: 48 }} />
        )
      ) : (
        <Timeline items={items.map(toTimelineItem).concat(pendingReport ? [pendingReport] : [])} />
      )}
    </div>
  );
}
