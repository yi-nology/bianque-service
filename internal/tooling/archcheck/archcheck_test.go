package archcheck

// archcheck 宿主侧的行为单测。
//
// 宿主侧只剩三件事（定位仓根 / 加载 policy / 渲染报告），判定执行体在
// agent-harness/archcheck。故本文件的判据面是**宿主自己的那三件事的契约**：
//
//   - 退出码：0=通过，1=有阻断违规，2=policy 加载/执行/写报告出错；
//   - 报告形态：覆盖行（执行体 + 规则条数）、末行结论行、违规定位（文件 + 依赖路径）；
//   - **不许假绿**：门禁给不出结论时必须非零退出，绝不能「看不出问题就当通过」。
//
// 最后一条是这套门禁最贵的失败形态：判据写错时门禁不是变红而是**变绿**
// （「一条都判不到，但报告显示零违规」）。故每条用例都带「必然违反」样本，
// 且「声明自身不合法」（requires 引用了不存在的模块 id）必须响亮失败——
// 那种声明会让「这条依赖是否被允许」变成永远为假的判定。
//
// 夹具一律用 t.TempDir() 造的小仓：**不扫本仓**（慢，且与并发会话的在途改动耦合）。

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// archCapture 跑一次 fn，把退出码、stdout、stderr 三件套原样取回。
//
// Main 用 fmt.Printf 写 stdout、用 fmt.Fprintln(os.Stderr, ...) 写诊断，
// 两者都走包级变量 os.Stdout / os.Stderr，故替换变量（不是 fd）才与真实路径一致。
func archCapture(t *testing.T, fn func() int) (int, string, string) {
	t.Helper()
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outW, errW
	defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()

	outCh := make(chan string, 1)
	errCh := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(outR)
		outCh <- string(b)
	}()
	go func() {
		b, _ := io.ReadAll(errR)
		errCh <- string(b)
	}()

	code := fn()

	os.Stdout, os.Stderr = oldOut, oldErr
	_ = outW.Close()
	_ = errW.Close()
	out, errOut := <-outCh, <-errCh
	_ = outR.Close()
	_ = errR.Close()
	return code, out, errOut
}

// archWriteFile 在仓内写一个文件（自动建父目录）。
func archWriteFile(t *testing.T, root, rel, body string) {
	t.Helper()
	full := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// archPolicy 造一段 modules 段的 policy 文本。
//
// 形态照抄真实 policy 的写法：逐模块登记 {id, roots, requires}，
// requires 的条目是**本仓模块 id**（外部包面才写 ext:<import 路径前缀>）。
func archPolicy(modules string) string {
	return "version: 1\n" + modules
}

// archViolationPolicy 违规夹具：beta 未登记 requires，却 import 了 alpha。
func archViolationPolicy() string {
	return archPolicy(`modules:
  - id: alpha
    roots: [internal/alpha]
    requires: []
  - id: beta
    roots: [internal/beta]
    requires: []
`)
}

// archCleanPolicy 合规夹具：beta 已在 requires 里登记了 alpha。
func archCleanPolicy() string {
	return archPolicy(`modules:
  - id: alpha
    roots: [internal/alpha]
    requires: []
  - id: beta
    roots: [internal/beta]
    requires: [alpha]
`)
}

// archFixtureRepo 造一个最小仓：go.mod + docs/architecture-policy.yaml + 包源码。
//
// policy 必须落在 docs/ 下——宿主的 policyRelPath 写死是 docs/architecture-policy.yaml。
func archFixtureRepo(t *testing.T, policy string, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	archWriteFile(t, root, "go.mod", "module example.com/fixture\n\ngo 1.21\n")
	archWriteFile(t, root, "docs/architecture-policy.yaml", policy)
	for rel, body := range files {
		archWriteFile(t, root, rel, body)
	}
	return root
}

// archViolatingFiles 造一对互相越界的包：beta import 了未登记的 alpha。
func archViolatingFiles() map[string]string {
	return map[string]string{
		"internal/alpha/a.go": "package alpha\n",
		"internal/beta/b.go":  "package beta\n\nimport _ \"example.com/fixture/internal/alpha\"\n",
	}
}

// archCleanFiles 合规的一对包：beta 声明了 alpha，故该 import 合法。
func archCleanFiles() map[string]string {
	return map[string]string{
		"internal/alpha/a.go": "package alpha\n",
		"internal/beta/b.go":  "package beta\n\nimport _ \"example.com/fixture/internal/alpha\"\n",
	}
}

// archLastLine 取输出的末行（结论行）。
func archLastLine(s string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) == 0 {
		return ""
	}
	return lines[len(lines)-1]
}

