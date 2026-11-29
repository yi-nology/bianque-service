package main

// spawn 跨副本配额的**装配判据**（批次五百八十八）：把「配了」与「生效了」分开。
//
// 为什么需要它：`generalist.spawn_quota_global: true` 只表达意图；装配期
// EnsureLimit 失败（DB 不可用）会**退回进程内闸**（日志 ERROR）。若只看配置，
// 那种「看起来开了、其实没开」的状态在面板上完全不可见——本用例断言的是
// 装配结果（Runner 里账本是否真的接上 + 账本上限是否落库），不是配置值。

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

func TestWithSpawnQuotaWiring(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.QuotaLedger{}, &model.QuotaLease{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	newRunner := func() *runner.Runner {
		return (&runner.Runner{}).WithGuards(runner.GuardOptions{SpawnCapacity: 4})
	}
	cfg := &conf.Config{}
	cfg.Generalist.SpawnQuotaGlobal = true
	cfg.Generalist.MaxConcurrentSpawns = 4

	r := withSpawnQuota(newRunner(), db, cfg, nil)
	if !r.SpawnQuotaEnabled() {
		t.Fatal("开关开着且 DB 可用时应装配账本")
	}
	// 上限必须真的落在账本里（不是只接了个 store）。
	usage, err := repo.NewQuotaStore(db).Usage(ctx, "spawn")
	if err != nil {
		t.Fatal(err)
	}
	if usage.Limit != 4 {
		t.Fatalf("账本上限应为 4（EffectiveSpawnLimit 归一后），实际 %d", usage.Limit)
	}

	// 开关关着 ⇒ 不装配（缺省行为，零变化）。
	off := &conf.Config{}
	off.Generalist.MaxConcurrentSpawns = 4
	if withSpawnQuota(newRunner(), db, off, nil).SpawnQuotaEnabled() {
		t.Fatal("开关关着时不得装配账本")
	}
	// 不限档（负值）⇒ 没有上限可共享，不装配。
	unlimited := &conf.Config{}
	unlimited.Generalist.SpawnQuotaGlobal = true
	unlimited.Generalist.MaxConcurrentSpawns = -1
	if withSpawnQuota(newRunner(), db, unlimited, nil).SpawnQuotaEnabled() {
		t.Fatal("不限档时账本无意义，不应装配")
	}
	// 缺省 0（=8）⇒ 装配且上限归一到 8。
	def := &conf.Config{}
	def.Generalist.SpawnQuotaGlobal = true
	if r2 := withSpawnQuota(newRunner(), db, def, nil); !r2.SpawnQuotaEnabled() {
		t.Fatal("缺省上限（0=8）也应装配")
	}
	if u, _ := repo.NewQuotaStore(db).Usage(ctx, "spawn"); u.Limit != 8 {
		t.Fatalf("缺省口径应归一到 8，实际 %d", u.Limit)
	}
}
