// 执行过程观测流：思考气泡 / 工具调用与返回 / 执行命令终端块。
// 由 StepNode（单步骤）与 SpecialistGroup（专家组合并流）共用。
import { Typography } from 'antd';
import { BulbOutlined, CodeOutlined, ToolOutlined } from '@ant-design/icons';
import { PRE_TEXT_STYLE } from '../../theme';
import type { ObservationVM } from '../../types/domain';

const PRE_STYLE: React.CSSProperties = {
  margin: '4px 0 0',
  fontSize: 11,
  color: '#8c8c8c',
  ...PRE_TEXT_STYLE,
};

// args 是 JSON 串：能 parse 就美化，不能就原文
function prettyJson(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return raw;
  }
}

function ThoughtRow({ obs }: { obs: Extract<ObservationVM, { type: 'thought' }> }) {
  return (
    <div
      style={{
        borderLeft: '3px solid #5b8ff6',
        padding: '4px 10px',
        background: 'rgba(91,143,246,0.06)',
        borderRadius: 4,
      }}
    >
      <Typography.Text type="secondary" style={{ fontSize: 11 }}>
        <BulbOutlined style={{ marginRight: 4 }} />
        {obs.agent || 'agent'} · 思考
      </Typography.Text>
      <Typography.Paragraph
        italic
        type="secondary"
        style={{ marginBottom: 0, fontSize: 12, whiteSpace: 'pre-wrap' }}
        ellipsis={{ rows: 6, expandable: 'collapsible', symbol: (expanded) => (expanded ? '收起' : '展开') }}
      >
        {obs.text}
      </Typography.Paragraph>
    </div>
  );
}

function ToolCallRow({ obs }: { obs: Extract<ObservationVM, { type: 'tool-call' }> }) {
  return (
    <div>
      <Typography.Text className="mono" style={{ fontSize: 12 }}>
        <ToolOutlined style={{ color: '#5b8ff6', marginRight: 4 }} />
        {obs.tool || 'tool'}
        {obs.agent && <span style={{ color: '#8c8c8c' }}> · {obs.agent}</span>}
      </Typography.Text>
      {obs.args && <pre className="mono" style={{ ...PRE_STYLE, color: '#bfbfbf' }}>{prettyJson(obs.args)}</pre>}
    </div>
  );
}

function ToolResultRow({ obs }: { obs: Extract<ObservationVM, { type: 'tool-result' }> }) {
  if (!obs.output) return null;
  return (
    <div>
      <Typography.Text type="secondary" className="mono" style={{ fontSize: 11 }}>
        ↳ {obs.tool || 'result'}
      </Typography.Text>
      <pre className="mono" style={PRE_STYLE}>{obs.output}</pre>
    </div>
  );
}

function ExecutionRow({ obs }: { obs: Extract<ObservationVM, { type: 'execution' }> }) {
  return (
    <div style={{ background: 'rgba(0,0,0,0.35)', border: '1px solid #2c3245', borderRadius: 6, padding: '6px 10px' }}>
      <div className="mono" style={{ fontSize: 12 }}>
        <CodeOutlined style={{ color: '#3fb950', marginRight: 6 }} />
        <span style={{ color: '#3fb950' }}>$</span> {obs.cmd}
        {obs.seq > 0 && <span style={{ color: '#8c8c8c' }}> · 第 {obs.seq} 步</span>}
      </div>
      {obs.output && <pre className="mono" style={PRE_STYLE}>{obs.output}</pre>}
      {obs.error && (
        <Typography.Text type="danger" style={{ fontSize: 11 }}>
          ✘ {obs.error}
        </Typography.Text>
      )}
    </div>
  );
}

function ObservationRow({ obs }: { obs: ObservationVM }) {
  switch (obs.type) {
    case 'thought':
      return <ThoughtRow obs={obs} />;
    case 'tool-call':
      return <ToolCallRow obs={obs} />;
    case 'tool-result':
      return <ToolResultRow obs={obs} />;
    case 'execution':
      return <ExecutionRow obs={obs} />;
  }
}

export function ObservationFeed({ items }: { items: ObservationVM[] }) {
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
      {items.map((o, i) => (
        <ObservationRow key={i} obs={o} />
      ))}
    </div>
  );
}
