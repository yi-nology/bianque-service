// 时间线主视图：conversationItems 投影产物 → antd Timeline 渲染分派；自动吸底 + 待审批定位。
// 视图切换：流式（默认，时间线）/ 树形（parent_step_id 真实拓扑嵌套）。
import { App as AntApp, Button, Segmented, Space, Timeline, Tooltip } from 'antd';
import { lsGetString, lsSetString } from '../../utils/localStorage';
import type { TimelineItemProps } from 'antd';
import { Empty } from 'antd';
import { DownOutlined, SearchOutlined } from '@ant-design/icons';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useAutoScroll } from '../../hooks/useAutoScroll';
import { useHotkeys } from '../../hooks/useHotkeys';
import { useThrottledValue } from '../../hooks/useThrottledValue';
import { noteScroll, recallScroll } from '../../utils/sessionScrollMemory';
import { shouldPrefetchEarlier } from '../../utils/historyPrefetch';
import { useAssetNav } from '../../store/assetNavStore';
import { useSessionStore } from '../../store/sessionStore';
import { useAuthStore } from '../../store/authStore';
import type { DeltaBucket } from '../../store/sessionStore';
import type { TimelineItem } from '../../types/domain';
import { liveReportText } from '../../store/sessionStore';
import { collectChartsFromSteps, currentRoundSteps } from '../../utils/planReport';
import { buildRounds, lastTurnBoundaryAt, planRoundRows } from '../../runtime/projections/rounds';
import { findTextOf } from '../../runtime/projections/findText';
import { conversationItems } from '../../runtime/projections';
import { execTimeline } from '../../runtime/projections/trajectory';
import { stepTree, treeFindIndex, treeContextOf } from '../../runtime/projections/steps';
import { buildThoughtStream } from '../../runtime/projections/thought';
import { useExpertNames } from '../../hooks/useExpertNames';
import { BianquePulse, BianqueMark } from '../shared/BianqueMark';
import { ReportCard } from './ReportCard';
import { TodoProgressPanel } from '../session/TodoProgressPanel';

