package effectctl

// 工具层判据：**只读的缺省**与**写库的显式门槛**。死信重放是破坏性操作面的近亲——
// 缺省一按就写库的话，运维会误触发「全部死信立刻重试」。

import (
	"context"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func seedDB(t *testing.T) (string, *gorm.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bianque.db")
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Effect{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, serr := db.DB(); serr == nil {
			_ = s.Close()
		}
	})
	return path, db
}

// pushDead 造一条死信行（Park 会把 attempts 累加、not_before 推到哨兵）。
func pushDead(t *testing.T, db *gorm.DB, key string) uint64 {
	t.Helper()
	ctx := context.Background()
	if err := repo.EnqueueEffect(ctx, db, "push", key, "{}"); err != nil {
		t.Fatal(err)
	}
	var row model.Effect
	if err := db.Order("id desc").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.ParkEffect(ctx, db, row.ID, "boom"); err != nil {
		t.Fatal(err)
	}
	return row.ID
}

func load(t *testing.T, db *gorm.DB, id uint64) model.Effect {
	t.Helper()
	var row model.Effect
	if err := db.First(&row, id).Error; err != nil {
		t.Fatal(err)
	}
	return row
}

// 缺省子命令是 list，且它必须只读：排障第一步是「看一眼」，看一眼不该有副作用。
func TestListOnlyReads(t *testing.T) {
	path, db := seedDB(t)
	id := pushDead(t, db, "k1")
	before := load(t, db, id)
	if code := Main([]string{"--db", path}); code != 0 {
		t.Fatalf("list 退出码应为 0，实得 %d", code)
	}
	after := load(t, db, id)
	if after.Attempts != before.Attempts || !after.NotBefore.Equal(before.NotBefore) {
		t.Fatalf("list 必须只读: before=%+v after=%+v", before, after)
	}
}

// 重放缺省 dry-run：没有 --apply 一行都不许改。
func TestRequeueDryRunDoesNotWrite(t *testing.T) {
	path, db := seedDB(t)
	id := pushDead(t, db, "k1")
	if code := Main([]string{"requeue", "--db", path, "--all"}); code != 0 {
		t.Fatalf("dry-run 退出码应为 0，实得 %d", code)
	}
	row := load(t, db, id)
	if row.Attempts == 0 || !row.NotBefore.Equal(model.EffectDeadLetter) {
		t.Fatalf("dry-run 不得改库: %+v", row)
	}
}

// --all --apply 真的把死信送回可执行面（attempts 清零 + not_before 退出哨兵）。
func TestRequeueAppliesWithAll(t *testing.T) {
	path, db := seedDB(t)
	id := pushDead(t, db, "k1")
	if code := Main([]string{"requeue", "--db", path, "--all", "--apply"}); code != 0 {
		t.Fatalf("--apply 退出码应为 0，实得 %d", code)
	}
	row := load(t, db, id)
	if row.Attempts != 0 {
		t.Fatalf("attempts 应清零: %+v", row)
	}
	if !row.NotBefore.Before(model.EffectDeadLetter) {
		t.Fatalf("not_before 应退出死信哨兵: %s", row.NotBefore)
	}
}

// 选择器缺省不猜：既没 --id 也没 --all 时必须拒绝（哪怕带了 --apply）。
func TestRequeueRequiresSelector(t *testing.T) {
	path, _ := seedDB(t)
	if code := Main([]string{"requeue", "--db", path, "--apply"}); code != 2 {
		t.Fatalf("无选择器应为参数错误(2)，实得 %d", code)
	}
}

// --id 与 --all 互斥：「点名」和「全量」是两种意图，混着给表明调用方没想清楚。
func TestRequeueRejectsIDAndAll(t *testing.T) {
	path, _ := seedDB(t)
	if code := Main([]string{"requeue", "--db", path, "--id", "1", "--all"}); code != 2 {
		t.Fatalf("互斥组合应为参数错误(2)，实得 %d", code)
	}
}

// 工具层也要钉住守卫：点到在途/退避行时 --apply 不得把它重置（写法比 repo 用例更靠近
// 用户操作面——这里错一次就是「运维按了按钮，正在跑的卡被第二个副本重发」）。
func TestRequeueApplyIgnoresInFlightRow(t *testing.T) {
	path, db := seedDB(t)
	ctx := context.Background()
	if err := repo.EnqueueEffect(ctx, db, "push", "live", "{}"); err != nil {
		t.Fatal(err)
	}
	var row model.Effect
	if err := db.Order("id desc").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	lease := time.Now().Add(time.Minute)
	if err := db.Model(&model.Effect{}).Where("id = ?", row.ID).
		UpdateColumns(map[string]any{"not_before": lease, "attempts": 1}).Error; err != nil {
		t.Fatal(err)
	}
	if code := Main([]string{"requeue", "--db", path, "--id", strconv.FormatUint(row.ID, 10), "--apply"}); code != 0 {
		t.Fatalf("退出码应为 0，实得 %d", code)
	}
	after := load(t, db, row.ID)
	if after.Attempts != 1 || !after.NotBefore.Equal(lease) {
		t.Fatalf("在途行不得被重放: %+v", after)
	}
}
