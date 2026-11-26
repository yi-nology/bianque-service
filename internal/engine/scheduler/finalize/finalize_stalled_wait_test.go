package finalize

// 批次五百四十四：会话卡在等待审批态时，终态收敛必须仍落得住。
//
// 缺口本体：挂起期的会话状态迁移写（进入 waiting_approval / 回迁 running）此前
// **丢弃返回值** ⇒ 回迁写一旦丢失（DB 抖动，或编排 ctx 已死导致 GORM 直接丢写），
// 会话就永久滞留在 waiting_approval。而终态写此前只认 running 一个起点 ⇒ 零行 ⇒
// **会话永不入终态**（终报已落、状态不落、事件谎报），且恢复循环对它无能为力：
// RecoverInterrupted 只扫 running；RecoverApproved 对「已批准且 token 已核销」的
// 审批单按设计跳过（不自动重跑——可能已有副作用）。
//
// 本用例钉的是**决策点**：终态收尾返回时，库里 status 必须已经是终态，且修复路径
// 留了痕（warn 日志）——「静默放行也要有账」：不报警 ≠ 不留痕。

import (
	"context"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	akllm "github.com/oagentkit/llm"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// stallCore 捕获日志的宿主替身（复用同包 fakeCore 的依赖面）。
type stallCore struct {
	*fakeCore
	warns []string
	logs  []string
}

func (c *stallCore) Logf(format string, args ...any) {
	c.logs = append(c.logs, format)
}

func (c *stallCore) LogWarn(format string, args ...any) {
	c.warns = append(c.warns, format)
}

func stalledFixture(t *testing.T, status string) (*gorm.DB, *stallCore) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.FinalizeOutbox{}); err != nil {
		t.Fatal(err)
	}
	sess := &model.Session{SessionID: "sess-stalled", CaseID: "c1", Status: status}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	core := &stallCore{fakeCore: &fakeCore{
		comp: &fakeCompactor{}, queue: &fakeQueue{}, verif: &fakeVerifier{}, pub: &fakePublisher{},
	}}
	return db, core
}

// TestFinalizeSuccessConvergesStalledWaitingSession 成功收尾：会话卡在 waiting_approval
// 时终态必须仍落得住（**本批核心判据**）。
func TestFinalizeSuccessConvergesStalledWaitingSession(t *testing.T) {
	db, core := stalledFixture(t, model.SessionWaitingApproval)
	f := New(core)
	sess := &model.Session{SessionID: "sess-stalled", CaseID: "c1", Status: model.SessionWaitingApproval}

	final := &protocol.Report{Summary: "审批已批、执行完毕"}
	status, ferr := f.FinalizeTaskSuccess(context.Background(), db, sess, final)
	if ferr != nil {
		t.Fatalf("成功收尾不应报错: %v", ferr)
	}
	if status != model.SessionSucceeded {
		t.Fatalf("滞留等待审批态的会话应收敛到 succeeded，实际 %q —— "+
			"这正是挂起期迁移写丢失后的形态：终态写只认 running 起点 ⇒ 零行 ⇒ 会话永不入终态", status)
	}
	var st string
	if err := db.Model(&model.Session{}).Where("session_id = ?", sess.SessionID).
		Pluck("status", &st).Error; err != nil {
		t.Fatal(err)
	}
	if st != model.SessionSucceeded {
		t.Fatalf("库内终态应为 succeeded，实际 %q", st)
	}
	// 修复路径必须留痕（不报警 ≠ 不留痕）。
	if len(core.warns) == 0 {
		t.Fatal("从滞留等待审批态收敛属修复路径，必须留痕（warn 日志）")
	}
	if !strings.Contains(core.warns[0], "等待审批态") {
		t.Fatalf("留痕文案应点名滞留等待审批态，实际 %q", core.warns[0])
	}
}

// TestFinalizeErrorConvergesStalledWaitingSession 失败收尾同款：滞留等待审批态的会话
// 也要能收敛到 failed（否则它连失败终态都进不去）。
func TestFinalizeErrorConvergesStalledWaitingSession(t *testing.T) {
	db, core := stalledFixture(t, model.SessionWaitingApproval)
	f := New(core)
	sess := &model.Session{SessionID: "sess-stalled", CaseID: "c1", Status: model.SessionWaitingApproval}

	status, ferr := f.FinalizeTaskError(context.Background(), db, sess, context.DeadlineExceeded)
	if ferr == nil {
		t.Fatal("失败收尾应返回原错误")
	}
	if status != model.SessionFailed {
		t.Fatalf("滞留等待审批态的失败收尾应落 failed，实际 %q", status)
	}
	var st string
	if err := db.Model(&model.Session{}).Where("session_id = ?", sess.SessionID).
		Pluck("status", &st).Error; err != nil {
		t.Fatal(err)
	}
	if st != model.SessionFailed {
		t.Fatalf("库内终态应为 failed，实际 %q", st)
	}
}

// TestFinalizeSuccessKeepsRunningStartNormalPath 正常路径（会话在 running）不受影响：
// 不得误走修复路径（留痕计数只在真滞留时出现）。
func TestFinalizeSuccessKeepsRunningStartNormalPath(t *testing.T) {
	db, core := stalledFixture(t, model.SessionRunning)
	f := New(core)
	sess := &model.Session{SessionID: "sess-stalled", CaseID: "c1", Status: model.SessionRunning}

	status, ferr := f.FinalizeTaskSuccess(context.Background(), db, sess,
		&protocol.Report{Summary: "巡检完成"})
	if ferr != nil || status != model.SessionSucceeded {
		t.Fatalf("正常路径收尾应落 succeeded: status=%q err=%v", status, ferr)
	}
	if len(core.warns) != 0 {
		t.Fatalf("正常路径不应出现滞留修复路径留痕: %v", core.warns)
	}
}

// 编译期占位：确保测试文件引用的契约面没被改签名（akllm/protocol 已被同包其它文件引用，
// 此处显式引用以免 import 漂移时被 goimports 悄悄删掉）。
var _ = akllm.PriceUnpriced
