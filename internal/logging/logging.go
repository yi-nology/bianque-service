// Package logging —— 服务层日志缝（oekit/logx 的宿主门面单源）。
//
// # 它解决什么
//
// 本仓的日志后端由组合根配置（cmd/bianque main:`logx.NewSlogLogger` +
// `logx.SetDefault`）；服务层的历史站点却用 stdlib `log.Printf` 直写 stderr
// ——不带级别、不带组件归属、不随后端格式（JSON/级别闸）走。本包把「取
// logger」收成一个入口：消费方 `logging.For("approval")` 即得带
// `component=approval` 属性的 logger，输出跟随全局后端。
//
// # 为什么用 Delegating
//
// 包级变量若在 init 时捕获 `logx.Default()`，会永远绑定 init 时刻的实现——
// 组合根随后 SetDefault 对它无效（logx 文档明确的反面例子）。Delegating
// 每次调用才解析当前 Default，初始化顺序无关；同名域复用同一实例（缓存）。
//
// 生命周期: Experimental（内部共享日志缝，不对外导出）
package logging

import (
	"sync"

	"github.com/oekit/logx"
)

var (
	mu       sync.Mutex
	byDomain = map[string]logx.Logger{}
)

// For 取一个域 logger（域名为 component 属性值；同名复用同一实例）。
//
// 域名的选取：用稳定的短词（包/子系统名，如 "plugin"、"approval"），
// 不要拼动态值（动态维度走调用点的 kv 参数）。
func For(domain string) logx.Logger {
	mu.Lock()
	defer mu.Unlock()
	if l, ok := byDomain[domain]; ok {
		return l
	}
	l := logx.Delegating(domain)
	byDomain[domain] = l
	return l
}
