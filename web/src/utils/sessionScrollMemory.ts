// 会话滚动记忆（批次六百三十九，ZCode chatSessionScrollMemory 对标）：切走时记下
// 阅读位置，切回时恢复——长诊断会话翻到中间再切走，回来不再从尾（或头）重新找。
//
// # 恢复判据（组件侧落地，本模块只管存取与上限）
//
// - 仅 **stream 视图**恢复：树形/思维流是文档态、从头读（批623 定案的落点语义不破）；
// - 仅 **终态会话**恢复：运行中切回 = 看实时进展，吸底语义不变（跟随权不抢）；
// - 恢复动作交给 scroll 事件翻转 pinned——恢复点不在底部时，「回到底部」按钮自然浮出，
//   用户仍可一键回尾。程序化赋值 scrollTop 与 useAutoScroll 的 stick 同一提交内先后
//   执行（hook 先于本恢复 effect），恢复点胜出、无中间帧闪烁。
//
// # 上限
//
// 模块级 Map + FIFO 裁剪（超 MAX 只保留最近 MAX 个会话）——会话数无界增长下的
// 内存有界；测试用 clear() 归零模块态。
const MAX_SESSIONS = 16;

const memory = new Map<string, number>();

export function noteScroll(sid: string, top: number): void {
  if (!sid || !Number.isFinite(top)) return;
  memory.set(sid, top);
  while (memory.size > MAX_SESSIONS) {
    const oldest = memory.keys().next().value;
    if (oldest === undefined) break;
    memory.delete(oldest);
    void oldest;
  }
}

export function recallScroll(sid: string): number | undefined {
  return sid ? memory.get(sid) : undefined;
}

export function clearScrollMemory(): void {
  memory.clear();
}
