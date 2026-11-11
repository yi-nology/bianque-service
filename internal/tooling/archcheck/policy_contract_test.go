package archcheck

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	harness "github.com/yi-nology/goagent-kernel/archcheck"
	"gopkg.in/yaml.v3"
)

// ── policy 契约测试：policy 与执行体之间的约定 ──
//
// 判定执行体已下沉到 goagent-kernel/archcheck（全仓只剩一份判定实现）。本文件
// 守的是**另一侧**的契约：policy 写得对不对、写法有没有退化成「永不报警的活规则」。
//
// 为什么这类测试不能省：policy 写错时的失效形态是**静默**的——
//   - 正则尾部多一个引号 → 与判据面（import 路径无引号）不匹配 → 一条都判不到；
//   - 豁免的 anchor 写错位置 → 豁免不生效 → 合法 import 被报成违规；
//   - 字段名拼错 → 该规则没有执行体 → 规则看着在跑、实则什么都不判。
// 三者都不会让门禁变红，只会让门禁**白绿**。故本文件的每条用例都带
// 「**必然违反**」样本：只测「合规样本不报」的用例等于没测。
//
// 判据：夹具 + 上游执行体（harness.Run）——与门禁跑的是同一份执行体，
// 不另造一份「测试用判据」。

// policyTestPath policy 文件相对**测试包目录**的路径（测试进程的工作目录是包目录）。
const policyTestPath = "../../../docs/architecture-policy.yaml"

// loadPolicy 读仓库 policy（宿主与上游执行体共用同一个文件——单一事实源）。
func loadPolicy(t *testing.T) (*harness.Policy, map[string]interface{}) {
	t.Helper()
	raw, err := os.ReadFile(policyTestPath)
	if err != nil {
		t.Fatalf("读 policy: %v", err)
	}
	pol, err := harness.Load(policyTestPath)
	if err != nil {
		t.Fatalf("上游 policy 解析: %v", err)
	}
	var doc map[string]interface{}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("policy 解析: %v", err)
	}
	return pol, doc
}

// repoRootOf 定位仓库根（测试进程的工作目录是包目录）。
func repoRootOf(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs(policyTestPath)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(filepath.Dir(abs))
}

// violationKey 违规定位键：路径 + 行号（文本两侧格式不同，不进键）。
func violationKey(path string, line int) string {
	return filepath.ToSlash(path) + ":" + fmt.Sprint(line)
}

// ruleFixture 一条规则的夹具：必然违反的样本 + 必然不违反的样本。
type ruleFixture struct {
	id       string
	scope    string // 夹具文件相对路径
	file     string // 文件名
	body     string // 违反样本内容
	complain string // 合规样本内容（可空）
	excluded string // 命中豁免面（scope_exclude）的样本目录，可空
	exclBody string
}

// fixtures 11 条规则各一组夹具。
func fixtures() []ruleFixture {
	return []ruleFixture{
		{
			id: "model-zero-internal", scope: "internal/model", file: "m.go",
			body: "package model\n\nimport _ \"git.enjoye.top/enjoydream/bianque/internal/conf\"\n",
		},
		{
			id: "mcpserver-leaf-boundary", scope: "internal/mcpserver", file: "s.go",
			body: "package mcpserver\n\nimport _ \"git.enjoye.top/enjoydream/bianque/internal/engine\"\n",
		},
		{
			id: "openaicompat-leaf-boundary", scope: "internal/openaicompat", file: "o.go",
			body: "package openaicompat\n\nimport _ \"git.enjoye.top/enjoydream/bianque/internal/engine/runner\"\n",
		},
		{
			id: "repo-no-upward", scope: "internal/repo", file: "r.go",
			body: "package repo\n\nimport _ \"git.enjoye.top/enjoydream/bianque/internal/service\"\n",
		},
		{
			id: "service-subpkg-no-root-import", scope: "internal/service", file: "svc.go",
			body: "package service\n\nimport _ \"git.enjoye.top/enjoydream/bianque/internal/service\"\n",
			// 子包间互引是允许的（那正是我们要的依赖方向）——必须不报。
			complain: "package service\n\nimport _ \"git.enjoye.top/enjoydream/bianque/internal/service/web\"\n",
		},
		{
			id: "engine-no-service", scope: "internal/engine", file: "e.go",
			body: "package engine\n\nimport _ \"git.enjoye.top/enjoydream/bianque/internal/service\"\n",
		},
		{
			id: "service-no-biz", scope: "internal/service", file: "b.go",
			body: "package service\n\nimport _ \"git.enjoye.top/enjoydream/bianque/biz\"\n",
		},
		{
			id: "llm-isolated", scope: "internal/llm", file: "l.go",
			body: "package llm\n\nimport _ \"git.enjoye.top/enjoydream/bianque/internal/engine\"\n",
		},
		{
			id: "memstore-leaf-boundary", scope: "internal/memstore", file: "m.go",
			body: "package memstore\n\nimport _ \"git.enjoye.top/enjoydream/bianque/internal/service\"\n",
		},
		{
			id: "agent-memory-single-entry", scope: "internal/svc", file: "a.go",
			body: "package svc\n\nimport _ \"github.com/yi-nology/agent-memory/types\"\n",
			// 豁免面：internal/memstore 是唯一获准引内核的包——必须不报。
			excluded: "internal/memstore", exclBody: "package memstore\n\nimport _ \"github.com/yi-nology/agent-memory/types\"\n",
		},
		{
			id: "web-fetch-client-only", scope: "web/src", file: "w.ts",
			body: "export const f = () => fetch('/api/v1/x')\n",
			// 豁免面：api 客户端目录 + 两个 SSE 流式钩子——必须不报。
			excluded: "web/src/api", exclBody: "export const f = () => fetch('/api/v1/x')\n",
		},
	}
}

