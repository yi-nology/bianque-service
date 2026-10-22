// 上下文构成条（批次八十一，对标 Octop ContextWindowRing）：从会话事件窗取最新
// context_composition，按段渲染堆叠条 + Popover 明细（段名/字符数/占比）。会话级
// 展示「上下文被什么吃了」——最后一次环节装配的画像；无事件（旧会话/未跑环节）不渲染。
import { Popover, Space, Tooltip } from 'antd';
import { useSessionStore } from '../../store/sessionStore';
import type { WireEvent } from '../../types/domain';

// 段位与配色（顺序即堆叠序；键与 runner assembleSegs 单源对齐——批次二百七十九：
// dispatch_roster 新段紧随专家提示，memory 移位到 env_notes 之后=动态段后置保前缀缓存；
// 批次二百九十六契约测试钉双向：后端 14 段名全量收录〔此前 custom_instruction/
// skills_pinned/artifacts 三段静默丢渲染=温水漂移实锤〕，前端臆造段=死配置）。
const SEGMENTS: { key: string; label: string; color: string }[] = [
  { key: 'soul', label: '平台灵魂', color: '#8c8c8c' },
  { key: 'prompt', label: '专家提示', color: 'var(--fn-color-brand)' },
  { key: 'dispatch_roster', label: '可派名册', color: '#2f54eb' },
  { key: 'custom_instruction', label: '会话设定', color: '#d4380d' },
  { key: 'defense', label: '注入防线', color: '#fa541c' },
  { key: 'skills', label: '技能正文', color: '#52c41a' },
  { key: 'skills_list', label: '技能清单', color: '#95de64' },
  { key: 'skills_pinned', label: '钉选技能', color: '#7cb305' },
  { key: 'env_notes', label: '环境速查', color: '#13c2c2' },
  { key: 'memory', label: '患者档案', color: '#eb2f96' },
  { key: 'todo', label: '任务清单', color: '#faad14' },
  { key: 'tools', label: '工具定义', color: '#722ed1' },
  { key: 'query', label: '本轮指令', color: '#f759ab' },
  { key: 'artifacts', label: '上游产物', color: '#08979c' },
];

interface CompositionSegs {
  segs?: Record<string, unknown>;
}

// 请求压力读数（批次二百八十七后端字段，dsh token-meter 对标；批次二百九十一透出）：
// usage 锚定与启发式双基线取大的估算值 + 窗口占比。旧事件/压力面关闭时无字段=null，
// 构成条退回存量形态（零漂移）。
export interface PressureReading {
  tokens: number;
  window: number;
  pct: number;
  baseline: string; // usage=provider 真值锚定主导 | estimated=启发式主导
}

interface CompositionPayload extends CompositionSegs {
  pressure_tokens?: unknown;
  window_tokens?: unknown;
  window_pct?: unknown;
  pressure_baseline?: unknown;
}

// readingOf 单个 context_composition 载荷 → 读数（segs 必选，pressure 可选；导出供单测）。
export function readingOf(payload: unknown): { segs: Record<string, number>; pressure: PressureReading | null } | null {
  const p = payload as CompositionPayload | undefined;
  const segs = p?.segs;
  if (!segs || typeof segs !== 'object') return null;
  const out: Record<string, number> = {};
  for (const [k, v] of Object.entries(segs)) {
    if (typeof v === 'number' && Number.isFinite(v) && v >= 0) out[k] = Math.floor(v);
  }
  let pressure: PressureReading | null = null;
  const pt = p?.pressure_tokens;
  const wt = p?.window_tokens;
  const pc = p?.window_pct;
  if (typeof pt === 'number' && typeof wt === 'number' && wt > 0 && typeof pc === 'number') {
    pressure = {
      tokens: pt,
      window: wt,
      pct: pc,
      baseline: typeof p?.pressure_baseline === 'string' ? p.pressure_baseline : 'estimated',
    };
  }
  return { segs: out, pressure };
}

// latestComposition 最新构成事件（倒扫事件窗；无则 null）。
function latestComposition(events: WireEvent[]): { segs: Record<string, number>; pressure: PressureReading | null } | null {
  for (let i = events.length - 1; i >= 0; i--) {
    const ev = events[i];
    if (ev.type !== 'context_composition') continue;
    return readingOf(ev.payload);
  }
  return null;
}

