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
	"sync"
	"time"

	einomodel "github.com/cloudwego/eino/components/model"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// byoTTL 条目存活期（键变即时失效由调用侧保证，TTL 只兜底回收）。
const byoTTL = 30 * time.Minute

// byoMaxEntries 硬顶：32 个并存自带端点足够，超顶逐出最旧（防异常刷键膨胀）。
const byoMaxEntries = 32

type byoEntry struct {
	model einomodel.BaseChatModel
	name  string
	built time.Time
}

// BYOCache 自带端点链缓存（组合根单实例注入 runner；并发安全）。
type BYOCache struct {
	base    conf.LLMConfig
	mu      sync.Mutex
	entries map[string]byoEntry
}

// NewBYOCache 构造：全局 llm 配置（并发/熔断参数与平台链同源）。
func NewBYOCache(base conf.LLMConfig) *BYOCache {
	return &BYOCache{base: base, entries: map[string]byoEntry{}}
}

// Chain 取/装链：spec 不可用或装配报错不落缓存（下次重试，装配错误不粘滞）。
func (c *BYOCache) Chain(ctx context.Context, cacheKey string, spec RoleSpec) (einomodel.BaseChatModel, string, error) {
	c.mu.Lock()
	if e, ok := c.entries[cacheKey]; ok && time.Since(e.built) < byoTTL {
		c.mu.Unlock()
		return e.model, e.name, nil
	}
	c.mu.Unlock()
	m, name, err := BuildSpecChain(ctx, c.base, spec)
	if err != nil {
		return nil, "", err
	}
	c.mu.Lock()
	if len(c.entries) >= byoMaxEntries {
		var oldestK string
		var oldest time.Time
		for k, e := range c.entries {
			if oldestK == "" || e.built.Before(oldest) {
				oldestK, oldest = k, e.built
			}
		}
		if oldestK != "" {
			delete(c.entries, oldestK)
		}
	}
	c.entries[cacheKey] = byoEntry{model: m, name: name, built: time.Now()}
	c.mu.Unlock()
	return m, name, nil
}
