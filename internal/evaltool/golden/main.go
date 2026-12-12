// Package golden 是金标准评测 runner（原 scripts/eval-golden/run.sh 的 Go 化；真实 LLM，花钱）的可导入实现。
//
// 20 条运维工单逐条建会话 → 等终态（waiting_approval 自动批准）→ 抓报告。
//
// 用法：
//
//	export OPENAI_API_KEY=sk-...          # 或 etc llm.api_key_env 指定的 key 名
//	export BQ_TOOLS_BIN=.../bianque-tools # 工具面二进制（可选，缺失=工具面降级）
//	go run ./cmd/eval golden              # 结果落 scripts/eval-golden/out/<ts>/
//
// 端口/库均隔离（BQ_EVAL_PORT=8946、data-eval/），不影响 8900 用户实例。评分见
// scripts/eval-golden/score.md；路由维度可用 cmd/evalgrade 自动判分。
//
// 断点续跑：BQ_EVAL_OUT 指向既有目录即续跑模式（summary 已有 id 跳过），分多个
// 块接力。与原 bash 版的既知偏差（改进）：断点检查前置——原版先建会话再跳过，
// 会给续跑工单留下孤儿会话。
//
// 入口形态（批次三百五十六 cmd 入口收拢）：实现下沉为可导入包，Main(args) 返回
// 退出码；命令行面由 internal/evaltool 族门面分发（bianque eval golden …）。
package golden

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oagentkit/runtime/procx"
)

const (
	defaultPort        = 8946
	defaultPerCaseWait = 1800 // 真实链路预算（秒）：实测 docker-restart 诊断段 85 次 LLM 调用约 18 分钟，审批 30min TTL——更短预算会在审批出现前耗尽
)

type caseRow struct {
	id, entry, host, input string
}

// evalEnv 评测运行环境（端口/目录/预算/token 的 env 装配产物）。
type evalEnv struct {
	port      int
	base      string
	bin       string
	dataDir   string
	outDir    string
	casesPath string
	perCase   int
	evalTok   string // 可缺省：eval 实例 auth 关闭，Bearer 不被解析
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// str 宽容取值：map 链上任何一环缺失/类型不符返回 ""（对齐原 python try/except
// 的兜底语义——响应形态漂移不炸 runner）。
func str(m any, path ...string) string {
	cur := m
	for _, k := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = mm[k]
	}
	s, _ := cur.(string)
	return s
}

// pendingField 挂起字段双路径读（与 status 的 data.session./data. 双形对齐）：
// 嵌套 session 形与扁平形都吃，缺字段返回 ""（应答块自然不触发＝旧行为兜底）。
func pendingField(sr any, key string) string {
	if v := str(sr, "data", "session", key); v != "" {
		return v
	}
	return str(sr, "data", key)
}

// clarifyAnswer 澄清应答选择（2026-12-12 二轮）：cpu-load 实锤——带选项的
// pending_question（CPU/内存/磁盘 IO/…）复读 case input 不被采纳，模型再问、
// cap 烧完带「待确认」假终报。选择序：target 挂起答 host；带选项时选项标签在
// 用例文本（input+entry+id 小写）里首个命中、未命中取首项（具体选项优于复读）；
// 否则重发 case input（term 消歧走「换话题」分支＝原诉求重新分类进真实诊断）。
func clarifyAnswer(sr any, c caseRow) string {
	if pc := pendingField(sr, "pending_clarify"); strings.Contains(pc, `"k":"target"`) {
		return c.host
	}
	if raw := pendingField(sr, "pending_options"); raw != "" {
		var opts []struct {
			Label string `json:"label"`
		}
		if err := json.Unmarshal([]byte(raw), &opts); err == nil && len(opts) > 0 {
			hay := strings.ToLower(c.input + " " + c.entry + " " + c.id)
			for _, o := range opts {
				lb := strings.ToLower(strings.TrimSpace(o.Label))
				if lb != "" && strings.Contains(hay, lb) {
					return o.Label
				}
			}
			return opts[0].Label
		}
	}
	return c.input
}

