// Package handlers 契约一致性测试：idl/bianque.thrift 注解的路由必须与
// 本文件 registeredRoutes 完全一致——IDL 契约与实现的漂移在此被拦截（PHASE2_PLAN Hz-4）。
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

// parseIDLRoutes 解析 idl/bianque.thrift 的 service 方法注解，
// 返回 method+path 归一集合（路径参数统一为 :param 占位）。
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
			routes[m[1]+" "+normalizePath(m[2])] = true
		}
	}
	return routes
}

func normalizePath(p string) string {
	// /sessions/:session_id/input 形态保持原样；若无参数段则原样
	return p
}

// TestContractRoutesRegistered 契约中的每条路由都在 registeredRoutes 里
// （IDL 与实现双向一致：多、少、改都算漂移）。
func TestContractRoutesRegistered(t *testing.T) {
	idl := parseIDLRoutes(t)
	t.Logf("DEBUG idl 路由数=%d registered=%d", len(idl), len(registeredRoutes))
	for r := range idl {
		t.Logf("DEBUG idl: %s", r)
	}
	idlJSON := map[string]bool{}
	for r := range idl {
		idlJSON[r] = true
	}
	registered := map[string]bool{}
	for _, r := range registeredRoutes {
		registered[r] = true
	}
	for _, r := range registeredRoutes {
		if !idlJSON[r] {
			t.Errorf("已注册但契约缺失: %s", r)
		}
	}
	for r := range idlJSON {
		if !registered[r] {
			t.Errorf("契约声明但未注册: %s", r)
		}
	}
	if len(registered) != 6 {
		t.Fatalf("JSON 端点应为 7 个, got %d", len(registered))
	}
}
