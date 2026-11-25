package guardcheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/tooling/repolayout"
)

// writeFile 写文件（建目录）。
func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fixtureRepo 造一个最小仓：复制**真实**的 main.go 与 tooling.go（让命令规则对着真
// 注册集验证），其余用合成文件。
func fixtureRepo(t *testing.T) string {
	t.Helper()
	real, err := findRepoRoot(".")
	if err != nil {
		t.Fatalf("定位真实仓根失败: %v", err)
	}
	root := t.TempDir()
	// 入口位置单源（仓根 main.go 或 cmd/bianque/main.go）；夹具统一落回仓根 main.go。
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
	writeFile(t, root, "docs/OPS_RUNBOOK.md", "# 运维手册\n\n```bash\nbianque migrate status\nbianque tool archcheck\n```\n")
	return root
}

// rulesOf 取报告里的规则号集合。
func rulesOf(rep Report) []string {
	out := make([]string, 0, len(rep.Violations))
	for _, v := range rep.Violations {
		out = append(out, v.Rule)
	}
	return out
}

func hasRule(rep Report, rule string) bool {
	for _, r := range rulesOf(rep) {
		if r == rule {
			return true
		}
	}
	return false
}

// TestSharedMutexInjectionDetected 互斥锁当形参注入 ⇒ 红。
func TestSharedMutexInjectionDetected(t *testing.T) {
	root := fixtureRepo(t)
	writeFile(t, root, "internal/svc/a.go", `package svc

import "sync"

// NewS 接收互斥锁 = 共享互斥的实现形态（事故根因面）。
func NewS(mu *sync.Mutex) *S { return &S{mu: mu} }

type S struct {
	mu sync.Mutex
}
`)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if !hasRule(rep, RuleSharedMutex) {
		t.Fatalf("互斥锁注入应报 %s，实际 %v", RuleSharedMutex, rulesOf(rep))
	}
}

// TestSharedMutexDeclarationAccepted 有显式声明 ⇒ 放行。
func TestSharedMutexDeclarationAccepted(t *testing.T) {
	root := fixtureRepo(t)
	writeFile(t, root, "internal/svc/a.go", `package svc

import "sync"

// NewS 构造。
//
// shared-lock: ok 理由：测试专用，锁不跨服务共享。
func NewS(mu *sync.Mutex) *S { return &S{mu: mu} }

type S struct {
	mu sync.Mutex
}
`)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if hasRule(rep, RuleSharedMutex) {
		t.Fatalf("已声明的共享锁不应报，实际 %v", rulesOf(rep))
	}
}

// TestMutexReentryDetected 同类型同锁重入 ⇒ 红（Go 互斥不可重入，必是死锁）。
func TestMutexReentryDetected(t *testing.T) {
	root := fixtureRepo(t)
	writeFile(t, root, "internal/svc/a.go", `package svc

import "sync"

type S struct {
	mu sync.Mutex
}

func (s *S) Outer() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Inner()
}

func (s *S) Inner() {
	s.mu.Lock()
	defer s.mu.Unlock()
}
`)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if !hasRule(rep, RuleMutexReentry) {
		t.Fatalf("同锁重入应报 %s，实际 %v", RuleMutexReentry, rulesOf(rep))
	}
}

// TestMutexAsyncCallNotFlagged go 语句里的调用在别的 goroutine ⇒ 不报（假红形态）。
func TestMutexAsyncCallNotFlagged(t *testing.T) {
	root := fixtureRepo(t)
	writeFile(t, root, "internal/svc/a.go", `package svc

import "sync"

type S struct {
	mu sync.Mutex
}

func (s *S) Outer() {
	s.mu.Lock()
	defer s.mu.Unlock()
	go s.Inner()
}

func (s *S) Inner() {
	s.mu.Lock()
	defer s.mu.Unlock()
}
`)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if hasRule(rep, RuleMutexReentry) {
		t.Fatalf("go 语句内的调用不应判为同锁重入，实际 %v", rulesOf(rep))
	}
}

