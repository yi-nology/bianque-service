// 实时推送断连胶囊：TopBar（无选中兜底）与 SessionHeader（会话视图）共用。
// 胶囊化是布局修整的一部分：此前是裸 Badge——TopBar 里作为 space-between 中间子元素
// 被顶到栏中央，SessionHeader 里插在行动按钮群中间且出现/消失会推移右侧按钮。
// 脉冲点传达「正在自动重试」；重试计数+立即重连（批三百，重连状态透出）。
// 文案纠错（同批）：旧文案「期间新事件由轮询补齐，不影响使用」不实——断线期间并无
// 轮询通道，真实语义=新事件暂停推送、重连后按游标续传补齐（已加载内容不受影响）。
import { Button, Tooltip } from 'antd';
import { useSessionStore } from '../../store/sessionStore';

export function ConnectionChip() {
  const reconnectCount = useSessionStore((s) => s.reconnectCount);
  const bumpReconnect = useSessionStore((s) => s.bumpReconnect);
  return (
    <Tooltip title="实时推送未连接，正在自动重试；断线期间新事件暂停推送，重连后自动续传补齐（已加载内容不受影响）">
      <span className="conn-chip" role="status" aria-label="实时推送连接断开，自动重试中">
        <span className="conn-chip-dot" aria-hidden="true" />
        连接断开{reconnectCount > 0 ? `（已重试 ${reconnectCount} 次）` : ''}
        <Button
          size="small"
          type="text"
          style={{ fontSize: 11, height: 18, padding: '0 4px', marginInlineStart: 2 }}
          onClick={() => bumpReconnect()}
        >
          立即重连
        </Button>
      </span>
    </Tooltip>
  );
}
