package session

// 批次二百五十 SetPolicyMode 单测（spec 2026-10-09-dialog-zcode-alignment §1）：
// 枚举归一/非法拒绝/审批分离钳拒（auto|full）/从严档不受钳/切档落库+审计留痕/
// full 档留痕升 warn（「配置齐即激活须显性化」纪律）。

import (
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/yi-nology/agent-harness/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func openPolicyModeDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Session{}, &model.Event{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestSetPolicyModeSwitch(t *testing.T) {
	db := openPolicyModeDB(t)
	s := NewSessionSvc(db, scheduler.New(contract.Deps{DB: db, Bus: eventbus.New()}), nil)
	db.Create(&model.Session{SessionID: "sp1", CaseID: "c1", PolicyMode: "confirm", Status: "succeeded"})

	// 大小写归一 + 落库回读。
	fresh, err := s.SetPolicyMode(t.Context(), "sp1", "PLAN")
	if err != nil || fresh.PolicyMode != "plan" {
		t.Fatalf("切 plan 应成功且归一: %+v err=%v", fresh, err)
	}
	// 未开分离时 full 可切，且留痕升 warn 级。
	if _, err := s.SetPolicyMode(t.Context(), "sp1", "full"); err != nil {
		t.Fatalf("未开分离应可切 full: %v", err)
	}
	var evs []model.Event
	db.Where("session_id = ? AND type = ?", "sp1", eventbus.EventOperationAudited).Find(&evs)
	if len(evs) != 2 {
		t.Fatalf("两次切换应各落一条审计事件: %d", len(evs))
	}
	if evs[0].Level != "info" || evs[1].Level != "warn" {
		t.Fatalf("full 切换留痕应升 warn（缺省 info）: %s/%s", evs[0].Level, evs[1].Level)
	}
	if !strings.Contains(string(evs[0].Payload), "policy_mode_switch") ||
		!strings.Contains(string(evs[1].Payload), `"from":"plan"`) {
		t.Fatalf("事件载荷应含 from/to 留痕: %s / %s", evs[0].Payload, evs[1].Payload)
	}
	// 非法枚举：400 带档位提示，库值不动。
	if _, err := s.SetPolicyMode(t.Context(), "sp1", "yolo"); err == nil ||
		!strings.Contains(err.Error(), "confirm|auto|plan|full") {
		t.Fatalf("非法档位应 400 并给枚举提示: %v", err)
	}
	fresh, _ = repo.GetSession(t.Context(), db, "sp1")
	if fresh.PolicyMode != "full" {
		t.Fatalf("非法切换不得改库: %q", fresh.PolicyMode)
	}
	// 不存在会话：报错。
	if _, err := s.SetPolicyMode(t.Context(), "no-such", "plan"); err == nil {
		t.Fatal("不存在会话应报错")
	}
}

func TestSetPolicyModeSeparationClamp(t *testing.T) {
	db := openPolicyModeDB(t)
	s := NewSessionSvc(db, scheduler.New(contract.Deps{DB: db, Bus: eventbus.New()}), nil)
	s.SetEnforceHumanConfirm(true)
	db.Create(&model.Session{SessionID: "sp2", CaseID: "c1", PolicyMode: "confirm", Status: "succeeded"})

	// 分离开启：放宽档 auto|full 拒绝（与创建准入同法——切换也是人的操作）。
	for _, m := range []string{"auto", "full"} {
		if _, err := s.SetPolicyMode(t.Context(), "sp2", m); err == nil {
			t.Fatalf("分离开启时应拒绝切 %s", m)
		}
	}
	// 从严/中性档不受钳。
	fresh, err := s.SetPolicyMode(t.Context(), "sp2", "plan")
	if err != nil || fresh.PolicyMode != "plan" {
		t.Fatalf("plan 档应放行: %+v err=%v", fresh, err)
	}
	// 留痕精确计数：auto|full 两次被拒零事件 + plan 放行一条（to=plan）。
	// （payload 列 BLOB 存储，SQL LIKE 不可靠——Go 侧 Contains 过滤。）
	var evs []model.Event
	db.Where("session_id = ?", "sp2").Find(&evs)
	n := 0
	for _, e := range evs {
		if strings.Contains(string(e.Payload), "policy_mode_switch") {
			n++
			if !strings.Contains(string(e.Payload), `"to":"plan"`) {
				t.Fatalf("被拒切换不应留 policy_mode_switch 事件: %s", e.Payload)
			}
		}
	}
	if n != 1 {
		t.Fatalf("分离钳制下应仅 plan 放行一条留痕: %d", n)
	}
}
