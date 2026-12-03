package deploy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestRenderPlaceholdersRejectsMissing 漏占位符必须报错。
//
// 这是本包最关键的不变量：漏换占位符的失效形态是
// 「服务能起、行为不对」（比如审批 HMAC 密钥是空字符串），
// 这种故障要到第一次真实审批才暴露。
func TestRenderPlaceholdersRejectsMissing(t *testing.T) {
	tpl := "a: <PLACEHOLDER_ONE>\nb: <PLACEHOLDER_TWO>\n"
	_, err := RenderPlaceholders(tpl, map[string]string{"ONE": "x"})
	if err == nil {
		t.Fatal("漏占位符必须报错")
	}
	if !strings.Contains(err.Error(), "TWO") {
		t.Fatalf("错误信息应指出缺哪个占位符，实际: %v", err)
	}
}

func TestRenderPlaceholdersRejectsEmptyValue(t *testing.T) {
	tpl := "a: <PLACEHOLDER_ONE>\n"
	_, err := RenderPlaceholders(tpl, map[string]string{"ONE": ""})
	if err == nil {
		t.Fatal("空值必须报错——空值与不替换等价，但错误信息要更贴近现场")
	}
}

func TestRenderPlaceholdersRejectsUnknownPlaceholder(t *testing.T) {
	// 模板新增了占位符，部署方必须显式提供。
	// 豁免「不认识的」看似友好，实则把「模板要一个我没提供的密钥」
	// 变成静默的未填充——放行即事故，故一律拦。
	tpl := "a: <PLACEHOLDER_KNOWN>\nb: <PLACEHOLDER_NEW>\n"
	_, err := RenderPlaceholders(tpl, map[string]string{"KNOWN": "v"})
	if err == nil {
		t.Fatal("未知占位符必须报错（不得静默放行）")
	}
	if !strings.Contains(err.Error(), "NEW") {
		t.Fatalf("错误信息应指出缺哪个占位符，实际: %v", err)
	}
	// 错误信息要告诉使用者怎么补
	if !strings.Contains(err.Error(), "--secret") {
		t.Fatalf("错误信息应说明如何提供密钥，实际: %v", err)
	}
}

func TestRenderPlaceholdersIgnoresCommentExamples(t *testing.T) {
	// 模板头部注释里就写着「占位符 <PLACEHOLDER_*> 在发放部署包时用 openssl rand 注入」——
	// 那不是真占位符。扫到它会误报「缺一个叫 PLACEHOLDER_ 的占位符」。
	tpl := "# 占位符 <PLACEHOLDER_*> 在发放部署包时注入\nsecret: \"<PLACEHOLDER_APPROVAL_SECRET>\"\n"
	out, err := RenderPlaceholders(tpl, map[string]string{"APPROVAL_SECRET": "v"})
	if err != nil {
		t.Fatalf("注释里的示例不应被判为缺占位符: %v", err)
	}
	if !strings.Contains(out, "secret: \"v\"") {
		t.Fatalf("真占位符应被替换: %q", out)
	}
	// 注释里的示例应原样保留（它是给人看的说明）
	if !strings.Contains(out, "<PLACEHOLDER_*>") {
		t.Fatalf("注释里的示例文本应原样保留: %q", out)
	}
}

