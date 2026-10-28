// 工作台入口按钮（批次四百五十五）。
//
// ⭐ 入口位置纪律：放在**会话头**（被操作的对象旁边），不做全局入口、不收进设置页
// ——终端/轨迹/工作区/改动全是**这个会话的上下文**，入口就该跟着会话走。
import { ControlOutlined } from '@ant-design/icons';
import { Button, Tooltip } from 'antd';
import { useWorkbenchStore } from '../../store/workbenchStore';

export function WorkbenchButton() {
  const open = useWorkbenchStore((s) => s.open);
  const toggle = useWorkbenchStore((s) => s.toggle);

  return (
    <Tooltip
      title={
        open
          ? '关闭工作台（轨迹 / 终端 / 工作区 / 改动）'
          : '打开工作台：运行轨迹、页面终端、工作区、改动差异'
      }
    >
      <Button
        size="small"
        type={open ? 'primary' : 'default'}
        icon={<ControlOutlined />}
        onClick={toggle}
        aria-pressed={open}
      >
        工作台
      </Button>
    </Tooltip>
  );
}
