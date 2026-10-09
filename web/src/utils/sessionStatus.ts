// 会话终态判定单源（批次二百六十一）：sessionStore 实况观看门与 App 输入台 terminal 原为
// 两份字面量；目标待确认显示契约（终端态隐徽标/占位符——后端位保留作后续轮目标消解的
// 事实驱动，坏的是显示非语义）复用同一判定，收编为单源。
const TERMINAL_STATUSES = new Set(['succeeded', 'failed', 'cancelled', 'timed_out']);

export function isTerminalStatus(status?: string): boolean {
  return status !== undefined && TERMINAL_STATUSES.has(status);
}
