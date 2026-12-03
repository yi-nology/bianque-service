package repo

// 链产物声明（M4-D）：声明幂等 + 依赖门两源并集（声明 ∪ 会话产物标题）。

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestChainArtifactDecls(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.ChainArtifactDecl{}, &model.Artifact{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if err := SaveChainArtifactDecls(ctx, db, "s1", "n1", []string{"disk.report", "disk.plan"}); err != nil {
		t.Fatal(err)
	}
	// 幂等覆盖：同键换节点再登记，不新增行。
	if err := SaveChainArtifactDecls(ctx, db, "s1", "n2", []string{"disk.report"}); err != nil {
		t.Fatal(err)
	}
	var cnt int64
	db.Model(&model.ChainArtifactDecl{}).Where("session_id = ?", "s1").Count(&cnt)
	if cnt != 2 {
		t.Fatalf("声明行应 2（幂等覆盖）: %d", cnt)
	}
	var row model.ChainArtifactDecl
	db.Where("session_id = ? AND key = ?", "s1", "disk.report").First(&row)
	if row.NodeID != "n2" {
		t.Fatalf("同键应覆盖 node_id: %+v", row)
	}

	// 依赖门：声明命中；会话产物标题命中；两者皆无 ⇒ missing。
	if err := db.Create(&model.Artifact{ArtifactID: "a1", SessionID: "s1", Kind: "report",
		Title: "外部报告", CreatedAt: time.Now(), UpdatedAt: time.Now()}).Error; err != nil {
		t.Fatal(err)
	}
	missing, err := MissingChainArtifactKeys(ctx, db, "s1", []string{"disk.plan", "外部报告", "nope"})
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 1 || missing[0] != "nope" {
		t.Fatalf("只应缺 nope: %v", missing)
	}

	// 跨会话隔离：另一会话不共享声明。
	if missing, _ := MissingChainArtifactKeys(ctx, db, "s2", []string{"disk.plan"}); len(missing) != 1 {
		t.Fatalf("声明应按会话隔离: %v", missing)
	}
}
