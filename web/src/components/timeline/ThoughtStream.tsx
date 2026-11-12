// 全局思维流（对标 ZCode reasoning 一行式）：跨步骤思考聚合 + 按 agent 过滤。
// 每条思考卡三态（对标 reasoning.tsx）：
//   运行中=展开+吸底跟随+扫光标签「正在思考·Ns」（实时耗时）；
//   完成=默认收起一行（标签+耗时，正文点开）；用户展开/收起一次即优先（跨重建保持）。
// 数据来自 reasoning 事件（buildThoughtStream），环节状态经 stepId 关联详情骨架。
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { fmtClock } from '../../utils/datetime';
import { durationText } from '../../utils/datetime';
import { Empty, Segmented } from 'antd';
import { AimOutlined, BulbOutlined } from '@ant-design/icons';
import type { StepView } from '../../types/api';
import { useSessionStore } from '../../store/sessionStore';
import { buildThoughtStream, streamAgents } from '../../runtime/projections/thought';
import { formatTokens } from '../../utils/usage';
import { useExpertNames } from '../../hooks/useExpertNames';
import { isTerminalStatus } from '../../utils/sessionStatus';
import { useNow } from '../../hooks/useNow';

// 用户交互优先（对标 autoCollapseKey/userInteractedRef）：VM 每帧全量重建，交互状态
// 只能外置——key=事件 id，Map 记用户最后选择；未交互过的卡走默认态（运行开/完成收）。
const userOpen = new Map<string, boolean>();

const RUNNING_STATUS = new Set(['running', 'created']);

function ThoughtCard({
  it,
  step,
  now,
  onJumpTo,
}: {
  it: ReturnType<typeof buildThoughtStream>[number];
  step?: StepView;
  now: number;
  /** 定位回时间线（切流式 + 展开所在轮 + 滚到该环节卡）；缺省不显定位按钮 */
  onJumpTo?: (stepId: number) => void;
}) {
  const agentName = useExpertNames();
  const running = step ? RUNNING_STATUS.has(step.status) : false;
  const key = `thought:${it.key}`;
  const jumpStepId = it.stepId; // const：闭包里保留 undefined 收窄，不必写断言
  // 默认态：运行中展开（跟随最新思考），完成收起一行；用户翻过以用户为准
  const open = userOpen.has(key) ? userOpen.get(key)! : running;
  // 耗时口径=本卡自己的思考窗（同环节同轮次的分片窗口），不再吃整步起止——
  // 三轮共用一张步卡时旧口径三张全显同一个「52.0s」（真机 sess-1009 实弹）。
  // 无分片窗口（存量/未开流）就不显耗时，宁缺勿错。
  const endAt = running ? new Date(now).toISOString() : it.thinkEnd;
  const dur = it.thinkStart && endAt ? durationText(it.thinkStart, endAt) : null;
  const tok = it.reasoningTokens ? formatTokens(it.reasoningTokens) : null;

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
    <div className="thought-card fade-up" style={{ borderLeft: '3px solid var(--fn-color-brand)' }}>
      {/* 头是 role=button 的 div（不是 <button>）：右侧要放「在时间线中定位」真按钮，
          嵌套 button 既是非法 HTML 也会被浏览器剥掉内层 */}
      <div
        className="thought-head"
        role="button"
        tabIndex={0}
        aria-expanded={open}
        onClick={toggle}
        onKeyDown={(e) => {
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault();
            toggle();
          }
        }}
      >
        <span className={`thought-caret${open ? ' open' : ''}`} aria-hidden="true" />
        <BulbOutlined style={{ fontSize: 11, color: 'var(--text-secondary)' }} />
        <span className="thought-label">
          {agentName(it.agent)}
          {it.iteration !== undefined && ` · 第 ${it.iteration} 轮`}
        </span>
        {running ? (
          <span className="bq-shimmer">{dur ? `正在思考 ${dur}` : '正在思考'}</span>
        ) : (
          (dur || tok) && (
            <span className="thought-dur">
              {dur ? `思考 ${dur}` : ''}
              {dur && tok && ' · '}
              {tok && `${tok} tok`}
            </span>
          )
        )}
        <span className="mono thought-clock">{fmtClock(it.occurredAt)}</span>
        {onJumpTo && jumpStepId !== undefined && (
          <button
            type="button"
            className="thought-jump"
            title="在时间线中定位（切到流式并展开所在轮）"
            aria-label="在时间线中定位"
            onClick={(e) => {
              e.stopPropagation();
              onJumpTo(jumpStepId);
            }}
          >
            <AimOutlined />
          </button>
        )}
      </div>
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

export function ThoughtStream({
  fallback,
  findIndexOf,
  onJumpTo,
}: { fallback?: ReactNode; findIndexOf?: Map<string, number>; onJumpTo?: (stepId: number) => void } = {}) {
  const steps = useSessionStore((s) => s.steps);
  const events = useSessionStore((s) => s.events);
  const deltas = useSessionStore((s) => s.deltas);
  const thinkSpans = useSessionStore((s) => s.thinkSpans);
  const status = useSessionStore((s) => s.session?.status);
  const agentName = useExpertNames();

  // 真流式：仍在生成中的轮次以活卡挂在尾部，文本随分片实时增长（权威到达后由常规卡接管）
  const items = useMemo(
    () => buildThoughtStream(events, steps, deltas, thinkSpans),
    [events, steps, deltas, thinkSpans],
  );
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
    // fallback=引擎正在编排的等待屏（EventTimeline 注入，与流式/树形同款）
    // ⭐ 文案随会话状态（D3，2026-11-12 实弹）：**终态**会话显示「等待专家开始推理」
    //   是进行时语义错位（实弹：已完成会话思维流空态写着「等待…」）——终态=压根没有
    //   思考流记录，如实说；非终态（在途/等待编排）保留原等待文案。
    //   终态判定复用 isTerminalStatus 单源（批次二百六十一），不自造集合。
    const desc = isTerminalStatus(status)
      ? '本会话无思考流记录'
      : '暂无思考流：等待专家开始推理';
    return <>{fallback ?? <Empty description={desc} style={{ marginTop: 48 }} />}</>;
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
        // data-find=⌘F 锚点（索引按未过滤顺序给，agent 过滤只改渲染不改索引）
        <div key={it.key} data-find={findIndexOf?.get(it.key)}>
          <ThoughtCard
            it={it}
            step={it.stepId !== undefined ? stepById.get(it.stepId) : undefined}
            now={now}
            onJumpTo={onJumpTo}
          />
        </div>
      ))}
    </div>
  );
}
