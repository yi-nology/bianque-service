package chain

// 包启停 ↔ 链模板引用的一致性面（批次四百六十八）。
//
// # 这组用例钉住的生产缺陷（2026-10-30 实弹，生产环境）
//
// `chain-starter` 包被停用 ⇒ 其专家 `imports/starter-analyst` 不注册
// ⇒ `workflow/custom/host-patrol` 的节点引用它 ⇒ 该链运行期瘫（派发被 Guard 拒，
// reason=not_allowed）⇒ 此前**零告警**，直到运行期才爆出来。
//
// # 判据设计
//
// 断言打在**真正被读取的量**上：
//   - `PackDisableImpact`：停用前判定出的受影响链清单（**按包归属**，不是按注册态）；
//   - `StaleChainImpacts`：存量体检列出的「引用未注册专家」的链。
//
// ⚠️ 关键区分（否则判据会假绿）：
//   - `PackDisableImpact` 判的是「**引用了本包**的专家」⇒ 判据必须用
//     `packOf` 缝（包归属），**不能**用 `registered`（注册态）——
//     否则「专家已因包停用而不注册」时反而查不到（要判的是**停用前**）；
//   - `StaleChainImpacts` 判的是「引用了**未注册**的专家」⇒ 用 `registered`。

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// impactFixture 造一个带两条链模板的服务：
//   - `host-patrol`：引用 `imports/starter-analyst`（属 chain-starter 包）
//   - `k8s-chain`：引用 `specialists/k8s-health`（属 k8s-ops 包）
//
// 注册态：starter-analyst **未注册**（模拟包已被停用），k8s-health 已注册。
func impactFixture(t *testing.T) *ChainSvc {
	t.Helper()
	svc, _ := chainSvcFixture(t)
	svc.SetRegistered(func(slug string) bool { return slug == "specialists/k8s-health" })
	svc.SetPackOf(func(slug string) string {
		switch slug {
		case "imports/starter-analyst":
			return "chain-starter"
		case "specialists/k8s-health":
			return "k8s-ops"
		}
		return ""
	})
	hostPatrol := `slug: workflow/custom/host-patrol
name: 主机巡检
version: 3
nodes:
    - id: n1
      type: agent
      agent: imports/starter-analyst
      instruction: 巡检 {{sys.input}}
edges: []
`
	k8sChain := `slug: workflow/custom/k8s-chain
name: 106 K8s 每日健康巡检
version: 3
nodes:
    - id: n1
      type: agent
      agent: specialists/k8s-health
      instruction: 巡检 {{sys.input}}
edges: []
`
	for _, row := range []struct{ slug, name, spec string }{
		{"workflow/custom/host-patrol", "主机巡检", hostPatrol},
		{"workflow/custom/k8s-chain", "106 K8s 每日健康巡检", k8sChain},
	} {
		tpl := &model.ChainTemplate{
			ID: "tpl-" + row.slug, Slug: row.slug, Name: row.name,
			Spec: []byte(row.spec), Enabled: true, CreatedBy: "admin",
		}
		if err := svc.db.Create(tpl).Error; err != nil {
			t.Fatal(err)
		}
	}
	return svc
}

// TestPackDisableImpactListsReferencingChains 停用 chain-starter ⇒ 只报出引用它的链。
func TestPackDisableImpactListsReferencingChains(t *testing.T) {
	svc := impactFixture(t)

	out := svc.PackDisableImpact(context.Background(), "chain-starter")

	if len(out) != 1 {
		t.Fatalf("应只报出引用 chain-starter 的 1 条链，实得 %d 条: %v", len(out), out)
	}
	line := out[0]
	for _, want := range []string{"workflow/custom/host-patrol", "imports/starter-analyst"} {
		if !strings.Contains(line, want) {
			t.Fatalf("描述行应含 %q，实得 %q", want, line)
		}
	}
	// 别的包的链不该被牵连。
	if strings.Contains(line, "k8s-chain") {
		t.Fatalf("不该报出引用别的包的链: %q", line)
	}
}

// TestPackDisableImpactEmptyForUnrelatedPack 停用无关包 ⇒ 无影响（别误伤）。
func TestPackDisableImpactEmptyForUnrelatedPack(t *testing.T) {
	svc := impactFixture(t)

	if out := svc.PackDisableImpact(context.Background(), "nginx-ops"); len(out) != 0 {
		t.Fatalf("无关包应无影响，实得 %v", out)
	}
}

// TestStaleChainImpactsListsUnregisteredRefs 存量体检：列出引用未注册专家的链。
//
// ⭐ 这条是「包已停用 ⇒ 链已瘫但没人知道」的事后可见面（生产真实形态：
// chain-starter 已停用 ⇒ host-patrol 引用 imports/starter-analyst ⇒ 该链瘫）。
func TestStaleChainImpactsListsUnregisteredRefs(t *testing.T) {
	svc := impactFixture(t)

	out, err := svc.StaleChainImpacts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 {
		t.Fatalf("应列出 1 条引用未注册专家的链，实得 %d 条: %+v", len(out), out)
	}
	im := out[0]
	if im.Slug != "workflow/custom/host-patrol" {
		t.Fatalf("应是 host-patrol，实得 %q", im.Slug)
	}
	if len(im.MissingExperts) != 1 || im.MissingExperts[0] != "imports/starter-analyst" {
		t.Fatalf("未注册专家清单不对，实得 %v", im.MissingExperts)
	}
}

// TestStaleChainImpactsIgnoresHealthyChains 健康链不该被列出来。
func TestStaleChainImpactsIgnoresHealthyChains(t *testing.T) {
	svc := impactFixture(t)
	// 只留健康链（把 host-patrol 停用）。
	if err := svc.db.Model(&model.ChainTemplate{}).
		Where("slug = ?", "workflow/custom/host-patrol").
		Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}

	out, err := svc.StaleChainImpacts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 0 {
		t.Fatalf("停用的链不参与体检（它已不可跑），实得 %+v", out)
	}
}

// TestStaleChainImpactsEmptyWhenHealthy 全健康 ⇒ 空清单。
func TestStaleChainImpactsEmptyWhenHealthy(t *testing.T) {
	svc, _ := chainSvcFixture(t)
	svc.SetRegistered(func(slug string) bool { return true })

	out, err := svc.StaleChainImpacts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 0 {
		t.Fatalf("全健康时应为空，实得 %+v", out)
	}
}