// TestPolicyRulesAllFire 逐条规则：「必然违反」样本必须真被上游执行体判出。
//
// 这是防「活规则」的主力用例：正则写错、字段名写错、判据面用错，三者都表现为
// 「这条规则判不到任何东西」——而门禁看上去全绿。
func TestPolicyRulesAllFire(t *testing.T) {
	pol, _ := loadPolicy(t)
	hRule := map[string]harness.Rule{}
	for _, r := range pol.Rules {
		hRule[r.ID] = r
	}

	for _, fx := range fixtures() {
		fx := fx
		t.Run(fx.id, func(t *testing.T) {
			hr, ok := hRule[fx.id]
			if !ok {
				t.Fatalf("policy 里没有规则 %s", fx.id)
			}
			root := t.TempDir()
			writeFixture(t, root, "go.mod", "module example.com/fixture\n\ngo 1.21\n")
			writeFixture(t, root, filepath.Join(fx.scope, fx.file), fx.body)
			if fx.complain != "" {
				writeFixture(t, root, filepath.Join(fx.scope, "ok_"+fx.file), fx.complain)
			}
			if fx.excluded != "" {
				writeFixture(t, root, filepath.Join(fx.excluded, "ex_"+fx.file), fx.exclBody)
			}

			keys := runRule(t, root, hr, fx.id)
			if len(keys) == 0 {
				t.Fatalf("规则 %s 的「必然违反」夹具没被判出——这条规则现在是活规则（正则/字段名/判据面用错）", fx.id)
			}
			// 合规样本必须不报。
			for _, k := range keys {
				if strings.Contains(k, "ok_"+fx.file) {
					t.Errorf("规则 %s 把合规样本判成违规：%s", fx.id, k)
				}
			}
			// 豁免面样本必须不报。
			if fx.excluded != "" {
				for _, k := range keys {
					if strings.HasPrefix(k, fx.excluded+"/") {
						t.Errorf("规则 %s 把豁免面内的样本判成违规：%s", fx.id, k)
					}
				}
			}
		})
	}
}

// TestPolicyNegativeFollowExemption negative_follow 豁免必须真的生效。
//
// 这是最隐蔽的一处：豁免判据依赖 anchor 的写法（anchor 必须落在被匹配文本里、
// 且其后紧跟 forbid_follow），写错时**门禁看上去全绿，policy 实际已分叉**。
// statemachine 包当前已迁出本仓（豁免是死路径），所以只能靠夹具验。
//
// 另含一条 import 判据面的豁免（上游 v0.6.1 修的那处：import 分支此前不应用
// negative_follow，豁免一条都没生效）——那是本轮上游修复的原始复现形态。
func TestPolicyNegativeFollowExemption(t *testing.T) {
	pol, _ := loadPolicy(t)
	var hr harness.Rule
	for _, r := range pol.Rules {
		if r.ID == "repo-no-upward" {
			hr = r
		}
	}
	if hr.ID == "" {
		t.Fatal("policy 里没有规则 repo-no-upward")
	}

	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.com/fixture\n\ngo 1.21\n")
	// 命中但被豁免：engine/statemachine。
	writeFixture(t, root, "internal/repo/ok.go",
		"package repo\n\nimport _ \"git.enjoye.top/enjoydream/bianque/internal/engine/statemachine\"\n")
	// 不豁免：engine 下的其他包。
	writeFixture(t, root, "internal/repo/bad.go",
		"package repo\n\nimport _ \"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler\"\n")

	keys := runRule(t, root, hr, hr.ID)
	for _, k := range keys {
		if strings.Contains(k, "ok.go") {
			t.Errorf("豁免样本被判成违规：%s（anchor 写法或豁免生效面不对）", k)
		}
	}
	if len(keys) == 0 {
		t.Fatal("非豁免样本没被判出——规则退化成活规则")
	}
}

