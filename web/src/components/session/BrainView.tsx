// 「诊断大脑」会话级观测台（批次一百三十五一期；一百五十二二期细化，参考用户 evolve
// 观测台）：矢状面 SVG 脑图 9 脑区，纯前端从会话事件窗派生活跃度（填充色=解剖分组
// 身份、半径+光晕=活跃度量级）；二期新增=状态外环（红=异常/琥珀=待决，失败会话
// 一眼可辨）+调度通路族谱（宽度=流量）+脑区全量事件卡（点击跳回时间线）+聚合指标
// 条+scrubber 当前事件读出条+回放速度档与键盘逐帧+同类会话基线对比（本地样本）。
// 二百二十=盲区显形（未分区事件徽标+伪区详情卡，regionOf 漏网类型不再静默消失）
// +排障直达（详情卡「只看异常」+异常条目红字）+大列表文本过滤+空格播放暂停。
// 二百二十二=病灶链（失败链红线+话术+跳第一处异常）+截断显形+量纲层（token 代谢
// 面板/审批等待量化/工具时延 top-N/环节章回）。
// 二百二十四=AI 解读（服务端链节+LLM 润色）+token 量纲切换（环节触面分摊）+缩放平移。
// 缩放平移（二百二十四用户拍板翻案原「禁缩放」纪律）：ctrl/cmd+滚轮缩放+背景拖拽
// 平移+双击复位——裸滚仍归页面滚动（原禁令的真实关切保持不放行）。
// 数据源=useSessionStore 事件窗（回放自水合，打开历史会话同样可看）。
import { useEffect, useMemo, useRef, useState } from 'react';
import { Button, Empty, Input, Segmented, Slider, Switch, Tooltip } from 'antd';
import { AimOutlined, CaretRightFilled, DownloadOutlined, ExportOutlined, PauseOutlined, ReloadOutlined, RollbackOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { useSessionStore } from '../../store/sessionStore';
import { compareSessions, getBaselines, getNarrative, saveBaseline } from '../../api/brain';
import {
  approvalWaits,
  BASELINE_MIN,
  baselineDelta,
  type BaselineSample,
  distributionFromHistogram,
  eventCardText,
  eventIsAnomaly,
  failureChain,
  firstAnomalyIndex,
  GROUP_COLORS,
  loadBaselines,
  meanOfSamples,
  mergeBaselineSamples,
  metabolismByAgent,
  type PathwayState,
  pathwayStates,
  type RegionActivity,
  regionActivities,
  type RegionStats,
  REGION_DEFS,
  regionDistribution,
  regionEvents,
  regionOf,
  regionStates,
  regionStats,
  recordSample,
  regionTokenBurn,
  STATUS_COLORS,
  stepSegments,
  toolLatencyTop,
  topRegionShare,
  unmappedEvents,
} from '../../utils/brain';
import { formatTokens } from '../../utils/usage';
import type { WireEvent } from '../../types/domain';

const PLAY_SPEEDS = [
  { label: '0.5×', ms: 700 },
  { label: '1×', ms: 350 },
  { label: '2×', ms: 160 },
  { label: '4×', ms: 70 },
];

// 全量列表每组先渲染的头几条（其余「展开余 N 条」）——千条工具事件不全量进 DOM
const GROUP_PAGE = 30;

// 矢状面脑形剪影（批次一百五十六「形象化」，浏览器视检四轮定型）：额叶朝左的大脑主体
// （额极陡/颞下缘双波起伏/枕极收）+独立小脑豆形+斜出脑干+脑沟装饰线，与 REGION_DEFS
// 解剖示意位对齐（九区全部落颅内）。纯装饰底形：只描轮廓+极淡填充，不承担数据语义
// （数据语义仍在圆点身份色/外环/半径）。
const BRAIN_MAIN =
  'M 74 190 C 68 146, 88 96, 140 66 C 196 38, 268 20, 348 16 C 424 12, 498 24, 556 52 ' +
  'C 614 78, 656 114, 676 150 C 692 176, 694 202, 678 224 C 664 242, 644 250, 622 252 ' +
  'C 600 258, 580 268, 566 284 C 556 306, 548 322, 536 334 C 498 346, 452 344, 416 334 ' +
  'C 376 350, 322 352, 272 334 C 224 316, 172 288, 136 252 C 108 228, 84 214, 74 190 Z';
const BRAIN_CEREBELLUM =
  'M 596 262 C 640 248, 684 262, 694 292 C 702 320, 682 346, 644 352 C 608 357, 578 344, 570 318 C 564 296, 572 274, 596 262 Z';
const BRAIN_STEM =
  'M 448 330 C 458 350, 468 368, 478 386 L 510 386 C 500 362, 490 340, 482 318 C 470 324, 458 328, 448 330 Z';
// 脑沟装饰线（中央沟/顶枕沟/颞沟+小脑沟）：低对比，只给「脑回」质感
const BRAIN_GROOVES =
  'M 340 22 C 330 56, 318 90, 306 120 M 552 58 C 538 88, 526 114, 520 142 M 152 268 C 220 300, 300 312, 380 308';
const BRAIN_CEREB_GROOVES = 'M 600 262 C 612 286, 616 310, 610 342 M 636 256 C 648 282, 652 310, 644 344';

export function BrainView({ onJump }: { onJump?: (ev: WireEvent) => void }) {
  const events = useSessionStore((s) => s.events);
  const session = useSessionStore((s) => s.session);
  const steps = useSessionStore((s) => s.steps);
  const sessions = useSessionStore((s) => s.sessions);
  const dropped = useSessionStore((s) => s.eventsDropped);
  const total = events.length;
  const svgRef = useRef<SVGSVGElement | null>(null);
  const [cutoff, setCutoff] = useState(total);
  const [playing, setPlaying] = useState(false);
  const [speedIdx, setSpeedIdx] = useState(1);
  const [selected, setSelected] = useState<string | null>(null);
  const [baselineOn, setBaselineOn] = useState(false);
  const [baseline, setBaseline] = useState<{ samples: number; mean: number[] | null }>(() => ({
    samples: 0,
    mean: null,
  }));
  const [groupOpen, setGroupOpen] = useState<Record<string, boolean>>({});
  const [groupFull, setGroupFull] = useState<Record<string, boolean>>({});
  const [filterQ, setFilterQ] = useState('');
  const [anomalyOnly, setAnomalyOnly] = useState(false);
  const [showUnmapped, setShowUnmapped] = useState(false);
  // 量纲切换（二百二十四）：事件数（记账事实）| token（环节触面归属模型，图例明示口径）
  const [metric, setMetric] = useState<'events' | 'tokens'>('events');
  // 脑图缩放平移（二百二十四翻案原「禁缩放」纪律）：ctrl/cmd+滚轮缩放、背景拖拽平移、
  // 双击复位——滚轮裸滚仍让页面滚（原禁令的真实关切），不放行
  const [view, setView] = useState({ x: 0, y: 0, w: 720, h: 400 });
  const viewIdentity = view.x === 0 && view.y === 0 && view.w === 720 && view.h === 400;
  const panRef = useRef<{ px: number; py: number; vx: number; vy: number } | null>(null);
  // AI 解读（二百二十四）：链在才显按钮；组件态缓存（换会话由 destroyOnClose 重建）
  const [narrText, setNarrText] = useState('');
  const [narrLoading, setNarrLoading] = useState(false);
  const [narrErr, setNarrErr] = useState('');
  // 同类失败对比（二百二十三）：按钮点开才取数（listSessions 缓存 + compare 端点）
  const [compareOpen, setCompareOpen] = useState(false);
  const [comparing, setComparing] = useState(false);
  const [compareRows, setCompareRows] = useState<{ sid: string; title: string; label: string; share: number; sameFocus: boolean; bucket: string }[]>([]);

  // 事件流增长时跟随到最新（回放中不抢位）；换会话由 store 替换事件数组，cutoff 重钳。
  useEffect(() => {
    if (!playing) setCutoff(total);
  }, [total, playing]);

  useEffect(() => {
    if (!playing) return;
    const t = setInterval(() => {
      setCutoff((c) => {
        if (c >= total) {
          setPlaying(false);
          return c;
        }
        return c + 1;
      });
    }, PLAY_SPEEDS[speedIdx].ms);
    return () => clearInterval(t);
  }, [playing, total, speedIdx]);

  // ←/→ 键盘逐帧 + 空格播放/暂停（二百二十）。焦点在滑杆/输入框/按钮内时不劫持——
  // slider 自身吃方向键；按钮聚焦时空格会触发 click，不拦会双重切换
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const isArrow = e.key === 'ArrowLeft' || e.key === 'ArrowRight';
      const isSpace = e.key === ' ';
      if (!isArrow && !isSpace) return;
      const t = e.target as HTMLElement | null;
      if (t && (t.closest('.ant-slider') || t.closest('input,textarea,[contenteditable="true"]') || t.closest('button'))) return;
      e.preventDefault();
      if (isSpace) {
        setPlaying((p) => !p);
        return;
      }
      setPlaying(false);
      setCutoff((c) => Math.max(1, Math.min(total, c + (e.key === 'ArrowRight' ? 1 : -1))));
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [total]);

  // 基线样本：终态会话整体分布按意图 target 分桶 upsert（本地 localStorage + 云桶
  // 双写，二百二十三；同会话重开抽屉不重复累积）。云桶失败静默——本地桶仍可用，
  // 服务端是增强不是依赖。
  const baselineLabel = useMemo(() => {
    const route = events.find((e) => e.type === 'intent_routed');
    const t = route?.payload?.target;
    return typeof t === 'string' && t ? t : 'general';
  }, [events]);
  const sid = session?.session_id ?? 'unknown';
  const terminal = !!session && ['succeeded', 'failed', 'cancelled'].includes(session.status);
  useEffect(() => {
    if (!terminal || total === 0) return;
    const dist = regionDistribution(events);
    setBaseline(recordSample(baselineLabel, sid, dist));
    void saveBaseline({ target: baselineLabel, session_id: sid, dist }).catch(() => {});
  }, [terminal, total, baselineLabel, sid, events]);
  // 已有样本直接带出（本地桶 ∪ 服务端桶按 session_id 合并——换浏览器不再归零）；
  // 未登录（分享页）getBaselines 空返回=本地桶行为不变。
  useEffect(() => {
    let alive = true;
    const local = (loadBaselines()[baselineLabel] ?? []) as BaselineSample[];
    getBaselines(baselineLabel)
      .then((server) => {
        if (!alive) return;
        const merged = mergeBaselineSamples(local, server);
        setBaseline({ samples: merged.length, mean: meanOfSamples(merged) });
      })
      .catch(() => {
        if (alive) setBaseline({ samples: local.length, mean: meanOfSamples(local) });
      });
    return () => {
      alive = false;
    };
  }, [baselineLabel]);

  const activities = useMemo(() => regionActivities(events, cutoff), [events, cutoff]);
  const pathways = useMemo(() => pathwayStates(events, cutoff), [events, cutoff]);
  const states = useMemo(() => regionStates(events, cutoff), [events, cutoff]);
  const selectedAct = activities.find((a) => a.region.key === selected) ?? null;

  // 详情卡数据源（批次二百二十）：选中脑区=该区窗内全量；未分区面板=regionOf 盲区
  // 事件（两者互斥——点徽标关选区、点选区关徽标）。过滤（文本+只看异常）作用于
  // 条目列表与统计行，窗内总数保留在头行对照（过滤掉多少一目了然）。
  const unmapped = useMemo(() => unmappedEvents(events, cutoff), [events, cutoff]);
  const panelList = useMemo(() => {
    if (showUnmapped) return unmapped;
    return selected ? regionEvents(events, cutoff, selected) : [];
  }, [showUnmapped, unmapped, selected, events, cutoff]);
  const q = filterQ.trim().toLowerCase();
  const filtering = anomalyOnly || q.length > 0;
  const panelFiltered = useMemo(
    () =>
      panelList.filter((ev) => {
        if (anomalyOnly && !eventIsAnomaly(ev)) return false;
        if (q && !eventCardText(ev).toLowerCase().includes(q)) return false;
        return true;
      }),
    [panelList, anomalyOnly, q],
  );
  const panelStats = useMemo(() => regionStats(panelFiltered), [panelFiltered]);
  const panelGroups = useMemo(() => {
    const byType = new Map<string, WireEvent[]>();
    for (const ev of panelFiltered) {
      const arr = byType.get(ev.type) ?? [];
      arr.push(ev);
      byType.set(ev.type, arr);
    }
    return panelStats.byType.map((t) => ({ type: t.type, items: byType.get(t.type) ?? [] }));
  }, [panelFiltered, panelStats]);
  // 盲区清零（换会话/截断点回拖）自动收起未分区面板，不留空壳
  useEffect(() => {
    if (showUnmapped && unmapped.length === 0) setShowUnmapped(false);
  }, [showUnmapped, unmapped.length]);

  // ── 二百二十二量纲面：病灶链/首异常/代谢/审批等待/工具时延/环节章回（全部窗内
  // 确定性派生，纯函数在 utils/brain.ts，组件只渲染）──────────────────────────
  const chain = useMemo(() => failureChain(events, cutoff), [events, cutoff]);
  const anomalyIdx = useMemo(() => firstAnomalyIndex(events, cutoff), [events, cutoff]);
  const metabAll = useMemo(() => metabolismByAgent(events, cutoff), [events, cutoff]);
  const metab = metabAll.slice(0, 3);
  const metabTotal = metabAll.reduce((s, r) => s + r.prompt + r.completion, 0);
  const waits = useMemo(() => approvalWaits(events, cutoff, Date.now()), [events, cutoff]);
  const latTop = useMemo(() => toolLatencyTop(events, cutoff, 5), [events, cutoff]);
  const segments = useMemo(
    () => stepSegments(events, cutoff, steps.map((s) => ({ id: s.id, agent_slug: s.agent_slug, status: s.status }))),
    [events, cutoff, steps],
  );
  const chainActive = !!chain && chain.regions.length >= 2; // 单点不成链（只有失败收尾时只出话术不出红线）
  const burn = useMemo(() => regionTokenBurn(events, cutoff), [events, cutoff]);
  const maxBurn = Math.max(1, ...burn);
  // AI 解读取数（链在才可点；服务端无链=空串给提示）
  const loadNarrative = () => {
    if (narrLoading || !chain) return;
    setNarrLoading(true);
    setNarrErr('');
    getNarrative(sid)
      .then((r) => {
        if (!r || !r.narrative) setNarrErr('服务端未产出叙述（无链或未装配 LLM）');
        else setNarrText(r.narrative);
      })
      .catch(() => setNarrErr('AI 解读失败——稍后重试'))
      .finally(() => setNarrLoading(false));
  };
  // 缩放：ctrl/cmd+滚轮以光标为锚（非被动监听才能 preventDefault 拦浏览器缩放手势）
  useEffect(() => {
    const svg = svgRef.current;
    if (!svg) return;
    const onWheel = (e: WheelEvent) => {
      if (!e.ctrlKey && !e.metaKey) return; // 裸滚让页面滚——原禁令的真实关切保持
      e.preventDefault();
      setView((v) => {
        const rect = svg.getBoundingClientRect();
        const px = v.x + ((e.clientX - rect.left) / rect.width) * v.w;
        const py = v.y + ((e.clientY - rect.top) / rect.height) * v.h;
        const factor = e.deltaY < 0 ? 0.88 : 1.14;
        const w = Math.min(1440, Math.max(180, v.w * factor));
        const scale = w / v.w;
        return { x: px - (px - v.x) * scale, y: py - (py - v.y) * scale, w, h: v.h * scale };
      });
    };
    svg.addEventListener('wheel', onWheel, { passive: false });
    return () => svg.removeEventListener('wheel', onWheel);
  }, []);
  // 平移：背景按下拖动（落在脑区 g[data-region] 上不劫持点击）
  const onPanStart = (e: React.PointerEvent<SVGSVGElement>) => {
    if ((e.target as Element).closest('[data-region]')) return;
    panRef.current = { px: e.clientX, py: e.clientY, vx: view.x, vy: view.y };
    e.currentTarget.setPointerCapture(e.pointerId);
  };
  const onPanMove = (e: React.PointerEvent<SVGSVGElement>) => {
    const p = panRef.current;
    if (!p) return;
    const rect = e.currentTarget.getBoundingClientRect();
    setView((v) => ({
      ...v,
      x: p.vx - (e.clientX - p.px) * (v.w / rect.width),
      y: p.vy - (e.clientY - p.py) * (v.h / rect.height),
    }));
  };
  const onPanEnd = () => {
    panRef.current = null;
  };

  // 同类失败对比（二百二十三 P2 参照系）：近 5 个失败会话（除本会话）的事件直方图
  // → 脑区分布 → top 病灶区；「同病灶」=与本会话病灶首区相同（流行病学的一步：
  // 「这是第 3 次小脑超时」不再靠人脑翻会话）。
  const focusKey = chain?.regions[0] ?? topRegionShare(regionDistribution(events))?.key ?? null;
  const runCompare = () => {
    if (comparing) return;
    setCompareOpen(true);
    setComparing(true);
    // 同类分桶（二百二十七）：wire 无 intent target，用 cluster/host 做代理桶——
    // 同集群 > 同主机 > 跨目标；「同类失败」不再把 K8s 诊断和 GitLab CI 失败混排
    const bucketOf = (s: { cluster: string; host: string }): number =>
      session?.cluster && s.cluster === session.cluster ? 0 : session?.host && s.host === session.host ? 1 : 2;
    const BUCKET_LABEL = ['同集群', '同主机', '跨目标'];
    const failed = sessions
      .filter((s) => s.status === 'failed' && s.session_id !== sid)
      .sort((a, b) => bucketOf(a) - bucketOf(b))
      .slice(0, 5);
    const ids = [sid, ...failed.map((s) => s.session_id)];
    compareSessions(ids)
      .then((r) => {
        const byId = new Map(r.sessions.map((h) => [h.session_id, h.counts ?? {}]));
        setCompareRows(
          failed.map((s) => {
            const top = topRegionShare(distributionFromHistogram(byId.get(s.session_id) ?? {}));
            return {
              sid: s.session_id,
              title: s.title || s.case_id,
              label: top?.label ?? '—',
              share: top?.share ?? 0,
              sameFocus: !!focusKey && !!top && top.key === focusKey,
              bucket: BUCKET_LABEL[bucketOf(s)],
            };
          }),
        );
      })
      .catch(() => setCompareRows([]))
      .finally(() => setComparing(false));
  };

  // SVG 快照导出（二百二十三知识闭环；二百二十七修独立文件丢样式）：脑图元素用
  // var(--border) 等 CSS 变量描色，脱离应用样式表 var() 不解析=快照黑块。导出前在
  // 克隆上把 var() 属性解析为计算后的实际色值（克隆不渲染，取色须读原件）。
  const exportSnapshot = () => {
    const svg = svgRef.current;
    if (!svg) return;
    const clone = svg.cloneNode(true) as SVGSVGElement;
    const src = svg.querySelectorAll('*');
    const dst = clone.querySelectorAll('*');
    src.forEach((el, i) => {
      const cs = getComputedStyle(el);
      for (const attr of ['stroke', 'fill'] as const) {
        const v = el.getAttribute(attr);
        if (v && v.includes('var(')) {
          const resolved = attr === 'stroke' ? cs.stroke : cs.fill;
          if (resolved && resolved !== 'none') dst[i].setAttribute(attr, resolved);
        }
      }
    });
    clone.setAttribute('style', `background:${getComputedStyle(svg).backgroundColor}`);
    clone.setAttribute('xmlns', 'http://www.w3.org/2000/svg');
    const blob = new Blob([new XMLSerializer().serializeToString(clone)], { type: 'image/svg+xml' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = `brain-${sid}.svg`;
    a.click();
    URL.revokeObjectURL(url);
  };

  // 回放读出条：当前事件（cutoff 处刚发生的一条）
  const current = cutoff > 0 ? events[cutoff - 1] : undefined;
  const currentRegion = current ? regionOf(current.type) : null;

  if (total === 0) {
    return <Empty description="暂无事件——会话跑起来脑区才会亮" style={{ padding: 48 }} />;
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 8, height: '100%' }}>
      {/* 图例：颜色=解剖分组（身份）——填充色唯一色彩语义；状态只上外环 */}
      <div style={{ display: 'flex', gap: 14, alignItems: 'center', flexWrap: 'wrap', flex: 'none' }}>
        {Object.entries(GROUP_COLORS).map(([g, c]) => (
          <span key={g} style={{ display: 'inline-flex', alignItems: 'center', gap: 5, fontSize: 12, color: 'var(--text-secondary)' }}>
            <span style={{ width: 9, height: 9, borderRadius: '50%', background: c, display: 'inline-block' }} />
            {g}
          </span>
        ))}
        <Tooltip title="外环状态：红=窗内出现错误级事件/环节失败；琥珀=审批提请未决。呼吸=窗尾仍在活动。">
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 5, fontSize: 12, color: 'var(--text-secondary)', cursor: 'help' }}>
            <span style={{ width: 9, height: 9, borderRadius: '50%', border: `2px solid ${STATUS_COLORS.error}`, display: 'inline-block' }} />
            异常
            <span style={{ width: 9, height: 9, borderRadius: '50%', border: `2px solid ${STATUS_COLORS.waiting}`, display: 'inline-block', marginLeft: 4 }} />
            待决
          </span>
        </Tooltip>
        {unmapped.length > 0 && (
          <Tooltip title="盲区自检：窗内存在未映射到任何脑区的事件类型。点开逐条查看——新增事件类型在此显形，不再静默消失">
            <span
              onClick={() => {
                setShowUnmapped((v) => !v);
                setSelected(null);
              }}
              style={{
                display: 'inline-flex',
                alignItems: 'center',
                gap: 5,
                fontSize: 12,
                cursor: 'pointer',
                color: showUnmapped ? '#1677ff' : 'var(--text-secondary)',
                borderBottom: showUnmapped ? '1px solid #1677ff' : '1px dashed var(--border)',
                paddingBottom: 1,
              }}
            >
              未分区 {unmapped.length} 条
            </span>
          </Tooltip>
        )}
        {dropped > 0 && (
          <Tooltip title={`事件窗容量上限（1000 条）：本会话累计 ${dropped} 条早期事件已被裁出窗外——脑图与回放只覆盖窗内。观测台诚实显形，不假装看过全部历史`}>
            <span style={{ fontSize: 12, color: STATUS_COLORS.waiting, cursor: 'help' }}>
              窗截断 · 更早 {dropped} 条不在脑内
            </span>
          </Tooltip>
        )}
        <span style={{ flex: 1 }} />
        <Tooltip title="同类失败对比：近 5 个失败会话的脑区分布 top 病灶与本会话对照（部署内直方图取数，越权会话不显形）">
          <Button size="small" onClick={runCompare} loading={comparing}>
            同类失败
          </Button>
        </Tooltip>
        <Tooltip title="导出当前脑图 SVG 快照（含病灶链红线）——复盘贴报告/归档用">
          <Button size="small" icon={<DownloadOutlined />} onClick={exportSnapshot} />
        </Tooltip>
        {!viewIdentity && (
          <Tooltip title="复位缩放平移（ctrl+滚轮缩放 · 背景拖拽平移 · 双击复位）">
            <Button size="small" icon={<RollbackOutlined />} onClick={() => setView({ x: 0, y: 0, w: 720, h: 400 })} />
          </Tooltip>
        )}
        {anomalyIdx >= 0 && (
          <Tooltip title="跳到窗内第一处异常事件（回放轴定位到根因现场）">
            <Button
              size="small"
              danger
              ghost={anomalyIdx + 1 !== cutoff}
              type={anomalyIdx + 1 !== cutoff ? 'default' : 'primary'}
              icon={<AimOutlined />}
              onClick={() => {
                setPlaying(false);
                setCutoff(anomalyIdx + 1);
              }}
            >
              第一处异常
            </Button>
          </Tooltip>
        )}
        <Tooltip title="脑区量纲：事件数=记账事实；token=归属模型（某次 LLM 调用烧的 token 按其环节触面的**事件数加权**分摊到解剖位，无触面回落语言区）——切 token 看哪个解剖面在承载消耗，基线对比仍按事件分布">
          <Segmented
            size="small"
            value={metric}
            onChange={(v) => setMetric(v as 'events' | 'tokens')}
            options={[
              { label: '事件', value: 'events' },
              { label: 'token', value: 'tokens' },
            ]}
          />
        </Tooltip>
        <Tooltip title="与本地同类会话（按意图分桶）的脑区分布均值对比；≥3 个终态样本出基线，±20% 内不打标">
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 5, fontSize: 12, color: 'var(--text-secondary)' }}>
            <Switch size="small" checked={baselineOn} onChange={setBaselineOn} />
            基线({baseline.samples}
            {baseline.mean ? '样' : `/${BASELINE_MIN}样`})
          </span>
        </Tooltip>
        <Segmented
          size="small"
          value={speedIdx}
          onChange={(v) => setSpeedIdx(v as number)}
          options={PLAY_SPEEDS.map((s, i) => ({ label: s.label, value: i }))}
        />
        <Button
          size="small"
          icon={playing ? <PauseOutlined /> : <CaretRightFilled />}
          onClick={() => {
            if (!playing && cutoff >= total) setCutoff(1); // 从头回放
            setPlaying((p) => !p);
          }}
        >
          {playing ? '暂停' : '回放'}
        </Button>
        <Button size="small" icon={<ReloadOutlined />} onClick={() => { setPlaying(false); setCutoff(total); }}>
          最新
        </Button>
      </div>

      {/* 同类失败对比面板（二百二十三）：与本会话病灶首区同区=「同病灶」红标——
          跨会话流行病学的一步，「这是第 3 次小脑超时」不再靠人脑翻会话 */}
      {compareOpen && (
        <div style={{ border: '1px solid var(--border)', borderRadius: 8, padding: '6px 10px', flex: 'none', background: 'var(--chart-bg)' }}>
          <div style={{ fontSize: 11, fontWeight: 600, color: 'var(--text-secondary)', marginBottom: 3 }}>
            近期失败会话 · 病灶 top 脑区对照{compareRows.length === 0 && '（无失败会话可比或取数失败）'}
          </div>
          {compareRows.map((r) => (
            <div key={r.sid} className="mono" style={{ fontSize: 11, color: 'var(--text-secondary)', display: 'flex', gap: 8, alignItems: 'baseline' }}>
              <span style={{ flexShrink: 0, opacity: 0.75 }}>[{r.bucket}]</span>
              <span style={{ flex: 1, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{r.title}</span>
              <span>
                {r.label} {r.share}%
              </span>
              {r.sameFocus && <span style={{ color: STATUS_COLORS.error, fontWeight: 700 }}>同病灶</span>}
            </div>
          ))}
        </div>
      )}

      <div style={{ display: 'flex', gap: 12, minHeight: 0, flex: 1 }}>
        {/* 矢状面脑图：布局常量固定，禁缩放平移 */}
        <svg
          ref={svgRef}
          viewBox={`${view.x} ${view.y} ${view.w} ${view.h}`}
          onPointerDown={onPanStart}
          onPointerMove={onPanMove}
          onPointerUp={onPanEnd}
          onPointerLeave={onPanEnd}
          onDoubleClick={() => setView({ x: 0, y: 0, w: 720, h: 400 })}
          style={{ flex: 1, minHeight: 0, background: 'var(--chart-bg)', borderRadius: 8, cursor: panRef.current ? 'grabbing' : 'default' }}
          role="img"
          aria-label="诊断大脑脑图（ctrl+滚轮缩放，背景拖拽平移，双击复位）"
        >
          {/* 脑形剪影：大脑主体+独立小脑+斜出脑干+脑沟装饰线（批次一百五十六形象化——区在脑中） */}
          <path d={BRAIN_MAIN} fill="rgba(127,127,127,0.05)" stroke="var(--border)" strokeWidth={1.6} />
          <path d={BRAIN_CEREBELLUM} fill="rgba(127,127,127,0.05)" stroke="var(--border)" strokeWidth={1.6} />
          <path d={BRAIN_STEM} fill="rgba(127,127,127,0.05)" stroke="var(--border)" strokeWidth={1.6} />
          <path d={BRAIN_GROOVES} fill="none" stroke="rgba(127,127,127,0.22)" strokeWidth={1.2} />
          <path d={BRAIN_CEREB_GROOVES} fill="none" stroke="rgba(127,127,127,0.22)" strokeWidth={1.2} />
          {/* 调度通路族谱：未点亮画极淡解剖骨架（9 区不再孤悬），点亮宽度=流量+虚线流动=信号传导 */}
          {pathways.map((pw) => (
            <PathwayLine key={pw.pathway.key} pw={pw} activities={activities} />
          ))}
          {/* 病灶链红线（批次二百二十二）：失败传导路径按窗内时序连病灶区，非病灶区压暗——
              「哪里出的事」从脑区红环升级为「怎么传到死的」 */}
          {chainActive && (
            <polyline
              points={chain!.regions
                .map((k) => activities.find((a) => a.region.key === k)?.region)
                .filter(Boolean)
                .map((r) => `${r!.x},${r!.y}`)
                .join(' ')}
              fill="none"
              stroke={STATUS_COLORS.error}
              strokeWidth={2.2}
              strokeDasharray="7 5"
              opacity={0.85}
              className="brain-flow"
            />
          )}
          {/* 当前事件涟漪：回放/拖动/实时流每帧在落点脑区扩散一圈（key=事件 id 重触发） */}
          {currentRegion && current && (
            <circle
              key={current.id}
              className="brain-ripple"
              cx={currentRegion.x}
              cy={currentRegion.y}
              r={16}
              fill="none"
              stroke={GROUP_COLORS[currentRegion.group]}
              strokeWidth={2}
            />
          )}
          {activities.map(({ region, count, magnitude, recent }) => {
            const color = GROUP_COLORS[region.group];
            const idx = REGION_DEFS.findIndex((x) => x.key === region.key);
            const mag = metric === 'tokens' ? Math.sqrt((burn[idx] ?? 0) / maxBurn) : magnitude;
            const r = 12 + 18 * mag;
            const active = count > 0;
            const hover = recent.map(eventCardText).join('\n');
            const tip = metric === 'tokens' ? `token≈${formatTokens(burn[idx] ?? 0)}（环节触面事件数加权口径）\n${hover}` : hover;
            const isSelected = selected === region.key;
            const st = states[region.key];
            const delta = baselineOn ? baselineDelta(count, total, baseline.mean, idx) : null;
            const dimmed = chainActive && !chain!.regions.includes(region.key); // 非病灶区压暗
            return (
              <g
                key={region.key}
                data-region={region.key}
                onClick={() => {
                  setSelected(isSelected ? null : region.key);
                  setShowUnmapped(false); // 选区与未分区面板互斥
                }}
                style={{ cursor: 'pointer' }}
                opacity={dimmed ? 0.32 : 1}
              >
                {/* 光晕：活跃度量级的第二表达（半径同源），不承担状态语义 */}
                {active && <circle cx={region.x} cy={region.y} r={r + 10 + 8 * magnitude} fill={color} opacity={0.1 + 0.16 * magnitude} />}
                {/* 状态外环：红=异常/琥珀=待决；窗尾仍在活动时呼吸 */}
                {st && st.status !== 'normal' && (
                  <circle
                    cx={region.x}
                    cy={region.y}
                    r={r + 5}
                    fill="none"
                    stroke={STATUS_COLORS[st.status]}
                    strokeWidth={2.4}
                    opacity={0.9}
                    className={st.breathing ? 'brain-breath' : undefined}
                  />
                )}
                <circle
                  cx={region.x}
                  cy={region.y}
                  r={r}
                  fill={active ? color : 'transparent'}
                  stroke={active ? color : 'var(--border)'}
                  strokeWidth={isSelected ? 3 : 1.6}
                  opacity={active ? 0.88 : 0.9}
                />
                <title>{`${region.label} · ${count} 条${metric === 'tokens' ? ` · ${formatTokens(burn[idx] ?? 0)} tok` : ''}${tip ? '\n' + tip : ''}`}</title>
                <text x={region.x} y={region.y + r + 14} textAnchor="middle" fontSize={11} fill="var(--text-secondary)">
                  {region.label}
                  {count > 0 ? ` · ${count}` : ''}
                </text>
                {/* 基线偏差徽标：|Δ|≥20% 才打标（±20% 内属正常抖动） */}
                {delta !== null && Math.abs(delta) >= 20 && (
                  <text x={region.x + r + 6} y={region.y - r + 6} fontSize={10} fontWeight={700} fill={delta > 0 ? STATUS_COLORS.error : '#52c41a'}>
                    {delta > 0 ? '+' : ''}
                    {delta}%
                  </text>
                )}
              </g>
            );
          })}
        </svg>

        {/* 详情卡：选中脑区全量事件 / 未分区盲区事件（二百二十）。头部控件=文本过滤
            +只看异常；异常条目红字；条目可跳回时间线 */}
        {(selectedAct || showUnmapped) && (
          <div style={{ width: 320, flex: 'none', overflowY: 'auto', border: '1px solid var(--border)', borderRadius: 8, padding: '10px 12px', background: 'var(--chart-bg)' }}>
            <div style={{ fontWeight: 600, marginBottom: 6 }}>
              {showUnmapped ? '未分区事件' : selectedAct?.region.label}
              <span style={{ color: 'var(--text-secondary)', fontWeight: 400 }}>
                {filtering ? ` · 过滤 ${panelStats.count} / 窗内 ${panelList.length} 条` : ` · 窗内 ${panelStats.count} 条`}
              </span>
              {panelStats.errors > 0 && <span style={{ color: STATUS_COLORS.error, fontWeight: 400 }}> · 错误 {panelStats.errors}</span>}
            </div>
            <StatsLine stats={panelStats} />
            {selected === 'cerebellum' && latTop.length > 0 && (
              <div style={{ fontSize: 11, color: 'var(--text-secondary)', marginBottom: 6, lineHeight: 1.7 }}>
                <div style={{ fontWeight: 600 }}>慢工具 top{latTop.length}</div>
                {latTop.map((t) => (
                  <div key={t.tool} className="mono">
                    {t.tool} · {t.totalMs >= 1000 ? `${(t.totalMs / 1000).toFixed(1)}s` : `${t.totalMs}ms`} / {t.count} 次 · max {t.maxMs}ms
                  </div>
                ))}
              </div>
            )}
            {selected === 'basal' && waits.waits.length > 0 && (
              <div style={{ fontSize: 11, color: 'var(--text-secondary)', marginBottom: 6, lineHeight: 1.7 }}>
                <div style={{ fontWeight: 600 }}>审批等待（approval_id 窗内配对）</div>
                {waits.waits.slice(0, 5).map((w, i) => (
                  <div key={`${w.requestedAt}:${i}`} className="mono">
                    {w.requestedAt.slice(11, 19)} {w.pending ? '未决' : '已裁'} · 等 {fmtDur(w.waitMs)}
                    {w.riskLevel ? ` · ${w.riskLevel}` : ''}
                  </div>
                ))}
                {waits.waits.length > 5 && <div>…共 {waits.waits.length} 单</div>}
              </div>
            )}
            <div style={{ display: 'flex', gap: 8, alignItems: 'center', marginBottom: 6 }}>
              <Input
                size="small"
                allowClear
                placeholder="过滤：类型 / 摘要"
                value={filterQ}
                onChange={(e) => setFilterQ(e.target.value)}
              />
              <Tooltip title="只看异常：error 级事件与失败环节收口（step_finished failed）">
                <span
                  onClick={() => setAnomalyOnly((v) => !v)}
                  style={{
                    fontSize: 11,
                    flexShrink: 0,
                    cursor: 'pointer',
                    whiteSpace: 'nowrap',
                    userSelect: 'none',
                    color: anomalyOnly ? STATUS_COLORS.error : 'var(--text-secondary)',
                    fontWeight: anomalyOnly ? 600 : 400,
                  }}
                >
                  {anomalyOnly ? '◉' : '○'} 只看异常
                </span>
              </Tooltip>
            </div>
            {panelGroups.length === 0 ? (
              <Empty
                description={filtering ? '无匹配条目——放宽过滤或关闭只看异常' : showUnmapped ? '截断点前无未分区事件' : '截断点前该脑区无事件'}
                image={Empty.PRESENTED_IMAGE_SIMPLE}
              />
            ) : (
              panelGroups.map(({ type, items }, gi) => {
                const openKey = `${showUnmapped ? '__unmapped__' : selectedAct?.region.key}:${type}`;
                const open = groupOpen[openKey] ?? gi === 0; // 缺省展开最忙的一组
                const full = groupFull[openKey] ?? false;
                const shown = full ? items : items.slice(0, GROUP_PAGE);
                return (
                  <div key={type} style={{ marginBottom: 6 }}>
                    <div
                      onClick={() => setGroupOpen((m) => ({ ...m, [openKey]: !open }))}
                      style={{ fontSize: 11, fontWeight: 600, color: 'var(--text-secondary)', cursor: 'pointer', padding: '3px 0', userSelect: 'none' }}
                    >
                      {open ? '▾' : '▸'} {type} × {items.length}
                    </div>
                    {open &&
                      shown.map((ev) => (
                        <Tooltip key={ev.id} title={onJump ? '点击跳回时间线对应位置' : eventCardText(ev)}>
                          <div
                            className="brain-item"
                            onClick={onJump ? () => onJump(ev) : undefined}
                            style={{
                              fontSize: 12,
                              padding: '4px 2px',
                              borderBottom: '1px solid var(--border)',
                              wordBreak: 'break-all',
                              color: eventIsAnomaly(ev) ? STATUS_COLORS.error : 'var(--text-secondary)',
                              display: 'flex',
                              gap: 4,
                              alignItems: 'baseline',
                            }}
                          >
                            <span style={{ flex: 1 }}>{eventCardText(ev)}</span>
                            {onJump && <ExportOutlined style={{ fontSize: 10, opacity: 0.6, flexShrink: 0 }} />}
                          </div>
                        </Tooltip>
                      ))}
                    {open && !full && items.length > shown.length && (
                      <div
                        onClick={() => setGroupFull((m) => ({ ...m, [openKey]: true }))}
                        className="brain-item"
                        style={{ fontSize: 11, color: '#1677ff', padding: '3px 0' }}
                      >
                        展开余 {items.length - shown.length} 条…
                      </div>
                    )}
                  </div>
                );
              })
            )}
          </div>
        )}
      </div>

      {/* 环节章回条（批次二百二十二）：回放从「第 837 条事件」变成「第 3 环在思考」——
          点击跳章，当前章高亮；≥2 章才显形（单环节会话没有章节语义） */}
      {segments.length >= 2 && (
        <div style={{ display: 'flex', gap: 4, flexWrap: 'wrap', flex: 'none' }}>
          {segments.length > 16 && (
            <span className="mono" style={{ fontSize: 11, color: 'var(--text-secondary)', padding: '1px 4px', alignSelf: 'center' }}>
              共 {segments.length} 章，显示前 15：
            </span>
          )}
          {segments.slice(0, 16).map((seg, i) => {
            const current = cutoff - 1 >= seg.startIndex && cutoff - 1 <= seg.endIndex;
            const color =
              seg.status === 'failed'
                ? STATUS_COLORS.error
                : seg.status === 'running' || seg.status === 'waiting_approval'
                  ? '#1677ff'
                  : seg.status === 'succeeded'
                    ? '#52c41a'
                    : 'var(--text-secondary)';
            return (
              <Tooltip key={`${seg.stepId}:${i}`} title={`环节 ${seg.stepId} · ${seg.slug}${seg.status ? ` · ${seg.status}` : ''}——点击回放轴跳到本章开头`}>
                <span
                  onClick={() => {
                    setPlaying(false);
                    setCutoff(seg.startIndex + 1);
                  }}
                  style={{
                    fontSize: 11,
                    padding: '1px 7px',
                    borderRadius: 9,
                    cursor: 'pointer',
                    userSelect: 'none',
                    whiteSpace: 'nowrap',
                    color: current ? '#fff' : color,
                    background: current ? color : 'transparent',
                    border: `1px solid ${color}`,
                  }}
                  className="mono"
                >
                  {i + 1}·{seg.slug.split('/').pop()}
                </span>
              </Tooltip>
            );
          })}
        </div>
      )}

      {/* 回放 scrubber：evolve 没有的杀器——历史会话按事件轴逐帧回放 */}
      <div style={{ display: 'flex', alignItems: 'center', gap: 10, flex: 'none' }}>
        <Slider
          style={{ flex: 1 }}
          min={1}
          max={total}
          value={cutoff}
          onChange={(v) => { setPlaying(false); setCutoff(v); }}
          tooltip={{
            formatter: (v) => {
              // 拖动预览：落点事件摘要直接进 tooltip（二百二十），不用松手才知道拖到哪
              const ev = typeof v === 'number' ? events[v - 1] : undefined;
              return ev ? `事件 ${v}/${total} · ${eventCardText(ev).slice(0, 48)}` : `事件 ${v}/${total}`;
            },
          }}
        />
        <span className="mono" style={{ fontSize: 11, color: 'var(--text-secondary)', flexShrink: 0 }}>
          {cutoff}/{total}
        </span>
      </div>
      {/* 当前事件读出条：拖动/回放时知道每一帧是什么（时间·类型·摘要） */}
      <div style={{ display: 'flex', alignItems: 'center', gap: 6, flex: 'none', minHeight: 18 }}>
        {currentRegion && (
          <span style={{ width: 8, height: 8, borderRadius: '50%', background: GROUP_COLORS[currentRegion.group], flexShrink: 0 }} />
        )}
        <span className="mono" style={{ fontSize: 12, color: 'var(--text-secondary)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', flex: 1 }}>
          {current ? eventCardText(current) : '—'}
        </span>
        {waits.pendingCount > 0 && (
          <Tooltip title={`审批提请未决 ${waits.pendingCount} 单，最长已等待 ${fmtDur(waits.pendingMaxMs)}（approval_id 窗内配对；运行中实时计）——批 214「十九分钟无人批」这类卡死在这里直接变数字`}>
            <span style={{ fontSize: 11, color: STATUS_COLORS.waiting, whiteSpace: 'nowrap', flexShrink: 0, cursor: 'help' }}>
              ◌ 审批未决 {waits.pendingCount} · 最长 {fmtDur(waits.pendingMaxMs)}
            </span>
          </Tooltip>
        )}
      </div>
      {/* 病灶链话术（批次二百二十二模板 + 二百二十四 AI 解读翻案项）：模板一行保底，
          AI 解读按钮按需产 2~3 句白话归因（服务端提取链节+LLM 润色，终态缓存） */}
      {chain && (
        <div style={{ flex: 'none' }}>
          <Tooltip title="病灶链：窗内 error 级事件与环节失败按时序串成传导路径（脑图红线）——点「第一处异常」直达根因现场；AI 解读=服务端提取链节、LLM 润色成白话归因（不编造链外事实）">
            <div style={{ fontSize: 12, color: STATUS_COLORS.error, cursor: 'help', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', display: 'flex', alignItems: 'baseline', gap: 8 }}>
              <span style={{ overflow: 'hidden', textOverflow: 'ellipsis' }}>病灶链 {chain.narrative}</span>
              <Button
                size="small"
                icon={<ThunderboltOutlined />}
                loading={narrLoading}
                onClick={loadNarrative}
                style={{ flexShrink: 0 }}
              >
                AI 解读
              </Button>
            </div>
          </Tooltip>
          {(narrText || narrErr) && (
            <div style={{ fontSize: 12, color: narrErr ? STATUS_COLORS.waiting : 'var(--text-secondary)', marginTop: 3, lineHeight: 1.6, whiteSpace: 'pre-wrap' }}>
              {narrText || narrErr}
            </div>
          )}
        </div>
      )}
      {/* 代谢行（批次二百二十二）：谁在烧 token——llm_usage 按 agent 聚合 top3 */}
      {metab.length > 0 && (
        <div className="mono" style={{ fontSize: 11, color: 'var(--text-secondary)', flex: 'none', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
          代谢 {formatTokens(metabTotal)} tok · {metab.map((r) => `${r.agent.split('/').pop()} ${formatTokens(r.prompt + r.completion)}×${r.calls}`).join(' · ')}
        </div>
      )}
      <div style={{ fontSize: 11, color: 'var(--text-secondary)', flex: 'none', opacity: 0.7 }}>
        ←/→ 逐帧 · 空格 播放/暂停 · ctrl+滚轮缩放 · 背景拖拽平移 · 双击复位 · 点脑区看全量 · 只看异常/过滤定位 · 病灶区红线相连
      </div>
    </div>
  );
}

// ── 渲染辅助（保持组件体清爽；纯展示判断不放 utils/brain.ts）───────────────────
// PathwayLine 通路连线：几何由两端脑区解剖位决定；未点亮=极淡骨架，点亮宽度随流量。
function PathwayLine({ pw, activities }: { pw: PathwayState; activities: RegionActivity[] }) {
  const from = activities.find((a) => a.region.key === pw.pathway.from)?.region;
  const to = activities.find((a) => a.region.key === pw.pathway.to)?.region;
  if (!from || !to) return null;
  const lit = pw.count > 0;
  const color = GROUP_COLORS[to.group];
  return (
    <line
      x1={from.x}
      y1={from.y}
      x2={to.x}
      y2={to.y}
      stroke={color}
      strokeWidth={lit ? 1.4 + 2.6 * pw.intensity : 1}
      strokeDasharray="6 4"
      opacity={lit ? 0.18 + 0.42 * pw.intensity : 0.07}
      className={lit ? 'brain-flow' : undefined}
    >
      <title>{`${pw.pathway.label} · ${pw.count} 条`}</title>
    </line>
  );
}

// fmtDur 等待时长人话（60000→「1min0s」，59000→「59s」）。
function fmtDur(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s >= 60) return `${Math.floor(s / 60)}min${s % 60}s`;
  return `${s}s`;
}

// StatsLine 聚合指标条：类型分布 top + 时间跨度 + 工具时延（小脑）
function StatsLine({ stats }: { stats: RegionStats }) {  const span =
    stats.firstAt && stats.lastAt
      ? `${stats.firstAt.slice(11, 19)} → ${stats.lastAt.slice(11, 19)}`
      : null;
  const latency =
    stats.latencySum !== undefined && stats.latencyCount
      ? stats.latencySum >= 1000
        ? `${(stats.latencySum / 1000).toFixed(1)}s / ${stats.latencyCount} 次`
        : `${stats.latencySum}ms / ${stats.latencyCount} 次`
      : null;
  return (
    <div style={{ fontSize: 11, color: 'var(--text-secondary)', marginBottom: 8, lineHeight: 1.7 }}>
      {stats.byType.length > 0 && (
        <div>
          {stats.byType.slice(0, 4).map((t) => `${t.type}×${t.count}`).join(' · ')}
          {stats.byType.length > 4 ? ' …' : ''}
        </div>
      )}
      {span && <div>跨度 {span}</div>}
      {latency && <div>工具时延 {latency}</div>}
    </div>
  );
}