// 实质节点词表（模块级：每次 render 重建 Set 曾是无谓分配）。
const SUBSTANTIVE = new Set(['intent', 'step', 'step-group', 'approval', 'report', 'spawn']);
// 时间线视图偏好键（跨会话持久，值 ∈ stream|tree|thoughts）
const VIEW_PREF_KEY = 'bq.timeline.view';
// 选择器未订阅时的稳定空值（引用相等 → zustand 不触发重渲染）
const EMPTY_DELTAS: Record<string, DeltaBucket> = {};
import { ErrorPanel, ErrorPanelActions } from '../shared/ErrorPanel';
import { StepTree } from './StepTree';
import { ThoughtStream } from './ThoughtStream';
import {
  fadeUp,
  failureReasonOf,
  jumpKeyOf,
  roleOfItem,
  roundCollapseItem,
  roundSummaryItem,
  toTimelineItem,
  type RowRole,
} from './timelineItems';
import { diagnosingItem, LiveActivity, StaleNote, TimelineSkeleton } from './statusIndicators';
import { RoundNav, type RoundRef } from './RoundNav';
import { useSessionFind, SessionFindBar } from './useSessionFind';
import { useReportActions } from './useReportActions';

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
  // 连接态（批次623）：断连时内容面给「可能不是最新」提示；首屏无内容时给骨架。
  const connected = useSessionStore((s) => s.connected);
  const bumpReconnect = useSessionStore((s) => s.bumpReconnect);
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

  // 终局报告的三个出口（沉淀为工作流 / 评估建议固化 / 按建议执行）已拆到
  // useReportActions.ts（批次四百零四）——同一语义域（终态报告的「下一步」）自成簇。
  const {
    promoting, promotable, onPromote,
    drafting, draftable, onDraft,
    handoffLoading, handoffReady, planHandoff, onAdviceHandoff,
  } = useReportActions({ session, steps, readonly, message, navigate });

  // conversationItems 对全量 events 重建（安全审查遗留项 O(n²) 收口）：流式期 100ms 节流采样，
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
    const exec = execTimeline(roundSteps);
    return exec ? [exec, ...collected] : collected;
  }, [steps, throttledEvents]);
  // 实况报告增量（SSE 真打字机）：delta 流进行中拼出实况 markdown；权威报告一旦
  // 到达（REST 拉取）即以权威为准（revealed 缓存保证同文秒出无重播）。
  const liveMarkdown = useMemo(
    () => (report === null ? liveReportText(reportDeltas) : null),
    [report, reportDeltas],
  );
  const items = useMemo(
    () => conversationItems({ session, steps, events: throttledEvents, approvals, report }),
    [session, steps, throttledEvents, approvals, report],
  );
  // 轮次导航（批次628）：用户气泡即一轮起点（目标续跑是系统合成，不计）；事件窗里
  // 没有 user_input 时自动隐藏（旧会话/纯系统事件）。
  const userRounds = useMemo<RoundRef[]>(() => {
    const out: RoundRef[] = [];
    for (const it of items) {
      if (it.kind === 'user-msg' && it.goalContinuation === undefined && it.ev) {
        out.push({ evId: it.ev.id, text: it.text, at: it.ev.occurred_at });
      }
    }
    return out;
  }, [items]);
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
  useHotkeys({
    id: 'EventTimeline',
    keys: ['Mod+f'],
    desc: '会话内查找',
    skipInputs: false,
    handler: (e: KeyboardEvent) => {
      e.preventDefault();
      setFindOpen(true);
      find.resetCursor();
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
    () => (view === 'tree' ? stepTree(steps, throttledEvents) : []),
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

  // 轮次导航跳转（批次628）：滚到该轮用户气泡并闪一下（复用 ⌘F 定位的视觉反馈）。
  const jumpToRound = useCallback((evId: number) => {
    const el = scrollRef.current?.querySelector(`[data-jump="ev-${evId}"]`) as HTMLElement | null;
    if (!el) return;
    el.scrollIntoView({ block: 'center', behavior: 'smooth' });
    el.classList.add('find-flash');
    window.setTimeout(() => el.classList.remove('find-flash'), 1200);
  }, [scrollRef]);

  // 「加载更早」（批二百九十三追一）：store 千条窗之前被裁的段按页补回，按钮只在
  // 有缺段（eventsDropped>0）且未补到会话起点时露出。点击时视口锚定——上方补页内容
  // 长高，按高度差回拨 scrollTop 保住阅读位置（吸底跟随由 useAutoScroll 自管：点击
  // 时必已上翻，pinned=false 不会被拉底）。
  const eventsDropped = useSessionStore((s) => s.eventsDropped);
  const earlierLoading = useSessionStore((s) => s.earlierLoading);
  const earlierExhausted = useSessionStore((s) => s.earlierExhausted);
  const loadEarlier = useSessionStore((s) => s.loadEarlier);
  const onLoadEarlier = useCallback(() => {
    const el = scrollRef.current;
    const prevH = el?.scrollHeight ?? 0;
    const prevTop = el?.scrollTop ?? 0;
    void loadEarlier().then(() => {
      requestAnimationFrame(() => {
        if (el) el.scrollTop = prevTop + (el.scrollHeight - prevH);
      });
    });
  }, [loadEarlier, scrollRef]);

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

  // 会话滚动记忆（批次六百三十九，ZCode chatSessionScrollMemory 对标）：切走记
  // scrollTop，切回恢复阅读位置。判据面：仅 stream 视图 + 终态会话恢复——运行中切回
  // = 看实时进展，吸底语义不破（跟随权不抢）；恢复点不在底部时 scroll 事件翻转
  // pinned，「回到底部」钮自然浮出，用户仍可一键回尾。恢复动作在 hook 的 stick effect
  // 之后执行（同提交内 hook 先声明先跑），恢复点胜出、无中间帧闪底。
  const restorePendingRef = useRef<{ sid: string; top: number } | null>(null);
  const prevSidRef = useRef<string | null>(null);
  // 记录：scroll 事件 passive 直写（Map set 便宜；程序化赋值也会经此记录同值）。
  useEffect(() => {
    const el = scrollRef.current;
    if (!el || !sessionId) return;
    const onSave = () => noteScroll(sessionId, el.scrollTop);
    el.addEventListener('scroll', onSave, { passive: true });
    return () => el.removeEventListener('scroll', onSave);
  }, [sessionId, scrollRef]);
  // 切换检测：会话 id 变化时预取上次位置（终态与 stream 视图判定延迟到恢复触发——
  // 详情/事件异步回包，切换瞬间 session 可能尚未就位）。
  useEffect(() => {
    if (prevSidRef.current === sessionId) return;
    prevSidRef.current = sessionId;
    if (!sessionId) return;
    const top = recallScroll(sessionId);
    if (top !== undefined && top > 0) restorePendingRef.current = { sid: sessionId, top };
  }, [sessionId]);
  // 历史分页预取（批次六百四十一，ZCode historyPrefetchTriggerPx 对标）：接近顶部前
  // 2 个视口高度即自动补更早页——「加载更早」从手动按钮升级为滚动即得（手动钮保留为
  // 首帧兜底与加载态指示）。判据单源 utils/historyPrefetch，防重复：loading 中不触发。
  useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    const onScroll = () => {
      if (shouldPrefetchEarlier(el.scrollTop, el.clientHeight, {
        hasMore: eventsDropped > 0,
        loading: earlierLoading,
        exhausted: earlierExhausted,
      })) {
        onLoadEarlier();
      }
    };
    el.addEventListener('scroll', onScroll, { passive: true });
    return () => el.removeEventListener('scroll', onScroll);
  }, [eventsDropped, earlierLoading, earlierExhausted, onLoadEarlier, scrollRef]);

  // 恢复触发：pending 就位 + stream 视图 + 终态 + 内容首帧渲染完成。非终态清意图
  // （运行中吸底）；内容未到保持 pending 等下一帧。
  useEffect(() => {
    const p = restorePendingRef.current;
    if (!p || p.sid !== sessionId || view !== 'stream') return;
    if (session && !['succeeded', 'failed', 'cancelled'].includes(session.status)) {
      restorePendingRef.current = null;
      return;
    }
    if (items.length === 0) return;
    const el = scrollRef.current;
    if (el) {
      el.scrollTop = p.top;
      restorePendingRef.current = null;
    }
  }, [sessionId, view, items.length, session?.status, scrollRef, items]);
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
  // 计时基准：**本轮**起点（最近一次轮次开始 / 用户提问）的事件时间——稳定，不随重渲染漂移。
  //
  // ⚠️ 曾用「会话第一个 session-start」⇒ 多轮会话里新一轮刚发起就显示「正在诊断… 5m26s」
  // （43 实弹：02:02 发问、底部立刻 326s，用户以为新问题卡了 5 分钟）。用户要读的是
  // **这一问**等多久 —— 本轮还没有轮次起点（极端首帧）才回落到会话起点。
  const waitingSince = useMemo(() => {
    const boundary = roundBoundary >= 0 ? items[roundBoundary] : undefined;
    const ev = boundary && (boundary.kind === 'session-start' || boundary.kind === 'user-msg') ? boundary.ev : undefined;
    const boundaryAt = ev ? new Date(ev.occurred_at).getTime() : NaN;
    if (!Number.isNaN(boundaryAt)) return boundaryAt;
    const first = items.find((i) => i.kind === 'session-start');
    if (first) {
      const t = new Date(first.ev.occurred_at).getTime();
      if (!Number.isNaN(t)) return t;
    }
    return Date.now();
  }, [items, roundBoundary]);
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
    // 历史轮结论的「已废弃」判定（批次六百一十九）：结论时刻早于**最后一处新回合起点**
    //（用户输入/会话起点）⇒ 该结论已被后续对话取代。按**时间**判，不按渲染序——快照
    // fallback 步骤追加在事件条目之后会让渲染序失真（CDP 实弹 2026-11-20）。终态报告
    // 不是回合起点（见 lastTurnBoundaryAt 注释）。
    const lastTurnMs = Date.parse(lastTurnBoundaryAt(rounds));
    const supersededOf = (it: TimelineItem): boolean => {
      if (it.kind !== 'round-report' || !it.at) return false;
      const ms = Date.parse(it.at);
      return Number.isFinite(ms) && Number.isFinite(lastTurnMs) && ms < lastTurnMs;
    };
    for (const row of planRoundRows(rounds, (key) => !!roundExpanded[key])) {
      if (row.kind === 'summary') {
        const key = row.seg.key;
        props.push(roundSummaryItem(row.seg, () => setRoundExpanded((m) => ({ ...m, [key]: true }))));
        texts.push('');
        roles.push('engine');
        avatars.push(engineRow(true)); // 折叠态整轮只剩摘要行+外露结论 ⇒ 头像归摘要行
        continue;
      }
      if (row.kind === 'collapse') {
        const key = row.seg.key;
        const collapseProps = roundCollapseItem(row.seg, () => setRoundExpanded((m) => ({ ...m, [key]: false })));
        props.push(collapseProps);
        texts.push('');
        roles.push('engine');
        avatars.push(false); // 收尾行不重复头像
        continue;
      }
      const item = row.item;
      const role = roleOfItem(item);
      if (row.kind === 'item' && role === 'user') turnAvatarUsed = false; // 新回合从用户输入开始
      push(
        toTimelineItem(item, verdicts, reportCharts, readonly, {
          superseded: supersededOf(item),
        }),
        findTextOf(item),
        jumpKeyOf(item),
        role,
        role === 'user' ? false : engineRow(true),
      );
    }
    // 实况报告卡（SSE 真打字机）：delta 流到达即开卡，边收边渲染；权威报告到达后
    // 本卡消失、由 conversationItems 的 report 项接管（同文 revealed 缓存秒出，无跳变）。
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
    return treeFindIndex(treeContext, treeRoots, tail);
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
  // 查找面（匹配/定位/浮条）已拆到 useSessionFind.tsx（批次四百零四）——自成一套状态与
  // 定位链，与三视图装配解耦；此处只提供文本源与滚动容器。
  const find = useSessionFind({ texts: findTexts, scrollRef });
  // 切视图=整批匹配集换血：游标回零，否则 3/7 的游标会停在新集合之外
  useEffect(() => {
    find.resetCursor();
  }, [view, find]);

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
        <SessionFindBar
          query={find.query}
          cursor={find.cursor}
          matchCount={find.matches.length}
          onQueryChange={find.setQuery}
          onStep={find.step}
          onClose={() => setFindOpen(false)}
        />
      )}
      <div ref={scrollRef} className="chat-scroll">
      <div className="chat-wrap">
        {/* 断连提示（批次623）：只在内容面已有东西时出现——否则骨架/等待屏已表达
            「尚未就绪」，两条提示叠加只是噪音。 */}
        {!connected && items.length > 0 && <StaleNote onReconnect={bumpReconnect} />}
        <div className="timeline-switcher">
          {/* 执行进程胶囊占切换条左端（todo_updated 驱动）：收起态零遮挡——旧的右上
              绝对定位浮层盖住首条用户气泡与思维流首卡时钟，三视图通病 */}
          <div className="timeline-switcher-left">
            <TodoProgressPanel />
            <RoundNav rounds={userRounds} onJump={jumpToRound} />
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
          ) : !connected ? (
            /* 首屏历史同步中（批次623）：快照已到、事件面还没补齐——给对话形状的
               骨架，而不是「暂无事件」这种看起来像最终结论的空态。 */
            <TimelineSkeleton />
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
        {/* 底部会话状态**唯一出口**（本次）：有流式正文 ⇒ 流式卡（卡头带相位词+计时）；
            否则 ⇒ 活动胶囊条。旧实现这里是 GeneratingSlot + 尾随 LiveOutputStream 两条
            通道，「正在诊断」与「正在输出」同屏双写。树形视图的流式卡内嵌在环节卡里
            （StepTree），此处只播相位词不重复建卡。 */}
        {sessionRunning && items.length > 0 && (
          <LiveActivity since={waitingSince} showPanel={view === 'stream'} />
        )}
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
      </div>
      </div>
    </div>
  );
}