// TestPolicyImportFaceNegativeFollow import 判据面上的豁免必须生效。
//
// 与上面那条同族，但判据面是 import 路径（不是源码行）：上游 v0.6.1 之前
// import 分支**不应用** negative_follow，于是这类豁免一条都没生效（假红）。
// 这里用上游 issue 里的原始复现形态钉住它。
func TestPolicyImportFaceNegativeFollow(t *testing.T) {
	rule := harness.Rule{
		ID:           "demo",
		Desc:         "演示：import 判据面上的豁免",
		Scope:        []string{"internal/demo"},
		Include:      []string{"*.go"},
		IgnoreTest:   true,
		ForbidImport: `example\.com/demo/internal/(engine|service)`,
		NegFollow: []harness.NegFollow{
			{Anchor: "example.com/demo/internal/engine/", ForbidFollow: "statemachine"},
		},
	}
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.com/fixture\n\ngo 1.21\n")
	writeFixture(t, root, "internal/demo/a.go",
		"package demo\n\nimport _ \"example.com/demo/internal/engine/statemachine\"\n")

	if keys := runRule(t, root, rule, rule.ID); len(keys) != 0 {
		t.Errorf("import 判据面上的豁免未生效（应豁免却报了违规）：%v", keys)
	}
}

// TestUpstreamRunClean 上游执行体跑本仓 policy 必须零**未豁免**违规、零阻断。
//
// 这一条覆盖宿主**没有**的那些判定：policy 自校验（规则无执行体、id 重复、
// 例外缺 until/拆除条件）、未登记包兜底、门面包不可变。它们只有在上游执行体里
// 存在——宿主侧漏了就永远没人查。
//
// ⚠️ 判据是「**未被豁免**的违反」，不是「清单为空」：上游把豁免记在 excused 键上、
// 报告时过滤，但**执行体不删原始清单** ⇒ 已登记例外的违反仍会出现在
// res.Violations 里（批次五百六十三登记 PTC 逃逸口的豁免后即如此）。
// 于是这里按条数对账：
//
//   - 违反数 > 豁免数 ⇒ 多出来的是真违规（逐条报出）；
//   - 豁免数 < policy 登记的例外数 ⇒ 有例外**失配或已到期**（规则/路径/行号漂了、
//     until 过期）——这类债必须当天重新欠账，不能悄悄躺着。
func TestUpstreamRunClean(t *testing.T) {
	pol, _ := loadPolicy(t)
	root := repoRootOf(t)
	res, err := harness.Run(root, pol)
	if err != nil {
		t.Fatalf("上游执行体: %v", err)
	}
	if res.Blocking > 0 {
		t.Errorf("上游阻断项 %d 条", res.Blocking)
	}
	if len(res.Violations) > res.Excused {
		for _, v := range res.Violations {
			t.Errorf("上游报违规（未被豁免）%s %s:%d: %s", v.Rule, v.Path, v.Line, v.Text)
		}
		t.Errorf("违反 %d 条但只有 %d 条命中豁免：其余为真违规", len(res.Violations), res.Excused)
	}
	if res.Excused != len(pol.Exceptions) {
		t.Errorf("命中豁免 %d 条，policy 登记 %d 条：少=有例外失配或已到期（债该重新欠账），"+
			"多=有例外指向的东西已不存在（登记该删）", res.Excused, len(pol.Exceptions))
	}
}

// TestPolicyUsesOnlyUpstreamFields policy 里不得出现上游执行体不认识的字段。
//
// 字段集一旦分叉，policy 就回到「各写一遍」：上游不认识的字段被静默忽略
// （规则看着在跑、实则判不到任何东西）。本测试把上游 Rule 的字段集显式写死，
// 新增字段时必须同步改这里。
func TestPolicyUsesOnlyUpstreamFields(t *testing.T) {
	_, doc := loadPolicy(t)
	allowedRule := map[string]bool{
		"id": true, "desc": true, "severity": true, "scope": true, "scope_exclude": true,
		"include": true, "ignore_test": true, "only_test": true,
		"forbid_import_regex": true, "forbid_regex": true, "negative_follow": true,
		// import_exempt（issue #15：import 路径级**精确**例外）与 examples
		// （批次五百零九：加载期验活样例）都是上游 Rule 的既有字段——表里漏登记
		// 会让合法用法被这条判据误报，而误报的唯一解是删掉字段，正好把两份
		// 字段集重新拉开。以 agent-harness v0.18.0 的 archcheck.Rule 为准逐字对齐。
		"import_exempt": true, "examples": true,
	}
	rules, _ := doc["rules"].([]interface{})
	for _, rawRule := range rules {
		m, ok := rawRule.(map[string]interface{})
		if !ok {
			continue
		}
		id, _ := m["id"].(string)
		for k := range m {
			if !allowedRule[k] {
				t.Errorf("规则 %s 使用了上游执行体不认识的字段 %q——"+
					"它会被静默忽略（规则看着在跑、实则判不到东西）", id, k)
			}
		}
	}
}

// runRule 用上游执行体跑单条规则，返回违规定位键（排序后）。
func runRule(t *testing.T, root string, r harness.Rule, ruleID string) []string {
	t.Helper()
	single := harness.Policy{Version: 1, Rules: []harness.Rule{r}}
	res, err := harness.Run(root, &single)
	if err != nil {
		t.Fatalf("上游执行体: %v", err)
	}
	var keys []string
	for _, v := range res.Violations {
		if v.Rule == ruleID {
			keys = append(keys, violationKey(v.Path, v.Line))
		}
	}
	sort.Strings(keys)
	return keys
}

func writeFixture(t *testing.T, root, rel, body string) {
	t.Helper()
	full := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}