// genEvalConfig 由 config-local.yaml 生成 config-eval.yaml：auth 段前插入放大
// 的匿名配额（auth.enabled=false 的实例仍受匿名提问配额（5 问/天）约束，第 6 条
// 起全部 create-failed；配额覆盖走独立文件——-mint admin token 不可行，auth
// 关闭时 Bearer 不被解析）。生成必须在二进制启动前——-env eval 依赖此文件。
// 勿把 anon_quota 写回 config-local（A76 生成器会撞重复键）。
func genEvalConfig(src string) (string, error) {
	before, after, ok := strings.Cut(src, "\nauth:\n")
	if !ok {
		return "", ekiterrors.New("config-local 缺 auth 段，eval 前置假设漂移")
	}
	head, sep, tail := before, "\nauth:\n", after
	// 剥既有 anon_quota 块（若有）——替换为单个 \n（吞掉块首换行须补回）
	re := regexp.MustCompile(`\n[ \t]*anon_quota:\n(\n|[ \t].*\n|\n)*`)
	if loc := re.FindStringIndex(tail); loc != nil {
		tail = tail[:loc[0]] + "\n" + tail[loc[1]:]
	}
	quota := "  anon_quota:\n    daily_questions: 9999\n    ip_daily: 9999\n"
	return head + sep + quota + tail, nil
}

func httpJSON(method, url string, body []byte, bearer string) (any, int) {
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		return nil, 0
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, 0
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var v any
	_ = json.Unmarshal(raw, &v)
	return v, resp.StatusCode
}

// loadEvalEnv 装配评测环境（env 覆盖 + 前置检查 + 目录准备）。
//
// 前置检查失败不在本处 os.Exit：诊断在发生点打印（输出逐字保持原样），退出码
// 以 exitErr 上抛，由 Main 翻译成返回值——库包不能自己终结进程。
func loadEvalEnv() (evalEnv, error) {
	port, _ := strconv.Atoi(envOr("BQ_EVAL_PORT", strconv.Itoa(defaultPort)))
	e := evalEnv{
		port:      port,
		base:      fmt.Sprintf("http://127.0.0.1:%d", port),
		bin:       envOr("BQ_EVAL_BIN", "bin/bianque-eval"), // 可改名隔离：多实例并跑时同名 pkill 会互杀（2026-12-13 双会话实锤）
		dataDir:   "data-eval",
		outDir:    envOr("BQ_EVAL_OUT", fmt.Sprintf("scripts/eval-golden/out/%s", time.Now().Format("20060102-150405"))),
		casesPath: "scripts/eval-golden/cases.tsv",
		perCase:   0,
		evalTok:   os.Getenv("EVAL_TOK"),
	}
	e.perCase, _ = strconv.Atoi(envOr("BQ_EVAL_TIMEOUT", strconv.Itoa(defaultPerCaseWait)))
	if _, err := os.Stat(e.casesPath); err != nil {
		fmt.Println("缺", e.casesPath)
		return e, &exitErr{code: 1}
	}
	if os.Getenv("OPENAI_API_KEY") == "" && os.Getenv("BAILIAN_API_KEY") == "" {
		fmt.Println("⚠ 未见 OPENAI_API_KEY/BAILIAN_API_KEY——若 llm.api_key_env 另有指定请自行导出，否则将静默回退 mock（评测无效）")
	}
	// 清理上一轮残留实例（原 pkill -f 语义）
	_ = exec.Command("pkill", "-f", e.bin).Run()
	_ = os.MkdirAll(e.dataDir, 0o755)
	_ = os.MkdirAll(e.outDir, 0o755)
	return e, nil
}

// evalChildEnv 评测实例（服务子进程）的环境：procx 白名单 + 配置点名过、
// 需要从父进程读的密钥变量 + 显式注入项。
//
// 为什么不再 os.Environ()（批次五百零一）：egress_paths 判据第 ⑤ 条禁止启动点
// 把全量父环境交给子进程——评测实例只需要「能跑」与「密钥」，不需要宿主 shell
// 的其余变量。密钥**按名透传**而不是注入值：密钥不落配置文件是既有纪律
// （conf.llm.api_key_env 只存变量名），所以必须把配置点过名的变量透传给子进程，
// 否则它读不到 key、静默回退 mock——评测看起来跑完了，结果却是无效的。
func evalChildEnv(cfg string, extra ...string) []string {
	names := append([]string{}, extra...)
	for _, m := range apiKeyEnvRe.FindAllStringSubmatch(cfg, -1) {
		names = append(names, m[1])
	}
	return procx.ChildEnv(names)
}

