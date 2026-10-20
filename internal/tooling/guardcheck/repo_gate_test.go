package guardcheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	// 复制真实注册源（一级子命令在 main.go、二级在 tooling.go）——规则 ⑤ 必须对着真表验。
	for _, rel := range []string{"main.go", "internal/tooling/tooling.go"} {
		data, err := os.ReadFile(filepath.Join(real, rel))
		if err != nil {
			t.Fatalf("读 %s 失败: %v", rel, err)
		}
		writeFile(t, root, rel, string(data))
	}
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
