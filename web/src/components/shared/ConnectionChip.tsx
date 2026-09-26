// 实时推送断连胶囊：TopBar（无选中兜底）与 SessionHeader（会话视图）共用。
// 胶囊化是布局修整的一部分：此前是裸 Badge——TopBar 里作为 space-between 中间子元素
// 被顶到栏中央，SessionHeader 里插在行动按钮群中间且出现/消失会推移右侧按钮。
// 脉冲点传达「正在自动重试」；详情（轮询补齐、不影响使用）留在 Tooltip。
import { Tooltip } from 'antd';

export function ConnectionChip() {
  return (
    <Tooltip title="实时推送未连接，正在自动重试；期间新事件由轮询补齐，不影响使用">
      <span className="conn-chip" role="status" aria-label="实时推送连接断开，自动重试中">
        <span className="conn-chip-dot" aria-hidden="true" />
        连接断开
      </span>
    </Tooltip>
  );
}