// apiKeyEnvRe 匹配配置里的 api_key_env 变量名（值可能带引号）。
// ⚠ `\s*` 不是 `s*`（批502 引入时反斜杠被吞 ⇒ 匹配恒空 ⇒ key 从未透传 ⇒ 此后
// 每轮金标准都静默回退 mock 假绿，直到批后复跑被 key401 挡住才没人发现；2026-12-12 实弹）。
var apiKeyEnvRe = regexp.MustCompile(`api_key_env:\s*"?([A-Za-z_][A-Za-z0-9_]*)"?`)

// llmKeyEnvName 只取 **llm 段**的 api_key_env（其余段如 embed 的占位 key 不设门槛）：
// 自 "\nllm:" 切到下一个顶层段（行首 [a-z_]+:，嵌套键带缩进不会误切）。
func llmKeyEnvName(cfg string) string {
	i := strings.Index(cfg, "\nllm:")
	if i < 0 {
		return ""
	}
	seg := cfg[i+len("\nllm:"):]
	if j := regexp.MustCompile(`\n[a-z_]+:`).FindStringIndex(seg); j != nil {
		seg = seg[:j[0]]
	}
	if m := apiKeyEnvRe.FindStringSubmatch(seg); m != nil {
		return m[1]
	}
	return ""
}

// envHasNonEmpty 子进程环境里 name 存在且值非空（纯名透传只在父进程有值时才带过去）。
func envHasNonEmpty(env []string, name string) bool {
	prefix := name + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) && len(kv) > len(prefix) {
			return true
		}
	}
	return false
}

