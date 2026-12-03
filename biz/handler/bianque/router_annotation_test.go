// Package bianque_test 路由注解面一致性测试：`@router` 注解 ↔ 生成 router
// 实际注册的运行时路由，双向一致。
//
// 背景：本仓路由有**三份面**——① IDL 声明面（idl/*.thrift）② 运行时注册面
// （biz/router/bianque，由 hz 从 IDL 生成）③ handler 上的 `@router` 注解面
// （手写注释，是开发者找端点时**最先读到的**那份）。
//
// ①② 由既有 TestContractRoutesRegistered 覆盖（漂移面收敛为「IDL ↔ 生成产物」）。
// 但③ 是**手写**的、无机器校验的第三份真相——实测已漂移：注解写
// `POST /api/v1/experts/:slug/enabled` 而真实路由是 `POST /api/v1/experts/enabled`
// （slug 走 body 不走 path）；注解写 `DELETE /api/v1/knowledge/doc` 而真实路由是
// `POST /api/v1/knowledge/doc/delete`（**方法与路径都错**）。照注解调接口 = 404。
//
// 本用例把③也接上执行体：注解面漂移（指向不存在的路由 / 真实路由缺注解）一律红。
// 判据用**归一化路径**（`:param` → `:x`），参数名不同不算漂移（只挡结构与方法的差异）。
package bianque_test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/cloudwego/hertz/pkg/app/server"

	router "git.enjoye.top/enjoydream/bianque/biz/router/bianque"
)

// annotationRe 匹配 handler 上的路由注解：// @router /api/v1/xxx [GET]
var annotationRe = regexp.MustCompile(`@router\s+(\S+)\s+\[(\w+)\]`)

// pathParamRe 匹配路径参数段（:session_id / :slug / :id）。
var pathParamRe = regexp.MustCompile(`:[a-zA-Z_][a-zA-Z0-9_]*`)

// normRoutePath 归一化路径：路径参数名抹平成 :x，末尾斜杠去掉。
// 归一化是**刻意放宽参数名**——真实路由的参数名由 hz 生成（`:session_id`），
// 注解里写成 `:id` 或 `:slug` 属可读性差异，不是漂移；但路径结构或方法不同是漂移。
func normRoutePath(p string) string {
	p = pathParamRe.ReplaceAllString(p, ":x")
	return strings.TrimSuffix(p, "/")
}

// routeKey 组成比较键：method + 空格 + 归一化路径（method 统一大写）。
func routeKey(method, path string) string {
	return strings.ToUpper(method) + " " + normRoutePath(path)
}

// parseHandlerAnnotations 扫 handler 包内所有非测试 Go 文件的 @router 注解，
// 返回 key → 出现位置（file:line）的映射。
func parseHandlerAnnotations(t *testing.T) map[string][]string {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("读 handler 目录失败: %v", err)
	}
	ann := map[string][]string{}
	total := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(".", name))
		if err != nil {
			t.Fatalf("读 %s 失败: %v", name, err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			m := annotationRe.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			total++
			key := routeKey(m[2], m[1])
			ann[key] = append(ann[key], fmt.Sprintf("%s:%d", name, i+1))
		}
	}
	if total == 0 {
		t.Fatalf("解析到 0 条 @router 注解——解析逻辑失效或注解面被清空（门禁不得静默放行）")
	}
	t.Logf("@router 注解 %d 条（去重后 %d 个 key）", total, len(ann))
	return ann
}

// TestRouterAnnotationsMatchRuntimeRoutes 注解面 ↔ 运行时注册面双向一致。
//
// 方向一（注解 → 运行时）：注解指向的路由**不存在** = 照注解调接口必然 404。
// 方向二（运行时 → 注解）：真实路由**没有注解** = 注解面这份人读索引不完整，
// 开发者按注解找不到该端点（新增路由忘写注解即漂移）。
func TestRouterAnnotationsMatchRuntimeRoutes(t *testing.T) {
	ann := parseHandlerAnnotations(t)

	h := server.New()
	router.Register(h)
	registered := map[string]bool{}
	for _, r := range h.Routes() {
		registered[routeKey(r.Method, r.Path)] = true
	}
	if len(registered) == 0 {
		t.Fatal("运行时注册路由为 0 条——router 注册失效或路由表解析异常")
	}

	orphan := []string{}  // 注解声明但运行时不存在
	missing := []string{} // 运行时已注册但注解缺失
	for key, locs := range ann {
		if !registered[key] {
			orphan = append(orphan, key+"  <- "+strings.Join(locs, ", "))
		}
	}
	for key := range registered {
		if _, ok := ann[key]; !ok {
			missing = append(missing, key)
		}
	}
	if len(orphan) > 0 || len(missing) > 0 {
		sort.Strings(orphan)
		sort.Strings(missing)
		t.Errorf("路由注解面漂移：\n  注解指向的路由不存在（照注解调用必然 404）%v\n  运行时已注册但缺 @router 注解%v",
			orphan, missing)
	}
}
