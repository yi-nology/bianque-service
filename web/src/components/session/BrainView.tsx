// 「诊断大脑」会话级观测台（批次一百三十五，参考用户 evolve 观测台）：
// 矢状面 SVG 脑图 9 脑区，纯前端从会话事件窗派生活跃度（颜色=解剖分组身份、半径+光晕
// =活跃度量级，刻意不画状态色）；丘脑投射线=意图路由通路点亮；回放 scrubber 是对
// evolve 的增强（历史会话时间轴回放）。禁加缩放平移（滚轮抢页面滚动）。数据源=
// useSessionStore 事件窗（回放自水合，打开历史会话同样可看）。
import { useEffect, useMemo, useState } from 'react';
import { Button, Empty, Slider, Tooltip } from 'antd';
import { CaretRightFilled, PauseOutlined, ReloadOutlined } from '@ant-design/icons';
import { useSessionStore } from '../../store/sessionStore';
import { eventCardText, GROUP_COLORS, projectionActive, regionActivities } from '../../utils/brain';

const PLAY_STEP_MS = 350;

export function BrainView() {
  const events = useSessionStore((s) => s.events);
  const total = events.length;
  const [cutoff, setCutoff] = useState(total);
  const [playing, setPlaying] = useState(false);
  const [selected, setSelected] = useState<string | null>(null);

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
    }, PLAY_STEP_MS);
    return () => clearInterval(t);
  }, [playing, total]);

  const activities = useMemo(() => regionActivities(events, cutoff), [events, cutoff]);
  const projection = useMemo(() => projectionActive(events, cutoff), [events, cutoff]);
  const selectedAct = activities.find((a) => a.region.key === selected) ?? null;

  if (total === 0) {
    return <Empty description="暂无事件——会话跑起来脑区才会亮" style={{ padding: 48 }} />;
  }

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 8, height: '100%' }}>
      {/* 图例：颜色=解剖分组（身份）——本图唯一色彩语义，活跃度只用半径+光晕表达 */}
      <div style={{ display: 'flex', gap: 14, alignItems: 'center', flexWrap: 'wrap', flex: 'none' }}>
        {Object.entries(GROUP_COLORS).map(([g, c]) => (
          <span key={g} style={{ display: 'inline-flex', alignItems: 'center', gap: 5, fontSize: 12, color: 'var(--text-secondary)' }}>
            <span style={{ width: 9, height: 9, borderRadius: '50%', background: c, display: 'inline-block' }} />
            {g}
          </span>
        ))}
        <span style={{ flex: 1 }} />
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
          {/* 丘脑投射线：意图路由通路（丘脑→前额叶调度） */}
          {projection && (
            <line x1={360} y1={200} x2={150} y2={80} stroke="#722ed1" strokeWidth={2} strokeDasharray="6 4" opacity={0.6} />
          )}
          {activities.map(({ region, count, magnitude, recent }) => {
            const color = GROUP_COLORS[region.group];
            const r = 12 + 18 * magnitude;
            const active = count > 0;
            const hover = recent.map(eventCardText).join('\n');
            const isSelected = selected === region.key;
            return (
              <g
                key={region.key}
                onClick={() => setSelected(isSelected ? null : region.key)}
                style={{ cursor: 'pointer' }}
              >
                {active && count > 5 && ( /* +N 徽标：事件量大时头部计数，详情点区看全量 */
                  <text x={region.x + r + 4} y={region.y - r + 2} fontSize={11} fill={color} fontWeight={700}>
                    +{count}
                  </text>
                )}
                {/* 光晕：活跃度量级的第二表达（半径同源），不承担状态语义 */}
                {active && <circle cx={region.x} cy={region.y} r={r + 10 + 8 * magnitude} fill={color} opacity={0.1 + 0.16 * magnitude} />}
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
                </text>
              </g>
            );
          })}
        </svg>

        {/* 选中脑区详情卡：窗内最近事件逐条 */}
        {selectedAct && (
          <div style={{ width: 300, flex: 'none', overflowY: 'auto', border: '1px solid var(--border)', borderRadius: 8, padding: '10px 12px', background: 'var(--chart-bg)' }}>
            <div style={{ fontWeight: 600, marginBottom: 8 }}>
              {selectedAct.region.label}
              <span style={{ color: 'var(--text-secondary)', fontWeight: 400 }}> · 窗内 {selectedAct.count} 条</span>
            </div>
            {selectedAct.recent.length === 0 ? (
              <Empty description="截断点前该脑区无事件" image={Empty.PRESENTED_IMAGE_SIMPLE} />
            ) : (
              selectedAct.recent.map((ev, i) => (
                <Tooltip key={ev.id} title={eventCardText(ev)}>
                  <div style={{ fontSize: 12, padding: '5px 0', borderBottom: '1px solid var(--border)', wordBreak: 'break-all', color: 'var(--text-secondary)' }}>
                    {eventCardText(ev)}
                  </div>
                </Tooltip>
              ))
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
    </div>
  );
}
