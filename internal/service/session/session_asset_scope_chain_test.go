package session

// 绑定面链作用域（批 680）：包禁用派生的链禁用必须在写入/绑定前拒绝（与专家同闸）。

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

func TestValidateExpertScopeForRejectsDisabledChain(t *testing.T) {
	svc := newIsoSvc(t, true, nil)
	svc.SetAssetScopeProvider(func(_ context.Context, username string) (*agents.AssetScope, error) {
		if username == "alice" {
			return &agents.AssetScope{Chains: map[string]bool{"workflow/patrol": true}}, nil
		}
		return nil, nil
	})
	if err := svc.ValidateExpertScopeFor("workflow/patrol", "alice"); err == nil ||
		!strings.Contains(err.Error(), "工作流") {
		t.Fatalf("被禁用链应拒且文案点名工作流: %v", err)
	}
	if err := svc.ValidateExpertScopeFor("workflow/other", "alice"); err != nil {
		t.Fatalf("未禁用链应放行: %v", err)
	}
	// 机器身份无作用域语义（自动化/告警运行期路径）。
	if err := svc.ValidateExpertScopeFor("workflow/patrol", "automation:x"); err != nil {
		t.Fatalf("机器身份不应被用户作用域拦: %v", err)
	}
}