// TestMainReportsRequiresViolation 违反 requires ⇒ 退出码 1，报告指出文件与依赖路径。
//
// 报告要能让人**直接定位**：文件路径、模块 id、被依赖的 import 路径三样都要在
// 输出里——只有「有违规」三个字的门禁，等于让人重新查一遍依赖图。
func TestMainReportsRequiresViolation(t *testing.T) {
	root := archFixtureRepo(t, archViolationPolicy(), archViolatingFiles())
	t.Chdir(root)

	code, out, errOut := archCapture(t, func() int { return Main(nil) })
	if code != 1 {
		t.Fatalf("有阻断违规应退出码 1，得 %d（stdout=%q stderr=%q）", code, out, errOut)
	}
	if errOut != "" {
		t.Errorf("违规报告应落 stdout（报告面），不该有 stderr，得 %q", errOut)
	}
	// 违规定位：文件 + 依赖路径 + 模块 id。
	for _, want := range []string{
		"internal/beta/b.go",                 // 违规定位到文件
		"example.com/fixture/internal/alpha", // 被依赖的 import 路径
		"包 beta",                             // 越界的模块 id
	} {
		if !strings.Contains(out, want) {
			t.Errorf("报告应含 %q，输出：\n%s", want, out)
		}
	}
	// 结论行是末行（scripts/doctor.sh 取末行作结论行）。
	last := archLastLine(out)
	if !strings.Contains(last, "架构治理检查未通过") || !strings.Contains(last, "1 项阻断违规") {
		t.Errorf("末行应是未通过结论行，得 %q", last)
	}
}

