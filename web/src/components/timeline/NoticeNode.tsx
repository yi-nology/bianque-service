// 杂项事件节点：调度拒绝/报告违约/校验告警出提示条；tool_call 等高频观测事件走弱化单行。
import { Alert, Typography } from 'antd';

export function NoticeNode({ level, text, subtle }: { level: 'info' | 'warn' | 'error'; text: string; subtle: boolean }) {
  if (subtle) {
    return (
      <Typography.Text type="secondary" className="mono" style={{ fontSize: 11, wordBreak: 'break-all' }}>
        {text}
      </Typography.Text>
    );
  }
  return (
    <Alert
      type={level === 'warn' ? 'warning' : level}
      showIcon
      message={text}
      style={{ borderRadius: 6 }}
    />
  );
}
