// 外部嵌入面（extapi）的可见性口径（批次四百五十四）。
//
// # 为什么「能不能对外嵌入」是**硬口径**而不是建议
//
// 外部接入面以**机器身份**看工作流清单 ⇒ 服务端 ChainSvc.List 对非 admin viewer
// 用 TeamRowsVisible 过滤掉**团队私有链** ⇒ 只剩「平台全局链 + 包声明链」对外可见。
//
// ⇒ 若给团队私有链也生成嵌入片段，接入方拿到后：
//   · 气泡里的工作流选择器**没有这一条**（清单里根本没有）；
//   · 启动运行会被拒。
// 而这类失败**没有任何提示**（挂不上、跑不了，接入方不会来问）⇒ 必须**在生成侧挡住**。

/**
 * 这条工作流能否对外嵌入。
 *
 * @param teamId 工作流的团队归属（空 = 平台全局链 ⇒ 可对外）
 */
export function chainEmbeddable(teamId: string | undefined | null): boolean {
  return !(teamId ?? '').trim();
}
