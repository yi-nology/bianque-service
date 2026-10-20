package clarify

// 接入引导卡单测（批次一百八十六）：构式双锚定（凭证词×配置动词，单侧不拦）、名册
// 匹配候选、泛引导垫底 generic、未装配旁路。判定是确定性词面，单测钉行为契约；
// routeInput 接线（覆盖时序/豁免）与前端卡渲染走 e2e/沙盘实弹。

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

func guideSched(roster []contract.CredentialTypeMeta) *Clarifier {
	return New(fakeCore{deps: &contract.Deps{CredentialTypes: func() []contract.CredentialTypeMeta { return roster }}})
}

var guideRoster = []contract.CredentialTypeMeta{
	{Name: "http_api", Title: "通用 HTTP 服务", Category: "generic"},
	{Name: "jira", Title: "Jira 工单源", Category: "itsm"},
}

func TestCredentialGuideHit(t *testing.T) {
	s := guideSched(guideRoster)
	card := s.credentialGuideFace("帮我把生产 GitLab 的凭证配上", "帮我把生产 gitlab 的凭证配上")
	if card == nil {
		t.Fatal("构式应命中出卡")
	}
	// 名册无 gitlab 类型 → 泛引导话术 + generic 垫底按钮（命中类型时才出专属候选）。
	if len(card.Types) != 1 || card.Types[0].Name != "http_api" {
		t.Fatalf("泛引导应垫底 http_api: %+v", card)
	}
	if card.Hint == "" || !strings.Contains(card.Hint, "凭证页") {
		t.Fatalf("泛引导话术缺失: %+v", card)
	}
	if card.Input == "" {
		t.Fatal("原话应随卡预填（深链 ?nl= 用）")
	}
	// 类型名命中（http_api 场景）
	card2 := s.credentialGuideFace("录入一个 http_api 的 token", "录入一个 http_api 的 token")
	if card2 == nil || len(card2.Types) != 1 || card2.Types[0].Name != "http_api" {
		t.Fatalf("类型名应进候选: %+v", card2)
	}
	if !strings.Contains(card2.Hint, "通用 HTTP 服务") {
		t.Fatalf("话术应带候选标题: %q", card2.Hint)
	}
}

func TestCredentialGuideSingleSideNoHit(t *testing.T) {
	s := guideSched(guideRoster)
	// 只有凭证词（咨询语义）不拦
	if card := s.credentialGuideFace("这个 token 是干嘛用的", "这个 token 是干嘛用的"); card != nil {
		t.Fatalf("单侧凭证词不应拦: %+v", card)
	}
	// 只有配置动词（域对象配置）不拦
	if card := s.credentialGuideFace("帮我配置一下 nginx 反代", "帮我配置一下 nginx 反代"); card != nil {
		t.Fatalf("无凭证词不应拦: %+v", card)
	}
	// 双侧命中（提问形态也算配置诉求）
	if card := s.credentialGuideFace("gitlab 的 token 在哪配置", "gitlab 的 token 在哪配置"); card == nil {
		t.Fatal("在哪配置构式应命中")
	}
}

func TestCredentialGuideGenericFallback(t *testing.T) {
	roster := []contract.CredentialTypeMeta{
		{Name: "ssh", Title: "SSH 主机", Category: "hosts"},
		{Name: "http_api", Title: "通用 HTTP 服务", Category: "generic"},
	}
	s := guideSched(roster)
	card := s.credentialGuideFace("配一下外部系统的凭据", "配一下外部系统的凭据")
	if card == nil || len(card.Types) != 1 || card.Types[0].Name != "http_api" {
		t.Fatalf("泛引导应垫底 generic 类型: %+v", card)
	}
}

func TestCredentialGuideBypass(t *testing.T) {
	// 未装配（nil provider）= 引导层旁路
	if card := New(fakeCore{deps: &contract.Deps{}}).credentialGuideFace("配置 gitlab 凭证", "配置 gitlab 凭证"); card != nil {
		t.Fatalf("nil 名册应旁路: %+v", card)
	}
	// 全 idempotent：标题大写归一匹配
	s := guideSched([]contract.CredentialTypeMeta{{Name: "jira", Title: "Jira 工单源"}})
	if card := s.credentialGuideFace("把 Jira 工单源 的密钥设置一下", "把 jira 工单源 的密钥设置一下"); card == nil || len(card.Types) != 1 {
		t.Fatalf("标题匹配应命中: %+v", card)
	}
}
