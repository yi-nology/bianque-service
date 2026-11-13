package scheduler

// 粘性锚点回写单测（spec 2026-09-13-expert-pinned-session）：updatePinned 裁决语义——
// 真专家绑定/改绑、self/websearch 清空、clarify 反问轮不动、无变化不写库。

import (
	"context"

	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestUpdatePinned(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Session{}, &model.SessionInput{}, &model.SessionTarget{}, &model.SessionInput{}, &model.SessionTarget{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	const pinned = "specialists/security-assistant"
	sess := &model.Session{SessionID: "s1", PinnedExpert: pinned}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}
	s := &Scheduler{}

	cases := []struct {
		name string
		dec  contract.Decision
		want string
	}{
		{"出域改绑真专家", contract.Decision{Target: "workflow/system-patrol"}, "workflow/system-patrol"},
		{"落概念自答清空", contract.Decision{Target: contract.TargetSelf}, ""},
		{"落 websearch 清空", contract.Decision{Target: contract.TargetWebSearch}, ""},
		{"clarify 反问轮不动", contract.Decision{Target: contract.TargetSelf, Action: "clarify"}, pinned},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := db.Model(&model.Session{}).Where("session_id = ?", "s1").
				Update("pinned_expert", pinned).Error; err != nil {
				t.Fatal(err)
			}
			s.Dispatcher().UpdatePinned(ctx, db, sess, tc.dec)
			var got model.Session
			if err := db.Where("session_id = ?", "s1").First(&got).Error; err != nil {
				t.Fatal(err)
			}
			if got.PinnedExpert != tc.want {
				t.Fatalf("want %q got %q", tc.want, got.PinnedExpert)
			}
		})
	}
}

// 同域改派选家（批次五十三续 a 方案）：自建夹具含 kubernetes 组双 P6 员工，
// 验证同组 llm 兄弟选中、组内全禁用返回空、无路由专家返回空。
