// 检索观测（批次四百四十九 A1）：把 agent 的 search_knowledge 消费行为变成
// 治理信号——「哪篇真在被用」「用户在问什么而库里没有」「用得越来越多还是
// 越来越少」。
//
// 为什么行业对标无先例可抄：检索分析在 Dify/FastGPT/RAGFlow 里要靠埋点才能
// 做，而 bianque 的检索行为本来就在 bq_event 里（agent 每次 search_knowledge
// 都留痕）⇒ 平台独有这张牌，本面把它翻出来。
//
// 口径提示（前端文案必须与后端口径一致）：
//  - 零命中 = 配对到的结果文本为空串（不是「没引用到文档」）；
//  - 未配对（工具异常/超时）单列，**不并入零命中**——「调用失败」≠「库里没有」；
//  - 非 admin 只看自己会话的检索行为（检索词可能含工单号/机器名）。
import { Alert, Button, Card, Empty, Progress, Space, Table, Tag, Typography } from 'antd';
import { ReloadOutlined } from '@ant-design/icons';
import { useCallback, useEffect, useState } from 'react';
import { getKnowledgeInsights, type KnowledgeInsightsView } from '../../api/knowledge';
import { fmtDateTime } from '../../utils/datetime';
import { ChartBlock } from '../charts/ChartBlock';
import type { ChartSpecVM } from '../../types/domain';
import { BianqueEmpty } from '../shared/BianqueEmpty';

const fmtTime = (rfc: string): string => {
  if (!rfc) return '-';
  const d = new Date(rfc);
  return Number.isNaN(d.getTime()) ? rfc : fmtDateTime(d.toISOString());
};

// 热度榜取前 N（榜单口径是全量，图表与表格都只展示头部——全量靠表格翻页）。
const HEAT_TOP = 10;

// 检索趋势图（周粒度：调用量 vs 零命中数两条线）。
function trendSpec(v: KnowledgeInsightsView): ChartSpecVM | null {
  if (!v.trend || v.trend.length === 0) return null;
  return {
    kind: 'line',
    title: '检索趋势（按周）',
    unit: '次',
    series: [
      { label: '检索调用', points: v.trend.map((t) => ({ t: t.week, v: t.calls })) },
      { label: '零命中', points: v.trend.map((t) => ({ t: t.week, v: t.zero_hits })) },
    ],
  };
}

// 文档热度柱状图（引用次数降序）。
function heatSpec(v: KnowledgeInsightsView): ChartSpecVM | null {
  const top = (v.doc_heat ?? []).slice(0, HEAT_TOP);
  if (top.length === 0) return null;
  return {
    kind: 'bar',
    title: `文档被引用次数（前 ${top.length}）`,
    unit: '次',
    series: [{ label: '引用次数', points: top.map((d) => ({ t: d.doc, v: d.hits })) }],
  };
}