// TestMainCoverageLineReportsRuleCount 开头一行是覆盖行（执行体 + 规则条数）。
//
// 覆盖行的作用是**证明门禁真的跑了、跑了多少条**——「条数对不上」正是
// 「规则悄悄不跑了」最容易被忽略的表现。
func TestMainCoverageLineReportsRuleCount(t *testing.T) {
	root := archFixtureRepo(t, archCleanPolicy(), archCleanFiles())
	t.Chdir(root)

	code, out, errOut := archCapture(t, func() int { return Main(nil) })
	if code != 0 {
		t.Fatalf("合规夹具应退出码 0，得 %d（stderr=%q）", code, errOut)
	}
	first := strings.SplitN(out, "\n", 2)[0]
	if !strings.Contains(first, "执行体：goagent-kernel/archcheck") {
		t.Errorf("首行应是覆盖行（执行体），得 %q", first)
	}
	m := regexp.MustCompile(`规则 (\d+) 条`).FindStringSubmatch(first)
	if m == nil {
		t.Fatalf("覆盖行应含规则条数，得 %q", first)
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n < 2 {
		t.Errorf("规则条数应至少含「依赖方向 + policy 自检」两条内建检查，得 %q", first)
	}
}

// TestMainPassesWhenDependencyDeclared 合规依赖 ⇒ 退出码 0、结论行是「通过」。
//
// 这是「活规则」的反面样本：只看「必然违反」样本的话，一条永远不报的规则
// 也能让用例全绿。
func TestMainPassesWhenDependencyDeclared(t *testing.T) {
	root := archFixtureRepo(t, archCleanPolicy(), archCleanFiles())
	t.Chdir(root)

	code, out, errOut := archCapture(t, func() int { return Main(nil) })
	if code != 0 {
		t.Fatalf("合规夹具应退出码 0，得 %d（stdout=%q stderr=%q）", code, out, errOut)
	}
	if strings.Contains(out, "架构门禁失败") {
		t.Errorf("合规夹具不该报违规，输出：\n%s", out)
	}
	if last := archLastLine(out); !strings.Contains(last, "架构治理检查通过") {
		t.Errorf("末行应是通过结论行，得 %q", last)
	}
}

// TestMainUnregisteredModuleIDFailsClosed requires 引用未登记模块 ⇒ 非零退出。
//
// 这是本门禁最关键的一条：**声明自身不合法必须响亮失败**。
// requires 里写错一个模块 id（多打一个字）不会让任何人看到错误，
// 但会让「这条依赖是否被允许」变成永远为假的判定——门禁看似在跑，
// 实则对该边完全放行。故这类声明错误必须当 policy 解析失败处理（非零退出）。
func TestMainUnregisteredModuleIDFailsClosed(t *testing.T) {
	policy := archPolicy(`modules:
  - id: alpha
    roots: [internal/alpha]
    requires: []
  - id: beta
    roots: [internal/beta]
    requires: [gamma]
`)
	root := archFixtureRepo(t, policy, archViolatingFiles())
	t.Chdir(root)

	code, out, errOut := archCapture(t, func() int { return Main(nil) })
	if code != 2 {
		t.Fatalf("声明自身不合法应退出码 2，得 %d（stdout=%q stderr=%q）", code, out, errOut)
	}
	if !strings.Contains(errOut, "gamma") {
		t.Errorf("错误串应指出未登记的模块 id %q，得 %q", "gamma", errOut)
	}
	if strings.Contains(out, "架构治理检查通过") {
		t.Errorf("给不出结论时不得输出「通过」，输出：\n%s", out)
	}
}

// TestMainMissingPolicyFailsClosed policy 缺失 ⇒ 退出码 2（不许当通过）。
func TestMainMissingPolicyFailsClosed(t *testing.T) {
	root := t.TempDir()
	archWriteFile(t, root, "go.mod", "module example.com/fixture\n\ngo 1.21\n")
	t.Chdir(root)

	code, out, errOut := archCapture(t, func() int { return Main(nil) })
	if code != 2 {
		t.Fatalf("policy 缺失应退出码 2，得 %d（stdout=%q stderr=%q）", code, out, errOut)
	}
	if !strings.Contains(errOut, "加载 policy") {
		t.Errorf("stderr 应说明是加载 policy 失败，得 %q", errOut)
	}
	if out != "" {
		t.Errorf("加载失败不该有 stdout，得 %q", out)
	}
}

// TestMainWithoutGoModFailsClosed 找不到仓根 ⇒ 退出码 2（不许当通过）。
//
// 判据是 go.mod 而不是 policy 文件的位置：宿主从当前目录向上找 go.mod，
// 在仓外跑时必须响亮失败，而不是拿一个错位的 policy 硬跑。
func TestMainWithoutGoModFailsClosed(t *testing.T) {
	t.Chdir(t.TempDir())

	code, out, errOut := archCapture(t, func() int { return Main(nil) })
	if code != 2 {
		t.Fatalf("找不到 go.mod 应退出码 2，得 %d（stdout=%q stderr=%q）", code, out, errOut)
	}
	if !strings.Contains(errOut, "未找到 go.mod") {
		t.Errorf("stderr 应说明找不到 go.mod，得 %q", errOut)
	}
	if out != "" {
		t.Errorf("定位失败不该有 stdout，得 %q", out)
	}
}

// TestMainReportFlagListsAllViolations --report ⇒ 输出全量违规（默认截断到 10 条）。
//
// 钉的是「--report 这个参数真的接到了报告的全量档上」：默认档按规则截断到
// 10 条并给出「另有 N 处」的提示，全量档必须一条不少地列出来。
func TestMainReportFlagListsAllViolations(t *testing.T) {
	files := map[string]string{"internal/alpha/a.go": "package alpha\n"}
	for i := 0; i < 11; i++ {
		files[filepath.Join("internal/beta", "b"+strconv.Itoa(i)+".go")] =
			"package beta\n\nimport _ \"example.com/fixture/internal/alpha\"\n"
	}
	root := archFixtureRepo(t, archViolationPolicy(), files)
	t.Chdir(root)

	_, truncated, _ := archCapture(t, func() int { return Main(nil) })
	if got := strings.Count(truncated, "[module_dep]"); got != 10 {
		t.Errorf("默认报告应截断到 10 条，实际列出 %d 条", got)
	}
	if !strings.Contains(truncated, "另有 1 处") {
		t.Errorf("默认报告应提示还有未列出的违规，输出：\n%s", truncated)
	}

	_, full, _ := archCapture(t, func() int { return Main([]string{"--report"}) })
	if got := strings.Count(full, "[module_dep]"); got != 11 {
		t.Errorf("--report 应列出全部 11 条，实际 %d 条", got)
	}
	if strings.Contains(full, "另有") {
		t.Errorf("--report 不该有截断提示，输出：\n%s", full)
	}
}

// TestMainReportWriteFailureFailsClosed 报告写不出来 ⇒ 退出码 2。
//
// 报告写了一半就失败（管道提前关闭、磁盘满）时，调用方必须知道「这份报告
// 不完整」——否则它会拿一份残缺的报告当结论。形态上用「写端已关闭的管道」
// 制造写入失败：不依赖 /dev/full 之类的设备，跨环境可复现。
func TestMainReportWriteFailureFailsClosed(t *testing.T) {
	root := archFixtureRepo(t, archViolationPolicy(), archViolatingFiles())
	t.Chdir(root)

	oldOut, oldErr := os.Stdout, os.Stderr
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = outW, errW
	_ = outW.Close() // 写端已关 ⇒ 后续写入一律失败
	code := Main(nil)
	os.Stdout, os.Stderr = oldOut, oldErr
	_ = errW.Close()
	errOut := archReadAll(t, errR)
	_ = errR.Close()
	_ = outR.Close()

	if code != 2 {
		t.Fatalf("报告写失败应退出码 2，得 %d（stderr=%q）", code, errOut)
	}
	if !strings.Contains(errOut, "写报告") {
		t.Errorf("stderr 应说明是写报告失败，得 %q", errOut)
	}
}

// TestMainWarningOnlyDoesNotBlock 警告级违规 ⇒ 退出码 0，结论行标明「不阻断」。
//
// 这条分支最容易在重构时被顺手改成「有违规就非零」——而那会让 warn 级规则
// 变成阻断级（policy 里显式写 severity: warn 的规则就失去意义了）。
// 故钉住：warn 级只报告、不改退出码，且结论行必须说清是警告级。
func TestMainWarningOnlyDoesNotBlock(t *testing.T) {
	policy := archPolicy(`modules:
  - id: alpha
    roots: [internal/alpha]
    requires: []
  - id: beta
    roots: [internal/beta]
    requires: [alpha]
rules:
  - id: warn-demo
    desc: 演示：警告级规则（不阻断）
    severity: warn
    scope: [internal/beta]
    include: ["*.go"]
    forbid_regex: "FORBIDDEN_TOKEN"
`)
	files := map[string]string{
		"internal/alpha/a.go": "package alpha\n",
		"internal/beta/b.go": "package beta\n\nimport _ \"example.com/fixture/internal/alpha\"\n\n" +
			"var marker = \"FORBIDDEN_TOKEN\"\n",
	}
	root := archFixtureRepo(t, policy, files)
	t.Chdir(root)

	code, out, errOut := archCapture(t, func() int { return Main(nil) })
	if code != 0 {
		t.Fatalf("警告级违规不该阻断（退出码应 0），得 %d（stdout=%q stderr=%q）", code, out, errOut)
	}
	if !strings.Contains(out, "warn-demo") {
		t.Errorf("报告应回显警告级规则 id %q，输出：\n%s", "warn-demo", out)
	}
	if !strings.Contains(out, "internal/beta/b.go") {
		t.Errorf("报告应定位到违规定位文件，输出：\n%s", out)
	}
	last := archLastLine(out)
	if !strings.Contains(last, "警告级") || !strings.Contains(last, "不阻断") {
		t.Errorf("末行应是「通过（警告级，不阻断）」结论行，得 %q", last)
	}
}

// archReadAll 读完一个管道并关闭它。
func archReadAll(t *testing.T, r *os.File) string {
	t.Helper()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestRepoRootFindsNearestGoMod repoRoot 从当前目录向上找 go.mod（最近的一个）。
func TestRepoRootFindsNearestGoMod(t *testing.T) {
	root := t.TempDir()
	archWriteFile(t, root, "go.mod", "module example.com/fixture\n\ngo 1.21\n")
	sub := filepath.Join(root, "internal", "tooling", "archcheck")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)

	got, err := repoRoot()
	if err != nil {
		t.Fatalf("仓内应定位到仓根: %v", err)
	}
	// macOS 上 /var 是 /private/var 的软链，Getwd 返回的路径与 t.TempDir() 的
	// 字面路径可能不同，故两边都解析一次再比。
	gotReal, err := filepath.EvalSymlinks(got)
	if err != nil {
		t.Fatal(err)
	}
	wantReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if gotReal != wantReal {
		t.Fatalf("应定位到最近的 go.mod 所在目录 %q，得 %q", wantReal, gotReal)
	}
}
