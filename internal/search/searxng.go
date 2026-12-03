package search

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/oagentkit/tools/websearch"

	"git.enjoye.top/enjoydream/bianque/internal/egress"
)

// Searxng SearXNG 自建实例客户端（零 API key、零调用成本；接口见 Service，
// 商业后端后续按同接口接入）。
//
// # 检索本体在上游（oagentkit/tools/websearch）
//
// 本仓只留两件自己的东西：
//
//  1. **热更**（批次二百治理面）：设置页保存即生效（UpdateEndpoint），
//     且与正在进行的检索并发安全——故用「不可变客户端 + 指针换手」：
//     换手时**新建**客户端（HTTP 连接池沿用），在途请求继续用旧客户端，
//     旧客户端此后不再被改写 → 无需在检索期间持锁。
//  2. **工具契约**（AsTool）：注册一次、长期复用，故闭包必须读**当前**端点
//     （上游 AsTool 闭包绑的是它自己的客户端实例，热更换手后仍指旧实例），
//     且错误契约须与本仓其它内置工具一致（失败返回可降级文本，不中止整轮）。
type Searxng struct {
	mu    sync.Mutex
	inner *websearch.Searxng
	// DefaultTopK 检索条数上限（boot 期由装配面直赋；运行期经 UpdateEndpoint 热更）。
	// 读取一律经 current()（锁内）——热更与检索并发安全。
	DefaultTopK int
}

// Option 检索客户端的装配选项。
type Option func(*options)

type options struct {
	fixture bool // 测试夹具缝：放行回环
}

// WithTestFixture 测试夹具缝：放行回环（httptest 跑在 127.0.0.1，而拨号守卫按
// 「回环=危险」判——不放开，测试会以「检索失败」的形式假红，issue #6 坑 1）。
//
// **守卫仍在**——只是放行面放宽（云元数据/链路本地段仍恒拒）。
// 生产路径不得使用：它等于把出站防线在这个面上打开。
func WithTestFixture() Option {
	return func(o *options) { o.fixture = true }
}

// NewSearxng 构造（timeout 为单次检索上限；≤0 用 10s 兜底）。
func NewSearxng(baseURL string, timeout time.Duration, opts ...Option) *Searxng {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	return &Searxng{inner: newClient(baseURL, timeout, 5, o.fixture), DefaultTopK: 5}
}

// newClient 造一个不可变的检索客户端（上游件；Language 缺省 zh-CN 与旧实现一致）。
func newClient(baseURL string, timeout time.Duration, topK int, fixture bool) *websearch.Searxng {
	c := websearch.NewSearxng(strings.TrimRight(strings.TrimSpace(baseURL), "/"), timeout)
	// 拨号层守卫（SSRF）：写面在设置页过闸（Search 面），这里把同一份放行面
	// 落到建连那一刻——写面是按 URL 判的，拨号层是按连接判的，两层同口径才
	// 闭合「写面校验 → 实际拨号」之间的 DNS rebinding 窗口。
	policy := egress.Search
	if fixture {
		policy = egress.TestFixture()
	}
	c.HTTP = policy.MustClient(&http.Client{Timeout: timeout})
	c.Language = "zh-CN" // 与旧实现同口径（中文检索结果）
	c.DefaultTopK = topK
	return c
}

// UpdateEndpoint 治理面热更（设置页保存即生效）。
//
// 换手式实现：**新建**客户端再换指针——在途请求继续用旧客户端（不被打断），
// 旧客户端此后不再被改写，故检索路径无需持锁（热更与检索天然不冲突）。
func (s *Searxng) UpdateEndpoint(baseURL string, topK int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := *s.inner // 拷贝当前配置（HTTP client 沿用，连接池不断）
	next.BaseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	s.inner = &next
	if topK > 0 {
		// 防御（批次四百七十二）：写面（UpdateGovernance）已拒 top_k<1，
		// 这里只拦非治理面直调。0 不再是「缺省」信号——缺省归一在 govBase。
		s.DefaultTopK = topK
	}
}

// current 取当前客户端与 topK（锁内读；热更与检索并发安全）。
func (s *Searxng) current() (*websearch.Searxng, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inner, s.DefaultTopK
}

// Search 实现 Service。HTTP 非 200 / 响应非 JSON（实例未开 json format 时返回 HTML）一律报错。
func (s *Searxng) Search(ctx context.Context, query string, topK int) ([]Result, error) {
	inner, _ := s.current()
	return inner.Search(ctx, query, topK)
}

// searchIn web_search 工具入参（utils.InferTool 自动推导 schema）。
type searchIn struct {
	Query string `json:"query" jsonschema:"检索 query，用运维/技术术语（可中英文）"`
}

// AsTool 把检索包成 web_search 内置工具（platform/websearch 专用；与 rag.AsTool 同形态）。
//
// 闭包每次调用都取**当前**客户端（热更后立即生效）；失败返回模型可读文本
// （agent 可自行降级/换路），不上抛框架错误通道中止整个 agent 运行——
// 与 rag.AsTool 同一错误契约。
func (s *Searxng) AsTool() tool.BaseTool {
	t, err := utils.InferTool("web_search",
		"检索公开资料（SearXNG）。返回按相关度排序的结果列表（标题/URL/摘要）。用于概念、方法论类问题的事实核查。",
		func(ctx context.Context, in *searchIn) (string, error) {
			_, topK := s.current()
			results, err := s.Search(ctx, in.Query, topK)
			if err != nil {
				return "检索失败：" + err.Error() + "。可稍后重试或改用已有信息作答。", nil
			}
			if len(results) == 0 {
				return "未检索到相关公开资料。", nil
			}
			var b strings.Builder
			for i, r := range results {
				b.WriteString(strconv.Itoa(i+1) + ". " + r.Title + "\n   " + r.URL + "\n   " + r.Snippet + "\n\n")
			}
			return b.String(), nil
		})
	if err != nil {
		panic("searxng: 构建 web_search 工具失败: " + err.Error()) // 静态 schema，构造失败即编程错误
	}
	return t
}