// useContextReading：会话最新一次上下文构成读数（段位 + 窗口压力）。
// 导出供 ContextWindowRing 复用——两个面（头部堆叠条 / 输入条环形）**同一份读数**，
// 禁止各自扫事件（两处扫 = 两个真相源 = 会漂移）。
export function useContextReading(): { segs: Record<string, number>; pressure: PressureReading | null } | null {
  const events = useSessionStore((s) => s.events);
  return latestComposition(events);
}

// pressureTone 窗口占比三档色：≥85%（后端高水位同源）红、≥70% 橙、其余次级文本色。
function pressureTone(pct: number): string {
  if (pct >= 0.85) return '#ff4d4f';
  if (pct >= 0.7) return '#faad14';
  return 'var(--text-secondary)';
}

// 上下文构成明细面板（头部堆叠条与输入条环形**共用同一份面板**——同源渲染，避免两处
// 措辞漂移）。宽度 280px（octop .contextUsagePanel）。
export function ContextUsagePanel(props: {
  segs: Record<string, number>;
  pressure: PressureReading | null;
}) {
  const { segs, pressure } = props;
  const rows = SEGMENTS.filter((m) => (segs[m.key] ?? 0) > 0);
  const total = rows.reduce((acc, m) => acc + segs[m.key], 0);
  return (
    <div className="context-usage-panel">
      <div className="context-usage-title">上下文构成</div>
      <div className="context-usage-hint">最近一次环节装配的画像——上下文被什么吃了</div>
      {rows.map((m) => {
        const v = segs[m.key];
        const pct = ((v / total) * 100).toFixed(1);
        return (
          <div key={m.key} className="context-usage-row">
            <span className="context-usage-swatch" style={{ background: m.color }} />
            <span className="context-usage-label">{m.label}</span>
            <span className="context-usage-value">
              {v.toLocaleString()} 字 · {pct}%
            </span>
          </div>
        );
      })}
      {total > 0 && (
        <div className="context-usage-total">合计约 {total.toLocaleString()} 字符</div>
      )}
      {pressure && (
        <div className="context-usage-pressure">
          <span>
            请求压力 ≈{pressure.tokens.toLocaleString()} tokens / 窗口 {pressure.window.toLocaleString()}
          </span>
          <span style={{ color: pressureTone(pressure.pct), marginLeft: 8 }}>
            （{(pressure.pct * 100).toFixed(0)}%{pressure.pct >= 0.85 ? ' · 高水位' : ''}）
          </span>
          <div className="context-usage-baseline">
            基线：{pressure.baseline === 'usage' ? 'provider 真值锚定（上次调用实际用量）' : '启发式估算（装配段字符折算）'}
          </div>
        </div>
      )}
    </div>
  );
}

export function ContextCompositionBar() {
  const reading = useContextReading();
  if (!reading) return null;
  const { segs, pressure } = reading;
  const rows = SEGMENTS.filter((m) => (segs[m.key] ?? 0) > 0);
  const total = rows.reduce((acc, m) => acc + segs[m.key], 0);
  if (total <= 0 || rows.length === 0) return null;

  return (
    <Popover content={<ContextUsagePanel segs={segs} pressure={pressure} />} title="上下文构成" trigger="click" placement="bottomLeft">
      <Space size={4} style={{ cursor: 'pointer', borderRadius: 4 }}>
        <Space size={0} style={{ borderRadius: 4, overflow: 'hidden', border: '1px solid #e5e5e5' }}>
          {rows.map((m) => (
            <Tooltip key={m.key} title={`${m.label} ${segs[m.key].toLocaleString()} 字`}>
              <span style={{ display: 'inline-block', height: 10, width: Math.max(4, Math.round((segs[m.key] / total) * 160)) , background: m.color }} />
            </Tooltip>
          ))}
        </Space>
        {pressure && (
          // 窗口占比芯片（点击同开 Popover）：压力有分母后「上下文还剩多少」一眼可读。
          <span style={{ fontSize: 11, lineHeight: '16px', color: pressureTone(pressure.pct), whiteSpace: 'nowrap' }}>
            窗口 {(pressure.pct * 100).toFixed(0)}%
          </span>
        )}
      </Space>
    </Popover>
  );
}
