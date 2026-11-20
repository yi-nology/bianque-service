// 运行中自动展开的折叠面板状态（批次六百一十九）：StepNode / SpecialistGroup 共用。
//
// 病根：思考/工具调用收在「执行过程（N）」折叠面板里且默认收起 ⇒ 对话进行时看不到
// 模型在想什么，只有结束后手动点开。用户令「优化下对话时思考」。
//
// 规则：
//   - 进入运行态（created/running）自动展开执行过程；进入终态自动收起；
//   - **用户手动开合优先**：一旦手动操作过，状态跃迁不再改写面板开合；
//   - 组件挂载时就处于运行态（回放/晚挂载）同样展开。
import { useEffect, useRef, useState } from 'react';

export function useRunningPanels(running: boolean, autoKey = 'obs') {
  const [activeKey, setActiveKey] = useState<string[]>(() => (running ? [autoKey] : []));
  const touched = useRef(false);
  const prevRunning = useRef(running);
  useEffect(() => {
    if (prevRunning.current === running) return;
    prevRunning.current = running;
    if (touched.current) return;
    setActiveKey(running ? [autoKey] : []);
  }, [running, autoKey]);
  return {
    activeKey,
    onChange: (keys: string[]) => {
      touched.current = true;
      setActiveKey(keys);
    },
  };
}