export function KnowledgeInsightsView({
  onCreateDoc,
}: {
  /** 零命中榜「补料」：把 query 预填进新建弹窗（设计稿 A1 的零命中→新建跳转）。 */
  onCreateDoc: (query: string) => void;
}) {
  const [data, setData] = useState<KnowledgeInsightsView | null>(null);
  const [loading, setLoading] = useState(false);
  const [days, setDays] = useState(7);

  const load = useCallback(() => {
    setLoading(true);
    void getKnowledgeInsights(days)
      .then(setData)
      .catch(() => setData(null))
      .finally(() => setLoading(false));
  }, [days]);

  useEffect(load, [load]);

  const zeroRate =
    data && data.total_calls > 0 ? Math.round((data.zero_hit_calls / data.total_calls) * 100) : 0;

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <Card
        size="small"
        title="检索观测"
        extra={
          <Space>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              窗口
            </Typography.Text>
            {[7, 14, 30].map((d) => (
              <Button
                key={d}
                size="small"
                type={days === d ? 'primary' : 'default'}
                onClick={() => setDays(d)}
              >
                {d} 天
              </Button>
            ))}
            <Button size="small" icon={<ReloadOutlined />} onClick={load} loading={loading} />
          </Space>
        }
      >
        {data && data.total_calls === 0 ? (
          <div style={{ display: 'grid', placeItems: 'center', padding: 24 }}>
            <BianqueEmpty />
            <Typography.Text type="secondary" style={{ fontSize: 12, marginTop: 8 }}>
              近 {data.window_days} 天没有检索调用——知识检索面还没被用起来。
            </Typography.Text>
          </div>
        ) : (
          data && (
            <Space wrap size={20} align="center">
              <span>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  检索调用
                </Typography.Text>
                <Typography.Text strong style={{ fontSize: 20, marginLeft: 6 }}>
                  {data.total_calls}
                </Typography.Text>
              </span>
              <span>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  零命中
                </Typography.Text>
                <Typography.Text strong style={{ fontSize: 20, marginLeft: 6 }}>
                  {data.zero_hit_calls}
                </Typography.Text>
                <Tag color={zeroRate >= 50 ? 'orange' : 'default'} style={{ marginLeft: 6 }}>
                  {zeroRate}%
                </Tag>
              </span>
              {data.unpaired > 0 && (
                <span>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    未配对（工具异常/超时）
                  </Typography.Text>
                  <Typography.Text strong style={{ fontSize: 20, marginLeft: 6 }}>
                    {data.unpaired}
                  </Typography.Text>
                </span>
              )}
              <span style={{ minWidth: 160 }}>
                <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block' }}>
                  零命中率
                </Typography.Text>
                <Progress
                  percent={zeroRate}
                  size="small"
                  strokeColor={zeroRate >= 50 ? '#ff7a45' : '#3fb950'}
                  format={(p) => `${p}%`}
                />
              </span>
            </Space>
          )
        )}
      </Card>

      {/* 周粒度趋势：点数少（<3）时用**紧凑表**而非折线图——单点折线图在整幅
          viewBox 里只有左侧两个孤点，坐标轴与图例却占满全宽（目视复核发现：
          "图占了整屏、信息只有两个点"）。周表信息密度更高也更好读。 */}
      {data && data.trend && data.trend.length > 0 && data.trend.length < 3 && (
        <Card size="small" title="检索趋势（按周）">
          <Table
            size="small"
            rowKey="week"
            dataSource={data.trend}
            pagination={false}
            columns={[
              { title: '周起始', dataIndex: 'week', width: 140 },
              { title: '检索调用', dataIndex: 'calls', width: 100, render: (v: number) => <span className="mono">{v}</span> },
              { title: '零命中', dataIndex: 'zero_hits', width: 100, render: (v: number) => <span className="mono">{v}</span> },
              {
                title: '零命中率',
                key: 'rate',
                render: (_, t) => {
                  const r = t.calls > 0 ? Math.round((t.zero_hits / t.calls) * 100) : 0;
                  return (
                    <Tag color={r >= 50 ? 'orange' : 'default'}>
                      {r}%
                    </Tag>
                  );
                },
              },
            ]}
          />
        </Card>
      )}

      {data && (trendSpec(data) || heatSpec(data)) && (
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(420px, 1fr))', gap: 12 }}>
          {data.trend && data.trend.length >= 3 && trendSpec(data) && <ChartBlock spec={trendSpec(data)!} />}
          {/* 热度柱状图只在文档数够多时给（<3 篇时下面的表更清楚，柱图只剩孤柱） */}
          {(data.doc_heat ?? []).length >= 3 && heatSpec(data) && <ChartBlock spec={heatSpec(data)!} />}
        </div>
      )}

      <Card size="small" title={`零命中查询榜（语料缺口清单，${data?.zero_hit_queries?.length ?? 0} 条）`}>
        {!data || (data.zero_hit_queries ?? []).length === 0 ? (
          <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="窗口内无零命中检索——库里的内容覆盖得还行" />
        ) : (
          <Table
            size="small"
            rowKey="query"
            dataSource={data.zero_hit_queries}
            pagination={{ pageSize: 10, showSizeChanger: false, showTotal: (n) => `共 ${n} 条` }}
            columns={[
              {
                title: '检索词',
                dataIndex: 'query',
                ellipsis: true,
                render: (v: string) => (
                  <Typography.Text style={{ fontSize: 13 }}>
                    {v}
                  </Typography.Text>
                ),
              },
              { title: '次数', dataIndex: 'count', width: 70, render: (v: number) => <span className="mono">{v}</span> },
              {
                title: '最近',
                dataIndex: 'last_at',
                width: 160,
                render: (v: string) => (
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {fmtTime(v)}
                  </Typography.Text>
                ),
              },
              {
                title: '操作',
                key: 'ops',
                width: 110,
                render: (_, r) => (
                  <Button size="small" type="link" onClick={() => onCreateDoc(r.query)}>
                    补料
                  </Button>
                ),
              },
            ]}
          />
        )}
      </Card>

      <Card size="small" title={`文档被引用榜（${data?.doc_heat?.length ?? 0} 篇）`}>
        {!data || (data.doc_heat ?? []).length === 0 ? (
          <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="窗口内没有检索命中记录" />
        ) : (
          <Table
            size="small"
            rowKey="doc"
            dataSource={data.doc_heat}
            pagination={{ pageSize: 10, showSizeChanger: false, showTotal: (n) => `共 ${n} 篇` }}
            columns={[
              {
                title: '文档',
                dataIndex: 'doc',
                ellipsis: true,
                render: (v: string) => (
                  <Typography.Text className="mono" style={{ fontSize: 12 }}>
                    {v}
                  </Typography.Text>
                ),
              },
              { title: '引用次数', dataIndex: 'hits', width: 90, render: (v: number) => <span className="mono">{v}</span> },
              {
                title: '最近',
                dataIndex: 'last_at',
                width: 160,
                render: (v: string) => (
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {fmtTime(v)}
                  </Typography.Text>
                ),
              },
            ]}
          />
        )}
      </Card>

      <Alert
        type="info"
        showIcon
        message="口径说明"
        description={
          <Typography.Text style={{ fontSize: 12 }}>
            零命中 = 检索结果为空串；「未配对」是工具异常/超时导致没拿到结果，不等于「库里没有」——
            两者分开列，避免把工具故障当成语料缺口去做治理。未被引用的文档不是垃圾（可能还没轮到被问），
            裁汰前请结合零命中榜一起看。
          </Typography.Text>
        }
      />
    </div>
  );
}
