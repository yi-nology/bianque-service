// useNow 按需心跳时钟单源（收敛 ApprovalCard 倒计时/ThoughtStream 实时耗时两份同款
// setInterval）：active=false 不起定时器（列表长挂不空转）；ms 缺省 1s。
import { useEffect, useState } from 'react';

export function useNow(active: boolean, ms = 1000): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active) return;
    const t = setInterval(() => setNow(Date.now()), ms);
    return () => clearInterval(t);
  }, [active, ms]);
  return now;
}
