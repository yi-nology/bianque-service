// 模型可见段落归属登记表与权限政策陈述的判据（批次五百四十七）。
//
// 这些判据不是「测行为」，而是**测纪律**：
//   - 装配面新增段落未登记 ⇒ 红（无归属的模型可见内容不得存在）。
//   - 同一归属登记两段 ⇒ 红（双主人防线）。
//   - 数据/纪律/政策段的段头缺语义声明 ⇒ 红（注入防线第 1 条依赖它）。
//   - 权限政策陈述与审计门不同源、漏报红线或写死风险阈值 ⇒ 红。
package runner

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"
)

// segAddPattern 装配面段名扫描（seg.add("name", …)）。
var segAddPattern = regexp.MustCompile(`seg\.add\("([a-z_]+)"`)

// riskLevelPattern 风险等级具体值（如 L2）——阈值来自外置策略文件、运行时可改，
// 陈述里写死具体等级就是与实际裁决漂移。
var riskLevelPattern = regexp.MustCompile(`L[0-9]`)

// assembledSegmentNames 扫描装配面（非测试文件）用到的全部段名。
func assembledSegmentNames(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("读装配面目录失败: %v", err)
	}
	seen := map[string]bool{}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("读 %s 失败: %v", name, err)
		}
		for _, m := range segAddPattern.FindAllStringSubmatch(string(b), -1) {
			if !seen[m[1]] {
				seen[m[1]] = true
				names = append(names, m[1])
			}
		}
	}
	return names
}

// TestPromptSegmentRegistryCoversAssembly 装配面用到的段名必须全部登记。
func TestPromptSegmentRegistryCoversAssembly(t *testing.T) {
	for _, name := range assembledSegmentNames(t) {
		if _, ok := lookupPromptSegment(name); !ok {
			t.Errorf("模型可见段落 %q 未在 promptSegmentRegistry 登记（无归属=无从回答这段是谁的、能不能被覆盖）", name)
		}
	}
}

// TestPromptSegmentOwnersUnique 归属非空且全局唯一（双主人防线）。
func TestPromptSegmentOwnersUnique(t *testing.T) {
	owner := map[string]string{}
	for _, s := range promptSegmentRegistry {
		if strings.TrimSpace(s.Owner) == "" {
			t.Errorf("段落 %q 未登记归属", s.Name)
			continue
		}
		if prev, dup := owner[s.Owner]; dup {
			t.Errorf("归属 %q 被两段共用（%q 与 %q）——同一内容源喂两段必须显式拆成两个归属", s.Owner, prev, s.Name)
			continue
		}
		owner[s.Owner] = s.Name
	}
}

// TestPromptSegmentHeaderObligations 段头语义义务：数据类声明数据语义、纪律类含强制语、
// 政策类声明「当前生效」。
func TestPromptSegmentHeaderObligations(t *testing.T) {
	for _, s := range promptSegmentRegistry {
		switch s.Class {
		case segClassData:
			if !strings.Contains(s.Header, "数据") {
				t.Errorf("数据类段落 %q 的段头必须声明数据语义（现: %q）", s.Name, s.Header)
			}
		case segClassDiscipline:
			if !strings.Contains(s.Header, "必须") {
				t.Errorf("纪律类段落 %q 的段头必须含强制语「必须」（现: %q）", s.Name, s.Header)
			}
		case segClassPolicy:
			if !strings.Contains(s.Header, "当前生效") {
				t.Errorf("政策类段落 %q 的段头必须声明「当前生效」（现: %q）", s.Name, s.Header)
			}
		}
	}
}

// TestPromptSegmentRegistryHeaderMatchesContent 登记的段头必须与真实段头一致（防登记漂移）。
func TestPromptSegmentRegistryHeaderMatchesContent(t *testing.T) {
	if !strings.HasPrefix(defensePrompt, defenseSegmentHeader) {
		t.Errorf("防线段正文未以登记的段头开头：want %q", defenseSegmentHeader)
	}
	for _, s := range promptSegmentRegistry {
		if s.Name != "defense" && s.Header == "" {
			continue
		}
		if s.Name == "defense" && !strings.HasPrefix(defensePrompt, s.Header) {
			t.Errorf("防线段登记段头与正文不符：%q", s.Header)
		}
	}
}

