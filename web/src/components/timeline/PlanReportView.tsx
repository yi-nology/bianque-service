// plan_report 结构化渲染：报告头（专家/域/审批结论/现象）→ 结论 → 图表 → 执行步骤 →
// 证据 → 回滚预案 → 已执行留痕 → 元信息 Tag；解析失败回退原文 <pre>（兼容旧对象/异常串形态）。
// 展示层升级批次：agent_name/domain/symptom/decision/executed_steps 协议字段此前零消费，
// 风险由纯文本 Tag 升级为 L1-L4 分级（复用 RiskTag）；步骤渲染统一剥离模型自带编号
// （utils/planReport.stripStepOrdinal，与 Go 侧 Render 同语义）。
import { Alert, Collapse, Space, Tag, Tooltip, Typography } from 'antd';
import { DownOutlined, RightOutlined } from '@ant-design/icons';
import { useMemo, useState } from 'react';
import { PRE_TEXT_STYLE } from '../../theme';
import type { PlanReport } from '../../types/domain';
import { parsePlanReport, rawText, riskLevelOf, stripStepOrdinal } from '../../utils/planReport';
import { ChartBlock } from '../charts/ChartBlock';
import { RiskTag } from '../shared/RiskTag';
import { requestTypePlain, confidencePlain } from '../../utils/vocab';

const PRE_STYLE: React.CSSProperties = {
  margin: 0,
  fontSize: 12,
  ...PRE_TEXT_STYLE,
};

// decision → 展示词表（protocol Decision* 枚举；未知值原样透出）。
const DECISION_META: Record<string, { color: string; label: string }> = {
  pending_approval: { color: 'gold', label: '待审批' },
  approved: { color: 'green', label: '已批准' },
  rejected: { color: 'red', label: '已驳回' },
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
  // 图表折叠（批次623/628）：与终报卡同口径——3 张以上默认收起（null=未操作，
  // 按数量决定），报告面图高 ≤220px，避免多图把结论/证据埋掉。
  const [chartsOpen, setChartsOpen] = useState<boolean | null>(null);
  if (!parsed) return <pre className="mono" style={PRE_STYLE}>{rawText(raw)}</pre>;
  const chartsExpanded = chartsOpen ?? (parsed.charts?.length ?? 0) <= 2;

  const rec = parsed.recommendation;
  const summary = parsed.conclusion || parsed.summary;
  const decision = parsed.decision ? DECISION_META[parsed.decision] ?? { color: 'default', label: parsed.decision } : null;
  const riskLevel = riskLevelOf(parsed.risk);

  return (
    <Space direction="vertical" size={8} style={{ width: '100%' }}>
      {(parsed.agent_name || parsed.domain || decision) && (
        <Space wrap size={4}>
          {parsed.agent_name && (
            <Tag color="geekblue" style={{ marginRight: 0 }}>
              {parsed.agent_name}
            </Tag>
          )}
          {parsed.domain && <Tag style={{ marginRight: 0 }}>{parsed.domain}</Tag>}
          {decision && (
            <Tag color={decision.color} style={{ marginRight: 0 }}>
              {decision.label}
            </Tag>
          )}
        </Space>
      )}
      {summary && (
        <Typography.Paragraph style={{ marginBottom: 0, fontSize: 13 }}>{summary}</Typography.Paragraph>
      )}
      {parsed.symptom && parsed.symptom !== summary && (
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          现象：{parsed.symptom}
        </Typography.Text>
      )}
      {parsed.impact && (
        <Typography.Text type="warning" style={{ fontSize: 12 }}>
          影响：{parsed.impact}
        </Typography.Text>
      )}
      {parsed.charts && parsed.charts.length > 0 && (
        <div className="report-charts report-charts--compact">
          <button
            type="button"
            className="report-charts-toggle"
            aria-expanded={chartsExpanded}
            onClick={() => setChartsOpen(!chartsExpanded)}
          >
            {chartsExpanded ? <DownOutlined style={{ fontSize: 10 }} /> : <RightOutlined style={{ fontSize: 10 }} />}
            <Typography.Text type="secondary" style={{ fontSize: 11 }}>
              关键图表（{parsed.charts.length}）
            </Typography.Text>
          </button>
          {chartsExpanded && (
            <div className="report-charts-grid">
              {parsed.charts.map((c, i) => (
                <ChartBlock key={i} spec={c} />
              ))}
            </div>
          )}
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
              <li key={i} style={{ fontSize: 13, lineHeight: 1.7 }}>
                {stripStepOrdinal(s)}
              </li>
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
                  <li key={i} style={{ fontSize: 12 }}>{stripStepOrdinal(s)}</li>
                ))}
              </ol>
            )
          }
        />
      )}
      {parsed.executed_steps && parsed.executed_steps.length > 0 && (
        <Space wrap size={4}>
          <Typography.Text type="secondary" style={{ fontSize: 11 }}>
            已执行环节：
          </Typography.Text>
          {parsed.executed_steps.map((s) => (
            <Tag key={s} color="success" style={{ marginRight: 0, fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace', fontSize: 11 }}>
              {s}
            </Tag>
          ))}
        </Space>
      )}
      <Space wrap size={4}>
        {parsed.confidence && <Tag color="cyan" style={{ marginRight: 0 }}>置信度 {confidencePlain(parsed.confidence, parsed.confidence)}</Tag>}
        {riskLevel !== null ? <RiskTag level={riskLevel} /> : parsed.risk && <Tag color="orange" style={{ marginRight: 0 }}>风险 {parsed.risk}</Tag>}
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
