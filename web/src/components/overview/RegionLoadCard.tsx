// 总览「科室脑区」卡（批次二百二十三，admin）：24h 全平台事件按脑区聚合的负载柱——
// 诊断大脑的跨会话横向层：单会话大脑是标本，这张卡是流行病学（哪个脑区在全系统层面
// 最挤）。脑区映射单源在 utils/brain.ts（distributionFromHistogram），后端只回原始计数。
import { Card, Tooltip, Typography } from 'antd';
import { BarChart } from '../charts/BarChart';
// task-4c2a：regionShortLabel 已搬进投影层，改读 projections；常量与其余函数留 utils/brain。
import { regionShortLabel } from '../../runtime/projections/brain';
import { GROUP_COLORS, REGION_DEFS, distributionFromHistogram } from '../../utils/brain';
import type { OverviewBrainExtView } from '../../types/api';

export function RegionLoadCard({ brain }: { brain: OverviewBrainExtView }) {
  // 排除思维流快照（二百二十七）：每次 LLM 调用都会发 reasoning+text 快照各一条，
  // 语言区被自产洪水淹没（真机 57053 事件里语言区 ~48k）——排除后语言区剩 llm_usage
  // （每次调用一条=调用量的诚实信号），其余脑区相对量级才可读。
  const MIND_STREAM = new Set(['reasoning', 'text']);
  const counts = Object.fromEntries(Object.entries(brain.counts ?? {}).filter(([t]) => !MIND_STREAM.has(t)));
  const dist = distributionFromHistogram(counts);
  const total = dist.reduce((a, b) => a + b, 0);
  // 按计数降序的类目（BarChart 类目轴=series 点序）
  const ranked = REGION_DEFS.map((r, i) => ({ key: r.key, label: regionShortLabel(r.key), v: dist[i], color: GROUP_COLORS[r.group] })).sort(
    (x, y) => y.v - x.v,
  );
  const spec = {
    kind: 'bar' as const,
    title: '脑区负载',
    unit: '事件',
    series: [{ label: '事件数', points: ranked.map((r) => ({ t: r.label, v: r.v })) }],
  };
  return (
    <Card
      size="small"
      title="科室脑区负载（24h）"
      style={{ marginTop: 12 }}
      extra={
        <Tooltip title="全平台事件按诊断大脑九脑区聚合（事件数，不含 reasoning/text 思维流快照——每次 LLM 调用双发会淹没其他区）：诊断大脑抽屉看单会话标本，本卡看全系统流行病学">
          <Typography.Text type="secondary" style={{ fontSize: 12, cursor: 'help' }}>
            共 {total} 事件 · 脑区映射同诊断大脑
          </Typography.Text>
        </Tooltip>
      }
    >
      {total === 0 ? (
        <Typography.Text type="secondary">24h 窗口内无事件</Typography.Text>
      ) : (
        <BarChart spec={spec} />
      )}
    </Card>
  );
}