// startEvalServer 生成 eval 配置 → 构建二进制 → 拉起隔离实例 → 等健康检查就绪。
// 返回服务进程（调用方 defer/收尾 Kill）。
//
// 各失败分支不再 os.Exit：诊断在发生点打印（输出逐字保持原样），退出码以
// exitErr 上抛，由 Main 翻译成返回值。
func startEvalServer(e evalEnv) (*exec.Cmd, error) {
	cfgSrc, err := os.ReadFile("etc/config-local.yaml")
	if err != nil {
		fmt.Println("读 etc/config-local.yaml:", err)
		return nil, &exitErr{code: 1}
	}
	cfg, err := genEvalConfig(string(cfgSrc))
	if err != nil {
		fmt.Println("生成 eval 配置:", err)
		return nil, &exitErr{code: 1}
	}
	if err := os.WriteFile("etc/config-eval.yaml", []byte(cfg), 0o644); err != nil {
		fmt.Println("写 etc/config-eval.yaml:", err)
		return nil, &exitErr{code: 1}
	}
	if _, code := httpJSON(http.MethodGet, e.base+"/health", nil, ""); code == 200 {
		fmt.Printf("⚠ %d 仍有存活实例（本轮跑在旧配置上）\n", e.port)
	}
	// 主二进制在 cmd/bianque（cmd 入口收拢后根目录无 .go）——`go build .` 会报
	// "no Go files in <根>" 直接 exit1（金标准自批356 收拢后首次复跑即踩，2026-12-12）。
	// BQ_EVAL_SKIP_BUILD=1 跳过构建直用既有 e.bin（无 Go 工具链的远端机跑法：
	// 本机交叉编译 linux/arm64 后整包 scp，2026-12-12 43 直连网关跑法）。
	if os.Getenv("BQ_EVAL_SKIP_BUILD") == "1" {
		if _, err := os.Stat(e.bin); err != nil {
			fmt.Println("✗ BQ_EVAL_SKIP_BUILD=1 但", e.bin, "不存在——先交叉编译放到位")
			return nil, &exitErr{code: 1}
		}
		fmt.Println("跳过构建（BQ_EVAL_SKIP_BUILD），直用", e.bin)
	} else {
		build := exec.Command("go", "build", "-o", e.bin, "./cmd/bianque")
		build.Env = procx.ChildEnv([]string{"GOCACHE", "GOPATH", "GOMODCACHE", "GOFLAGS", "GOPROXY", "GOTOOLCHAIN", "GOWORK", "CGO_ENABLED", "GOOS", "GOARCH"})
		build.Stdout, build.Stderr = os.Stdout, os.Stderr
		if err := build.Run(); err != nil {
			return nil, &exitErr{code: 1}
		}
	}
	serverLog, err := os.Create(filepath.Join(e.outDir, "server.log"))
	if err != nil {
		fmt.Println("开 server.log:", err)
		return nil, &exitErr{code: 1}
	}
	srv := exec.Command("./"+e.bin, "-env", "eval") // 必带：否则二进制缺省读 config-local，anon_quota 注入形同虚设（实弹：第 6 例起全 429）
	childEnv := evalChildEnv(cfg, "BQ_SERVER_PORT="+strconv.Itoa(e.port), "BQ_SQLITE_PATH="+e.dataDir+"/bianque.db", "BQ_TOOLS_BIN")
	// key fail-fast（2026-12-12 实弹）：llm.api_key_env 点名的变量在子进程环境缺失
	// ⇒ 服务静默回退 mock ⇒ 整轮「跑完」的评测全是占位报告（假绿）。宁可当场失败。
	if name := llmKeyEnvName(cfg); name != "" && !envHasNonEmpty(childEnv, name) {
		fmt.Printf("✗ llm.api_key_env=%s 在子进程环境为空——子进程会静默回退 mock（评测无效）。先 export %s=<key> 再跑。\n", name, name)
		return nil, &exitErr{code: 1}
	}
	if !envHasNonEmpty(childEnv, "BQ_TOOLS_BIN") {
		fmt.Println("⚠ 未透传 BQ_TOOLS_BIN：工具面将降级（7 个 MCP server 被剔），报告证据面残缺")
	}
	srv.Env = childEnv
	srv.Stdout, srv.Stderr = serverLog, serverLog
	if err := srv.Start(); err != nil {
		fmt.Println("起服务:", err)
		return nil, &exitErr{code: 1}
	}
	for range 40 {
		if _, code := httpJSON(http.MethodGet, e.base+"/health", nil, ""); code == 200 {
			fmt.Printf("服务就绪 :%d，报告目录 %s\n", e.port, e.outDir)
			return srv, nil
		}
		time.Sleep(time.Second)
	}
	fmt.Printf("服务未就绪（见 %s/server.log）\n", e.outDir)
	return nil, &exitErr{code: 1}
}

// loadResumeState 续跑态：summary.csv 既有 id 集合（断点跳过依据；新目录写表头）
// 与追加写句柄。
//
// 打开失败不再 os.Exit：诊断在发生点打印（输出逐字保持原样），退出码以 exitErr
// 上抛，由 Main 翻译成返回值。
func loadResumeState(e evalEnv) (*os.File, map[string]bool, error) {
	summaryPath := filepath.Join(e.outDir, "summary.csv")
	if _, err := os.Stat(summaryPath); err != nil {
		_ = os.WriteFile(summaryPath, []byte("id,status,session_id,case_id\n"), 0o644)
	}
	done := map[string]bool{}
	if raw, err := os.ReadFile(summaryPath); err == nil {
		for _, line := range strings.Split(string(raw), "\n")[1:] {
			if id := strings.SplitN(line, ",", 2); len(id) == 2 && id[0] != "" {
				done[id[0]] = true
			}
		}
	}
	summary, err := os.OpenFile(summaryPath, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		fmt.Println("开 summary:", err)
		return nil, nil, &exitErr{code: 1}
	}
	return summary, done, nil
}

