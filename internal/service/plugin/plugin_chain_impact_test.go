package plugin

// 包停用的**引用一致性**（批次四百六十八）：停用前查出受影响链并拒绝。
//
// # 这组用例钉住的生产缺陷（2026-10-30 实弹，215 生产）
//
// `chain-starter` 包被管理员停用 ⇒ 其专家 `imports/starter-analyst` 不注册
// ⇒ `workflow/custom/host-patrol` 的节点引用它 ⇒ 该链运行期瘫（派发被 Guard 拒，
// reason=not_allowed）⇒ 此前**零告警**，直到运行期才爆出来。
//
// # 判据设计
//
// 断言打在**真正被读取的量**上：停用动作的**结果**（包状态有没有真被停用）
// 与**拒绝文案**（必须点名受影响链 + 给可执行的下一步）。
//
// ⚠️ 只断言「返回了 error」是**无牙**的（任何 error 都满足）⇒ 必须同时断言
// 「包状态未被改动」（拒绝是**不落库**的）——那才是「停用没有发生」的证据。

import (
	"context"
	"errors"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// seedPlugin 登记一个已安装的包。
func seedPlugin(t *testing.T, svc *PluginSvc, name string) {
	t.Helper()
	// ⚠️ Source 用 market（**非 core**）：core 包有「不可禁用」铁律（治理红线），
	// 用 core 登记会先撞那条闸，测不到「引用一致性拒绝」这条路径。
	if err := repo.UpsertPlugin(context.Background(), svc.db, &model.Plugin{
		Name: name, Source: agents.PackSourceMarket, Version: "1.0.0", APIVersion: 1,
	}); err != nil {
		t.Fatal(err)
	}
}

// pluginDisabled 读包的停用态。
func pluginDisabled(t *testing.T, svc *PluginSvc, name string) bool {
	t.Helper()
	row, err := repo.GetPlugin(context.Background(), svc.db, name)
	if err != nil {
		t.Fatal(err)
	}
	if row == nil {
		t.Fatalf("包 %s 未登记", name)
	}
	return row.Disabled
}

// TestDisableRejectedWhenChainsReferencePack 停用被拒 + 状态未变 + 文案点名受影响链。
func TestDisableRejectedWhenChainsReferencePack(t *testing.T) {
	svc, _, calls := pluginFixture(t)
	seedPlugin(t, svc, "chain-starter")
	svc.SetChainImpactChecker(func(ctx context.Context, pack string) []string {
		return []string{"workflow/custom/host-patrol（引用 imports/starter-analyst）"}
	})

	err := svc.SetEnabled(context.Background(), "chain-starter", false, "admin")
	if err == nil {
		t.Fatal("有链引用该包专家时应拒绝停用")
	}
	// ① 拒绝文案必须点名受影响链 + 给出可执行的下一步。
	var impErr *ChainImpactError
	if !errors.As(err, &impErr) {
		t.Fatalf("应为 ChainImpactError（可判类型），实得 %T: %v", err, err)
	}
	msg := err.Error()
	for _, want := range []string{
		"chain-starter",
		"workflow/custom/host-patrol",
		"imports/starter-analyst",
		"请先停用这些工作流",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("拒绝文案应含 %q，实得: %s", want, msg)
		}
	}
	// ② 包状态**未被改动**（拒绝是不落库的）——这才是「停用没发生」的证据。
	if pluginDisabled(t, svc, "chain-starter") {
		t.Fatal("拒绝停用后包不应变为 disabled")
	}
	// ③ reload 不该被触发（没走到那一步）。
	if len(*calls) != 0 {
		t.Fatalf("拒绝停用不应触发 reload，实得 calls=%v", *calls)
	}
}

// TestDisableAllowedWhenNoChainReferences 无受影响链 ⇒ 正常停用（别误伤）。
func TestDisableAllowedWhenNoChainReferences(t *testing.T) {
	svc, _, calls := pluginFixture(t)
	seedPlugin(t, svc, "chain-starter")
	svc.SetChainImpactChecker(func(ctx context.Context, pack string) []string { return nil })

	if err := svc.SetEnabled(context.Background(), "chain-starter", false, "admin"); err != nil {
		t.Fatalf("无受影响链时应正常停用: %v", err)
	}
	if !pluginDisabled(t, svc, "chain-starter") {
		t.Fatal("包应已停用")
	}
	if len(*calls) != 1 {
		t.Fatalf("正常停用应触发一次 reload，实得 %v", *calls)
	}
}

// TestEnableNotBlockedByImpact 启用方向**不**受引用检查影响
// （停用检查是单向的：启用只会让专家回来，不会打断链）。
func TestEnableNotBlockedByImpact(t *testing.T) {
	svc, _, _ := pluginFixture(t)
	seedPlugin(t, svc, "chain-starter")
	svc.SetChainImpactChecker(func(ctx context.Context, pack string) []string {
		return []string{"workflow/custom/host-patrol（引用 imports/starter-analyst）"}
	})

	if err := svc.SetEnabled(context.Background(), "chain-starter", true, "admin"); err != nil {
		t.Fatalf("启用不应被引用检查拦: %v", err)
	}
	if pluginDisabled(t, svc, "chain-starter") {
		t.Fatal("启用后包不应是 disabled")
	}
}

// TestDisableWithoutCheckerStillWorks 判定面未装配 ⇒ 不检查（直构单测/未装配部署）。
func TestDisableWithoutCheckerStillWorks(t *testing.T) {
	svc, _, _ := pluginFixture(t)
	seedPlugin(t, svc, "chain-starter")
	// 不注入判定面。

	if err := svc.SetEnabled(context.Background(), "chain-starter", false, "admin"); err != nil {
		t.Fatalf("判定面未装配时应正常停用（不检查）: %v", err)
	}
	if !pluginDisabled(t, svc, "chain-starter") {
		t.Fatal("包应已停用")
	}
}
