package service

// registries_test.go 单一事实源注册表/谓词的直接锁（2026-10-04 设计模式收敛轮配套）：
// 这些表是各自域的唯一词表/执行源，此处逐项锁定契约——未来改表漏改消费端、或反向
// 漂移，此处先红。

import (
	"encoding/json"
	"git.enjoye.top/enjoydream/bianque/internal/service/approval"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/im"
	"git.enjoye.top/enjoydream/bianque/internal/service/webhook"
	"reflect"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// ── 团队行级过滤（team_svc.go）──

type teamFilterRow struct {
	TeamID string
	Name   string
}

func TestTeamRowsVisible(t *testing.T) {
	rows := []teamFilterRow{
		{TeamID: "", Name: "global"},      // 全局行恒可见
		{TeamID: "ops", Name: "mine"},     // 本队行
		{TeamID: "other", Name: "theirs"}, // 他队行不可见
	}
	got := identity.TeamRowsVisible(rows, map[string]bool{"ops": true}, func(r teamFilterRow) string { return r.TeamID })
	want := []teamFilterRow{{TeamID: "", Name: "global"}, {TeamID: "ops", Name: "mine"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("identity.TeamRowsVisible = %+v, want %+v", got, want)
	}
	// 空 mine（匿名/未挂团）：只见全局行。
	got = identity.TeamRowsVisible(rows, map[string]bool{}, func(r teamFilterRow) string { return r.TeamID })
	if len(got) != 1 || got[0].Name != "global" {
		t.Errorf("空 mine 应只见全局行: %+v", got)
	}
}

// ── 审批过期红线谓词（approval_svc.go；deny by default 单源）──

func TestExpiredFor(t *testing.T) {
	now := time.Now()
	cases := []struct {
		expiresAt time.Time
		decision  string
		want      bool
		note      string
	}{
		{now.Add(-time.Minute), model.ApprovalApproved, true, "过期+批准=拦"},
		{now.Add(time.Minute), model.ApprovalApproved, false, "未过期+批准=放"},
		{now.Add(-time.Minute), model.ApprovalRejected, false, "过期+驳回=放（deny 方向恒允许）"},
		{now.Add(time.Minute), model.ApprovalRejected, false, "未过期+驳回=放"},
	}
	for _, c := range cases {
		a := &model.Approval{ExpiresAt: c.expiresAt}
		if got := approval.ExpiredFor(a, c.decision); got != c.want {
			t.Errorf("expiredFor(%s, %s) = %v（%s）", c.decision, c.expiresAt.Format(time.RFC3339), got, c.note)
		}
	}
}

// ── webhook 过滤算子注册表（webhook_svc.go；has 门槛在算子内表达）──

func TestFilterHitOps(t *testing.T) {
	cases := []struct {
		f    WebhookFilter
		v    any
		has  bool
		want bool
	}{
		{WebhookFilter{Op: "eq", Value: "a"}, "a", true, true},
		{WebhookFilter{Op: "eq", Value: "a"}, "b", true, false},
		{WebhookFilter{Op: "eq", Value: "a"}, "a", false, false}, // 取值缺失不命中
		{WebhookFilter{Op: "ne", Value: "a"}, "b", true, true},
		{WebhookFilter{Op: "ne", Value: "a"}, "a", true, false},
		{WebhookFilter{Op: "ne", Value: "a"}, nil, false, false},
		{WebhookFilter{Op: "contains", Value: "ab"}, "xabc", true, true},
		{WebhookFilter{Op: "contains", Value: "zz"}, "xabc", true, false},
		{WebhookFilter{Op: "exists", Value: "true"}, nil, true, true},
		{WebhookFilter{Op: "exists", Value: "true"}, nil, false, false},
		{WebhookFilter{Op: "exists", Value: ""}, nil, true, true},       // 空 Value=期待存在
		{WebhookFilter{Op: "exists", Value: "false"}, nil, false, true}, // false=期待缺失
		{WebhookFilter{Op: "regex", Value: "^a+$"}, "aaa", true, true},
		{WebhookFilter{Op: "regex", Value: "^a+$"}, "aab", true, false},
		{WebhookFilter{Op: "regex", Value: "(["}, "aaa", true, false}, // 非法正则恒 false
		{WebhookFilter{Op: "nope", Value: "a"}, "a", true, false},     // 未登记算子 deny by default
	}
	for _, c := range cases {
		if got := webhook.FilterHit(c.f, c.v, c.has); got != c.want {
			t.Errorf("filterHit(%+v, %v, %v) = %v, want %v", c.f, c.v, c.has, got, c.want)
		}
	}
	// 校验词表与执行表同源（派生而非手抄）。
	for op := range webhook.WebhookFilterOps {
		if _, ok := webhook.WebhookFilterBuilders[op]; !ok {
			t.Errorf("词表 op %q 在执行注册表缺席", op)
		}
	}
	if len(webhook.WebhookFilterOps) != len(webhook.WebhookFilterBuilders) {
		t.Errorf("词表 %d 项 ≠ 执行表 %d 项", len(webhook.WebhookFilterOps), len(webhook.WebhookFilterBuilders))
	}
}

// ── IM 通道 kind 注册表（im_channel_svc.go）──

func TestChannelKindRegistry(t *testing.T) {
	wantKinds := []string{"dingtalk", "lark", "qq", "wecom", "wecom_aibot"} // 字典序（校验文案派生口径）
	if got := im.SupportedChannelKinds(); !reflect.DeepEqual(got, wantKinds) {
		t.Errorf("supportedChannelKinds = %v, want %v", got, wantKinds)
	}
	wantSecrets := map[string][]string{
		"lark":        {"app_id", "app_secret"},
		"dingtalk":    {"client_id", "client_secret"},
		"wecom":       {"token", "encoding_aes_key", "corp_id", "corp_secret", "agent_id"},
		"qq":          {"app_id", "app_secret"},
		"wecom_aibot": {"bot_id", "bot_secret"},
	}
	for kind, want := range wantSecrets {
		def, ok := im.ChannelKindRegistry[kind]
		if !ok {
			t.Fatalf("kind %q 注册表缺席", kind)
		}
		if !reflect.DeepEqual(def.SecretFields, want) {
			t.Errorf("kind %q secretFields = %v, want %v", kind, def.SecretFields, want)
		}
		if def.Build == nil || def.Probe == nil {
			t.Errorf("kind %q build/probe 未装配", kind)
		}
	}
}

// ── Notifier payload 策略表（notifier.go）──

func TestNotifyPayloadBuilders(t *testing.T) {
	// 三个平台渠道的字节契约单源 = gopkg/bot（上游按线格式钉住）；本仓只验
	// 「键名对得上 + 产物是合法 JSON」——字节级判据归上游用例。
	decode := func(b []byte, err error) map[string]any {
		t.Helper()
		if err != nil {
			t.Fatalf("builder 失败: %v", err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("产物不是合法 JSON: %v (%s)", err, b)
		}
		return m
	}
	wecom := decode(common.NotifyPayloadBuilders["wecom"]("**md**", "tx"))
	if wecom["msgtype"] != "markdown" {
		t.Errorf("wecom payload 契约漂移: %v", wecom)
	}
	feishu := decode(common.NotifyPayloadBuilders["feishu"]("**md**", "tx"))
	if feishu["msg_type"] != "text" {
		t.Errorf("feishu payload 契约漂移: %v", feishu)
	}
	raw := decode(common.NotifyPayloadBuilders["raw"]("**md**", "tx"))
	if raw["markdown"] != "**md**" || raw["text"] != "tx" {
		t.Errorf("raw 透传契约漂移: %v", raw)
	}
	// 全部 builder 的非空产物必须合法（send 的硬前提）；空内容由上游 fail-closed。
	for ch, build := range common.NotifyPayloadBuilders {
		if _, err := build("**md**", "tx"); err != nil {
			t.Errorf("builder %q 失败: %v", ch, err)
		}
	}
}
