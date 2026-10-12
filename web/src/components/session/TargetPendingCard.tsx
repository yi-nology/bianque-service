// 目标反问待确认卡（批次一百三十八；三百三十加 hint 次级文案）：target_pending 且有结构化选项时，输入框上方
// 渲染问题+可点选选项（点击即注入对应回复文本，走既有目标消解/序数消解）+逃生提示
// （直接在输入框自由输入=换话题逃逸，引擎既有语义）。分享只读页用 ReadOnly 变体明示。
import { Button, Tag, Typography } from 'antd';
import { injectInput } from '../../api/sessions';
import type { PendingTargetOption } from '../../types/api';

interface CardSession {
  session_id: string;
  target_pending?: boolean;
  pending_question?: string;
  pending_options?: string; // JSON 数组串（后端 thrift string 通道）
}

// parseOptions 选项 JSON 容错解析：非法/空一律视同无选项（不渲染卡）。
function parseOptions(raw?: string): PendingTargetOption[] {
  if (!raw) return [];
  try {
    const arr = JSON.parse(raw);
    if (!Array.isArray(arr)) return [];
    return arr.filter((o) => o && typeof o.label === 'string' && o.label.trim() !== '');
  } catch {
    return [];
  }
}

export function TargetPendingCard({ session, readonly = false }: { session: CardSession; readonly?: boolean }) {
  const opts = parseOptions(session.pending_options);
  if (!session.target_pending || opts.length === 0) return null;
  return (
    <div
      aria-label="目标待确认"
      style={{
        flex: 'none', margin: '8px 16px 0', padding: '10px 14px',
        border: '1px solid var(--border)', borderLeft: '3px solid #722ed1', borderRadius: 8,
        background: 'var(--chart-bg)',
      }}
    >
      <div style={{ marginBottom: 8 }}>
        <Tag color="purple" style={{ marginRight: 6 }}>目标待确认</Tag>
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          {session.pending_question || '这次要诊断的目标是什么？（本机 / 远程主机 / K8s 集群或 Pod）'}
        </Typography.Text>
      </div>
      {readonly ? (
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          可选项：{opts.map((o) => o.label).join(' / ')} —— 分享页为只读回放，请在原会话中回复以继续。
        </Typography.Text>
      ) : (
        <div style={{ display: 'flex', gap: 8, flexWrap: 'wrap', alignItems: 'center' }}>
          {opts.map((o) => (
            <Button
              key={o.label}
              size="small"
              onClick={() => void injectInput(session.session_id, o.label)}
            >
              {o.label}
              {o.hint ? (
                <span style={{ marginLeft: 6, fontSize: 11, opacity: 0.6 }}>{o.hint}</span>
              ) : null}
            </Button>
          ))}
          <Typography.Text type="secondary" style={{ fontSize: 11 }}>
            或直接在下方输入（换目标/换问题均可，引擎自动识别）
          </Typography.Text>
        </div>
      )}
    </div>
  );
}
