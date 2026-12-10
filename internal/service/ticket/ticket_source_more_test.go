package ticket

// ticket_source_more_test.go —— 来源面注入缝的覆盖清偿（M1b 三通道之二）：
// SetRequirements / SetTickets 的装配投影（postFn 随 SetTickets 默认回写）。

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/service/requirement"
	"gorm.io/gorm"
)

type fakeTicketEnsurer struct{ called int }

func (f *fakeTicketEnsurer) EnsureFromSource(context.Context, requirement.EnsureInput) (uint64, bool, error) {
	f.called++
	return 1, true, nil
}

// TestSourceSvcInjection 装配缝逐项落字段。
func TestSourceSvcInjection(t *testing.T) {
	s := NewTicketSourceSvc(nil, nil, nil) // 注入缝测试不触库
	if s.requirements != nil || s.tickets != nil {
		t.Fatal("新实例的注入缝应为空")
	}
	fe := &fakeTicketEnsurer{}
	s.SetRequirements(fe)
	if s.requirements == nil {
		t.Fatal("SetRequirements 应落 requirements 缝")
	}
	ts := &TicketSvc{}
	s.SetTickets(ts)
	if s.tickets != ts {
		t.Fatal("SetTickets 应落 tickets 缝")
	}
	if s.postFn == nil {
		t.Fatal("SetTickets 应默认装配回写缝 postFn")
	}
	// postFn 指向 ts.PostComment：零值 TicketSvc 上调用应返回明确错误而非 panic
	//（无 db/网络面）——回写缝的失败语义自证。
	if _, err := s.postFn(context.Background(), TicketTarget{}, TicketPayload{}); err == nil {
		t.Fatal("零值 TicketSvc 的回写应报错（失败语义自证）")
	}
	var _ *gorm.DB // 保持 gorm 依赖显式（NewTicketSourceSvc 签名对齐）
}
