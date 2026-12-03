package compact

// 新轮开始时的**旧终报处理**（批次四百六十八）：先折叠进压缩面，再清终报位。
//
// # 这组用例钉住的生产缺陷（2026-10-30 实弹，生产环境）
//
// 会话 `sess-1030-2amnmbwh`：`status=running`、第 6 步在跑、事件流持续产出，
// 但 `final_report` 写着**上一轮**的「## 会话失败…请重新发起」⇒
// 控制台与 extapi 视图都显示「已失败，请重新发起」，而实际这一轮正在跑
// （且第 1、2 步都 succeeded）——**界面与真实进展相反**。
//
// 成因：终态续跑时 `final_report` **不清**（新轮的终报要等本轮成功收尾才写）⇒
// 新轮在跑期间，读者读到的是上一轮的终报。
//
// # 为什么判据写在**本包**（而不是 scheduler 层）
//
// 上一版判据写在 scheduler 层（断言「HandleTask 跑完后终报不含旧文案」）——
// **变异验证打不红**：HandleTask 是同步的，本轮收尾会写新终报覆盖旧终报 ⇒
// 断言测的是「本轮结论」而不是「清这个动作」⇒ 判据无牙。
//
// ⇒ 判据必须打在**真正被读取的量**上：直接调 `FoldAndClearStaleReport`
// （生产与测试走**同一入口**），断言它的两个效果：
//   ① 终报位被清（读者看不到上一轮结论）；
//   ② 旧结论进压缩面（信息没丢，下一轮 LLM 仍能读到）。
//
// 变异「去掉折叠」⇒ ② 变红；变异「去掉清」⇒ ① 变红。

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// staleReportTestDB 旧终报处理的内存库。
func staleReportTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.FinalizeOutbox{}, &model.SessionCompact{}, &model.CaseStep{}, &model.Event{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db
}

// seedSessionWithReport 造一个带终报的会话（内存快照与 DB 一致——生产路径
// `ClaimPendingSessions` 是 DB 新读，sess.FinalReport 必是旧终报）。
func seedSessionWithReport(t *testing.T, db *gorm.DB, sessionID, report string) *model.Session {
	t.Helper()
	sess := &model.Session{
		SessionID: sessionID, CaseID: "c1", Entry: "incident", Host: "localhost",
		Status: model.SessionSucceeded, FinalReport: report,
	}
	if err := db.Create(sess).Error; err != nil {
		t.Fatalf("建会话失败: %v", err)
	}
	return sess
}

// TestFoldAndClearStaleReport 清终报位 + 旧结论进压缩面（两个效果都要）。
func TestFoldAndClearStaleReport(t *testing.T) {
	db := staleReportTestDB(t)
	cx := New(fakeCore{deps: &contract.Deps{DB: db}})
	old := "## 上一轮结论\n\n节点水位偏高，需要扩容。"
	sess := seedSessionWithReport(t, db, "s1", old)

	cx.FoldAndClearStaleReport(db, sess)

	// ① 终报位被清。
	var got model.Session
	if err := db.Where("session_id = ?", "s1").First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(got.FinalReport) != "" {
		t.Fatalf("新轮开始后终报位应清空（读者不得看到上一轮结论），实得 %q", got.FinalReport)
	}
	// ② 旧结论进压缩面（信息没丢 ⇒ 下一轮 LLM 仍能读到）。
	row, err := repo.GetSessionCompact(context.Background(), db, "s1")
	if err != nil {
		t.Fatalf("读压缩面: %v", err)
	}
	folded := false
	for _, p := range repo.SessionCompactPendings(row) {
		if strings.Contains(p, "节点水位偏高") {
			folded = true
		}
	}
	if !folded {
		t.Fatalf("旧结论应折叠进压缩面（裸清会丢上一轮诊断），实得 pendings=%v", repo.SessionCompactPendings(row))
	}
}

// TestFoldAndClearNoStaleReport 首轮（无旧结论）：no-op，不凭空生折叠内容、不写库。
func TestFoldAndClearNoStaleReport(t *testing.T) {
	db := staleReportTestDB(t)
	cx := New(fakeCore{deps: &contract.Deps{DB: db}})
	sess := seedSessionWithReport(t, db, "s1", "")

	cx.FoldAndClearStaleReport(db, sess)

	row, err := repo.GetSessionCompact(context.Background(), db, "s1")
	if err != nil {
		t.Fatalf("读压缩面: %v", err)
	}
	if pendings := repo.SessionCompactPendings(row); len(pendings) != 0 {
		t.Fatalf("首轮无旧结论可折叠，实得 pendings=%v", pendings)
	}
	var got model.Session
	if err := db.Where("session_id = ?", "s1").First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.FinalReport != "" {
		t.Fatalf("首轮终报本应为空，实得 %q", got.FinalReport)
	}
}

// TestFoldAndClearNilSession nil 安全（防御：调用方传 nil 不该炸）。
func TestFoldAndClearNilSession(t *testing.T) {
	db := staleReportTestDB(t)
	cx := New(fakeCore{deps: &contract.Deps{DB: db}})
	cx.FoldAndClearStaleReport(db, nil) // 不应 panic
}
