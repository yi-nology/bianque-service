// plan_report 结构化渲染：结论 → 图表 → 执行步骤 → 证据 → 回滚预案 → 元信息 Tag；
// 解析失败回退原文 <pre>（兼容旧对象/异常串形态）。
import { Alert, Collapse, Space, Tag, Tooltip, Typography } from 'antd';
import { useMemo } from 'react';
import { PRE_TEXT_STYLE } from '../../theme';
import type { PlanReport } from '../../types/domain';
import { parsePlanReport, rawText } from '../../utils/planReport';
import { ChartBlock } from '../charts/ChartBlock';
import { requestTypePlain } from '../../utils/vocab';

const PRE_STYLE: React.CSSProperties = {
  margin: 0,
  fontSize: 12,
  ...PRE_TEXT_STYLE,
};

function EvidenceList({ plan }: { plan: PlanReport }) {
  return (
    <Space direction="vertical" size={6} style={{ width: '100%' }}>
      {plan.evidence?.map((e, i) => (
        <div key={i}>
          <Typography.Text strong style={{ fontSize: 12 }}>
            {e.tool || `证据 ${i + 1}`}
          </Typography.Text>
          {e.interpretation && (
            <div>
              <Typography.Text style={{ fontSize: 12 }}>{e.interpretation}</Typography.Text>
            </div>
          )}
          {e.snippet && (
            <pre className="mono" style={{ ...PRE_STYLE, background: 'var(--bg-panel)', borderRadius: 4, padding: 6 }}>
              {e.snippet}
            </pre>
          )}
        </div>
      ))}
    </Space>
  );
}

export function PlanReportView({ raw }: { raw: unknown }) {
  const parsed = useMemo(() => parsePlanReport(raw), [raw]);
  if (!parsed) return <pre className="mono" style={PRE_STYLE}>{rawText(raw)}</pre>;

  const rec = parsed.recommendation;
  const summary = parsed.conclusion || parsed.summary;

  return (
    <Space direction="vertical" size={8} style={{ width: '100%' }}>
      {summary && (
        <Typography.Paragraph style={{ marginBottom: 0, fontSize: 13 }}>{summary}</Typography.Paragraph>
      )}
      {parsed.impact && (
        <Typography.Text type="warning" style={{ fontSize: 12 }}>
          影响：{parsed.impact}
        </Typography.Text>
      )}
      {parsed.charts && parsed.charts.length > 0 && (
        <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(320px, 1fr))', gap: 8 }}>
          {parsed.charts.map((c, i) => (
            <ChartBlock key={i} spec={c} />
          ))}
        </div>
      )}
      {rec && rec.steps.length > 0 && (
        <div>
          <Typography.Text strong style={{ fontSize: 12 }}>
            执行步骤{rec.requires_approval ? '（需审批）' : ''}
          </Typography.Text>
          {rec.change_ref ? (
            <Tooltip title="命令本体来自包内受审变更块（changes/ 编目，参数化模板固化）——模型只提供参数">
              <Tag color="geekblue" style={{ marginLeft: 8 }}>编目处方 · {rec.change_ref}</Tag>
            </Tooltip>
          ) : (
            rec.requires_execution && (
              <Tooltip title="命令由模型自由生成（未引用编目变更块）；站点可用 approval.curated_only 收紧为仅编目可执行">
                <Tag color="default" style={{ marginLeft: 8 }}>未编目</Tag>
              </Tooltip>
            )
          )}
          <ol style={{ margin: '4px 0 0', paddingLeft: 20 }}>
            {rec.steps.map((s, i) => (
              <li key={i} style={{ fontSize: 13, lineHeight: 1.7 }}>{s}</li>
            ))}
          </ol>
        </div>
      )}
      {parsed.evidence && parsed.evidence.length > 0 && (
        <Collapse
          size="small"
          items={[{ key: 'evidence', label: `证据（${parsed.evidence.length}）`, children: <EvidenceList plan={parsed} /> }]}
        />
      )}
      {(parsed.rollback || parsed.rollback_steps) && (
        <Alert
          type="warning"
          showIcon
          message={`回滚预案：${parsed.rollback || '见步骤'}`}
          description={
            parsed.rollback_steps && (
              <ol style={{ margin: 0, paddingLeft: 20 }}>
                {parsed.rollback_steps.map((s, i) => (
                  <li key={i} style={{ fontSize: 12 }}>{s}</li>
                ))}
              </ol>
            )
          }
        />
      )}
      <Space wrap size={4}>
        {parsed.confidence && <Tag color="cyan" style={{ marginRight: 0 }}>置信度 {parsed.confidence}</Tag>}
        {parsed.risk && <Tag color="orange" style={{ marginRight: 0 }}>风险 {parsed.risk}</Tag>}
        {parsed.request_type && (
          <Tooltip title={parsed.request_type}>
            <Tag style={{ marginRight: 0 }}>{requestTypePlain(parsed.request_type)}</Tag>
          </Tooltip>
        )}
        {parsed.needs_followup?.map((f) => (
          <Tag key={f} color="gold" style={{ marginRight: 0 }}>
            跟进：{f}
          </Tag>
        ))}
      </Space>
    </Space>
  );
}
