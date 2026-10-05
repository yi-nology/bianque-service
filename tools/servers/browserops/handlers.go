// handlers.go — browserops 八工具的 handler 面（browserops.go 为管理器/守卫）。
// 输入解析/裁剪在此收口；chromedp v0.19 泛型 Action[T] 逐 Run 串联。
package browserops

import (
	"context"
	"encoding/base64"
	"fmt"
	"time"

	"git.enjoye.top/enjoydream/bianque/tools/serverkit"

	"github.com/chromedp/chromedp"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// browser_open。
func (mm *manager) openHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		rawURL, err := req.RequireString("url")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		u, err := normalizeURL(rawURL)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		timeout, err := clampTimeout(req.GetString("timeout_seconds", ""), openTimeoutDefault, openTimeoutCap)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		tab, err := mm.newTab()
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		deadline := time.Now().Add(timeout)
		if _, terr := runTab[chromedp.Void](tab, deadline, chromedp.Navigate(u)); terr != nil {
			_ = mm.dropTab(tab.id)
			return mcp.NewToolResultError(fmt.Sprintf("导航失败: %v", terr)), nil
		}
		if _, terr := runTab[chromedp.Void](tab, deadline, chromedp.WaitVisible(chromedp.CSS("body"))); terr != nil {
			_ = mm.dropTab(tab.id)
			return mcp.NewToolResultError(fmt.Sprintf("页面渲染等待失败（预算 %v）: %v", timeout, terr)), nil
		}
		title, terr := runTab[string](tab, deadline, chromedp.Title())
		if terr != nil {
			_ = mm.dropTab(tab.id)
			return mcp.NewToolResultError(fmt.Sprintf("标题读取失败: %v", terr)), nil
		}
		loc, _ := runTab[string](tab, deadline, chromedp.Location())
		tab.url, tab.title = loc, title
		return serverkit.Structured(map[string]any{
			"tab_id": tab.id, "url": loc, "title": title,
		}), nil
	}
}

// browser_content。
func (mm *manager) contentHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, err := req.RequireString("tab_id")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		tab, err := mm.getTab(id)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		maxChars := clampInt(req.GetString("max_chars", ""), defaultContentChars, 100, maxContentChars)
		deadline := time.Now().Add(opTimeoutDefault)
		text, err := runTab[string](tab, deadline, chromedp.Evaluate[string](
			`document.body ? document.body.innerText : ""`))
		if err != nil {
			_ = mm.dropTab(tab.id)
			return mcp.NewToolResultError(fmt.Sprintf("正文抽取失败（tab 已回收重开）: %v", err)), nil
		}
		title, _ := runTab[string](tab, deadline, chromedp.Title())
		loc, _ := runTab[string](tab, deadline, chromedp.Location())
		return serverkit.Structured(map[string]any{
			"url": loc, "title": title, "text": truncateRunes(text, maxChars),
		}), nil
	}
}

// browser_screenshot。
func (mm *manager) screenshotHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, err := req.RequireString("tab_id")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		tab, err := mm.getTab(id)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		quality := clampInt(req.GetString("quality", ""), 75, 10, 100)
		viewportOnly := wantBool(req.GetString("viewport_only", ""))
		deadline := time.Now().Add(opTimeoutCap)
		var shot []byte
		format := "jpeg"
		if viewportOnly {
			if shot, err = runTab[[]byte](tab, deadline, chromedp.CaptureScreenshot()); err != nil {
				return mcp.NewToolResultError(fmt.Sprintf("截图失败: %v", err)), nil
			}
			format = "png"
		} else {
			if shot, err = runTab[[]byte](tab, deadline, chromedp.FullScreenshot(quality)); err != nil {
				return mcp.NewToolResultError(fmt.Sprintf("截图失败: %v", err)), nil
			}
		}
		return serverkit.Structured(map[string]any{
			"format": format, "bytes": len(shot),
			"base64": base64.StdEncoding.EncodeToString(shot),
		}), nil
	}
}

// browser_tabs。
func (mm *manager) tabsHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		mm.mu.Lock()
		type row struct {
			TabID       string `json:"tab_id"`
			URL         string `json:"url"`
			Title       string `json:"title"`
			IdleSeconds int64  `json:"idle_seconds"`
		}
		rows := make([]row, 0, len(mm.tabs))
		for id, t := range mm.tabs {
			rows = append(rows, row{TabID: id, URL: t.url, Title: t.title,
				IdleSeconds: int64(time.Since(t.lastUsed).Seconds())})
		}
		mm.mu.Unlock()
		return serverkit.Structured(map[string]any{"tabs": rows}), nil
	}
}

// browser_close。
func (mm *manager) closeHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, err := req.RequireString("tab_id")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if err := mm.dropTab(id); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return serverkit.Structured(map[string]any{"closed": true, "tab_id": id}), nil
	}
}

// browser_click。
func (mm *manager) clickHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, err := req.RequireString("tab_id")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		sel, err := req.RequireString("selector")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		tab, err := mm.getTab(id)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		timeout, err := clampTimeout(req.GetString("timeout_seconds", ""), opTimeoutDefault, opTimeoutCap)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if _, err := runTab[chromedp.Void](tab, time.Now().Add(timeout), chromedp.Click(chromedp.CSS(sel))); err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("点击失败（selector %q）: %v", sel, err)), nil
		}
		return serverkit.Structured(map[string]any{"clicked": true, "tab_id": id, "selector": sel}), nil
	}
}

// browser_type。
func (mm *manager) typeHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, err := req.RequireString("tab_id")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		sel, err := req.RequireString("selector")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		text, err := req.RequireString("text")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		tab, err := mm.getTab(id)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		if wantBool(req.GetString("submit", "")) {
			text += "\n" // chromedp SendKeys 将 \n 映射为 Enter（表单提交）
		}
		if _, err := runTab[chromedp.Void](tab, time.Now().Add(opTimeoutDefault), chromedp.SendKeys(chromedp.CSS(sel), text)); err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("输入失败（selector %q）: %v", sel, err)), nil
		}
		return serverkit.Structured(map[string]any{"typed": true, "tab_id": id, "selector": sel}), nil
	}
}

// browser_eval。
func (mm *manager) evalHandler() server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, err := req.RequireString("tab_id")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		expr, err := req.RequireString("expression")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		tab, err := mm.getTab(id)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		// JSON.stringify 包裹：任意返回值统一串行化（循环引用/undefined 由 JS 侧 try/catch 兜底）。
		out, err := runTab[string](tab, time.Now().Add(opTimeoutDefault), chromedp.Evaluate[string](
			`(() => { try { return JSON.stringify(`+expr+`); } catch (e) { return JSON.stringify({__eval_error: String(e)}); } })()`))
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("JS 执行失败: %v", err)), nil
		}
		return serverkit.Structured(map[string]any{"tab_id": id, "value_json": out}), nil
	}
}