func TestRenderPlaceholdersIgnoresHashInsideQuotes(t *testing.T) {
	// 值里的 # 不是注释（token#abc），不能被当注释切掉。
	tpl := "token: \"a#b<PLACEHOLDER_X>\"\n"
	out, err := RenderPlaceholders(tpl, map[string]string{"X": "z"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "a#bz") {
		t.Fatalf("引号内的 # 不应被当注释，实际: %q", out)
	}
}

func TestRenderPlaceholdersSuccess(t *testing.T) {
	tpl := "secret: \"<PLACEHOLDER_APPROVAL_SECRET>\"\n"
	out, err := RenderPlaceholders(tpl, map[string]string{"APPROVAL_SECRET": "abc123"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "abc123") || strings.Contains(out, "PLACEHOLDER") {
		t.Fatalf("渲染结果不对: %q", out)
	}
}

func TestUnfilledPlaceholders(t *testing.T) {
	tpl := "<PLACEHOLDER_A> <PLACEHOLDER_B> <PLACEHOLDER_C>"
	got := UnfilledPlaceholders(tpl, map[string]string{"A": "x", "B": ""})
	if len(got) != 2 {
		t.Fatalf("应报 2 个未填充，实际: %v", got)
	}
}

func TestGenerateSecretLength(t *testing.T) {
	s, err := GenerateSecret(32)
	if err != nil {
		t.Fatal(err)
	}
	if len(s) != 64 {
		t.Fatalf("32 字节 hex 应为 64 字符，实际 %d", len(s))
	}
	// 两次生成必须不同——相同即随机源坏了。
	s2, _ := GenerateSecret(32)
	if s == s2 {
		t.Fatal("两次生成相同——随机源有问题")
	}
}

func TestGenerateSecretRejectsNonPositive(t *testing.T) {
	if _, err := GenerateSecret(0); err == nil {
		t.Fatal("0 字节必须报错")
	}
}

func TestParseEnvIgnoresCommentsAndQuotes(t *testing.T) {
	env := ParseEnv("# 注释\nA=1\nB=\"two\"\nC='three'\n\nD=\n")
	if env.Values["A"] != "1" {
		t.Fatalf("A 应为 1，实际 %q", env.Values["A"])
	}
	if env.Values["B"] != "two" {
		t.Fatalf("B 应去掉引号，实际 %q", env.Values["B"])
	}
	if env.Values["C"] != "three" {
		t.Fatalf("C 应去掉引号，实际 %q", env.Values["C"])
	}
	if env.Values["D"] != "" {
		t.Fatalf("D 应为空，实际 %q", env.Values["D"])
	}
}

func TestParseEnvDoesNotExpandShell(t *testing.T) {
	// .env 是数据不是脚本：解析器若跑 shell 展开，
	// 一个从模板复制来的值里带 $(...) 就会在部署机上执行。
	env := ParseEnv("CMD=$(rm -rf /)\n")
	if env.Values["CMD"] != "$(rm -rf /)" {
		t.Fatalf("不应展开 shell，实际 %q", env.Values["CMD"])
	}
}

func TestEnvFileEmptyKeys(t *testing.T) {
	env := ParseEnv("A=1\nB=\n")
	empty := env.EmptyKeys()
	if len(empty) != 1 || empty[0] != "B" {
		t.Fatalf("空键应只有 B，实际 %v", empty)
	}
}

func TestWriteFileSecurePermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", ".env")
	if err := WriteFileSecure(path, []byte("K=v\n")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("权限应为 0600，实际 %o", perm)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "K=v\n" {
		t.Fatalf("内容不对: %q", data)
	}
}

func TestWriteFileSecureNoPartialFileOnFailure(t *testing.T) {
	// 目标路径是目录时写入必须失败，且**不能留下半截文件**。
	dir := t.TempDir()
	target := filepath.Join(dir, "adir")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileSecure(target, []byte("x")); err == nil {
		t.Fatal("写入目录应失败")
	}
	// 目录里不该多出临时文件残留
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Fatalf("留下临时文件残留: %s", e.Name())
		}
	}
}

// ── 探活 ──

func TestProbeDistinguishesFailureKinds(t *testing.T) {
	// 服务没起（连接拒绝） vs 服务起了但不健康（500）——修法完全不同。
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL
	dead.Close() // 关掉即连接拒绝

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		_, _ = w.Write([]byte("boom"))
	}))
	defer bad.Close()

	rep := Probe(context.Background(), &http.Client{Timeout: 2 * time.Second}, []ProbeTarget{
		{Name: "死的", URL: deadURL, Critical: true},
		{Name: "坏的", URL: bad.URL, Critical: true},
	})
	if rep.OK {
		t.Fatal("两项都失败，整体不应通过")
	}
	failed := rep.Failed()
	if len(failed) != 2 {
		t.Fatalf("应报 2 项失败，实际 %d", len(failed))
	}
	// 两项的失败原因必须不同：一个是连接失败，一个是 HTTP 500
	if failed[0].Detail == failed[1].Detail {
		t.Fatalf("失败原因应可区分，实际两���相同: %q", failed[0].Detail)
	}
}

