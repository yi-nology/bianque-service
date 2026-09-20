// 「停用需确认、启用直通」交互骨架单源（批次三十一收敛 Credentials/Automations/Mcp/
// Experts 四处抄写）：破坏向操作（停用/禁用）弹 danger 确认，恢复向（启用）直通执行。
// 文案各调用方自带（域语义不同，此处不统一措辞）。
import type { ModalFuncProps } from 'antd';

type ConfirmCapable = { confirm: (config: ModalFuncProps) => unknown };

export function confirmOnDisable(
  modal: ConfirmCapable,
  enabled: boolean,
  confirmCfg: { title: string; content: string; okText: string },
  apply: () => void,
): void {
  if (!enabled) {
    modal.confirm({
      ...confirmCfg,
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: apply,
    });
  } else {
    apply();
  }
}
