package common

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// TestLintAssetsSeed 内嵌 seed 可整建制通过（CI 无 experts/ 目录时的确定性回退路径）。
// 注：LintAssets 的 depends_on 悬空/区间失败语义由 TestValidatePackDeps 直接覆盖
// （LintAssets 级负例需要完整平台基座夹具，收益不成比例）。
func TestLintAssetsSeed(t *testing.T) {
	res, err := LintAssets(agents.SeedFS(), nil, nil)
	if err != nil {
		t.Fatalf("seed 应通过: %v", err)
	}
	if res.Experts == 0 || res.Skills == 0 || res.Packs == 0 {
		t.Fatalf("seed 统计异常: %+v", res)
	}
}

// TestLintRouteWordFaceSeed seed 词面基线（批次一百一十八 C 项）：① 零跨条目重复——
// 重复=优先级序隐式 precedence，seed 不许有（新包带入重复在 lint 报 warning 后由词面
// 评审处置）；② 过广词黑名单只告警不阻断，seed 存量在册风险（「日志」「健康」等）必须
// 如实出现——断言 lint 通道本身有效，防黑名单被清空后静默失效。
func TestLintRouteWordFaceSeed(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), 5)
	reg := out.Reg
	if err != nil {
		t.Fatal(err)
	}
	warns := lintRouteWordFace(reg.Routing())
	for _, w := range warns {
		if strings.Contains(w, "跨条目重复") || strings.Contains(w, "方案词交叠") {
			t.Fatalf("seed 词面出现重复/交叠（禁入基线）：%s", w)
		}
	}
	found := false
	for _, w := range warns {
		if strings.Contains(w, "裸泛词") {
			found = true
		}
	}
	if !found {
		t.Fatal("seed 已知过广词（如「日志」「健康」）应产出裸泛词告警——词面 lint 通道失效")
	}
}
