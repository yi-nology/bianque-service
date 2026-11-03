// 总览路由观察卡（批次二百四十一，批 196 R3 track 落点侧口径的前端消费）：
// intent_routed 轨道分布（确定性轨/通用轨=双轨分界「有无确定性承接」）+ 误路由纠偏
// 信号计数（反问挂起/词面仲裁翻案/词面兜底落点）。误路由无 ground truth——本卡显形
// 纠偏面原料，非结论数字；no_track 为批 196 部署前的存量事件诚实留痕。
import { Card, Space, Tag, Typography } from 'antd';
import type { OverviewRouteStatsView } from '../../types/api';

// 命中层人话化（与 IntentRouteCard SOURCE_PLAIN 词表同源，此处取短标签）。
const SOURCE_LABEL: Record<string, string> = {
  keyword: '关键词',
  'keyword-hard': '硬关键词',
  disambig: '消歧',
  llm: 'LLM 语义',
  decision: '决策模型',
  semantic: '语义向量',
  fallback: '兜底',
  pinned: '粘性直派',
  clarify: '反问衔接',
  mode: '模式',
  entry: '入口',
  memory_hint: '记忆先读',
  unknown: '未知',
};

export function RouteObserveCard(props: { route: OverviewRouteStatsView }) {
  const r = props.route;
  return (
    <div className="bq-insight-cell">
      <Card size="small" title="路由观察" style={{ height: '100%' }}>
        {r.total === 0 ? (
          <Typography.Text type="secondary">窗口内无路由记录</Typography.Text>
        ) : (
          <Space direction="vertical" size={6} style={{ width: '100%' }}>
            <Space wrap size={6}>
              <Tag color="geekblue" style={{ marginRight: 0 }}>
                确定性轨 {r.deterministic}
              </Tag>
              <Tag color="purple" style={{ marginRight: 0 }}>
                通用轨 {r.general}（{r.general_rate.toFixed(1)}%）
              </Tag>
              {r.no_track > 0 && (
                <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                  轨道标记前存量 {r.no_track}
                </Typography.Text>
              )}
            </Space>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              纠偏信号：反问 {r.clarify} · 仲裁翻案 {r.arbitrated} · 词面兜底 {r.fallback} / 共 {r.total} 轮
            </Typography.Text>
            <Space wrap size={4}>
              {(r.sources ?? []).map((s) => (
                <Tag key={s.source} style={{ marginRight: 0, fontSize: 11 }}>
                  {SOURCE_LABEL[s.source] ?? s.source} {s.n}
                </Tag>
              ))}
            </Space>
          </Space>
        )}
      </Card>
    </div>
  );
}
