package flow

import (
	"context"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"strings"
	"testing"
	"unicode/utf8"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// artifactFixture 产物落库测试夹具：内存库 + 最小宿主替身（只需 DB）。
func artifactFixture(t *testing.T) (*Engine, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.FinalizeOutbox{}, &model.Artifact{}, &model.ArtifactVersion{},
		&model.CaseStep{}, &model.Event{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return newFakeCore(&contract.Deps{DB: db}), db
}

// TestPersistToolArtifact 采集原文落库：**证据层存完整原文**（渲染层的 400/600
// 截断只是给人看的那一份）。此前全文不进库（bq_artifact 0 行），报告里只剩
// 切在 JSON 中间的半截，事后无法审计与二次分析。
func TestPersistToolArtifact(t *testing.T) {
	t.Run("完整原文入库（不被 400 截断）", func(t *testing.T) {
		s, db := artifactFixture(t)
		e := s
		sess := &model.Session{SessionID: "sess-1", CaseID: "case-1", Creator: "u1"}
		// 1200 字符（> 报告层 400 截断门槛）：入库内容必须是全文
		raw := strings.Repeat("采集行;", 200) + "TAIL"
		aid, trunc, err := e.persistToolArtifact(context.Background(), sess, 3, "ask-ops.get_x", raw)
		if err != nil {
			t.Fatalf("落库失败: %v", err)
		}
		if trunc {
			t.Fatal("未超限，truncated 应为 false")
		}
		if aid == "" {
			t.Fatal("artifact_id 应非空")
		}
		var heads int64
		db.Model(&model.Artifact{}).Count(&heads)
		if heads != 1 {
			t.Fatalf("bq_artifact 行数 = %d, want 1", heads)
		}
		var v model.ArtifactVersion
		if err := db.Where("artifact_id = ?", aid).First(&v).Error; err != nil {
			t.Fatalf("取产物版本失败: %v", err)
		}
		if v.Content != raw {
			t.Fatalf("入库内容被截断了：len=%d want=%d", len(v.Content), len(raw))
		}
		if !strings.Contains(v.Content, "TAIL") {
			t.Fatal("原文尾部丢失——存的不是完整原文")
		}
		var head model.Artifact
		if err := db.Where("artifact_id = ?", aid).First(&head).Error; err != nil {
			t.Fatal(err)
		}
		if head.Kind != "data" {
			t.Fatalf("kind = %q, want data", head.Kind)
		}
		if !strings.Contains(head.Title, "ask-ops.get_x") {
			t.Fatalf("title = %q, 应含工具名", head.Title)
		}
	})

	t.Run("空文本不落库", func(t *testing.T) {
		s, db := artifactFixture(t)
		e := s
		sess := &model.Session{SessionID: "sess-2", CaseID: "case-2"}
		aid, _, err := e.persistToolArtifact(context.Background(), sess, 1, "ask-ops.get_x", "")
		if err != nil || aid != "" {
			t.Fatalf("空文本应不落库: aid=%q err=%v", aid, err)
		}
		var heads int64
		db.Model(&model.Artifact{}).Count(&heads)
		if heads != 0 {
			t.Fatalf("bq_artifact 行数 = %d, want 0", heads)
		}
	})

	t.Run("超限截断且留痕（不静默丢尾）", func(t *testing.T) {
		s, db := artifactFixture(t)
		e := s
		sess := &model.Session{SessionID: "sess-3", CaseID: "case-3"}
		raw := strings.Repeat("x", toolArtifactContentMax+1024)
		aid, trunc, err := e.persistToolArtifact(context.Background(), sess, 1, "ask-ops.get_x", raw)
		if err != nil {
			t.Fatalf("落库失败: %v", err)
		}
		if !trunc {
			t.Fatal("超限应报 truncated")
		}
		var v model.ArtifactVersion
		if err := db.Where("artifact_id = ?", aid).First(&v).Error; err != nil {
			t.Fatal(err)
		}
		if len(v.Content) > toolArtifactContentMax {
			t.Fatalf("入库长度 = %d, 应 ≤ %d", len(v.Content), toolArtifactContentMax)
		}
		if !strings.Contains(v.Reason, "truncated") {
			t.Fatalf("reason = %q, 应留截断痕迹", v.Reason)
		}
	})

	t.Run("同名工具不同节点 → 不同产物（各自一份完整原文）", func(t *testing.T) {
		s, db := artifactFixture(t)
		e := s
		sess := &model.Session{SessionID: "sess-4", CaseID: "case-4"}
		for seq := 1; seq <= 2; seq++ {
			if _, _, err := e.persistToolArtifact(context.Background(), sess, seq, "ask-ops.get_x", "body-"+string(rune('0'+seq))); err != nil {
				t.Fatal(err)
			}
		}
		var heads int64
		db.Model(&model.Artifact{}).Count(&heads)
		if heads != 2 {
			t.Fatalf("bq_artifact 行数 = %d, want 2（同名工具不同节点是两份产物）", heads)
		}
	})
}

// TestTruncateUTF8Bytes 截断点回退到合法 UTF-8 边界（半个多字节字符进库会让
// 内容不可解析）。
func TestTruncateUTF8Bytes(t *testing.T) {
	s := strings.Repeat("中", 10) // 每字 3 字节
	got, trunc := truncateUTF8Bytes(s, 8)
	if !trunc {
		t.Fatal("应报截断")
	}
	if len(got) > 8 {
		t.Fatalf("长度 = %d, 应 ≤ 8", len(got))
	}
	if !utf8.ValidString(got) {
		t.Fatalf("截断结果不是合法 UTF-8: %q", got)
	}
	if got == s {
		t.Fatal("未实际截断")
	}
}
