// Package search 公开资料检索抽象（P5 概念类兜底用）：接口可插拔，缺省实现 SearXNG
// 自建实例（免 API key、零调用成本）；base_url 未配置时调度器不派发、保持引导话术降级。
//
// # 检索本体委派 oagentkit/tools/websearch
//
// 客户端（HTTP/JSON 解析/参数拼装/结果裁剪）此前在本仓自造一份，与上游
// oagentkit/tools/websearch 的 searxng.go **同形**（同一接口、同一 Service
// 抽象、同一 AsTool 描述与输出格式）。自造的那份还少了上游的一个改进：
// 检索失败时返回**可降级文本**（agent 可自行换路作答），而不是把错误抛进
// 框架错误通道中止整轮——后者与本仓 rag.AsTool 的错误契约不一致。
//
// 本包保留的是**本仓自己的东西**：热更（设置页保存即生效）与工具契约。
package search

import (
	"github.com/oagentkit/tools/websearch"
)

// Result 单条检索结果（= 上游 websearch.Result；类型别名，调用方零改动）。
type Result = websearch.Result

// Service 检索服务抽象。失败返回 error（调用方按降级收口）；无命中返回空切片 + nil error。
type Service = websearch.Service
