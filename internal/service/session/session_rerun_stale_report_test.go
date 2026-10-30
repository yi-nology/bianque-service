package session

// 终态续跑时的**旧终报处理**（批次四百六十八）：重开那一刻就折叠+清。
//
// # 这组用例钉住的生产缺陷（2026-10-30 实弹，215 生产）
//
// 会话 `sess-1030-2amnmbwh`：`status=running`、第 6 步在跑、事件流持续产出，
// 但 `final_report` 写着**上一轮**的「## 会话失败…请重新发起」⇒
// 控制台与 extapi 视图都显示「已失败，请重新发起」，而实际这一轮正在跑
// （且第 1、2 步都 succeeded）——**界面与真实进展相反**。
//
// 成因：终态续跑时 `final_report` **不清**（新轮的终报要等本轮成功收尾才写）⇒
// 新轮在跑期间，读者读到的是上一轮的终报。
//
// # 判据设计（与上一版的差别）
//
// 上一版判据写在 scheduler 层（断言「整轮跑完后终报不含旧文案」）——
// **变异验证打不红**：HandleTask 同步跑完会写新终报覆盖旧终报 ⇒
// 断言测的是「本轮结论」而不是「清这个动作」⇒ 判据无牙
// （实测：把 handle.go 的调用整段删掉，用例照样全绿）。
//
// ⇒ 判据改打在**真正被读取的量**上：直接走 `InjectInput` 的终态续跑分支，
// 断言**落库状态**：终报位已空 + 旧结论进压缩面（信息没丢）。
// 这两条都是「读者/下一轮 LLM 真正会读到的量」。

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"github.com/yi-nology/agent-harness/eventbus"
)

// staleReportViewer 测试用 viewer（非空角色 ⇒ 配额闸门不过滤；注入不被身份拦）。
var staleReportViewer = identity.Viewer{Identity: "u1", Role: "user"}

// staleReportSvc 造一个带 scheduler 的 SessionSvc（压缩面可达 ⇒ 折叠+清都能发生）。
func staleReportSvc(t *testing.T) (*SessionSvc, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.SessionTarget{},
		&model.SessionCompact{}, &model.CaseStep{}, &model.Event{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	sched := scheduler.New(scheduler.Deps{DB: db, Bus: eventbus.New()})
	return NewSessionSvc(db, sched, nil), db
}

// seedTerminalSession 造一个已终态、带旧终报的会话（实弹形态：恢复循环写的失败终报）。
func seedTerminalSession(t *testing.T, db *gorm.DB, sessionID, report string) {
	t.Helper()
	sess := &model.Session{
		SessionID: sessionID, CaseID: "c1", Entry: "incident", Host: "localhost",
		Status: model.SessionSucceeded, FinalReport: report, Creator: "u1",
	}
	if err := db.Create(sess).Error; err != nil {
		t.Fatalf("建会话失败: %v", err)
	}
}

// TestRerunClearsStaleFinalReport 终态续跑 ⇒ 终报位清空 + 旧结论进压缩面。
func TestRerunClearsStaleFinalReport(t *testing.T) {
	svc, db := staleReportSvc(t)
	old := "## 会话失败\n\n会话中断且审批已终态（expired）：按 deny by default 收敛，请重新发起"
	seedTerminalSession(t, db, "s1", old)

	if _, _, err := svc.InjectInput(context.Background(), "s1", "你看看现在咋样", false, staleReportViewer); err != nil {
		t.Fatalf("InjectInput: %v", err)
	}

	// ① 终报位已清（读者不再看到上一轮结论）。
	var got model.Session
	if err := db.Where("session_id = ?", "s1").First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(got.FinalReport) != "" {
		t.Fatalf("续跑后终报位应清空（读者不得看到上一轮结论），实得 %q", got.FinalReport)
	}
	// 会话已被重开（状态不是终态）。
	if model.IsSessionTerminal(got.Status) {
		t.Fatalf("续跑后会话应已重开（created），实得 %s", got.Status)
	}

	// ② 旧结论进压缩面（信息没丢 ⇒ 下一轮 LLM 仍能读到上一轮诊断）。
	row, err := repo.GetSessionCompact(context.Background(), db, "s1")
	if err != nil {
		t.Fatalf("读压缩面: %v", err)
	}
	folded := false
	for _, p := range repo.SessionCompactPendings(row) {
		if strings.Contains(p, "请重新发起") {
			folded = true
		}
	}
	if !folded {
		t.Fatalf("旧结论应折叠进压缩面（裸清会丢上一轮诊断），实得 pendings=%v", repo.SessionCompactPendings(row))
	}
}

// TestRerunWithoutStaleReportUnaffected 无旧结论时不产生副作用。
func TestRerunWithoutStaleReportUnaffected(t *testing.T) {
	svc, db := staleReportSvc(t)
	seedTerminalSession(t, db, "s1", "")

	if _, _, err := svc.InjectInput(context.Background(), "s1", "继续", false, staleReportViewer); err != nil {
		t.Fatalf("InjectInput: %v", err)
	}

	row, err := repo.GetSessionCompact(context.Background(), db, "s1")
	if err != nil {
		t.Fatalf("读压缩面: %v", err)
	}
	if pendings := repo.SessionCompactPendings(row); len(pendings) != 0 {
		t.Fatalf("无旧结论不该凭空折叠，实得 pendings=%v", pendings)
	}
}

// TestRerunKeepsInputAdmitted 续跑不丢输入（重开路径的既有契约，回归护栏）。
func TestRerunKeepsInputAdmitted(t *testing.T) {
	svc, db := staleReportSvc(t)
	seedTerminalSession(t, db, "s1", "## 旧结论")

	if _, _, err := svc.InjectInput(context.Background(), "s1", "你看看", false, staleReportViewer); err != nil {
		t.Fatalf("InjectInput: %v", err)
	}

	var cnt int64
	if err := db.Model(&model.SessionInput{}).
		Where("session_id = ? AND status = ?", "s1", repo.InputAdmitted).
		Count(&cnt).Error; err != nil {
		t.Fatal(err)
	}
	if cnt != 1 {
		t.Fatalf("续跑后应有 1 条 admitted 输入，实得 %d", cnt)
	}
}
