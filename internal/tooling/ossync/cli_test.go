package main

import (
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oagentkit/runtime/procx"
)

// 这份用例覆盖 CLI 编排面（main.go）+ 提交面（commit.go）+ 构建门禁面
// （buildgate.go）——三者此前**零覆盖**，于是「同步器只 commit 受管路径」
// 「构建红不许落公仓提交」「禁词命中即拒同步」这三条承重事实**没人查**。
//
// 断言的是**行为**（退出码、落盘、提交内容、门禁拒绝），不是某段代码长什么样。

// --- 小工具 -------------------------------------------------------------------

// gitIn 在 dir 里跑一条 git 命令；失败即测试失败（不把失败吞成空串）。
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = procx.ChildEnv(nil)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// gitInFail 跑一条**预期失败**的 git 命令并返回其输出。
//
// 用于「这一条不该成立」的判据（如「公仓此时不该有提交」）：断言的是
// **失败这件事**，而不是失败原因。
func gitInFail(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = procx.ChildEnv(nil)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("git %v: 预期失败却成功了: %s", args, out)
	}
	return strings.TrimSpace(string(out))
}

// captureIO 跑 fn 并捕获它的 stdout/stderr。
func captureIO(t *testing.T, fn func()) (string, string) {
	t.Helper()
	rOut, wOut, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	rErr, wErr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = wOut, wErr
	outCh, errCh := make(chan string, 1), make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(rOut)
		outCh <- string(b)
	}()
	go func() {
		b, _ := io.ReadAll(rErr)
		errCh <- string(b)
	}()

	fn()

	os.Stdout, os.Stderr = oldOut, oldErr
	wOut.Close()
	wErr.Close()
	return <-outCh, <-errCh
}

// runCLI 调 CLI 入口 run()，返回退出码与两路输出。
//
// run() 用**全局 flag 包**解析参数 ⇒ 同一进程里调第二次会 panic（flag
// redefined）。故每次调用前把 flag.CommandLine 换成新的 FlagSet，并把 os.Args
// 换成本次调用的参数——这样每条分支都能在同一个测试进程里独立跑。
func runCLI(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	oldArgs, oldCmdLine := os.Args, flag.CommandLine
	defer func() { os.Args, flag.CommandLine = oldArgs, oldCmdLine }()
	flag.CommandLine = flag.NewFlagSet("ossync", flag.ContinueOnError)
	flag.CommandLine.SetOutput(io.Discard)
	os.Args = append([]string{"ossync"}, args...)

	code := 0
	stdout, stderr := captureIO(t, func() { code = run() })
	return code, stdout, stderr
}

// srcRepo 建一个「源仓」：git 仓库 + 一次提交 + go.mod（guardSelfSync 要读它）。
func srcRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q")
	wf(t, dir, "go.mod", "module git.enjoye.top/enjoydream/bianque\n\ngo 1.27\n")
	wf(t, dir, "main.go", "package main\n\nfunc main() {}\n")
	for f, c := range files {
		wf(t, dir, f, c)
	}
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-qm", "init")
	return dir
}

// pubRepoForSync 建一个「公仓」：git 仓库 + **本地**提交身份 + 可编译的 Go
// 模块 + 一个公仓自有的 LICENSE（用来断言「只提交受管路径」）。
func pubRepoForSync(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "config", "user.email", "t@t")
	gitIn(t, dir, "config", "user.name", "t")
	gitIn(t, dir, "config", "commit.gpgsign", "false")
	// 这两个占位文件与「导出内容」**逐字不同**——否则 Apply 会判它们未变
	// （内容相同即无需落盘），于是它们不会进这次提交，夹具就测不到「受管路径
	// 真的被提交」这件事。
	wf(t, dir, "go.mod", "module github.com/tuxbuddy/bianque\n\ngo 1.27\n\n// public-owned placeholder\n")
	wf(t, dir, "main.go", "package main\n\n// public-owned placeholder\nfunc main() {}\n")
	wf(t, dir, "LICENSE", "apache-2.0\n")
	return dir
}

