package extapi

import (
	"embed"
	"io/fs"
	"net/http"
	"time"
)

// assets 挂件静态件（脚本 + 样式 + 演示页）。
//
// ⭐ 为什么是**仓内静态件**而不是前端构建产物：挂件的交付形态是「别的程序引一个
// <script>」⇒ 必须**零构建、零 node_modules、单文件可拷**。挂进扁鹊控制台的
// pnpm 构建链会让「拷一个文件就能用」这件事当场作废（还要跑构建、还要发版）。
//
//go:embed assets/widget.js assets/widget.css assets/demo.html
var assets embed.FS

// handleWidgetJS 挂件脚本（公开：宿主页面要先取到脚本，才谈填 token）。
func (s *Server) handleWidgetJS(w http.ResponseWriter, _ *http.Request) {
	data, err := assets.ReadFile("assets/widget.js")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "挂件脚本缺失"})
		return
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}

// handleWidgetCSS 挂件样式（公开；脚本按同源规则自动挂载）。
func (s *Server) handleWidgetCSS(w http.ResponseWriter, _ *http.Request) {
	data, err := assets.ReadFile("assets/widget.css")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "挂件样式缺失"})
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}

// handleDemo 演示页（公开）：看挂件长什么样 + 抄嵌入片段。
func (s *Server) handleDemo(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	data, err := assets.ReadFile("assets/demo.html")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "演示页缺失"})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}

// handleMeta 探活（版本 + 形态名；给宿主程序做健康检查）。
func (s *Server) handleMeta(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"service": "bianque-ext",
		"version": Version,
		"time":    s.now().UTC().Format(time.RFC3339),
	})
}

// assetsFS 静态件只读视图（测试用：确认嵌入件齐全）。
func assetsFS() fs.FS { return assets }