// loadCases 读取工单 TSV（跳过表头；至少 4 列且 id 非空）。
//
// 读取/解析失败不再 os.Exit：诊断在发生点打印（输出逐字保持原样），退出码以
// exitErr 上抛，由 Main 翻译成返回值。
func loadCases(e evalEnv) ([]caseRow, error) {
	raw, err := os.ReadFile(e.casesPath)
	if err != nil {
		fmt.Println("读 cases:", err)
		return nil, &exitErr{code: 1}
	}
	tsv := csv.NewReader(bytes.NewReader(raw))
	tsv.Comma = '\t'
	recs, err := tsv.ReadAll()
	if err != nil {
		fmt.Println("cases.tsv 解析:", err)
		return nil, &exitErr{code: 1}
	}
	var out []caseRow
	for _, r := range recs[1:] {
		if len(r) < 4 || r[0] == "" {
			continue
		}
		out = append(out, caseRow{id: r[0], entry: r[1], host: r[2], input: r[3]})
	}
	return out, nil
}

// runCase 单工单：建会话 → 等终态（waiting_approval 自动批准，评测口径=评诊断质量
// 不评审批门，单工单最多批 3 次）→ 抓报告 markdown 落盘 → 追加 summary 行。
func runCase(e evalEnv, summary *os.File, c caseRow) {
	payload, _ := json.Marshal(map[string]string{"entry": c.entry, "input": c.input, "host": c.host})
	resp, code := httpJSON(http.MethodPost, e.base+"/api/v1/sessions", payload, e.evalTok)
	sid := str(resp, "data", "session_id")
	if sid == "" {
		fmt.Fprintln(summary, c.id+",create-failed,,,")
		fmt.Println("✗", c.id, "建会话失败（http", code, "）")
		return
	}
	status := ""
	approved := 0
	answered := 0 // 澄清自动应答次数（上限 2，防拉锯）
	for i := 0; i < e.perCase; i++ {
		sr, _ := httpJSON(http.MethodGet, e.base+"/api/v1/sessions/"+sid, nil, e.evalTok)
		st := str(sr, "data", "session", "status")
		if st == "" {
			st = str(sr, "data", "status")
		}
		if st == "waiting_approval" && approved < 3 {
			ar, _ := httpJSON(http.MethodGet, e.base+"/api/v1/approvals?status=pending&limit=200", nil, e.evalTok)
			if aid := findApproval(ar, sid); aid != "" {
				body, _ := json.Marshal(map[string]string{"decision": "approved", "decision_note": "eval-golden 自动批准"})
				_, _ = httpJSON(http.MethodPost, e.base+"/api/v1/approvals/"+aid+"/decide", body, e.evalTok)
				approved++
				fmt.Printf("  · %s 审批单 %s 已自动批准\n", c.id, aid)
			}
		}
		// 澄清自动应答（2026-12-12，r3 cpu-load 实锤；同日二轮修）：关键词消歧/target
		// 反问在 eval 无人应答 ⇒ 会话带「待确认」报告收口（假终报，评分面拿不到诊断）。
		// 对齐审批自动批的思路：检测 pending_question → 应答 → 继续轮询。应答选择见
		// clarifyAnswer（带选项按用例文本匹配标签，复读 input 不被采纳=二轮实锤）。
		// 上限 3 次：答完仍挂起=接受终态（不再拉锯）。
		if q := pendingField(sr, "pending_question"); q != "" && answered < 3 {
			ans := clarifyAnswer(sr, c)
			body, _ := json.Marshal(map[string]string{"text": ans})
			_, _ = httpJSON(http.MethodPost, e.base+"/api/v1/sessions/"+sid+"/input", body, e.evalTok)
			answered++
			fmt.Printf("  · %s 澄清自动应答（%s）\n", c.id, ans)
			// 等状态机消费应答（pending 异步清除）——立即重询读到 stale pending 会
			// 双答同问烧光 cap（二轮实锤：两次同文应答秒回，再问无人接=假终报）。
			time.Sleep(6 * time.Second)
			continue
		}
		switch st {
		case "succeeded", "failed", "timed_out", "cancelled", "needs_review":
			status = st
		}
		if status != "" {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if status == "" {
		status = "pending-timeout"
	}
	cr, _ := httpJSON(http.MethodGet, e.base+"/api/v1/sessions/"+sid, nil, e.evalTok)
	caseID := str(cr, "data", "session", "case_id")
	if caseID == "" {
		caseID = str(cr, "data", "case_id")
	}
	if caseID != "" {
		// 报告体原样落盘（markdown 文本）
		if b, err := httpGetBytes(e.base + "/api/v1/cases/" + caseID + "/report"); err == nil {
			_ = os.WriteFile(filepath.Join(e.outDir, c.id+".md"), b, 0o644)
		}
	}
	fmt.Fprintf(summary, "%s,%s,%s,%s\n", c.id, status, sid, caseID)
	fmt.Printf("· %s → %s\n", c.id, status)
}

// Main 是命令行入口：跑一轮金标准评测，返回进程退出码（0=成功，1=失败）。
//
// 参数面用独立 FlagSet 而非全局 flag——族门面把多个工具塞进同一二进制，全局
// flag 集会让同名 flag 互相覆盖（flag redefined panic），且各工具的 flag 语义
// 互不相干。
func Main(args []string) int {
	// -only 定向补跑（批次一百三十二）：id 含该子串的用例才执行——补冲突类用例时
	// 不重烧全量额度；断点续跑（BQ_EVAL_OUT 复用）语义不变，两者可叠加。
	fs := flag.NewFlagSet("golden", flag.ExitOnError)
	only := fs.String("only", "", "只跑 id 含该子串的用例（定向补跑；缺省全量）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	e, err := loadEvalEnv()
	if err != nil {
		return exitCode(err)
	}
	srv, err := startEvalServer(e)
	if err != nil {
		return exitCode(err)
	}
	defer func() { _ = srv.Process.Kill() }()

	summary, done, err := loadResumeState(e)
	if err != nil {
		return exitCode(err)
	}
	defer summary.Close()

	cases, err := loadCases(e)
	if err != nil {
		return exitCode(err)
	}
	for _, c := range cases {
		if *only != "" && !strings.Contains(c.id, *only) {
			continue
		}
		if done[c.id] {
			fmt.Println("↷", c.id, "已有记录（断点续跑跳过）")
			continue
		}
		runCase(e, summary, c)
	}

	_ = srv.Process.Kill()
	_ = exec.Command("pkill", "-f", e.bin).Run()
	fmt.Printf("完成。逐条报告：%s/*.md；汇总：%s\n", e.outDir, filepath.Join(e.outDir, "summary.csv"))
	fmt.Println("下一步：对照 scripts/eval-golden/score.md 人工打分，归档为当轮基线；路由维度可 go run ./cmd/evalgrade <summary.csv> <sqlite> cases.tsv")
	return 0
}

// exitErr 是「诊断已在发生点打印、进程应以该码退出」的信号——库包不能自己
// os.Exit（族门面还要收尾），故把退出码沿调用链上抛，Main 只翻译成返回值，
// 不重复打印（原实现是打印后直接退出，输出逐字保持）。
type exitErr struct {
	code int
}

func (e *exitErr) Error() string {
	return fmt.Sprintf("exit %d", e.code)
}

// exitCode 把上抛的退出错误翻译成退出码；非 exitErr 一律按 1 处理（保守侧）。
func exitCode(err error) int {
	if ee, ok := errors.AsType[*exitErr](err); ok {
		return ee.code
	}
	return 1
}

// digItems/findApproval 审批单匹配：data.items[] 中 session_id 相同者的 approval_id
// （端点键=items——曾误写 approvals 导致自动批准从未生效，实弹教训在案）。
func findApproval(root any, sid string) string {
	data, _ := root.(map[string]any)
	if data == nil {
		return ""
	}
	items, _ := data["data"].(map[string]any)
	if items == nil {
		return ""
	}
	list, _ := items["items"].([]any)
	for _, it := range list {
		m, _ := it.(map[string]any)
		if m == nil {
			continue
		}
		if s, _ := m["session_id"].(string); s == sid {
			if aid, _ := m["approval_id"].(string); aid != "" {
				return aid
			}
		}
	}
	return ""
}

func httpGetBytes(url string) ([]byte, error) {
	resp, err := http.DefaultClient.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}