// TestMutexCallAfterUnlockNotFlagged 解锁后再调 ⇒ 不报。
func TestMutexCallAfterUnlockNotFlagged(t *testing.T) {
	root := fixtureRepo(t)
	writeFile(t, root, "internal/svc/a.go", `package svc

import "sync"

type S struct {
	mu sync.Mutex
}

func (s *S) Outer() {
	s.mu.Lock()
	s.mu.Unlock()
	s.Inner()
}

func (s *S) Inner() {
	s.mu.Lock()
	defer s.mu.Unlock()
}
`)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if hasRule(rep, RuleMutexReentry) {
		t.Fatalf("解锁后调用不应判为同锁重入，实际 %v", rulesOf(rep))
	}
}

// TestLockCallbackUndeclared 服务层持锁调注入回调未声明 ⇒ 红。
func TestLockCallbackUndeclared(t *testing.T) {
	root := fixtureRepo(t)
	writeFile(t, root, "internal/service/svc/svc.go", `package svc

import "sync"

type S struct {
	mu sync.Mutex
	cb func() error
}

func (s *S) Run() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cb != nil {
		return s.cb()
	}
	return nil
}
`)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if !hasRule(rep, RuleLockCallback) {
		t.Fatalf("持锁调注入回调未声明应报 %s，实际 %v", RuleLockCallback, rulesOf(rep))
	}
}

// TestLockCallbackDeclared 有声明 ⇒ 放行；且声明必须带理由。
func TestLockCallbackDeclared(t *testing.T) {
	root := fixtureRepo(t)
	writeFile(t, root, "internal/service/svc/svc.go", `package svc

import "sync"

type S struct {
	mu sync.Mutex
	cb func() error
}

func (s *S) Run() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cb != nil {
		// lock-callback: safe 回调在别的服务面，不取本服务锁。
		return s.cb()
	}
	return nil
}
`)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if hasRule(rep, RuleLockCallback) {
		t.Fatalf("已声明的持锁回调不应报，实际 %v", rulesOf(rep))
	}

	// 裸标签（无理由）不算声明。
	root2 := fixtureRepo(t)
	writeFile(t, root2, "internal/service/svc/svc.go", `package svc

import "sync"

type S struct {
	mu sync.Mutex
	cb func() error
}

func (s *S) Run() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cb != nil {
		// lock-callback: safe
		return s.cb()
	}
	return nil
}
`)
	rep2, err := Check(root2)
	if err != nil {
		t.Fatal(err)
	}
	if !hasRule(rep2, RuleLockCallback) {
		t.Fatalf("裸标签不应算声明，实际 %v", rulesOf(rep2))
	}
}

// TestBreakingDDLDetected 破坏性 DDL ⇒ 红。
func TestBreakingDDLDetected(t *testing.T) {
	root := fixtureRepo(t)
	writeFile(t, root, "internal/repo/m.go", `package repo

func dropIt(db *DB) error {
	return db.Exec(`+"`ALTER TABLE t DROP COLUMN c`"+`).Error
}
`)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if !hasRule(rep, RuleBreakingDDL) {
		t.Fatalf("DROP COLUMN 应报 %s，实际 %v", RuleBreakingDDL, rulesOf(rep))
	}
}

// TestBreakingDDLAddNotNull ADD COLUMN NOT NULL 无默认 ⇒ 红；带默认 ⇒ 放行。
func TestBreakingDDLAddNotNull(t *testing.T) {
	root := fixtureRepo(t)
	writeFile(t, root, "internal/repo/m.go", `package repo

func addNoDefault(db *DB) error {
	return db.Exec(`+"`ALTER TABLE t ADD COLUMN c TEXT NOT NULL`"+`).Error
}

func addWithDefault(db *DB) error {
	return db.Exec(`+"`ALTER TABLE t ADD COLUMN c TEXT NOT NULL DEFAULT ''`"+`).Error
}
`)
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if !hasRule(rep, RuleBreakingDDL) {
		t.Fatalf("ADD COLUMN NOT NULL 无默认应报 %s，实际 %v", RuleBreakingDDL, rulesOf(rep))
	}
	// 只应报一处（带默认的那处放行）。
	n := 0
	for _, v := range rep.Violations {
		if v.Rule == RuleBreakingDDL {
			n++
			if !strings.Contains(v.Msg, "ADD COLUMN") {
				t.Fatalf("报错应指向 ADD COLUMN，实际 %s", v.Msg)
			}
		}
	}
	if n != 1 {
		t.Fatalf("带默认的 ADD COLUMN 不该报，实际报了 %d 处", n)
	}
}

