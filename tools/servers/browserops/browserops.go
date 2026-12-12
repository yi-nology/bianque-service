// Package browserops 浏览器自动化 server（批次一百四十八，OPENOCTA §7.5-③ 行动
// 面）：chromedp 驱动无头 Chromium——JS 单页应用渲染取证（正文/截图）是纯 HTTP
// 采集（datasources/a2ax）够不着的面。工具分档按 tools 契约：只读档 open/content/
// screenshot/tabs/close（采集与本地会话管理，serverkit.ReadOnly）；执行档 click/
// type/eval（改变页面状态/JS 执行——eval 最高危，无注解=平台审批/policy 闸覆盖）。
//
// 生命周期：浏览器惰性首启（首个工具调用才拉起——tools/list/selfcheck 零浏览器
// 依赖，e2e 编目面断言不需要 Chromium）；Chromium 二进制解析=BQ_BROWSER_PATH 显式
// 指定 > 系统常见路径（chromedp 默认探测）——不做运行时下载（部署机 chromium 经
// 包管理器安装是运维常态，供应链面比运行时下载小）；tab 空闲 5 分钟回收；单 server
// 进程单浏览器实例。
//
// 守卫：仅 http(s)（file://ftp:// 拒——本地文件面不经浏览器出，a2ax 同款先例）。
// 已知边界（v1 如实声明）：①内网地址不拦——内网控制台恰是主诊断对象，闸在 conf
// 启用+平台审批层，不在工具层臆造网段策略；②依赖活性教训：原选型 go-rod 源仓在
// GitHub 消失（org 清空/repo 404/ssh not found 三路实证，三家代理回源同步失败）
// ——改 chromedp v0.19.1 精确锁版（源仓活+代理缓存可得，sdk 消失风险=锁版文化
// 的活教材）；③chromedp 不做浏览器下载，fresh 部署需先装 chromium；④v0.19 子
// ctx cancel 卡死 target 动作队列（runTab 处注明实证）——per-call 超时走竞速不
// 走 ctx cancel，超时的 tab 一律回收重开。
package browserops

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"git.enjoye.top/enjoydream/bianque/tools/serverkit"

	"github.com/chromedp/chromedp"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/oagentkit/textx/textutil"
	"github.com/oekit/pkg/convert"
)

const (
	openTimeoutDefault  = 45 * time.Second
	openTimeoutCap      = 120 * time.Second
	opTimeoutDefault    = 20 * time.Second
	opTimeoutCap        = 60 * time.Second
	tabIdleTTL          = 5 * time.Minute // tab 空闲回收
	gcInterval          = time.Minute
	maxContentChars     = 50000 // content 单次抽取上限（rune）
	defaultContentChars = 8000
)

// Register 注册八件工具（catalog 组合根消费）：五只读+三执行。
func Register(r *serverkit.Registrar) {
	r.Add(mcp.NewTool("browser_open",
		serverkit.ReadOnly(),
		mcp.WithDescription(`Open a new browser tab and navigate to a URL (headless Chromium).
Waits for the page body to render, returns tab_id plus final URL/title after redirects.
Use browser_content/browser_screenshot on the tab_id for extraction. A JS-heavy SPA needs
this instead of plain HTTP fetch. Args: url - http(s) only; timeout_seconds - optional
navigation budget (default 45, cap 120).`),
		mcp.WithString("url", mcp.Required(), mcp.Description("http(s) URL to open")),
		mcp.WithString("timeout_seconds", mcp.Description("navigation budget in seconds (default 45, cap 120)")),
	), m.openHandler())

	r.Add(mcp.NewTool("browser_content",
		serverkit.ReadOnly(),
		mcp.WithDescription(`Extract rendered text content from an open browser tab (post-JS DOM).
Returns url/title/text. This is the SPA-safe alternative to raw HTTP fetch.
Args: tab_id - from browser_open; max_chars - optional truncation (default 8000, cap 50000).`),
		mcp.WithString("tab_id", mcp.Required(), mcp.Description("tab id from browser_open")),
		mcp.WithString("max_chars", mcp.Description("text truncation limit (default 8000, cap 50000)")),
	), m.contentHandler())

	r.Add(mcp.NewTool("browser_screenshot",
		serverkit.ReadOnly(),
		mcp.WithDescription(`Capture a screenshot of an open browser tab (JPEG, base64-encoded).
Default captures the full page; set viewport_only=true for the visible viewport only.
Args: tab_id - from browser_open; quality - JPEG quality 10-100 (default 75);
viewport_only - optional (default false = full page).`),
		mcp.WithString("tab_id", mcp.Required(), mcp.Description("tab id from browser_open")),
		mcp.WithString("quality", mcp.Description("JPEG quality 10-100 (default 75)")),
		mcp.WithString("viewport_only", mcp.Description("true = visible viewport only (default full page)")),
	), m.screenshotHandler())

	r.Add(mcp.NewTool("browser_tabs",
		serverkit.ReadOnly(),
		mcp.WithDescription(`List open browser tabs with their ids, URLs, titles and idle seconds.
Tabs idle for over 5 minutes are garbage-collected automatically.`),
	), m.tabsHandler())

	r.Add(mcp.NewTool("browser_close",
		serverkit.ReadOnly(),
		mcp.WithDescription(`Close an open browser tab and free its resources (no effect on the
target system — local session only). Args: tab_id - from browser_open.`),
		mcp.WithString("tab_id", mcp.Required(), mcp.Description("tab id from browser_open")),
	), m.closeHandler())

	r.Add(mcp.NewTool("browser_click",
		mcp.WithDescription(`Click an element on an open browser tab (EXECUTE: changes page state).
CSS selector is resolved against the tab's current DOM. Args: tab_id - from browser_open;
selector - CSS selector; timeout_seconds - optional wait budget (default 20, cap 60).`),
		mcp.WithString("tab_id", mcp.Required(), mcp.Description("tab id from browser_open")),
		mcp.WithString("selector", mcp.Required(), mcp.Description("CSS selector of the element to click")),
		mcp.WithString("timeout_seconds", mcp.Description("wait budget in seconds (default 20, cap 60)")),
	), m.clickHandler())

	r.Add(mcp.NewTool("browser_type",
		mcp.WithDescription(`Type text into an input element on an open browser tab (EXECUTE).
Set submit=true to press Enter after typing (form submit). Args: tab_id; selector - CSS
selector of the input; text - text to type; submit - optional (default false).`),
		mcp.WithString("tab_id", mcp.Required(), mcp.Description("tab id from browser_open")),
		mcp.WithString("selector", mcp.Required(), mcp.Description("CSS selector of the input element")),
		mcp.WithString("text", mcp.Required(), mcp.Description("text to type")),
		mcp.WithString("submit", mcp.Description("true = press Enter after typing (default false)")),
	), m.typeHandler())

	r.Add(mcp.NewTool("browser_eval",
		mcp.WithDescription(`Evaluate a JavaScript expression in the open browser tab (EXECUTE, the
most powerful browser tool — the expression runs with the page's origin and privileges).
The result is JSON.stringify-ed before returning. Args: tab_id; expression - JS expression.`),
		mcp.WithString("tab_id", mcp.Required(), mcp.Description("tab id from browser_open")),
		mcp.WithString("expression", mcp.Required(), mcp.Description("JavaScript expression to evaluate")),
	), m.evalHandler())
}

