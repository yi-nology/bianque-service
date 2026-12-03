package guardcheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/tooling/repolayout"
)

// TestRepoGate 仓级门禁：真实仓内不得有纪律缺口。
//
// 这道测试随 `go test ./internal/...` 跑 ⇒ 被 `make check` 的 cover-gate 覆盖
// （cover-gate 只跑 ./internal/...，仓根 package main 的测试进不了它）。
func TestRepoGate(t *testing.T) {
	root, err := findRepoRoot(".")
	if err != nil {
		t.Fatalf("定位仓根失败: %v", err)
	}
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range rep.Violations {
		t.Errorf("纪律缺口: %s", v)
	}
	if len(rep.Violations) > 0 {
		t.Fatalf("纪律门禁: %d 处缺口", len(rep.Violations))
	}
	// 判据面不能退化成「永不报警」：每条规则都要扫到东西。
	if rep.Files == 0 {
		t.Fatalf("扫描文件数为 0——判据面退化（推导失效？）")
	}
	if rep.Scanned[RuleLockCallback] == 0 {
		t.Fatalf("%s 命中面为 0——持锁调注入回调的判据面退化了？", RuleLockCallback)
	}
	if rep.Scanned[RuleBreakingDDL] == 0 {
		t.Fatalf("%s 命中面为 0——迁移 DDL 的判据面退化了？", RuleBreakingDDL)
	}
	if rep.Scanned[RuleUnknownCommand] == 0 {
		t.Fatalf("%s 命中面为 0——runbook 命令的判据面退化了？", RuleUnknownCommand)
	}
	if rep.Scanned[RuleToolNameBare] == 0 {
		t.Fatalf("%s 命中面为 0——工具名判据面的判据退化了（永远扫不到任何比较）？", RuleToolNameBare)
	}
}

// TestRepoGateTeeth 牙齿自测：把五种违规形态注入真实仓的副本（复制真实的
// main.go / tooling.go 以对着真注册集验证），断言门禁**逐条抓住**。
//
// 没有这一步，门禁可能因为「判据实现失效」而恒绿（形同虚设）。
func TestRepoGateTeeth(t *testing.T) {
	real, err := findRepoRoot(".")
	if err != nil {
		t.Fatalf("定位真实仓根失败: %v", err)
	}
	root := t.TempDir()
	// 复制真实注册源（一级子命令在 CLI 入口、二级在 tooling.go）——规则 ⑤ 必须对着真表验。
	mainSrc, err := repolayout.MainGo(real)
	if err != nil {
		t.Fatalf("定位真实 CLI 入口失败: %v", err)
	}
	data, err := os.ReadFile(mainSrc)
	if err != nil {
		t.Fatalf("读 %s 失败: %v", mainSrc, err)
	}
	writeFile(t, root, "main.go", string(data))
	toolingSrc := filepath.Join(real, "internal", "tooling", "tooling.go")
	tdata, err := os.ReadFile(toolingSrc)
	if err != nil {
		t.Fatalf("读 %s 失败: %v", toolingSrc, err)
	}
	writeFile(t, root, "internal/tooling/tooling.go", string(tdata))
	// 注入五类违规。
	writeFile(t, root, "internal/service/svc/svc.go", `package svc

import "sync"

// NewS 互斥锁注入（规则 ①）。
func NewS(mu *sync.Mutex) *S { return &S{mu: mu} }

type S struct {
	mu sync.Mutex
	cb func() error
}

// Outer 持锁调同类型再取同锁的方法（规则 ②）。
func (s *S) Outer() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Inner()
}

func (s *S) Inner() {
	s.mu.Lock()
	defer s.mu.Unlock()
}

// Run 持锁调注入回调且未声明（规则 ③）。
func (s *S) Run() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cb != nil {
		return s.cb()
	}
	return nil
}
`)
	writeFile(t, root, "internal/repo/m.go", `package repo

// dropIt 破坏性 DDL（规则 ④）。
func dropIt(db *DB) error {
	return db.Exec(`+"`ALTER TABLE t DROP COLUMN c`"+`).Error
}
`)
	writeFile(t, root, "docs/OPS_RUNBOOK.md", "# 运维手册\n\n```bash\nbianque totally-not-a-command\n```\n")

	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{RuleSharedMutex, RuleMutexReentry, RuleLockCallback, RuleBreakingDDL, RuleUnknownCommand} {
		if !hasRule(rep, rule) {
			t.Errorf("门禁未抓住 %s（实际违反：%v）", rule, rulesOf(rep))
		}
	}
	if len(rep.Violations) == 0 {
		t.Fatalf("注入违规后门禁仍全绿——判据实现已失效")
	}
	// 红点要可定位（文件 + 行号）
	for _, v := range rep.Violations {
		if v.File == "" || v.Line <= 0 {
			t.Errorf("红点缺定位信息: %+v", v)
		}
	}
}

// TestRunbookScopeOnlyUserFacingDocs 判据面只取「用户照着敲的文档」：设计稿里的
// 组件名（bianque lease / acp / runner）不该被判成未注册命令。
func TestRunbookScopeOnlyUserFacingDocs(t *testing.T) {
	root := fixtureRepo(t)
	writeFile(t, root, "docs/SOME_DESIGN.md", "# 设计稿\n\n设想：bianque lease 闲置回收、bianque acp 入站、bianque runner 薄消费。\n")
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range rep.Violations {
		if v.Rule == RuleUnknownCommand && strings.Contains(v.Msg, "lease") {
			t.Errorf("设计稿不该纳入命令判据面: %s", v)
		}
	}
}

// TestToolNameBareTeeth 牙齿自测（规则 ⑦）：注入「暴露名与裸名直接比较」的两种
// 形态，门禁必须逐条抓住；且**平台自建工具**（无 server 命名空间）不得误伤。
//
// 没有这一步，门禁可能因判据实现失效而恒绿（形同虚设）。
func TestToolNameBareTeeth(t *testing.T) {
	root := fixtureRepo(t)
	writeFile(t, root, "internal/engine/runner/x.go", `package runner

import "github.com/cloudwego/eino/components/tool"

// Bad1 暴露名与裸名变量直接比较（修复前的真实形态）。
func Bad1(t tool.BaseTool, name string) bool {
	return toolName(t) == name
}
`)
	writeFile(t, root, "internal/engine/runner/y.go", `package runner

import "github.com/cloudwego/eino/components/tool"

// Bad2 暴露名与 MCP 工具裸名字面量直接比较。
func Bad2(t tool.BaseTool) bool {
	return toolName(t) == "run_approved_command"
}
`)
	writeFile(t, root, "internal/engine/runner/z.go", `package runner

import "github.com/cloudwego/eino/components/tool"

// OK 平台自建工具（use_skill 无 server 命名空间）⇒ 字面量比较合法。
func OK(t tool.BaseTool) bool {
	return toolName(t) == "use_skill"
}
`)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if !hasRule(rep, RuleToolNameBare) {
		t.Fatalf("门禁未抓住暴露名/裸名直接比较（实际违反：%v）", rulesOf(rep))
	}
	// 两个坏形态都要被抓到
	caught := 0
	for _, v := range rep.Violations {
		if v.Rule == RuleToolNameBare {
			caught++
			if strings.Contains(v.Msg, "use_skill") {
				t.Errorf("平台自建工具不该被判成违规: %s", v)
			}
		}
	}
	if caught < 2 {
		t.Fatalf("两种坏形态应各被抓一次，实际 %d 次: %v", caught, rep.Violations)
	}
}
