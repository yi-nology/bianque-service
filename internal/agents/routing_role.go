// 路由角色单源（方案 §5.4 noWait guard 的判据面）。
//
// 什么是「路由角色」：**面对人的那一层**——主会话/通用顾问这一轨，以及编排器。
// 它们的共同点不是「权限大」，而是**阻塞的代价由整轮对话承担**：子任务与报告
// 会自动送到，路由角色一旦 sleep / 拉长超时，用户就只是在等一个不会更快的结果。
//
// 与 routing.go 的区别（别混）：routing.go 是**意图路由表**（数据 + 启动校验），
// 回答「这条用户输入该派给谁」；本文件是**角色分类**，回答「这个 slug 属于不该
// 阻塞的那一层吗」。两者都用「路由」这个词但判据面完全不同，故分文件。
//
// 为什么需要单源：slug 字面量此前散在 seed（_shared/scheduler.yaml 的
// dispatch_allow、各包的 spawnable_by）、contract.TargetGeneralist、intent 的
// 路由表与多处测试里。AGENTS.md 的纪律是「平台治理/执行链 slug 单源在
// internal/agents（消费方禁自持字面量副本）」——本文件是那句话的执行体。
// 漂移由 parity 用例拦（contract 侧断言 TargetGeneralist 与本表相等），不靠人记。
package agents

// 路由角色 slug（单源）。
const (
	// RoutingGeneralistSlug 主会话/通用顾问轨（双轨对话的通用轨入口）。
	RoutingGeneralistSlug = "platform/generalist"
	// RoutingSchedulerSlug 编排器（意图路由 + 环节状态机 + 汇总渲染）。
	RoutingSchedulerSlug = "ops-scheduler"
)

// routingSlugs 路由角色清单（判据只读这张表）。
var routingSlugs = map[string]bool{
	RoutingGeneralistSlug: true,
	RoutingSchedulerSlug:  true,
}

// IsRoutingSlug 是否路由角色。
//
// **空 slug 不是路由角色**：空 slug 意味着调用方没声明身份（测试假体、旧路径），
// 把「不知道」当成「路由角色」会让闸在全仓随机生效——判据必须是「明确是」，
// 不能是「不是不是」。这条与准入矩阵「无发送者来源只有点名格可用」同族：
// 缺信息时选保守侧，而保守侧在这里是**不动存量行为**。
func IsRoutingSlug(slug string) bool {
	if slug == "" {
		return false
	}
	return routingSlugs[slug]
}

// RoutingSlugList 路由角色清单（按声明序；日志与诊断用，调用方改不到本表）。
func RoutingSlugList() []string {
	return []string{RoutingGeneralistSlug, RoutingSchedulerSlug}
}
