import { Timeline } from 'antd';
import ReactMarkdown from 'react-markdown';

export interface ChainNode {
  title: string;
  description?: string;
  status: 'pending' | 'success' | 'error';
}

interface ChatFlowProps {
  chainNodes: ChainNode[];
  sessionStatus: string;
  reportMarkdown: string | null;
}

export function ChatFlowView(props: ChatFlowProps) {
  const { chainNodes, sessionStatus, reportMarkdown } = props;
  const items = chainNodes.map((n) => ({
    color: n.status === 'success' ? 'green' : n.status === 'error' ? 'red' : n.status === 'pending' ? 'blue' : 'gray',
    children: (
      <div>
        <div style={{ fontWeight: 600, fontSize: 13 }}>{n.title}</div>
        {n.description && <div style={{ color: '#999', fontSize: 12 }}>{n.description}</div>}
      </div>
    ),
  }));
  return (
    <div>
      <Timeline items={items} />
      {sessionStatus === 'succeeded' && reportMarkdown && (
        <div className="report-md" style={{ marginTop: 12, padding: 12, background: '#1a1a2e', borderRadius: 8 }}>
          <ReactMarkdown>{reportMarkdown}</ReactMarkdown>
        </div>
      )}
    </div>
  );
}
