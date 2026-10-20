package archcheck

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	harness "github.com/yi-nology/agent-harness/archcheck"
	"gopkg.in/yaml.v3"
)

// ── 双执行体一致性：宿主执行体 vs agent-harness/archcheck ──
//
// # 为什么要有这个测试
//
// policy 只有一份，判据面曾有两套：宿主按**源码行文本**判 import 禁令，
// harness 按 **AST import 路径**判。两边的差异不会自己暴露——两边各跑一遍、
// 各自报绿，门禁看上去一切正常，直到某条规则在某个仓里静默失效（尾引号那条
// 就是这么来的：宿主判据下成立、harness 判据下是「一条都匹配不上」的活规则）。
//
// 换句话说：**判据面漂移 = 各判一套 = 门禁失去意义**。把它变成红灯的手段就是
// 让两个执行体在同一个夹具上跑同一份 policy，判定必须逐条一致。
//
// 纪律（AGENTS.md 同源）：
//   - 夹具必须包含「**必然违反**」的样本——只测「合规样本不报」等于没测；
//   - 断言方向要盯（放行 ≠ 失败），断言写反的用例照样绿；
//   - 本测试与宿主执行体**同源**：断言的是同一个 policy 文件，不是复制品。

const policyRelPath = "../../../docs/architecture-policy.yaml"

// loadPolicy 读仓库 policy（宿主与 harness 共用同一个文件——单一事实源）。
func loadPolicy(t *testing.T) (*policyFile, *harness.Policy) {
	t.Helper()
	raw, err := os.ReadFile(policyRelPath)
	if err != nil {
		t.Fatalf("读 policy: %v", err)
	}
	var host policyFile
	if err := yaml.Unmarshal(raw, &host); err != nil {
		t.Fatalf("宿主 policy 解析: %v", err)
	}
	hp, err := harness.Load(policyRelPath)
	if err != nil {
		t.Fatalf("harness policy 解析: %v", err)
	}
	return &host, hp
}

// repoRootOf 定位仓库根（测试进程的工作目录是包目录）。
func repoRootOf(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs(policyRelPath)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(filepath.Dir(abs))
}

// violationKey 违规定位键：路径 + 行号（文本两侧格式不同，不进键）。
func violationKey(path string, line int) string {
	return filepath.ToSlash(path) + ":" + fmt.Sprint(line)
}

// hostViolations 宿主执行体在给定根上跑全部 rules 段规则的判定。
func hostViolations(t *testing.T, root string, rules []rule) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, r := range rules {
		vs, err := checkRule(root, r)
		if err != nil {
			t.Fatalf("宿主执行体规则 %s: %v", r.ID, err)
		}
		keys := make([]string, 0, len(vs))
		for _, v := range vs {
			keys = append(keys, violationKey(v.path, v.line))
		}
		sort.Strings(keys)
		out[r.ID] = keys
	}
	return out
}

// harnessViolations harness 执行体在给定根上跑同一份 policy，取 rules 段规则的判定。
func harnessViolations(t *testing.T, root string, hp *harness.Policy) map[string][]string {
	t.Helper()
	res, err := harness.Run(root, hp)
	if err != nil {
		t.Fatalf("harness 执行体: %v", err)
	}
	known := map[string]bool{}
	for _, r := range hp.Rules {
		known[r.ID] = true
	}
	out := map[string][]string{}
	for id := range known {
		out[id] = []string{}
	}
	for _, v := range res.Violations {
		if !known[v.Rule] {
			continue // 模块级/自检类违规不属于 rules 段，另行断言
		}
		out[v.Rule] = append(out[v.Rule], violationKey(v.Path, v.Line))
	}
	for k := range out {
		sort.Strings(out[k])
	}
	return out
}

