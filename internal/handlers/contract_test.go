// Package handlers 契约一致性测试：idl/bianque.thrift 注解的路由必须与
// 本文件 registeredRoutes 完全一致——IDL 契约与实现的漂移在此被拦截（PHASE2_PLAN Hz-4）。
// 注：method 统一小写（与 IDL api.get/api.post 捕获值一致）。
package handlers

import (
	"bufio"
	"os"
	"regexp"
	"strings"
	"testing"
)

// registeredRoutes 当前实际注册的 JSON API 路由（与 main/handlers Register 同步维护；
// SSE / Markdown 直出 / console 为 custom 路由，不在 IDL 契约内，不列于此）。
var registeredRoutes = []string{
	"get /api/v1/sessions",
	"post /api/v1/sessions",
	"get /api/v1/sessions/:session_id",
	"post /api/v1/sessions/:session_id/input",
	"get /api/v1/approvals/:approval_id",
	"post /api/v1/approvals/:approval_id/decide",
	// get /api/v1/cases/:case_id/report 为 Markdown 直出 custom 路由，不在 IDL 契约内
}

// customRoutes custom 路由（不参与 IDL 契约比对）：
// SSE（流式直写）与 Markdown 报告（非 JSON 信封）。
var customRoutes = map[string]bool{
	"get /api/v1/sessions/:session_id/events": true,
	"get /api/v1/cases/:case_id/report":       true,
}

// parseIDLRoutes 解析 idl/bianque.thrift 的 service 方法注解，
// 返回 method+path 归一集合（method 小写）。
// 仅识别 (api.get="/...") 与 (api.post="/...")。
func parseIDLRoutes(t *testing.T) map[string]bool {
	const idlPath = "../../idl/bianque.thrift"
	f, err := os.Open(idlPath)
	if err != nil {
		t.Skipf("IDL 不存在（%v），跳过契约一致性检查", err)
	}
	defer f.Close()

	routes := map[string]bool{}
	scanner := bufio.NewScanner(f)
	re := regexp.MustCompile(`\(api\.(get|post)="(/[^"]+)"\)`)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.Contains(line, "custom 路由") || strings.Contains(line, "例外") {
			continue
		}
		if m := re.FindStringSubmatch(line); m != nil {
			r := strings.ToLower(m[1]) + " " + normalizePath(m[2])
			if !customRoutes[r] {
				routes[r] = true
			}
		}
	}
	return routes
}

func normalizePath(p string) string { return p }

// TestContractRoutesRegistered IDL 契约与实际注册路由双向一致
// （多、少、改任何一侧都算漂移并报错）。
func TestContractRoutesRegistered(t *testing.T) {
	idl := parseIDLRoutes(t)
	registered := map[string]bool{}
	for _, r := range registeredRoutes {
		registered[r] = true
	}
	missing := []string{}
	orphan := []string{}
	for r := range registered {
		if !idl[r] {
			orphan = append(orphan, r)
		}
	}
	for r := range idl {
		if !registered[r] {
			missing = append(missing, r)
		}
	}
	if len(orphan) > 0 {
		t.Errorf("已注册但契约缺失: %v", orphan)
	}
	if len(missing) > 0 {
		t.Errorf("契约声明但未注册: %v", missing)
	}
}
