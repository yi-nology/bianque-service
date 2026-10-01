// 全局思维流（对标 ZCode reasoning 一行式）：跨步骤思考聚合 + 按 agent 过滤。
// 每条思考卡三态（对标 reasoning.tsx）：
//   运行中=展开+吸底跟随+扫光标签「正在思考·Ns」（实时耗时）；
//   完成=默认收起一行（标签+耗时，正文点开）；用户展开/收起一次即优先（跨重建保持）。
// 数据来自 reasoning 事件（buildThoughtStream），环节状态经 stepId 关联详情骨架。
import { useEffect, useMemo, useRef, useState } from 'react';
import { fmtClock } from '../../utils/datetime';
import { durationText } from '../../utils/datetime';
import { Empty, Segmented } from 'antd';
import { BulbOutlined } from '@ant-design/icons';
import type { StepView } from '../../types/api';
import { useSessionStore } from '../../store/sessionStore';
import { buildThoughtStream, streamAgents } from '../../utils/thoughtStream';
import { useExpertNames } from '../../hooks/useExpertNames';

// 用户交互优先（对标 autoCollapseKey/userInteractedRef）：VM 每帧全量重建，交互状态
// 只能外置——key=事件 id，Map 记用户最后选择；未交互过的卡走默认态（运行开/完成收）。
const userOpen = new Map<string, boolean>();

const RUNNING_STATUS = new Set(['running', 'created']);

// 运行中的卡需要实时耗时：流内存在运行环节时 1s 一跳（不逐卡起 interval）。
function useNow(active: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active) return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [active]);
  return now;
}

function ThoughtCard({
  it,
  step,
  now,
}: {
  it: ReturnType<typeof buildThoughtStream>[number];
  step?: StepView;
  now: number;
}) {
  const agentName = useExpertNames();
  const running = step ? RUNNING_STATUS.has(step.status) : false;
  const key = `thought:${it.key}`;
  // 默认态：运行中展开（跟随最新思考），完成收起一行；用户翻过以用户为准
  const open = userOpen.has(key) ? userOpen.get(key)! : running;
  const dur = step
    ? durationText(step.started_at, running ? new Date(now).toISOString() : step.finished_at)
    : null;

  const bodyRef = useRef<HTMLDivElement | null>(null);
  const followRef = useRef(true);
  const [overflow, setOverflow] = useState(false);
  // 吸底跟随（对标 REASONING_BOTTOM_LOCK_DISTANCE_PX=2）：运行中内容增长贴底；
  // 用户上滚暂停跟随，滚回底部恢复
  useEffect(() => {
    const el = bodyRef.current;
    if (!el) return;
    setOverflow(el.scrollHeight > el.clientHeight + 2);
    if (running && followRef.current) el.scrollTop = el.scrollHeight;
  }, [it.text, open, running]);

  const toggle = () => {
    userOpen.set(key, !open);
    // 交互后立即重渲本卡：借用局部 state 触发（Map 是模块级真源）
    setTick((t) => t + 1);
  };
  const [tick, setTick] = useState(0);
  void tick;

  return (
    <div className="thought-card fade-up" style={{ borderLeft: '3px solid #5b8ff6' }}>
      <button type="button" className="thought-head" onClick={toggle} aria-expanded={open}>
        <span className={`thought-caret${open ? ' open' : ''}`} aria-hidden="true" />
        <BulbOutlined style={{ fontSize: 11, color: 'var(--text-secondary)' }} />
        <span className="thought-label">
          {agentName(it.agent)}
          {it.iteration !== undefined && ` · 第 ${it.iteration} 轮`}
        </span>
        {running ? (
          <span className="bq-shimmer">正在思考</span>
        ) : (
          dur && <span className="thought-dur">思考 {dur}</span>
        )}
        <span className="mono thought-clock">{fmtClock(it.occurredAt)}</span>
      </button>
      {open && (
        <div
          ref={bodyRef}
          className={`thought-body${overflow ? ' fade-bottom' : ''}`}
          onScroll={() => {
            const el = bodyRef.current;
            if (!el) return;
            followRef.current = el.scrollHeight - el.scrollTop - el.clientHeight <= 2;
          }}
        >
          {it.text}
        </div>
      )}
    </div>
  );
}

export function ThoughtStream() {
  const steps = useSessionStore((s) => s.steps);
  const events = useSessionStore((s) => s.events);
  const deltas = useSessionStore((s) => s.deltas);
  const agentName = useExpertNames();

  // 真流式：仍在生成中的轮次以活卡挂在尾部，文本随分片实时增长（权威到达后由常规卡接管）
  const items = useMemo(() => buildThoughtStream(events, steps, deltas), [events, steps, deltas]);
  const agents = useMemo(() => streamAgents(items), [items]);
  const [selected, setSelected] = useState<string>('all');
  // 切会话后原过滤的 agent 可能不存在了：失效时自动回落"全部"，避免空列表且无选中态
  const agent = agents.includes(selected) ? selected : 'all';

  const stepById = useMemo(() => new Map(steps.map((s) => [s.id, s])), [steps]);
  const anyRunning = useMemo(
    () => items.some((it) => it.stepId !== undefined && RUNNING_STATUS.has(stepById.get(it.stepId)?.status ?? '')),
    [items, stepById],
  );
  const now = useNow(anyRunning);

  const filtered = agent === 'all' ? items : items.filter((i) => i.agent === agent);
  if (items.length === 0) {
    return <Empty description="暂无思考流：等待专家开始推理" style={{ marginTop: 48 }} />;
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
      <div>
        <Segmented
          size="small"
          value={agent}
          onChange={(v) => setSelected(v as string)}
          options={[{ label: `全部 ${items.length}`, value: 'all' }].concat(
            agents.map((a) => ({
              label: `${agentName(a)} ${items.filter((i) => i.agent === a).length}`,
              value: a,
            })),
          )}
        />
      </div>
      {filtered.map((it) => (
        <ThoughtCard key={it.key} it={it} step={it.stepId !== undefined ? stepById.get(it.stepId) : undefined} now={now} />
      ))}
    </div>
  );
}