func TestProbeDoesNotShortCircuit(t *testing.T) {
	// 第一项失败不能导致后续项不跑——排障需要知道「哪几项挂了」。
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer first.Close()
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer second.Close()

	rep := Probe(context.Background(), nil, []ProbeTarget{
		{Name: "一", URL: first.URL, Critical: true},
		{Name: "二", URL: second.URL, Critical: true},
	})
	if len(rep.Results) != 2 {
		t.Fatalf("应跑完两项，实际 %d", len(rep.Results))
	}
}

func TestProbeNonCriticalFailureDoesNotFailOverall(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
	}))
	defer srv.Close()
	rep := Probe(context.Background(), nil, []ProbeTarget{
		{Name: "指标", URL: srv.URL, Critical: false},
	})
	if !rep.OK {
		t.Fatal("非阻断项失败不应让整体失败")
	}
	if len(rep.Warned()) != 1 {
		t.Fatalf("应报 1 项告警，实际 %d", len(rep.Warned()))
	}
}

func TestProbeExtractsDegradedStatus(t *testing.T) {
	// 「HTTP 200 + status=degraded」比「HTTP 200」信息量大得多——
	// 后者会让人以为服务正常。
	//
	// 形态取**真实信封**（status 与 checks 都在 data 下、checks 是数组、
	// 单项详情在 error 字段），与 probe_contract_test.go 里驱动真 handler
	// 的那条同源。此前这里手写的是扁平形态，解析器与夹具一起错、永远绿。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"data":{"status":"degraded","checks":[` +
			`{"name":"db","status":"ok"},{"name":"mcp-url","status":"degraded","error":"url server 超时"}` +
			`]},"message":"service degraded"}`))
	}))
	defer srv.Close()
	rep := Probe(context.Background(), nil, []ProbeTarget{{Name: "健康", URL: srv.URL, Critical: true}})
	res := rep.Results[0]
	if !strings.Contains(res.Detail, "degraded") {
		t.Fatalf("应摘出 degraded，实际: %q", res.Detail)
	}
	if !strings.Contains(res.Detail, "mcp-url") {
		t.Fatalf("应摘出失败检查项名 mcp-url，实际: %q", res.Detail)
	}
	if !strings.Contains(res.Detail, "url server 超时") {
		t.Fatalf("应摘出失败检查项详情，实际: %q", res.Detail)
	}
}

func TestWaitHealthyTimesOutWithReport(t *testing.T) {
	// 超时后仍必须返回完整报告：那一刻各项状态是排障第一手信息。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
	}))
	defer srv.Close()
	rep, err := WaitHealthy(context.Background(), srv.URL, 2*time.Second)
	if err == nil {
		t.Fatal("应超时")
	}
	if rep == nil || len(rep.Results) == 0 {
		t.Fatal("超时必须带回报告")
	}
}