// TestParityOnRealRepo 真实仓库上两个执行体的判定必须逐条一致。
//
// 这是本轮的核心断言：policy 改写后，宿主与 harness 对同一份文件、同一份
// policy 必须给出同一组（规则, 位置）。任何一边多报或少报都说明判据面漂了。
func TestParityOnRealRepo(t *testing.T) {
	host, hp := loadPolicy(t)
	root := repoRootOf(t)

	hostRes := hostViolations(t, root, host.Rules)
	harnessRes := harnessViolations(t, root, hp)

	for _, r := range host.Rules {
		hv, hr := hostRes[r.ID], harnessRes[r.ID]
		if strings.Join(hv, "|") != strings.Join(hr, "|") {
			t.Errorf("规则 %s 两执行体判定不一致：\n  宿主:   %v\n  harness: %v", r.ID, hv, hr)
		}
	}
}

// TestHarnessFullRunIsClean harness 执行体跑全量 policy 必须零阻断。
//
// 覆盖宿主**没有**的那几条（未登记包兜底、policy 自检、门面包兜底）——
// 它们只有在上游执行体里存在，宿主侧漏了就永远没人查。这一条红 = 有东西该
// 登记进 policy 或该找上游修。
func TestHarnessFullRunIsClean(t *testing.T) {
	_, hp := loadPolicy(t)
	root := repoRootOf(t)
	res, err := harness.Run(root, hp)
	if err != nil {
		t.Fatalf("harness 执行体: %v", err)
	}
	for _, v := range res.Violations {
		t.Errorf("harness 报违规 %s %s:%d: %s", v.Rule, v.Path, v.Line, v.Text)
	}
	if res.Blocking > 0 {
		t.Errorf("harness 阻断项 %d 条", res.Blocking)
	}
}

// ruleFixture 一条规则的夹具：必然违反的样本 + 必然不违反的样本。
type ruleFixture struct {
	id       string
	scope    string // 夹具文件相对路径
	file     string // 文件名
	body     string // 违反样本内容
	complain string // 合规样本内容（可空）
	excluded string // 命中豁免面（scope_exclude）的样本路径，可空
	exclBody string
}

// fixtures 11 条规则各一组夹具。
//
// 「必然违反」是硬要求：只测「合规样本不报」的用例，等于没测——一条判不出任何
// 东西的活规则（正则写错、字段名写错、判据面用错）会照样绿。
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

// TestParityRuleFixtures 逐条规则：两个执行体在同一条夹具上判定必须一致，
// 且「必然违反」必须真被违反。
func TestParityRuleFixtures(t *testing.T) {
	host, hp := loadPolicy(t)
	byID := map[string]rule{}
	for _, r := range host.Rules {
		byID[r.ID] = r
	}
	hRule := map[string]harness.Rule{}
	for _, r := range hp.Rules {
		hRule[r.ID] = r
	}

	for _, fx := range fixtures() {
		fx := fx
		t.Run(fx.id, func(t *testing.T) {
			hr, ok := byID[fx.id]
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

			// 宿主执行体
			hv, err := checkRule(root, hr)
			if err != nil {
				t.Fatalf("宿主执行体: %v", err)
			}
			// harness 执行体（同一份 policy 收窄到本条规则）
			single := harness.Policy{Version: 1, Rules: []harness.Rule{hRule[fx.id]}}
			res, err := harness.Run(root, &single)
			if err != nil {
				t.Fatalf("harness 执行体: %v", err)
			}
			var hvKeys, rrKeys []string
			for _, v := range hv {
				hvKeys = append(hvKeys, violationKey(v.path, v.line))
			}
			for _, v := range res.Violations {
				if v.Rule == fx.id {
					rrKeys = append(rrKeys, violationKey(v.Path, v.Line))
				}
			}
			sort.Strings(hvKeys)
			sort.Strings(rrKeys)

			if len(hvKeys) == 0 {
				t.Fatalf("规则 %s 的「必然违反」夹具没被宿主执行体判出——这条规则现在是活规则（正则/字段名/判据面用错）", fx.id)
			}
			if strings.Join(hvKeys, "|") != strings.Join(rrKeys, "|") {
				t.Errorf("规则 %s 两执行体判定不一致：\n  宿主:   %v\n  harness: %v", fx.id, hvKeys, rrKeys)
			}
			// 豁免面样本必须两侧都不报。
			if fx.excluded != "" {
				for _, k := range hvKeys {
					if strings.HasPrefix(k, fx.excluded+"/") {
						t.Errorf("规则 %s 把豁免面内的样本判成违规：%s", fx.id, k)
					}
				}
				for _, k := range rrKeys {
					if strings.HasPrefix(k, fx.excluded+"/") {
						t.Errorf("规则 %s（harness）把豁免面内的样本判成违规：%s", fx.id, k)
					}
				}
			}
		})
	}
}

