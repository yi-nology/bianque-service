package webhook

// webhook_requirement_test.go —— 需求自动建档缝（M1b 三通道之一）的覆盖清偿：
// nil 缝 no-op / EnsureInput 投影逐字段 / 错误 best-effort 不炸主流程 / Close 占位。

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/requirement"
)

type fakeEnsurer struct {
	mu    sync.Mutex
	calls []requirement.EnsureInput
	err   error
}

func (f *fakeEnsurer) EnsureFromSource(_ context.Context, in requirement.EnsureInput) (uint64, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, in)
	return 1, true, f.err
}

// TestEnsureRequirementBestEffort 投影逐字段 + 双边界。
func TestEnsureRequirementBestEffort(t *testing.T) {
	s, _ := newWhSvc(t)
	ctx := context.Background()
	src := &model.WebhookSource{Name: "wh1", TeamID: "t1"}

	// nil 缝 = 关闭：no-op 不 panic。
	s.ensureRequirementBestEffort(ctx, src, "wh1", "标题行\n正文", "sess-1")

	fe := &fakeEnsurer{}
	s.SetRequirements(fe)
	s.Close() // 兼容占位：必须无害可调

	s.ensureRequirementBestEffort(ctx, src, "wh1", "  第一行标题\n第二行", "sess-1")
	if len(fe.calls) != 1 {
		t.Fatalf("应恰一次建档: %d", len(fe.calls))
	}
	in := fe.calls[0]
	if in.SourceType != model.ReqSourceWebhook {
		t.Fatalf("source_type=%q", in.SourceType)
	}
	if !strings.HasPrefix(in.SourceRef, "wh:wh1:") || len(in.SourceRef) != len("wh:wh1:")+16 {
		t.Fatalf("source_ref 形态（源名+指纹 16）: %q", in.SourceRef)
	}
	if in.Title != "第一行标题" {
		t.Fatalf("title 应取首行并去空白: %q", in.Title)
	}
	if in.TeamID != "t1" {
		t.Fatalf("team_id 应随源配置: %q", in.TeamID)
	}
	if in.Creator != model.CreatorWebhook+"wh1" {
		t.Fatalf("creator 机器身份: %q", in.Creator)
	}
	if in.SessionID != "sess-1" {
		t.Fatalf("session_id=%q", in.SessionID)
	}

	// 缝报错 = best-effort：留痕不炸（本调用不得 panic）。
	fe.err = errors.New("boom")
	s.ensureRequirementBestEffort(ctx, src, "wh1", "再次投递", "sess-1")
	if len(fe.calls) != 2 {
		t.Fatalf("报错路径仍应到达缝: %d", len(fe.calls))
	}
}
