package service

// 灵魂只读透出服务面（批次二百三十五「灵魂设定」，会话页答主卡消费）：已知 llm 专家
// 全字段齐、未知 slug 404、engine/flow 类无 prompt 按空串非错误。

import (
	"context"
	"strings"
	"testing"
)

func TestExpertSoulLLMKind(t *testing.T) {
	svc, _ := svcFor(t)
	row, err := svc.Soul(context.Background(), "specialists/io-analysis")
	if err != nil {
		t.Fatal(err)
	}
	if row.Slug != "specialists/io-analysis" || row.Name == "" {
		t.Fatalf("slug/name 应非空: %+v", row)
	}
	if !strings.Contains(row.Soul, "平台灵魂") {
		t.Fatalf("灵魂段应透出: %.80q", row.Soul)
	}
	if !strings.Contains(row.Prompt, "IO") && !strings.Contains(row.Prompt, "磁盘") && row.Prompt == "" {
		t.Fatalf("llm 专家应有角色 prompt: %.80q", row.Prompt)
	}
}

func TestExpertSoulUnknownSlug404(t *testing.T) {
	svc, _ := svcFor(t)
	if _, err := svc.Soul(context.Background(), "specialists/ghost"); err == nil {
		t.Fatal("未注册 slug 应 404")
	}
}

func TestExpertSoulEngineKindNoPrompt(t *testing.T) {
	svc, _ := svcFor(t)
	row, err := svc.Soul(context.Background(), "workflow/fault-diagnosis")
	if err != nil {
		t.Fatal(err)
	}
	if row.Prompt != "" {
		t.Fatalf("engine/flow 类无 prompt 资产，应为空串非错误: %.80q", row.Prompt)
	}
	if row.Soul == "" {
		t.Fatal("灵魂段仍应透出")
	}
}