// syncPolicyFile 写一份可用的 policy 文件并返回其路径。
func syncPolicyFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "oss-sync-policy.yaml")
	body := "public:\n" +
		"  repo: github.com/tuxbuddy/bianque\n" +
		"  commit_template: \"sync: import through {{.InternalSHA}} ({{.Date}})\"\n" +
		"rewrite:\n" +
		"  - from: git.enjoye.top/enjoydream/bianque\n" +
		"    to: github.com/tuxbuddy/bianque\n" +
		"rewrite_extensions: [.go, .mod]\n" +
		"forbidden:\n" +
		"  - name: hosts\n" +
		"    pattern: 'kylin\\.me'\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// --- CLI 编排面 ---------------------------------------------------------------

func TestRunFailsClosedOnMissingPolicy(t *testing.T) {
	code, _, stderr := runCLI(t, "-policy", filepath.Join(t.TempDir(), "absent.yaml"))
	if code != 1 {
		t.Fatalf("policy 读不到必须 exit 1，got %d", code)
	}
	if !strings.Contains(stderr, "read policy") {
		t.Fatalf("stderr 应说明 policy 读不到: %q", stderr)
	}
}

func TestRunFailsClosedOnExportError(t *testing.T) {
	code, _, stderr := runCLI(t, "-policy", syncPolicyFile(t), "-source", t.TempDir())
	if code != 1 {
		t.Fatalf("导出失败必须 exit 1，got %d", code)
	}
	if !strings.Contains(stderr, "ossync: export:") {
		t.Fatalf("stderr 应标出是导出失败: %q", stderr)
	}
}

// TestRunRefusesForbiddenToken 禁词命中 ⇒ 拒同步，且**一个字节都不许落到公仓**。
func TestRunRefusesForbiddenToken(t *testing.T) {
	pub := pubRepoForSync(t)
	code, _, stderr := runCLI(t,
		"-policy", syncPolicyFile(t),
		"-source", srcRepo(t, map[string]string{"leak.md": "see kylin.me here\n"}),
		"-public-repo", pub)
	if code != 1 {
		t.Fatalf("禁词命中必须拒同步（fail-closed），got %d", code)
	}
	if !strings.Contains(stderr, "FORBIDDEN") || !strings.Contains(stderr, "refused") {
		t.Fatalf("stderr 应点名禁词并说明拒同步: %q", stderr)
	}
	if _, err := os.Stat(filepath.Join(pub, "leak.md")); !os.IsNotExist(err) {
		t.Fatal("被拒的同步不得落任何文件到公仓")
	}
}