// TestParityNegativeFollowExemption negative_follow 豁免在两个执行体下都要生效。
//
// 这是本轮最隐蔽的一处：豁免判据依赖 anchor 的写法（anchor 必须是命中串的完整
// 前缀），写错时**一边豁免一边不豁免**——门禁看上去全绿，policy 实际已经分叉。
// statemachine 包当前已迁出本仓（豁免是死路径），所以只能靠夹具验。
func TestParityNegativeFollowExemption(t *testing.T) {
	host, hp := loadPolicy(t)
	var hr rule
	for _, r := range host.Rules {
		if r.ID == "repo-no-upward" {
			hr = r
		}
	}
	if hr.ID == "" {
		t.Fatal("policy 里没有规则 repo-no-upward")
	}
	var hRule harness.Rule
	for _, r := range hp.Rules {
		if r.ID == "repo-no-upward" {
			hRule = r
		}
	}

	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.com/fixture\n\ngo 1.21\n")
	// 命中但被豁免：engine/statemachine。
	writeFixture(t, root, "internal/repo/ok.go",
		"package repo\n\nimport _ \"git.enjoye.top/enjoydream/bianque/internal/engine/statemachine\"\n")
	// 不豁免：engine 下的其他包。
	writeFixture(t, root, "internal/repo/bad.go",
		"package repo\n\nimport _ \"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler\"\n")

	hv, err := checkRule(root, hr)
	if err != nil {
		t.Fatalf("宿主执行体: %v", err)
	}
	for _, v := range hv {
		if strings.Contains(v.path, "ok.go") {
			t.Errorf("宿主执行体把豁免样本判成违规：%s:%d %s", v.path, v.line, v.text)
		}
	}

	single := harness.Policy{Version: 1, Rules: []harness.Rule{hRule}}
	res, err := harness.Run(root, &single)
	if err != nil {
		t.Fatalf("harness 执行体: %v", err)
	}
	for _, v := range res.Violations {
		if v.Rule == "repo-no-upward" && strings.Contains(v.Path, "ok.go") {
			t.Errorf("harness 把豁免样本判成违规：%s:%d %s", v.Path, v.Line, v.Text)
		}
	}
}

// TestPolicyUsesOnlySharedFields policy 里不得出现「只有一个执行体认识」的字段。
//
// 字段集一旦分叉，policy 就回到「各写一遍」：宿主不认识的字段被静默忽略
// （规则看起来在跑、实则判不到任何东西），harness 不认识的字段同理。
// 本测试把「两个执行体字段集的交集」显式写死，新增字段时必须同步改这里。
func TestPolicyUsesOnlySharedFields(t *testing.T) {
	raw, err := os.ReadFile(policyRelPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]interface{}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}

	allowedTop := map[string]bool{
		"version": true, "modules": true, "rules": true,
		"thresholds": true, "dependency_direction": true, "exceptions": true,
	}
	for k := range doc {
		if !allowedTop[k] {
			t.Errorf("policy 顶层字段 %q 不在两个执行体共同认识的集合里", k)
		}
	}

	allowedRule := map[string]bool{
		"id": true, "desc": true, "severity": true, "scope": true, "scope_exclude": true,
		"include": true, "ignore_test": true, "only_test": true,
		"forbid_import_regex": true, "forbid_regex": true, "negative_follow": true,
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
				t.Errorf("规则 %s 使用了字段 %q：两个执行体不一定都认识——"+
					"宿主不认识的字段被静默忽略（规则看着在跑、实则判不到东西）", id, k)
			}
		}
	}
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