// TestUnknownRunbookCommand runbook 里的未注册命令 ⇒ 红；已注册 ⇒ 放行。
func TestUnknownRunbookCommand(t *testing.T) {
	root := fixtureRepo(t)
	writeFile(t, root, "docs/OPS_RUNBOOK.md", "# 运维手册\n\n```bash\nbianque migrate status\nbianque tool archcheck\nbianque totally-not-a-command\nbianque tool totally-not-a-tool\n```\n")
	rep, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if !hasRule(rep, RuleUnknownCommand) {
		t.Fatalf("未注册命令应报 %s，实际 %v", RuleUnknownCommand, rulesOf(rep))
	}
	msgs := []string{}
	for _, v := range rep.Violations {
		if v.Rule == RuleUnknownCommand {
			msgs = append(msgs, v.Msg)
		}
	}
	joined := strings.Join(msgs, " | ")
	if !strings.Contains(joined, "totally-not-a-command") || !strings.Contains(joined, "totally-not-a-tool") {
		t.Fatalf("报错应分别指向一级与二级未注册命令，实际：%s", joined)
	}
}

// ── 规则 ⑥：链声明版本面 ────────────────────────────────────────────────

// TestChainSpecV3Detected v2 树模型链声明 ⇒ 红（仓内链声明必须是 v3 图模型）。
func TestChainSpecV3Detected(t *testing.T) {
	root := fixtureRepo(t)
	writeFile(t, root, "internal/agents/seed/p/chain.yaml",
		"slug: workflow/p-chain\nname: P\nroute_priority: P3\nsteps:\n  - agent: specialists/x\n    instruction: y\n")
	rep, err := Check(root)
	if err != nil {
		t.Fatalf("扫描失败: %v", err)
	}
	if !hasRule(rep, RuleChainSpecV3) {
		t.Fatalf("v2 链声明应触发 chain-spec-v3: %+v", rep.Violations)
	}
	if rep.Scanned[RuleChainSpecV3] != 1 {
		t.Fatalf("判据面应为 1 个链声明，实际 %d", rep.Scanned[RuleChainSpecV3])
	}
}

// TestChainSpecV3Accepted v3 图模型链声明 ⇒ 不红。
func TestChainSpecV3Accepted(t *testing.T) {
	root := fixtureRepo(t)
	writeFile(t, root, "internal/agents/seed/p/chain.yaml",
		"slug: workflow/p-chain\nname: P\nversion: 3\nroute_priority: P3\nnodes:\n  - id: n1\n    type: agent\n    agent: specialists/x\n    instruction: y\nedges: []\n")
	rep, err := Check(root)
	if err != nil {
		t.Fatalf("扫描失败: %v", err)
	}
	if hasRule(rep, RuleChainSpecV3) {
		t.Fatalf("v3 链声明不应触发 chain-spec-v3: %+v", rep.Violations)
	}
}

// TestChainSpecV3SkipsRuntimeDirs 运行时目录（experts/，内容单源在 hub）不在判据面内。
//
// 它装的扩展包若是 v2，由**装载期自动迁移**兜住——本仓只对自己的 seed 声明立纪律。
func TestChainSpecV3SkipsRuntimeDirs(t *testing.T) {
	root := fixtureRepo(t)
	writeFile(t, root, "experts/ext/chain.yaml",
		"slug: workflow/ext-chain\nname: E\nroute_priority: P3\nsteps:\n  - agent: specialists/x\n    instruction: y\n")
	rep, err := Check(root)
	if err != nil {
		t.Fatalf("扫描失败: %v", err)
	}
	if hasRule(rep, RuleChainSpecV3) {
		t.Fatalf("运行时目录不应进判据面: %+v", rep.Violations)
	}
	if rep.Scanned[RuleChainSpecV3] != 0 {
		t.Fatalf("判据面应为空，实际 %d", rep.Scanned[RuleChainSpecV3])
	}
}