// TestWaitHealthyJoinsTrailingSlashBaseURL 基址带尾斜杠时，探针路径不得拼成
// "//health"——双斜杠在网关/框架侧的处理并不一致（有的 404、有的 301，
// 301 还会把探活变成重定向链）。
//
// 这是批次六百三十八把三处 `strings.TrimRight(baseURL,"/") + "/x"` 收编到
// `pathx.JoinURL` 的承重用例：把 JoinURL 换回裸拼接，本用例立刻变红（服务端
// 收到 "//health" 返回 404 → 验收不通过）。
func TestWaitHealthyJoinsTrailingSlashBaseURL(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/health":
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		case "/readyz":
			_, _ = w.Write([]byte(`{"status":"ready"}`))
		case "/metrics":
			_, _ = w.Write([]byte("# HELP bianque_build_info 1\n"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	rep, err := WaitHealthy(context.Background(), srv.URL+"/", 5*time.Second)
	if err != nil {
		t.Fatalf("带尾斜杠基址应验收通过, err=%v report=%+v", err, rep)
	}
	for _, p := range paths {
		if strings.Contains(p, "//") {
			t.Fatalf("探针路径出现双斜杠: %v", paths)
		}
	}
}

// ── 计划（幂等）──

func writeTemplates(t *testing.T, dir string) (string, string) {
	t.Helper()
	tpl := filepath.Join(dir, "config.yaml.example")
	env := filepath.Join(dir, ".env.example")
	if err := os.WriteFile(tpl, []byte("secret: \"<PLACEHOLDER_APPROVAL_SECRET>\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(env, []byte("OPENAI_API_KEY=\nBQ_CREDENTIAL_KEY=\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return tpl, env
}

func TestPlanIsIdempotentAndDoesNotRotateSecrets(t *testing.T) {
	src := t.TempDir()
	tpl, envTpl := writeTemplates(t, src)
	deployDir := t.TempDir()

	opt := Options{
		Dir:             deployDir,
		TemplatePath:    tpl,
		EnvTemplatePath: envTpl,
		SkipStart:       true,
		SkipProbe:       true,
	}
	res1, err := Plan(context.Background(), opt)
	if err != nil {
		t.Fatal(err)
	}
	if len(res1.Generated) == 0 {
		t.Fatal("首次应生成密钥")
	}
	firstSecret := res1.Generated["APPROVAL_SECRET"]

	// 第二次跑：不应重新生成（幂等）
	res2, err := Plan(context.Background(), opt)
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Generated) != 0 {
		t.Fatalf("重复部署不应重新生成密钥，实际: %v", res2.Generated)
	}
	// 渲染出的 config 里必须还是第一次的密钥
	data, err := os.ReadFile(res2.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), firstSecret) {
		t.Fatalf("重复部署应复用原密钥")
	}
}

func TestPlanRotateSecretsGeneratesNew(t *testing.T) {
	src := t.TempDir()
	tpl, envTpl := writeTemplates(t, src)
	deployDir := t.TempDir()

	opt := Options{Dir: deployDir, TemplatePath: tpl, EnvTemplatePath: envTpl, SkipStart: true, SkipProbe: true}
	res1, _ := Plan(context.Background(), opt)
	opt.RotateSecrets = true
	res2, err := Plan(context.Background(), opt)
	if err != nil {
		t.Fatal(err)
	}
	if res2.Generated["APPROVAL_SECRET"] == res1.Generated["APPROVAL_SECRET"] {
		t.Fatal("轮换应产生新密钥")
	}
}

func TestPlanFailsOnUnfilledPlaceholder(t *testing.T) {
	src := t.TempDir()
	envTpl := filepath.Join(src, ".env.example")
	tpl := filepath.Join(src, "config.yaml.example")
	// 模板里有一个本工具不提供值的占位符 → 必须失败
	if err := os.WriteFile(tpl, []byte("a: <PLACEHOLDER_APPROVAL_SECRET>\nb: <PLACEHOLDER_SOME_NEW_KEY>\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envTpl, []byte("OPENAI_API_KEY=\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Plan(context.Background(), Options{
		Dir: t.TempDir(), TemplatePath: tpl, EnvTemplatePath: envTpl, SkipStart: true, SkipProbe: true,
	})
	if err == nil {
		t.Fatal("占位符填不全必须失败——不能放行")
	}
	if !strings.Contains(err.Error(), "SOME_NEW_KEY") {
		t.Fatalf("错误应指出缺哪个占位符，实际: %v", err)
	}
}

func TestPlanAcceptsExternallyProvidedSecret(t *testing.T) {
	src := t.TempDir()
	envTpl := filepath.Join(src, ".env.example")
	tpl := filepath.Join(src, "config.yaml.example")
	if err := os.WriteFile(tpl, []byte("a: <PLACEHOLDER_SOME_NEW_KEY>\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(envTpl, []byte("OPENAI_API_KEY=\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	deployDir := t.TempDir()
	res, err := Plan(context.Background(), Options{
		Dir: deployDir, TemplatePath: tpl, EnvTemplatePath: envTpl,
		Secrets:   map[string]string{"SOME_NEW_KEY": "externally-provided"},
		SkipStart: true, SkipProbe: true,
	})
	if err != nil {
		t.Fatalf("外部提供的密钥应被接受: %v", err)
	}
	data, _ := os.ReadFile(res.ConfigPath)
	if !strings.Contains(string(data), "externally-provided") {
		t.Fatalf("外部密钥应被渲染进配置，实际: %q", string(data))
	}
}

func TestPlanDryRunWritesNothing(t *testing.T) {
	src := t.TempDir()
	tpl, envTpl := writeTemplates(t, src)
	deployDir := t.TempDir()
	_, err := Plan(context.Background(), Options{
		Dir: deployDir, TemplatePath: tpl, EnvTemplatePath: envTpl, DryRun: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(deployDir, "etc", "config-prod.yaml")); !os.IsNotExist(err) {
		t.Fatal("dry-run 不应落盘")
	}
}