func TestRunVerifyOnly(t *testing.T) {
	code, stdout, stderr := runCLI(t,
		"-policy", syncPolicyFile(t),
		"-source", srcRepo(t, nil),
		"-verify-only")
	if code != 0 {
		t.Fatalf("verify-only 应 exit 0，got %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, "verify-only OK") {
		t.Fatalf("stdout 应给出复验结论: %q", stdout)
	}
}

func TestRunSyncRequiresPublicRepo(t *testing.T) {
	code, _, stderr := runCLI(t,
		"-policy", syncPolicyFile(t),
		"-source", srcRepo(t, nil))
	if code != 1 {
		t.Fatalf("同步模式缺 --public-repo 必须 exit 1，got %d", code)
	}
	if !strings.Contains(stderr, "--public-repo required") {
		t.Fatalf("stderr 应点名缺参: %q", stderr)
	}
}

// TestRunRefusesSelfSync 自我同步的两种形态都要拒：同一个目录、module 路径等于公仓。
func TestRunRefusesSelfSync(t *testing.T) {
	pol := syncPolicyFile(t)
	src := srcRepo(t, nil)
	code, _, stderr := runCLI(t, "-policy", pol, "-source", src, "-public-repo", src)
	if code != 1 || !strings.Contains(stderr, "refusing self-sync") {
		t.Fatalf("源仓=公仓必须拒: code=%d stderr=%q", code, stderr)
	}

	src2 := srcRepo(t, map[string]string{
		"go.mod": "module github.com/tuxbuddy/bianque\n\ngo 1.27\n",
	})
	code, _, stderr = runCLI(t, "-policy", pol, "-source", src2, "-public-repo", pubRepoForSync(t))
	if code != 1 || !strings.Contains(stderr, "equals public repo") {
		t.Fatalf("module 路径等于公仓必须拒: code=%d stderr=%q", code, stderr)
	}
}

// TestRunDryRunAppliesWithoutCommit dry-run = 落盘但不构建、不提交。
func TestRunDryRunAppliesWithoutCommit(t *testing.T) {
	pub := pubRepoForSync(t)
	code, stdout, stderr := runCLI(t,
		"-policy", syncPolicyFile(t),
		"-source", srcRepo(t, nil),
		"-public-repo", pub,
		"-dry-run")
	if code != 0 {
		t.Fatalf("dry-run 应 exit 0，got %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, "dry-run") {
		t.Fatalf("stdout 应说明是试跑: %q", stdout)
	}
	if _, err := os.Stat(filepath.Join(pub, "main.go")); err != nil {
		t.Fatalf("dry-run 的落盘应发生: %v", err)
	}
	gitInFail(t, pub, "rev-parse", "--verify", "HEAD")
}

// TestRunBuildGateFailureRefusesCommit 公仓构建红 ⇒ 不许落公仓提交。
func TestRunBuildGateFailureRefusesCommit(t *testing.T) {
	pub := pubRepoForSync(t)
	code, _, stderr := runCLI(t,
		"-policy", syncPolicyFile(t),
		"-source", srcRepo(t, map[string]string{
			"main.go": "package main\n\nimport _ \"git.enjoye.top/enjoydream/bianque/internal/x\"\n",
		}),
		"-public-repo", pub)
	if code != 1 {
		t.Fatalf("构建门禁红必须拒提交，got %d", code)
	}
	if !strings.Contains(stderr, "build gate FAILED") {
		t.Fatalf("stderr 应点名构建门禁: %q", stderr)
	}
	gitInFail(t, pub, "rev-parse", "--verify", "HEAD")
}

// TestRunFullSyncCommitsOnlyManagedPaths 全量同步的落点：只提交受管路径，
// 公仓自有文件（LICENSE）不进这次提交。
func TestRunFullSyncCommitsOnlyManagedPaths(t *testing.T) {
	pol := syncPolicyFile(t)
	src := srcRepo(t, nil)
	pub := pubRepoForSync(t)
	sha := gitIn(t, src, "rev-parse", "--short", "HEAD")

	code, stdout, stderr := runCLI(t, "-policy", pol, "-source", src, "-public-repo", pub)
	if code != 0 {
		t.Fatalf("同步应成功，got %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, "synced") {
		t.Fatalf("stdout 应报告同步结果: %q", stdout)
	}
	msg := gitIn(t, pub, "log", "-1", "--pretty=%s")
	if !strings.Contains(msg, sha) {
		t.Fatalf("提交信息应含内部 sha %q，实际 %q", sha, msg)
	}
	files := gitIn(t, pub, "ls-tree", "-r", "--name-only", "HEAD")
	if strings.Contains(files, "LICENSE") {
		t.Fatalf("公仓自有文件不得被提交: %s", files)
	}
	if !strings.Contains(files, "main.go") {
		t.Fatalf("受管文件应进提交: %s", files)
	}

	// 第二次同步：树没变 ⇒ no-op（不得再造一个提交）
	code, stdout, stderr = runCLI(t, "-policy", pol, "-source", src, "-public-repo", pub)
	if code != 0 {
		t.Fatalf("二次同步应 exit 0，got %d: %s", code, stderr)
	}
	if !strings.Contains(stdout, "no-op") {
		t.Fatalf("树未变时应报 no-op: %q", stdout)
	}
}

// --- 提交面 / 构建门禁面 / git 输出面 ------------------------------------------

// TestCommitStagesOnlyGivenPaths 提交只认给定的路径（禁 git add -A）。
func TestCommitStagesOnlyGivenPaths(t *testing.T) {
	pub := pubRepoForSync(t)
	wf(t, pub, "a.txt", "v1\n")
	wf(t, pub, "b.txt", "v2\n")
	if err := commit(pub, "abc1234", []string{"+a.txt"}, testPolicy()); err != nil {
		t.Fatalf("commit: %v", err)
	}
	msg := gitIn(t, pub, "log", "-1", "--pretty=%s")
	if !strings.Contains(msg, "abc1234") {
		t.Fatalf("提交信息应套用 policy 模板并填入 sha: %q", msg)
	}
	files := gitIn(t, pub, "ls-tree", "-r", "--name-only", "HEAD")
	if !strings.Contains(files, "a.txt") {
		t.Fatalf("受管文件应进提交: %s", files)
	}
	if strings.Contains(files, "b.txt") {
		t.Fatalf("未列出的路径不得被提交（禁 git add -A）: %s", files)
	}
}

func TestCommitRefusesEmptyPaths(t *testing.T) {
	if err := commit(pubRepoForSync(t), "sha", nil, testPolicy()); err == nil {
		t.Fatal("空路径集必须报错")
	}
}

func TestCommitReportsAddFailure(t *testing.T) {
	err := commit(pubRepoForSync(t), "sha", []string{"+absent.txt"}, testPolicy())
	if err == nil {
		t.Fatal("add 不存在的路径必须报错")
	}
	if !strings.Contains(err.Error(), "git add") {
		t.Fatalf("错误应指明是 add 失败: %v", err)
	}
}

func TestBuildGate(t *testing.T) {
	ok := t.TempDir()
	wf(t, ok, "go.mod", "module example.com/ok\n\ngo 1.27\n")
	wf(t, ok, "main.go", "package main\n\nfunc main() {}\n")
	if err := BuildGate(ok); err != nil {
		t.Fatalf("可编译的公仓应过构建门禁: %v", err)
	}

	bad := t.TempDir()
	wf(t, bad, "go.mod", "module example.com/bad\n\ngo 1.27\n")
	wf(t, bad, "main.go", "package main\n\nfunc main() { this is not go }\n")
	err := BuildGate(bad)
	if err == nil {
		t.Fatal("编译红的公仓必须被构建门禁拒绝")
	}
	if !strings.Contains(err.Error(), "build gate FAILED") {
		t.Fatalf("错误应指明是构建门禁: %v", err)
	}
}

func TestGitOut(t *testing.T) {
	repo := srcRepo(t, nil)
	want := gitIn(t, repo, "rev-parse", "--short", "HEAD")
	if got := gitOut(repo, "rev-parse", "--short", "HEAD"); got != want {
		t.Fatalf("gitOut = %q，want %q", got, want)
	}
	if got := gitOut(t.TempDir(), "rev-parse", "HEAD"); got != "" {
		t.Fatalf("命令失败时 gitOut 应返回空串，got %q", got)
	}
}

// TestReportFindings 真命中判失败；allowlist 命中放行但**必须报告**。
func TestReportFindings(t *testing.T) {
	rules := []ForbiddenRule{
		{Name: "hosts", Pattern: "kylin\\.me"},
		{Name: "legacy-port", Pattern: "\\b215\\b", Allowlist: []string{"web/ok.ts"}},
	}
	var fail bool
	_, stderr := captureIO(t, func() {
		fail = reportFindings(map[string][]byte{"a.md": []byte("see kylin.me\n")}, &Policy{Forbidden: rules})
	})
	if !fail {
		t.Fatal("真命中必须判失败")
	}
	if !strings.Contains(stderr, "FORBIDDEN") {
		t.Fatalf("真命中应报到 stderr: %q", stderr)
	}

	stdout, stderr := captureIO(t, func() {
		fail = reportFindings(map[string][]byte{"web/ok.ts": []byte("const x = 215\n")}, &Policy{Forbidden: rules})
	})
	if fail {
		t.Fatal("allowlist 命中不该判失败")
	}
	if !strings.Contains(stdout, "[allowlisted]") {
		t.Fatalf("放行不等于沉默：allowlist 命中也要报告: %q", stdout)
	}
	if strings.Contains(stderr, "FORBIDDEN") {
		t.Fatalf("放行的命中不该报成 FORBIDDEN: %q", stderr)
	}
}
