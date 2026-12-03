// 用户可用面服务单测（批次六百二十六）：两层叠加 / 包级展开 / 锁定拒绝 / 整层替换。
// 夹具用内嵌 seed（agents.SeedFS）——真实装载器的 packOf/Skills 归属都在，避免手搓
// 私有字段（Registry.packOf 不可从包外构造）。
package assetscope

import (
	"context"
	"errors"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func fixture(t *testing.T) (*Svc, *agents.Snapshot) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.UserAssetToggle{}, &model.User{}); err != nil {
		t.Fatal(err)
	}
	// 骨架用户：SetForUser 自批 680 起要求目标账号真实存在（防幽灵天花板行）。
	for _, u := range []string{"admin", "alice"} {
		if err := db.Create(&model.User{Username: u, PwdHash: "h", Role: "user"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	out, err := agents.LoadExperts(agents.SeedFS(), 8)
	if err != nil {
		t.Fatalf("seed 装载失败: %v", err)
	}
	snap := &agents.Snapshot{Reg: out.Reg, Table: out.Table, Metas: out.Metas, Skills: out.Skills,
		Chains: out.Chains, Plug: agents.NewPlugboard(out.Reg.Slugs(), nil)}
	store := &agents.SnapshotStore{}
	store.Store(snap)
	svc := New(db, store)
	svc.SetMCPProvider(func(context.Context) ([]MCPInfo, error) {
		return []MCPInfo{{Name: "k8sgpt", Pack: "os-basics", Enabled: true}}, nil
	})
	return svc, snap
}

// findExpert 找一个可业务开关的专家（未锁定且非 _shared 平台骨架）。
func findExpert(t *testing.T, snap *agents.Snapshot, wantPack string, locked bool) *agents.AgentDef {
	t.Helper()
	for _, slug := range snap.Reg.Slugs() {
		def, ok := snap.Reg.Get(slug)
		if !ok {
			continue
		}
		if snap.Reg.PackOf(slug) != wantPack {
			continue
		}
		if def.Locked() == locked {
			return def
		}
	}
	t.Fatalf("包 %s 下找不到 locked=%v 的专家", wantPack, locked)
	return nil
}

func TestResolveLayersAndPackExpansion(t *testing.T) {
	svc, snap := fixture(t)
	ctx := context.Background()
	mustReplace := func(layer string, rows ...model.UserAssetToggle) {
		t.Helper()
		if err := repo.ReplaceUserAssetToggles(ctx, svc.db, "alice", layer, rows); err != nil {
			t.Fatal(err)
		}
	}
	// admin 层关包 os-basics（即使写面会拒——本用例直接落库验证解析展开）。
	mustReplace(model.AssetLayerAdmin, model.UserAssetToggle{Kind: model.AssetKindPack, AssetKey: "os-basics"})
	// self 层关一个包外专家。
	mustReplace(model.AssetLayerSelf, model.UserAssetToggle{Kind: model.AssetKindExpert, AssetKey: "imports/argus-review-analyst"})

	sc, err := svc.Resolve(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if sc == nil || !sc.Packs["os-basics"] {
		t.Fatalf("admin 层包禁用应进作用域: %+v", sc)
	}
	if !sc.Experts["imports/argus-review-analyst"] {
		t.Fatal("self 层专家禁用应进作用域")
	}
	// 包内专家展开（os-basics 的任意成员都该命中）。
	var packExpert string
	for slug := range sc.Experts {
		if snap.Reg.PackOf(slug) == "os-basics" {
			packExpert = slug
			break
		}
	}
	if packExpert == "" {
		t.Fatal("关包应展开到包内专家")
	}
	// 包内技能展开（装载期 PackMeta.Skills）。
	if !sc.Skills["k8s-node-diagnosis"] {
		t.Fatalf("关包应展开到包内技能: %+v", sc.Skills)
	}
	// 包声明 MCP 展开（provider 注入的 k8sgpt 属于 os-basics）。
	if !sc.MCPDisabled("k8sgpt") {
		t.Fatal("关包应展开到包声明的 MCP server")
	}

	// 其他用户 / 机器身份 / 空身份 = 无作用域。
	for _, u := range []string{"bob", "", "automation:1", "alerts:webhook"} {
		if got, err := svc.Resolve(ctx, u); err != nil || got != nil {
			t.Fatalf("%q 不应有作用域: %+v err=%v", u, got, err)
		}
	}
}

func TestSetSelfValidationAndLayerIsolation(t *testing.T) {
	svc, snap := fixture(t)
	ctx := context.Background()
	argus := findExpert(t, snap, "argus-review", false)

	// 未知键 ⇒ ErrUnknownAsset。
	if err := svc.SetSelf(ctx, "alice", Sets{Experts: []string{"specialists/nope"}}); !errors.Is(err, ErrUnknownAsset) {
		t.Fatalf("未知专家应拒绝: %v", err)
	}
	// 锁定专家 ⇒ ErrLockedAsset（os-basics 的 system-patrol 装载期闭锁）。
	locked := findExpert(t, snap, "os-basics", true)
	if err := svc.SetSelf(ctx, "alice", Sets{Experts: []string{locked.Slug}}); !errors.Is(err, ErrLockedAsset) {
		t.Fatalf("锁定专家应拒绝: %v", err)
	}
	// 含锁定专家的包 ⇒ ErrLockedAsset。
	if err := svc.SetSelf(ctx, "alice", Sets{Packs: []string{"os-basics"}}); !errors.Is(err, ErrLockedAsset) {
		t.Fatalf("含锁定专家的包应拒绝: %v", err)
	}
	// 平台级（_shared）专家 ⇒ ErrLockedAsset。
	if err := svc.SetSelf(ctx, "alice", Sets{Experts: []string{"ops-scheduler"}}); !errors.Is(err, ErrLockedAsset) {
		t.Fatalf("平台骨架应拒绝: %v", err)
	}
	// 合法写入：self 层替换。
	if err := svc.SetSelf(ctx, "alice", Sets{Packs: []string{"argus-review"}, Experts: []string{argus.Slug}}); err != nil {
		t.Fatalf("合法写入应通过: %v", err)
	}
	// 二次写入（整层替换）：新集合覆盖旧集合。
	if err := svc.SetSelf(ctx, "alice", Sets{Packs: []string{"argus-review"}}); err != nil {
		t.Fatal(err)
	}
	rows, err := repo.ListUserAssetToggles(ctx, svc.db, "alice")
	if err != nil {
		t.Fatal(err)
	}
	var selfN, adminN int
	for _, r := range rows {
		if r.Layer == model.AssetLayerSelf {
			selfN++
		} else {
			adminN++
		}
	}
	if selfN != 1 || adminN != 0 {
		t.Fatalf("整层替换应只留 1 条 self 行: self=%d admin=%d", selfN, adminN)
	}
	// 管理员层写同一用户：不动 self 行（两层互不覆盖）。
	if err := svc.SetForUser(ctx, "admin", "alice", Sets{Experts: []string{argus.Slug}}); err != nil {
		t.Fatal(err)
	}
	rows, _ = repo.ListUserAssetToggles(ctx, svc.db, "alice")
	selfN, adminN = 0, 0
	for _, r := range rows {
		if r.Layer == model.AssetLayerSelf {
			selfN++
		} else {
			adminN++
		}
	}
	if selfN != 1 || adminN != 1 {
		t.Fatalf("两层应各留一条: self=%d admin=%d", selfN, adminN)
	}
}

func TestSurfaceStates(t *testing.T) {
	svc, snap := fixture(t)
	ctx := context.Background()
	argus := findExpert(t, snap, "argus-review", false)
	if err := svc.SetForUser(ctx, "admin", "alice", Sets{Experts: []string{argus.Slug}}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetSelf(ctx, "alice", Sets{Skills: []string{"k8s-node-diagnosis"}}); err != nil {
		t.Fatal(err)
	}
	surface, err := svc.Surface(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	var expertItem, skillItem *Item
	for i := range surface.Experts {
		if surface.Experts[i].Key == argus.Slug {
			expertItem = &surface.Experts[i]
		}
	}
	for i := range surface.Skills {
		if surface.Skills[i].Key == "k8s-node-diagnosis" {
			skillItem = &surface.Skills[i]
		}
	}
	if expertItem == nil || !expertItem.AdminDenied || expertItem.EffectiveEnabled {
		t.Fatalf("专家应显示管理员禁用且不可用: %+v", expertItem)
	}
	if skillItem == nil || !skillItem.SelfDisabled || skillItem.EffectiveEnabled {
		t.Fatalf("技能应显示本人关闭且不可用: %+v", skillItem)
	}
	// 无用户身份的 Surface：返回资产目录本身（状态位全为"无层"），不报错。
	s, err := svc.Surface(ctx, "")
	if err != nil || s == nil || len(s.Experts) == 0 {
		t.Fatalf("空用户应返回目录视图: %+v err=%v", s, err)
	}
	for _, it := range append(append([]Item{}, s.Experts...), s.Skills...) {
		if it.AdminDenied || it.SelfDisabled {
			t.Fatalf("空用户不应有层标记: %+v", it)
		}
	}
}

// TestSetForUserRequiresExistingHuman 管理员写天花板前必须确认目标账号真实存在且是
// 真人（批 680）：此前任意字符串都能落行——拼错用户名留下幽灵天花板，之后同名账号
// 注册即继承；机器前缀（alerts:/automation:）也永远不消费这些行。
func TestSetForUserRequiresExistingHuman(t *testing.T) {
	svc, snap := fixture(t)
	ctx := context.Background()
	expert := findExpert(t, snap, "argus-review", false)
	if err := svc.SetForUser(ctx, "admin", "ghost", Sets{Experts: []string{expert.Slug}}); !errors.Is(err, ErrUnknownUser) {
		t.Fatalf("不存在账号应拒: %v", err)
	}
	if err := svc.SetForUser(ctx, "admin", "automation:x", Sets{Experts: []string{expert.Slug}}); !errors.Is(err, ErrNoUser) {
		t.Fatalf("机器身份应拒: %v", err)
	}
	// 存在的真人账号照常可写。
	if err := svc.SetForUser(ctx, "admin", "alice", Sets{Experts: []string{expert.Slug}}); err != nil {
		t.Fatalf("真实账号应可写: %v", err)
	}
}

// TestPackExpansionIncludesChains 禁用包必须连带禁用包内声明的内置链（批 680）：
// 此前链不在作用域四维里，用户关包后工作流仍可绑定/触发，跑到步骤才被 skip。
func TestPackExpansionIncludesChains(t *testing.T) {
	svc, snap := fixture(t)
	ctx := context.Background()
	var pack, chain string
	for slug, c := range snap.Chains {
		if c == nil || c.Pack() == "" || c.Pack() == "_shared" {
			continue
		}
		pack, chain = c.Pack(), slug
		break
	}
	if chain == "" {
		t.Skip("seed 无可归属包的内置链")
	}
	if err := repo.ReplaceUserAssetToggles(ctx, svc.db, "alice", model.AssetLayerSelf,
		[]model.UserAssetToggle{{Kind: model.AssetKindPack, AssetKey: pack}}); err != nil {
		t.Fatal(err)
	}
	sc, err := svc.Resolve(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if sc == nil || !sc.ChainDisabled(chain) {
		t.Fatalf("禁用包 %s 未派生禁用链 %s: %+v", pack, chain, sc)
	}
	if !sc.Disabled(chain) {
		t.Fatalf("Disabled 应覆盖派生的链: %+v", sc)
	}
}
