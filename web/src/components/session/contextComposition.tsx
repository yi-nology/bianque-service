// 上下文构成**共享读数与明细面板**（批次八十一起；批次四百七十一收窄）。
//
// 职责：从会话事件窗取最新 context_composition，产出「上下文被什么吃了」的读数
// （段位构成 + 窗口压力），并渲染共用明细面板。
//
// ⚠️ **批次四百七十一：会话头的「上下文构成条」已移除**（本模块不再导出条组件）。
//    删除理由（实弹核对，非推测）：
//      ① 头部条与**输入台右端的窗口环**构成纯重复——环的 Popover 弹的就是本模块的
//         ContextUsagePanel（**逐字相同**），且信息是头部条的**严格超集**
//         （段位构成 + 每段字数 + 占比 + 窗口压力 + 基线说明）；
//      ② 头部条旁的「窗口 N%」文字与环心的数字**是同一个值**（实弹都是 4%）。
//    ⇒ 两处显示同一个数字、点开是同一块面板 ⇒ 头部那份纯冗余，且它占会话头次行
//      209px，把 case_id / token 等元信息往右挤。
//    ⇒ 保留输入台右端的环（语境更对：那是用户「下一步要发消息」的位置）。
//
// ⚠️ **读数与面板组件保留**（环仍依赖）：禁止让环另起一份扫事件的实现
//    （两处扫 = 两个真相源 = 会漂移）。
// 注：antd 组件导入随「头部条」移除一并清掉——本模块只留纯读数与面板（无 antd 组件依赖）。
import { useSessionStore } from '../../store/sessionStore';
import type { WireEvent } from '../../types/domain';

// 段位与配色（顺序即堆叠序；键与 runner assembleSegs 单源对齐——批次二百七十九：
// dispatch_roster 新段紧随专家提示，memory 移位到 env_notes 之后=动态段后置保前缀缓存；
// 批次五百四十七新增 policy 段（权限与审批政策陈述给模型）；批次二百九十六契约测试钉双向：
// 后端 15 段名全量收录〔此前 custom_instruction/
// skills_pinned/artifacts 三段静默丢渲染=温水漂移实锤〕，前端臆造段=死配置）。
//
// ⚠️ 配色走 CSS 变量（批次四百七十）：此前是**硬编码的 antd 亮色 hex**，在暗色界面
// 上呈块块高饱和色带（实弹：会话头右侧的构成条像乱码色带）⇒ 色值下沉到变量层
// （--ctx-c0..c13，明暗各一套），与 --chart-c* 同一纪律：色值单源在样式层。
const SEGMENTS: { key: string; label: string; color: string }[] = [
  { key: 'soul', label: '平台灵魂', color: 'var(--ctx-c0)' },
  { key: 'prompt', label: '专家提示', color: 'var(--ctx-c1)' },
  { key: 'dispatch_roster', label: '可派名册', color: 'var(--ctx-c2)' },
  { key: 'policy', label: '权限政策', color: 'var(--ctx-c14)' },
  { key: 'custom_instruction', label: '会话设定', color: 'var(--ctx-c3)' },
  { key: 'defense', label: '注入防线', color: 'var(--ctx-c4)' },
  { key: 'skills', label: '技能正文', color: 'var(--ctx-c5)' },
  { key: 'skills_list', label: '技能清单', color: 'var(--ctx-c6)' },
  { key: 'skills_pinned', label: '钉选技能', color: 'var(--ctx-c7)' },
  { key: 'env_notes', label: '环境速查', color: 'var(--ctx-c8)' },
  { key: 'memory', label: '患者档案', color: 'var(--ctx-c9)' },
  { key: 'todo', label: '任务清单', color: 'var(--ctx-c10)' },
  { key: 'tools', label: '工具定义', color: 'var(--ctx-c11)' },
  { key: 'query', label: '本轮指令', color: 'var(--ctx-c12)' },
  { key: 'artifacts', label: '上游产物', color: 'var(--ctx-c13)' },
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

// 上下文构成明细面板（输入台窗口环**唯一**的面板——同源渲染，避免两处措辞漂移）。
// 宽度 280px（octop .contextUsagePanel）。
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
