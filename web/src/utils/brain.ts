// 「诊断大脑」纯逻辑面（批次一百三十五，参考用户 evolve 观测台设计纪律）：
// 编码纪律=颜色是解剖分组（身份），半径+光晕是活跃度量级——刻意不画状态色（高活跃
// ≠红）；布局常量固定，禁缩放平移（滚轮抢页面滚动）。事件类型→脑区映射见 REGION_DEFS。
import type { WireEvent } from '../types/domain';

export interface BrainRegion {
  key: string;
  label: string;
  group: '输入感知' | '决策中枢' | '记忆' | '执行运动' | '语言输出';
  x: number; // SVG 布局常量（viewBox 720x400，人脑矢状面示意位）
  y: number;
  types: string[]; // 精确事件类型
  prefixes?: string[]; // 前缀匹配（如 memory_*）
}

export const REGION_DEFS: BrainRegion[] = [
  { key: 'thalamus', label: '丘脑·意图路由', group: '输入感知', x: 360, y: 200, types: ['intent_routed', 'user_input'] },
  { key: 'amygdala', label: '杏仁核·告警守卫', group: '输入感知', x: 330, y: 320, types: ['alert_received', 'dispatch_denied', 'session_cancel_requested'] },
  { key: 'prefrontal', label: '前额叶·调度', group: '决策中枢', x: 150, y: 80, types: ['step_started', 'session_created'] },
  { key: 'basal', label: '基底节·审批门', group: '决策中枢', x: 390, y: 110, types: ['approval_requested', 'approval_decided', 'approval_expired', 'chain_gate_requested', 'operation_audited'] },
  { key: 'orbitofrontal', label: '眶额叶·结论合议', group: '决策中枢', x: 560, y: 120, types: ['verdict_judged'] },
  { key: 'prospective', label: '前瞻·目标驻留', group: '决策中枢', x: 480, y: 44, types: ['goal_set', 'goal_verified', 'goal_completed'] },
  { key: 'hippocampus', label: '海马·记忆召回', group: '记忆', x: 240, y: 292, types: ['memory_recalled'], prefixes: ['memory_'] },
  { key: 'cerebellum', label: '小脑·工具 MCP', group: '执行运动', x: 600, y: 300, types: ['tool_call', 'tool_result'] },
  { key: 'language', label: '语言区·思维与报告', group: '语言输出', x: 104, y: 196, types: ['reasoning', 'text', 'reasoning_delta', 'text_delta', 'report_delta', 'step_finished'] },
];

export const GROUP_COLORS: Record<BrainRegion['group'], string> = {
  输入感知: '#1677ff',
  决策中枢: '#722ed1',
  记忆: '#13c2c2',
  执行运动: '#fa8c16',
  语言输出: '#52c41a',
};

export function regionOf(type: string): BrainRegion | null {
  for (const r of REGION_DEFS) {
    if (r.types.includes(type)) return r;
    if (r.prefixes?.some((p) => type.startsWith(p))) return r;
  }
  return null;
}

export interface RegionActivity {
  region: BrainRegion;
  count: number;
  magnitude: number; // 0~1（sqrt 归一：低活跃也有可见半径，高活跃不突变）
  recent: WireEvent[]; // 窗内最近 5 条（悬停/详情卡）
}

const RECENT_CAP = 5;

// regionActivities 事件窗（cutoff 前的切片）→ 各脑区活跃度。无事件的脑区 magnitude=0
// （仍渲染解剖位，灰环——脑图是解剖结构不是热力图，区域恒在）。
export function regionActivities(events: WireEvent[], cutoff: number): RegionActivity[] {
  const window = events.slice(0, Math.max(0, Math.min(cutoff, events.length)));
  const byRegion = new Map<string, WireEvent[]>();
  for (const ev of window) {
    const r = regionOf(ev.type);
    if (!r) continue;
    const arr = byRegion.get(r.key) ?? [];
    arr.push(ev);
    byRegion.set(r.key, arr);
  }
  const max = Math.max(1, ...[...byRegion.values()].map((a) => a.length));
  return REGION_DEFS.map((region) => {
    const arr = byRegion.get(region.key) ?? [];
    return {
      region,
      count: arr.length,
      magnitude: Math.sqrt(arr.length / max),
      recent: arr.slice(-RECENT_CAP).reverse(),
    };
  });
}

// projectionActive 丘脑投射线判据：窗内存在意图路由事件（丘脑→前额叶调度通路点亮）。
export function projectionActive(events: WireEvent[], cutoff: number): boolean {
  return events
    .slice(0, Math.max(0, Math.min(cutoff, events.length)))
    .some((e) => e.type === 'intent_routed');
}

// eventCardText 悬停/详情卡的行文本：时间 + 类型 + 关键载荷摘要。
export function eventCardText(ev: WireEvent): string {
  const p = ev.payload ?? {};
  const agent = typeof p.agent === 'string' ? p.agent : '';
  let detail = '';
  if (typeof p.preview === 'string') detail = p.preview;
  else if (typeof p.text === 'string') detail = p.text;
  else if (typeof p.conclusion === 'string') detail = p.conclusion;
  else if (ev.type === 'tool_call' && typeof p.tool === 'string') detail = p.tool;
  else if (ev.type === 'intent_routed' && typeof p.expert === 'string') detail = p.expert;
  const time = ev.occurred_at?.slice(11, 19) ?? '';
  const body = [agent, detail].filter(Boolean).join(' · ');
  return `${time} ${ev.type}${body ? ' — ' + body.slice(0, 80) : ''}`;
}
