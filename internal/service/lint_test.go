package service

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// TestLintAssetsSeed 内嵌 seed 可整建制通过（CI 无 experts/ 目录时的确定性回退路径）。
// 注：LintAssets 的 depends_on 悬空/区间失败语义由 TestValidatePackDeps 直接覆盖
// （LintAssets 级负例需要完整平台基座夹具，收益不成比例）。
func TestLintAssetsSeed(t *testing.T) {
	res, err := LintAssets(agents.SeedFS(), nil)
	if err != nil {
		t.Fatalf("seed 应通过: %v", err)
	}
	if res.Experts == 0 || res.Skills == 0 || res.Packs == 0 {
		t.Fatalf("seed 统计异常: %+v", res)
	}
}