// ── 浏览器/tab 管理器 ─────────────────────────────────────────────────────────

type tabEntry struct {
	id       string
	ctx      context.Context
	cancel   context.CancelFunc
	url      string
	title    string
	created  time.Time
	lastUsed time.Time
}

// manager 单进程单浏览器：惰性首启 + tab 注册表 + 空闲回收。
type manager struct {
	mu         sync.Mutex
	allocCtx   context.Context
	allocStop  context.CancelFunc
	browser    context.Context // 浏览器分配根（nil=未启动）
	browserErr error
	tabs       map[string]*tabEntry
	nextID     int
	gcOnce     sync.Once
}

var m = &manager{tabs: map[string]*tabEntry{}}

// browserOpts 从环境装配 allocator 选项（BQ_BROWSER_PATH/BQ_BROWSER_HEADLESS）。
func browserOpts() []chromedp.ExecAllocatorOption {
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", strings.TrimSpace(osGetenv("BQ_BROWSER_HEADLESS")) != "0"),
	)
	if p := strings.TrimSpace(osGetenv("BQ_BROWSER_PATH")); p != "" {
		opts = append(opts, chromedp.ExecPath(p))
	}
	return opts
}

// osGetenv 环境读取间接层（单测缝合点）。
var osGetenv = os.Getenv

// ensureBrowser 惰性首启（返回浏览器分配根；失败错误缓存显形——每次调用重试拉起）。
func (mm *manager) ensureBrowser() (context.Context, error) {
	mm.mu.Lock()
	defer mm.mu.Unlock()
	if mm.browser != nil {
		return mm.browser, nil
	}
	allocCtx, stop := chromedp.NewExecAllocator(context.Background(), browserOpts()...)
	browserCtx, _ := chromedp.NewContext(allocCtx)
	// 触发浏览器进程拉起（空目标跑一次最小动作；失败即显形——坏路径/无 chromium）。
	if _, err := chromedp.Run(browserCtx, chromedp.Title()); err != nil {
		stop()
		mm.browserErr = err
		return nil, fmt.Errorf("浏览器拉起失败（检查 chromium 安装或 BQ_BROWSER_PATH）: %w", err)
	}
	mm.allocCtx, mm.allocStop, mm.browser = allocCtx, stop, browserCtx
	mm.browserErr = nil
	mm.gcOnce.Do(func() { go mm.gcLoop() })
	return mm.browser, nil
}

// newTab 开新 tab（浏览器首启随取）。
func (mm *manager) newTab() (*tabEntry, error) {
	browser, err := mm.ensureBrowser()
	if err != nil {
		return nil, err
	}
	mm.mu.Lock()
	defer mm.mu.Unlock()
	tctx, tcancel := chromedp.NewContext(browser)
	mm.nextID++
	id := fmt.Sprintf("t%d", mm.nextID)
	entry := &tabEntry{id: id, ctx: tctx, cancel: tcancel, created: time.Now(), lastUsed: time.Now()}
	mm.tabs[id] = entry
	return entry, nil
}

