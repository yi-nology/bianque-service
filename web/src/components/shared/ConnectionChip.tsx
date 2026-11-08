// 实时推送断连胶囊：TopBar（无选中兜底）与 SessionHeader（会话视图）共用。
// 胶囊化是布局修整的一部分：此前是裸 Badge——TopBar 里作为 space-between 中间子元素
// 被顶到栏中央，SessionHeader 里插在行动按钮群中间且出现/消失会推移右侧按钮。
// 脉冲点传达「正在自动重试」；重试计数+立即重连（批三百，重连状态透出）。
// 文案纠错（同批）：旧文案「期间新事件由轮询补齐，不影响使用」不实——断线期间并无
// 轮询通道，真实语义=新事件暂停推送、重连后按游标续传补齐（已加载内容不受影响）。
import { Button, Tooltip } from 'antd';
import { useSessionStore } from '../../store/sessionStore';

// 未知事件胶囊（P2 可观测）：**词表里没有的类型出现时必须可见**——否则未知帧又回到
// 静默黑洞（与 eventsDropped 的诚实性同源）。按 kind 聚合计数，悬浮展开清单。
// 不做自动上报（P4 再说）；这里只负责「让人看得见」。
export function UnknownEventsChip() {
  const unknownKinds = useSessionStore((s) => s.unknownKinds);
  const entries = Object.entries(unknownKinds).sort((a, b) => b[1] - a[1]);
  if (entries.length === 0) return null;
  const total = entries.reduce((n, [, c]) => n + c, 0);
  return (
    <Tooltip
      title={
        <div>
          {entries.map(([kind, count]) => (
            <div key={kind}>
              {kind} × {count}
            </div>
          ))}
        </div>
      }
    >
      <span className="conn-chip" role="status" aria-label="收到前端词表外的未知事件类型">
        <span className="conn-chip-dot" aria-hidden="true" />
        未知事件 {entries.length} 类 · {total} 条
      </span>
    </Tooltip>
  );
}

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
