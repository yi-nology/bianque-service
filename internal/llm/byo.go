package llm

// 用户自带 LLM 端点的执行期链缓存（批次二百五十七，spec dialog-zcode-alignment §6
// 「端点/凭证归属」挂账清偿）：BYO 端点不进平台档案快照（routerState 语义保持纯
// 平台面——热换装/悬空回落/计价零改动），会话 model_profile 存 "cred:<凭证名>"，
// 执行期由 runner 经注入缝解析 RoleSpec 后走本缓存现场装链。缓存键必须含凭证生效
// 字段摘要（调用侧保证「内容变键必变」：轮换密钥→键变→重装），TTL 惰性回收删除
// 后不再被引用的残留条目；装饰链与平台档案同规格（BuildSpecChain 单源：governor→
// breaker/failover→retry），并发闸门独立实例——自带慢端点不侵占平台端点在飞额度。

import (
	"context"
	"time"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/oekit/pkg/cache"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// byoTTL 条目存活期（键变即时失效由调用侧保证，TTL 只兜底回收）。
const byoTTL = 30 * time.Minute

// byoMaxEntries 硬顶：32 个并存自带端点足够，超顶逐出最旧（防异常刷键膨胀）。
const byoMaxEntries = 32

// byoChain 缓存值：装好的装饰链 + 其名（两值同源同生命周期，故收成一个结构体）。
type byoChain struct {
	model einomodel.BaseChatModel
	name  string
}

// BYOCache 自带端点链缓存（组合根单实例注入 runner；并发安全）。
//
// 缓存本体用 oekit/pkg/cache.LocalCache：TTL 判定、过期条目的惰性删除、
// 硬顶逐出都只有一份实现，不在本文件再手写一遍 map+TTL+淘汰。
//
// 语义与旧的手搓实现逐条对齐：
//   - TTL 从**写入**时起算（30min），读命中不续期；
//   - 硬顶 32 条，超顶逐出最旧（写序 FIFO + 重写提升——与旧实现「按 built
//     时间逐出最旧」同口径）；
//   - 装配失败**不落缓存**（装配错误不粘滞，下次仍尝试）。
type BYOCache struct {
	base  conf.LLMConfig
	cache *cache.LocalCache[byoChain]
}

// NewBYOCache 构造：全局 llm 配置（并发/熔断参数与平台链同源）。
func NewBYOCache(base conf.LLMConfig) *BYOCache {
	return &BYOCache{
		base: base,
		cache: cache.NewLocalCache(cache.LocalConfig[byoChain]{
			TTL:     byoTTL,
			MaxSize: byoMaxEntries,
			// 不起后台清扫协程：本仓纪律是「不引入宿主看不见的常驻件」——
			// 过期条目由读路径惰性删除回收（硬顶逐出本就兜住了条目数）。
			NoBackgroundSweep: true,
		}),
	}
}

// Chain 取/装链：spec 不可用或装配报错不落缓存（下次重试，装配错误不粘滞）。
func (c *BYOCache) Chain(ctx context.Context, cacheKey string, spec RoleSpec) (einomodel.BaseChatModel, string, error) {
	if v, ok, _ := c.cache.GetEx(ctx, cacheKey); ok && v != nil {
		return v.model, v.name, nil
	}
	m, name, err := BuildSpecChain(ctx, c.base, spec)
	if err != nil {
		return nil, "", err
	}
	_ = c.cache.Set(ctx, cacheKey, &byoChain{model: m, name: name})
	return m, name, nil
}