// getTab 取 tab 并刷新使用时间。
func (mm *manager) getTab(id string) (*tabEntry, error) {
	mm.mu.Lock()
	defer mm.mu.Unlock()
	t, ok := mm.tabs[id]
	if !ok {
		return nil, fmt.Errorf("tab %q 不存在或已回收（browser_tabs 可查在册清单）", id)
	}
	t.lastUsed = time.Now()
	return t, nil
}

// dropTab 摘除并关闭 tab（close 工具/GC 共用）。
func (mm *manager) dropTab(id string) error {
	mm.mu.Lock()
	t, ok := mm.tabs[id]
	if ok {
		delete(mm.tabs, id)
	}
	mm.mu.Unlock()
	if !ok {
		return fmt.Errorf("tab %q 不存在或已回收", id)
	}
	if err := chromedp.Cancel(t.ctx); err != nil {
		t.cancel() // 兜底强收
	}
	return nil
}

// gcLoop tab 空闲回收（1 分钟扫一轮，空闲超 5 分钟关闭）。
func (mm *manager) gcLoop() {
	ticker := time.NewTicker(gcInterval)
	defer ticker.Stop()
	for range ticker.C {
		mm.mu.Lock()
		var expired []string
		for id, t := range mm.tabs {
			if time.Since(t.lastUsed) > tabIdleTTL {
				expired = append(expired, id)
			}
		}
		victims := make([]*tabEntry, 0, len(expired))
		for _, id := range expired {
			victims = append(victims, mm.tabs[id])
			delete(mm.tabs, id)
		}
		mm.mu.Unlock()
		for _, t := range victims {
			_ = chromedp.Cancel(t.ctx)
			t.cancel()
		}
	}
}

// runTab 单 tab 动作执行（外部超时竞速口径）。chromedp v0.19 实证：跑过 query
// （WaitVisible）的 WithTimeout 子 ctx 一旦 cancel 会卡死该 target 的动作队列
// （后续所有动作永久排队超时）——故 per-tab 只持一个长命 ctx（dropTab/GC 时唯一
// 一次 cancel），每调用超时改为竞速：超时即判定 tab 已不可靠，调用方回收重开。
func runTab[T any](tab *tabEntry, deadline time.Time, a chromedp.Action[T]) (T, error) {
	type outcome struct {
		v   T
		err error
	}
	remain := time.Until(deadline)
	if remain <= 0 {
		remain = time.Second
	}
	ch := make(chan outcome, 1)
	go func() {
		v, err := chromedp.Run(tab.ctx, a)
		ch <- outcome{v, err}
	}()
	select {
	case o := <-ch:
		return o.v, o.err
	case <-time.After(remain):
		var zero T
		return zero, fmt.Errorf("动作超时（预算 %v 内未完成；tab 已判不可靠）", remain.Round(time.Millisecond))
	}
}

// ── 守卫 ─────────────────────────────────────────────────────────────────────

// normalizeURL 仅放行 http(s)（file://ftp:// 拒——本地文件面不经浏览器出）。
func normalizeURL(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return "", errors.New("url 必填")
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return "", fmt.Errorf("仅支持 http(s) 地址（拒 %q——file/本地面不经浏览器出）", truncateStr(u, 60))
	}
	pu, err := url.Parse(u)
	if err != nil || pu.Host == "" {
		return "", fmt.Errorf("url 非法: %q", truncateStr(u, 60))
	}
	return u, nil
}

// truncateStr rune 截断 + 省略号（口径单源 = textutil.TruncEllipsis，批次四百七十九收编）。
func truncateStr(s string, n int) string { return textutil.TruncEllipsis(s, n) }

// truncateRunes rune 截断 + 「…（截断）」尾注（口径单源 = textutil.TruncWithNote，
// 批次四百七十九收编；handlers.go 消费。textx v0.15 TruncNote→TruncWithNote 更名跟进）。
func truncateRunes(s string, n int) string { return textutil.TruncWithNote(s, n, "截断") }

// clampTimeout 秒数入参 → 有界时长（默认档/上限档统一收口）。
func clampTimeout(raw string, def, cap time.Duration) (time.Duration, error) {
	if strings.TrimSpace(raw) == "" {
		return def, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return def, nil
	}
	d := time.Duration(n) * time.Second
	if d > cap {
		return cap, nil
	}
	return d, nil
}

// clampInt 字符串入参 → 有界整数（解析口径单源 = oekit/pkg/convert，钳制用
// builtin min/max；空串/非法串取缺省）。
func clampInt(raw string, def, lo, hi int) int {
	return max(lo, min(hi, convert.Str2Int(strings.TrimSpace(raw), def)))
}

func wantBool(raw string) bool {
	return strings.EqualFold(strings.TrimSpace(raw), "true") || strings.TrimSpace(raw) == "1"
}