// TestPolicyStatementPerMode 四档语义 + 跨档红线 + 缺答按拒绝。
func TestPolicyStatementPerMode(t *testing.T) {
	for _, mode := range []string{"", "confirm", "auto", "plan", "full"} {
		stmt := policyStatement(mode)
		if !strings.HasPrefix(stmt, policySegmentHeader) {
			t.Fatalf("档位 %q 陈述未以政策段头开头: %.60q", mode, stmt)
		}
		if !policyStatementMentionsMode(stmt, mode) {
			t.Errorf("档位 %q 的陈述未说明本档语义: %s", mode, stmt)
		}
		if !strings.Contains(stmt, "变更类工具一律被拒") {
			t.Errorf("档位 %q 的陈述漏了红线（LLM 自主变更调用一律被拒）: %s", mode, stmt)
		}
		if !strings.Contains(stmt, "按拒绝处理") {
			t.Errorf("档位 %q 的陈述漏了「审批未通过/超时按拒绝处理」: %s", mode, stmt)
		}
		if riskLevelPattern.MatchString(stmt) {
			t.Errorf("档位 %q 的陈述写死了风险等级（阈值运行时可改，写死即漂移）: %s", mode, stmt)
		}
	}
}

// TestPolicyStatementFailsSafeToConfirm 非法/空档位归一到 confirm（不乐观放行）。
func TestPolicyStatementFailsSafeToConfirm(t *testing.T) {
	confirm := policyStatement("confirm")
	for _, dirty := range []string{"", "  ", "AUTO", "unknown-mode", "auto "} {
		if got := policyStatement(dirty); got != confirm {
			t.Errorf("非法档位 %q 应回落 confirm 语义，实际: %s", dirty, got)
		}
	}
}

// TestPolicyStatementDiffersPerMode 四档陈述必须互不相同（否则就是同一句话糊弄四个档）。
func TestPolicyStatementDiffersPerMode(t *testing.T) {
	seen := map[string]string{}
	for _, mode := range []string{"confirm", "auto", "plan", "full"} {
		stmt := policyStatement(mode)
		if prev, dup := seen[stmt]; dup {
			t.Errorf("档位 %q 与 %q 的陈述完全相同——四档语义必须可区分", prev, mode)
		}
		seen[stmt] = mode
	}
}

// TestPolicySegmentInAssembledPrompt 政策段进系统提示、在防线段之前、且进入计量段名。
func TestPolicySegmentInAssembledPrompt(t *testing.T) {
	r := testRunnerForTools(t)
	def, ok := r.reg.Get("specialists/io-analysis")
	if !ok {
		t.Fatal("io-analysis 未注册")
	}
	system, _, _, seg := r.assembleSegs(context.Background(), def, RunRequest{AgentSlug: def.Slug, Host: "h1", PolicyMode: "plan"})
	if !strings.Contains(system, policySegmentHeader) {
		t.Fatalf("系统提示缺权限政策段: %.120q", system)
	}
	if !strings.Contains(system, "档位 plan") {
		t.Fatalf("系统提示未带上本轮档位（plan）: %.160q", system)
	}
	policyAt := strings.Index(system, policySegmentHeader)
	defAt := strings.Index(system, defenseSegmentHeader)
	if policyAt < 0 || defAt < 0 || policyAt > defAt {
		t.Fatalf("政策段应在防线段之前: policy=%d defense=%d", policyAt, defAt)
	}
	if _, ok := seg["policy"]; !ok {
		t.Fatalf("政策段未进入计量段名（context_composition 将无该段留痕）: %v", seg)
	}
	if seg["policy"] == 0 {
		t.Fatalf("政策段计量为 0 字节——段内容为空或未计量")
	}
}
