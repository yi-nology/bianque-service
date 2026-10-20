package packlint

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
)

// TestToolSurfaceMatchesRegistry 工具面**第三面对账**（真实 seed + 真实注册表）：
// 专家/技能授权的工具，必须在本仓实现的 server 里**真的注册了**。
//
// 为什么这条要钉死：授权面与实际面此前**无人核对**（仓内已有的两面对账都只碰纸面——
// 声明面 vs 声明面、最小权限面）。于是「专家授权了 X，但 X 根本没实现」会**静默潜伏**：
// 专家在真实诊断里调用 X 才发现不存在，浪费一整轮诊断与一轮 LLM 成本，
// 且症状「工具不可用」与凭证/网络故障混读，排查成本极高。
//
// 判据面（与 service 层单测同款，判据细则见 internal/service/common/surface.go）：
//   - Missing（授权了但实际没有）→ 失败（专家调用必然失败）；
//   - Extra（实际有但没人显式授权）→ **不报**（探活/审批执行面/按站点启用的数据源
//     工具都是有意不授权；且「空 allow = 全量授予」使该 server 的 Extra 本就无意义）；
//   - 外部 server（argus/kylin-insight/zentao-mini/k8sgpt…）→ **整段跳过**
//     （实际面在远端，本仓无从判定；不跳过 = 整片假红）。
//
// 本测试同时是**门禁**（make check 的 cover-gate 跑 go test ./internal/...）：
// 有人改了 server 的工具名而没同步专家授权面（或反之），这里即红。
func TestToolSurfaceMatchesRegistry(t *testing.T) {
	out, err := agents.LoadExperts(agents.SeedFS(), agents.DefaultMaxDepth)
	if err != nil {
		t.Fatalf("加载内嵌 seed 失败: %v", err)
	}
	actual := actualToolSurface()
	if len(actual) == 0 {
		t.Fatal("实际面为空：tools/manifest 注册面没取到（serverkit 注册面失明，对账会恒绿）")
	}
	for _, w := range common.ReconcileToolSurface(out.Reg, out.Skills, actual) {
		t.Errorf("%s", w)
	}
}
