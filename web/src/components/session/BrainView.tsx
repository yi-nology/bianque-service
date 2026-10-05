// 「诊断大脑」会话级观测台（批次一百三十五一期；一百五十二二期细化，参考用户 evolve
// 观测台）：矢状面 SVG 脑图 9 脑区，纯前端从会话事件窗派生活跃度（填充色=解剖分组
// 身份、半径+光晕=活跃度量级）；二期新增=状态外环（红=异常/琥珀=待决，失败会话
// 一眼可辨）+调度通路族谱（宽度=流量）+脑区全量事件卡（点击跳回时间线）+聚合指标
// 条+scrubber 当前事件读出条+回放速度档与键盘逐帧+同类会话基线对比（本地样本）。
// 禁加缩放平移（滚轮抢页面滚动）。数据源=useSessionStore 事件窗（回放自水合，打开
// 历史会话同样可看）。
import { useEffect, useMemo, useState } from 'react';
import { Button, Empty, Segmented, Slider, Switch, Tooltip } from 'antd';
import { CaretRightFilled, ExportOutlined, PauseOutlined, ReloadOutlined } from '@ant-design/icons';
import { useSessionStore } from '../../store/sessionStore';
import {
  baselineDelta,
  baselineMeanFor,
  eventCardText,
  GROUP_COLORS,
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
  STATUS_COLORS,
} from '../../utils/brain';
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
  const total = events.length;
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

  // ←/→ 键盘逐帧（焦点在滑杆/输入框内时不劫持——slider 自身吃方向键）
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return;
      const t = e.target as HTMLElement | null;
      if (t && (t.closest('.ant-slider') || t.closest('input,textarea,[contenteditable="true"]'))) return;
      e.preventDefault();
      setPlaying(false);
      setCutoff((c) => Math.max(1, Math.min(total, c + (e.key === 'ArrowRight' ? 1 : -1))));
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [total]);

  // 基线样本：终态会话整体分布按意图 target 分桶 upsert（本机 localStorage，≥3 出均值）。
  // recordSample 按会话 id 去重，重开抽屉/事件重放不重复累积。
  const baselineLabel = useMemo(() => {
    const route = events.find((e) => e.type === 'intent_routed');
    const t = route?.payload?.target;
    return typeof t === 'string' && t ? t : 'general';
  }, [events]);
  const sid = session?.session_id ?? 'unknown';
  const terminal = !!session && ['succeeded', 'failed', 'cancelled'].includes(session.status);
  useEffect(() => {
    if (!terminal || total === 0) return;
    setBaseline(recordSample(baselineLabel, sid, regionDistribution(events)));
  }, [terminal, total, baselineLabel, sid, events]);
  // 已有历史样本直接带出（本会话首次打开也能对比到往期）
  useEffect(() => {
    setBaseline(baselineMeanFor(baselineLabel));
  }, [baselineLabel]);

  const activities = useMemo(() => regionActivities(events, cutoff), [events, cutoff]);
  const pathways = useMemo(() => pathwayStates(events, cutoff), [events, cutoff]);
  const states = useMemo(() => regionStates(events, cutoff), [events, cutoff]);
  const selectedAct = activities.find((a) => a.region.key === selected) ?? null;

  // 选中区全量列表+聚合指标（详情卡「看全量」的兑现：一期只有 recent 5 条）
  const selList = useMemo(() => (selected ? regionEvents(events, cutoff, selected) : []), [events, cutoff, selected]);
  const selStats = useMemo(() => (selected ? regionStats(selList) : null), [selected, selList]);
  const selGroups = useMemo(() => {
    if (!selected) return [];
    const order = selStats?.byType.map((t) => t.type) ?? [];
    const byType = new Map<string, WireEvent[]>();
    for (const ev of selList) {
      const arr = byType.get(ev.type) ?? [];
      arr.push(ev);
      byType.set(ev.type, arr);
    }
    return order.map((type) => ({ type, items: byType.get(type) ?? [] }));
  }, [selected, selList, selStats]);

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
        <span style={{ flex: 1 }} />
        <Tooltip title="与本地同类会话（按意图分桶）的脑区分布均值对比；≥3 个终态样本出基线，±20% 内不打标">
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 5, fontSize: 12, color: 'var(--text-secondary)' }}>
            <Switch size="small" checked={baselineOn} onChange={setBaselineOn} />
            基线({baseline.samples}样)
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

      <div style={{ display: 'flex', gap: 12, minHeight: 0, flex: 1 }}>
        {/* 矢状面脑图：布局常量固定，禁缩放平移 */}
        <svg viewBox="0 0 720 400" style={{ flex: 1, minHeight: 0, background: 'var(--chart-bg)', borderRadius: 8 }} role="img" aria-label="诊断大脑脑图">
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
            const r = 12 + 18 * magnitude;
            const active = count > 0;
            const hover = recent.map(eventCardText).join('\n');
            const isSelected = selected === region.key;
            const st = states[region.key];
            const idx = REGION_DEFS.findIndex((x) => x.key === region.key);
            const delta = baselineOn ? baselineDelta(count, total, baseline.mean, idx) : null;
            return (
              <g
                key={region.key}
                onClick={() => setSelected(isSelected ? null : region.key)}
                style={{ cursor: 'pointer' }}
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
                <title>{`${region.label} · ${count} 条${hover ? '\n' + hover : ''}`}</title>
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

        {/* 选中脑区详情卡：聚合指标条+全量事件（按类型分组，条目可跳回时间线） */}
        {selectedAct && selStats && (
          <div style={{ width: 320, flex: 'none', overflowY: 'auto', border: '1px solid var(--border)', borderRadius: 8, padding: '10px 12px', background: 'var(--chart-bg)' }}>
            <div style={{ fontWeight: 600, marginBottom: 6 }}>
              {selectedAct.region.label}
              <span style={{ color: 'var(--text-secondary)', fontWeight: 400 }}> · 窗内 {selStats.count} 条</span>
              {selStats.errors > 0 && <span style={{ color: STATUS_COLORS.error, fontWeight: 400 }}> · 错误 {selStats.errors}</span>}
            </div>
            <StatsLine stats={selStats} />
            {selGroups.length === 0 ? (
              <Empty description="截断点前该脑区无事件" image={Empty.PRESENTED_IMAGE_SIMPLE} />
            ) : (
              selGroups.map(({ type, items }, gi) => {
                const openKey = `${selectedAct.region.key}:${type}`;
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
                            style={{ fontSize: 12, padding: '4px 2px', borderBottom: '1px solid var(--border)', wordBreak: 'break-all', color: 'var(--text-secondary)', display: 'flex', gap: 4, alignItems: 'baseline' }}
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

      {/* 回放 scrubber：evolve 没有的杀器——历史会话按事件轴逐帧回放 */}
      <div style={{ display: 'flex', alignItems: 'center', gap: 10, flex: 'none' }}>
        <Slider
          style={{ flex: 1 }}
          min={1}
          max={total}
          value={cutoff}
          onChange={(v) => { setPlaying(false); setCutoff(v); }}
          tooltip={{ formatter: (v) => `事件 ${v}/${total}` }}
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
        <span className="mono" style={{ fontSize: 12, color: 'var(--text-secondary)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>
          {current ? eventCardText(current) : '—'}
        </span>
      </div>
      <div style={{ fontSize: 11, color: 'var(--text-secondary)', flex: 'none', opacity: 0.7 }}>
        ←/→ 逐帧 · 点脑区看全量 · 点条目跳回时间线 · 涟漪=当前事件落点 · 虚线流动=通路信号传导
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

// StatsLine 聚合指标条：类型分布 top + 时间跨度 + 工具时延（小脑）
function StatsLine({ stats }: { stats: RegionStats }) {
  const span =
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
