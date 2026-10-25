// 耗时构成芯片（会话头）：端到端耗时 ＝ 执行 + 审批等待。
//
// # 为什么放在会话头
//
// 运维判断「这次诊断快不快、慢在哪」时，看的就是会话头；步骤级耗时散在时间线里，
// 汇总成本高、且**看不出审批等待占了大头**。⇒ 会话头直接给构成。
//
// # 为什么要「审批等待」这一项（台账 §2.3）
//
// 扁鹊的端到端 ≈8min 里 ≈7min 是**人工审批等待**（诊断本身 ≈45s）⇒ 只显示
// 「8m02s」会让人得出「平台慢」的错误结论。⇒ 构成可见 ⇒ 要提速就去改审批策略，
// 而不是优化那 47 秒的引擎。
//
// ⚠️ 运行中的会话每���刷新（等待仍在累计）⇒ 用 1s 间隔的本地时钟。
import { Tooltip } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import { useSessionStore } from '../../store/sessionStore';
import { computeSessionTiming, formatElapsed } from '../../utils/elapsed';

export function SessionElapsedChip() {
  const session = useSessionStore((s) => s.session);
  const steps = useSessionStore((s) => s.steps);
  const approvals = useSessionStore((s) => s.approvals);

  // 运行中 ⇒ 每秒走一次（等待与执行都在累计）。
  const running = session?.status === 'running' || session?.status === 'waiting_approval';
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!running) return;
    const t = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(t);
  }, [running]);

  const timing = useMemo(() => {
    const list = Object.values(approvals ?? {}).filter(
      (a) => !a.session_id || !session?.session_id || a.session_id === session.session_id,
    );
    return computeSessionTiming(steps, list, now);
  }, [steps, approvals, session?.session_id, now]);

  if (!timing.hasTiming) return null;

  const parts = [`执行 ${formatElapsed(timing.activeMs)}`];
  if (timing.waitingMs > 0) {
    parts.push(`审批等待 ${formatElapsed(timing.waitingMs)}`);
  }
  const tip = [
    `端到端 ${formatElapsed(timing.totalMs)}`,
    ...parts,
    timing.pendingApprovals > 0 ? `（还有 ${timing.pendingApprovals} 单未决，等待仍在累计）` : '',
    '',
    '审批等待是**人工闸门**的成本，不是系统性能问题——要提速请调审批策略（自动批/风险分档）。',
  ]
    .filter(Boolean)
    .join('\n');

  return (
    <Tooltip title={tip} styles={{ root: { maxWidth: 320 } }}>
      <span className="mono" style={{ fontSize: 11, cursor: 'default', whiteSpace: 'nowrap' }}>
        耗时 {formatElapsed(timing.totalMs)}
        {timing.waitingMs > 0 && (
          <span style={{ color: 'var(--text-secondary)' }}>（等待 {formatElapsed(timing.waitingMs)}）</span>
        )}
      </span>
    </Tooltip>
  );
}
