// bq-routecheck 路由 golden 回归检查器（批次一百一十八 B 项）：golden 路由用例
// （internal/engine/scheduler/testdata/golden_routing.yaml）对指定路由表全量重放。
// 与 go test 门禁同数据源；本 CLI 的增量价值 = 指向运行时 experts/ 目录（-dir/-env）
// 校验「改了词面的运行时副本」，以及 CI 外的本地快速反馈。退出码：任一失败=1。
//
// 用法：
//
//	go run ./cmd/bq-routecheck                     # 内嵌 seed 路由表（与 go test 门禁等价）
//	go run ./cmd/bq-routecheck -dir experts        # 运行时领域包目录
//	go run ./cmd/bq-routecheck -golden <path>      # 自有用例集
package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"os"

	"gopkg.in/yaml.v3"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
)

type goldenCase struct {
	Name       string   `yaml:"name"`
	Input      string   `yaml:"input"`
	WantTarget string   `yaml:"want_target"`
	WantPlan   *bool    `yaml:"want_plan,omitempty"`
	WantSource string   `yaml:"want_source,omitempty"`
	WantAction string   `yaml:"want_action,omitempty"`
	WantNot    []string `yaml:"want_not,omitempty"`
}

type goldenFile struct {
	Cases []goldenCase `yaml:"cases"`
}

func main() {
	dir := flag.String("dir", "", "领域包根目录（缺省尝试 ./experts，不存在则回退内嵌 seed）")
	golden := flag.String("golden", "internal/engine/scheduler/testdata/golden_routing.yaml", "golden 用例集路径")
	flag.Parse()

	raw, err := os.ReadFile(*golden)
	if err != nil {
		fatalf("golden 用例读取失败: %v", err)
	}
	var gf goldenFile
	if err := yaml.Unmarshal(raw, &gf); err != nil {
		fatalf("golden 用例解析失败: %v", err)
	}

	var fsys fs.FS
	src := "内嵌 seed"
	switch {
	case *dir != "":
		if _, err := os.Stat(*dir); err != nil {
			fatalf("领域包目录 %s 不存在", *dir)
		}
		fsys, src = os.DirFS(*dir), *dir
	default:
		if _, err := os.Stat("experts"); err == nil {
			fsys, src = os.DirFS("experts"), "experts"
		} else {
			fsys = agents.SeedFS()
		}
	}
	outcome, err := agents.LoadExperts(fsys, 5)
	if err != nil {
		fatalf("领域包加载失败 [%s]: %v", src, err)
	}
	router, err := scheduler.NewIntentRouter(nil, outcome.Table)
	if err != nil {
		fatalf("路由器装配失败: %v", err)
	}

	failed := 0
	for _, c := range gf.Cases {
		dec := router.Classify(context.Background(), c.Input)
		bad := ""
		switch {
		case c.WantTarget != "" && dec.Target != c.WantTarget:
			bad = fmt.Sprintf("target=%s 期望 %s", dec.Target, c.WantTarget)
		case len(c.WantNot) > 0 && contains(c.WantNot, dec.Target):
			bad = fmt.Sprintf("target=%s 命中禁入名单", dec.Target)
		case c.WantPlan != nil && dec.WantPlan != *c.WantPlan:
			bad = fmt.Sprintf("want_plan=%v 期望 %v", dec.WantPlan, *c.WantPlan)
		case c.WantSource != "" && dec.Source != c.WantSource:
			bad = fmt.Sprintf("source=%s 期望 %s", dec.Source, c.WantSource)
		case c.WantAction != "" && dec.Action != c.WantAction:
			bad = fmt.Sprintf("action=%q 期望 %q", dec.Action, c.WantAction)
		}
		if bad != "" {
			failed++
			fmt.Printf("  ✗ %s\n      input=%q\n      %s（reason=%s）\n", c.Name, c.Input, bad, dec.Reason)
		}
	}
	if failed > 0 {
		fatalf("✗ 路由 golden 回归 %d/%d 失败 [%s]", failed, len(gf.Cases), src)
	}
	fmt.Printf("✓ 路由 golden 回归全绿 [%s]：%d cases\n", src, len(gf.Cases))
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func fatalf(format string, a ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
	os.Exit(1)
}
