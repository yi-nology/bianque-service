// 上下文构成条（批次八十一，对标 Octop ContextWindowRing）：从会话事件窗取最新
// context_composition，按段渲染堆叠条 + Popover 明细（段名/字符数/占比）。会话级
// 展示「上下文被什么吃了」——最后一次环节装配的画像；无事件（旧会话/未跑环节）不渲染。
import { Popover, Space, Tooltip } from 'antd';
import { useSessionStore } from '../../store/sessionStore';
import type { WireEvent } from '../../types/domain';

// 段位与配色（顺序即堆叠序；键与 runner assembleSegs 单源对齐——批次二百七十九：
// dispatch_roster 新段紧随专家提示，memory 移位到 env_notes 之后=动态段后置保前缀缓存）。
const SEGMENTS: { key: string; label: string; color: string }[] = [
  { key: 'soul', label: '平台灵魂', color: '#8c8c8c' },
  { key: 'prompt', label: '专家提示', color: '#1677ff' },
  { key: 'dispatch_roster', label: '可派名册', color: '#2f54eb' },
  { key: 'defense', label: '注入防线', color: '#fa541c' },
  { key: 'skills', label: '技能正文', color: '#52c41a' },
  { key: 'skills_list', label: '技能清单', color: '#95de64' },
  { key: 'env_notes', label: '环境速查', color: '#13c2c2' },
  { key: 'memory', label: '患者档案', color: '#eb2f96' },
  { key: 'todo', label: '任务清单', color: '#faad14' },
  { key: 'tools', label: '工具定义', color: '#722ed1' },
  { key: 'query', label: '本轮指令', color: '#f759ab' },
];

interface CompositionSegs {
  segs?: Record<string, unknown>;
}

// latestComposition 最新构成事件（倒扫事件窗；无则 null）。
function latestComposition(events: WireEvent[]): Record<string, number> | null {
  for (let i = events.length - 1; i >= 0; i--) {
    const ev = events[i];
    if (ev.type !== 'context_composition') continue;
    const segs = (ev.payload as CompositionSegs | undefined)?.segs;
    if (segs && typeof segs === 'object') {
      const out: Record<string, number> = {};
      for (const [k, v] of Object.entries(segs)) {
        if (typeof v === 'number' && Number.isFinite(v) && v >= 0) out[k] = Math.floor(v);
      }
      return out;
    }
    return null;
  }
  return null;
}

export function ContextCompositionBar() {
  const events = useSessionStore((s) => s.events);
  const segs = latestComposition(events);
  if (!segs) return null;
  const rows = SEGMENTS.filter((m) => (segs[m.key] ?? 0) > 0);
  const total = rows.reduce((acc, m) => acc + segs[m.key], 0);
  if (total <= 0 || rows.length === 0) return null;

  const content = (
    <div style={{ maxWidth: 320 }}>
      {rows.map((m) => {
        const v = segs[m.key];
        const pct = ((v / total) * 100).toFixed(1);
        return (
          <div key={m.key} style={{ display: 'flex', alignItems: 'center', gap: 8, fontSize: 12, padding: '2px 0' }}>
            <span style={{ width: 8, height: 8, borderRadius: 2, background: m.color, flex: 'none' }} />
            <span style={{ flex: 1 }}>{m.label}</span>
            <span style={{ color: 'var(--text-secondary)' }}>
              {v.toLocaleString()} 字 · {pct}%
            </span>
          </div>
        );
      })}
      <div style={{ borderTop: '1px solid var(--border)', marginTop: 6, paddingTop: 6, fontSize: 12, color: 'var(--text-secondary)' }}>
        合计约 {total.toLocaleString()} 字符（最近一次环节装配）
      </div>
    </div>
  );

  return (
    <Popover content={content} title="上下文构成" trigger="click" placement="bottomLeft">
      <Space size={0} style={{ cursor: 'pointer', borderRadius: 4, overflow: 'hidden', border: '1px solid #e5e5e5' }}>
        {rows.map((m) => (
          <Tooltip key={m.key} title={`${m.label} ${segs[m.key].toLocaleString()} 字`}>
            <span style={{ display: 'inline-block', height: 10, width: Math.max(4, Math.round((segs[m.key] / total) * 160)) , background: m.color }} />
          </Tooltip>
        ))}
      </Space>
    </Popover>
  );
}
