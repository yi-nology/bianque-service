// webhook 补测（pkgcov ratchet：internal/service/webhook 71.1% vs 基线 79.5%）。
//
// 覆盖面=上游收编后留下的**适配层与纯函数**：源/事件存储适配器（管道读面）、
// 过滤器单条目判定、sink 错误信封与拒绝原因翻译、源配置校验的数值/JSON 域。
// 管理面 CRUD 的产品语义已有既有用例（webhook_svc_test.go），本文件不重复。
//
// ⚠️ 断言口径：每条断言用**可区分**的特征串（具体文案 / 具体字段值），
//
//	不用「只要不报错就算过」——那种断言恒真，是假绿。
package webhook

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/gopkg/eventsrc"
)

// TestWebhookFilterHitSingleEntry 单条目判定（未登记 op 恒不命中=deny by default）。
func TestWebhookFilterHitSingleEntry(t *testing.T) {
	eq := WebhookFilter{Path: "level", Op: "eq", Value: "critical"}
	if !FilterHit(eq, "critical", true) {
		t.Error("eq 命中失败")
	}
	if FilterHit(eq, "warning", true) {
		t.Error("值不等不应命中")
	}
	if FilterHit(eq, "critical", false) {
		t.Error("取值缺失时 eq 不应命中")
	}
	exists := WebhookFilter{Path: "level", Op: "exists", Value: "true"}
	if !FilterHit(exists, nil, true) {
		t.Error("exists 应命中")
	}
	if FilterHit(exists, nil, false) {
		t.Error("取值不存在时 exists 不应命中")
	}
	if FilterHit(WebhookFilter{Path: "level", Op: "wat"}, "x", true) {
		t.Error("未登记 op 恒不命中")
	}
}

// TestWebhookSvcConstructAndClose 构造面与关闭面（上游无后台协程 ⇒ Close 是占位）。
func TestWebhookSvcConstructAndClose(t *testing.T) {
	_, db := newWhSvc(t)
	svc := NewWebhookSvc(db, nil)
	if svc == nil {
		t.Fatal("NewWebhookSvc 应返回实例")
	}
	if svc.svc == nil {
		t.Error("五段管道未装配")
	}
	svc.Close()
}

// TestWebhookSinkErrorAndRejectTranslation 错误信封：sink 失败取回原始业务错误；
// 上游拒绝原因 → 本仓错误信封；未登记原因原样返回。
func TestWebhookSinkErrorAndRejectTranslation(t *testing.T) {
	base := errors.New("sink 挂了")
	se := sinkError{base}
	if se.Error() != "sink 挂了" {
		t.Errorf("Error() = %q，期望原文", se.Error())
	}
	if !errors.Is(se.Unwrap(), base) {
		t.Error("Unwrap 应还原底层错误")
	}
	if got := translateIngestErr(se); !errors.Is(got, base) {
		t.Errorf("sink 错误应取回原文，实得 %v", got)
	}
	plain := errors.New("普通错误")
	if got := translateIngestErr(plain); !errors.Is(got, plain) {
		t.Errorf("非拒绝类错误应原样返回，实得 %v", got)
	}
	rej := &eventsrc.RejectError{Reason: eventsrc.ReasonBadPayload, Message: "载荷不合法-坏载荷标记"}
	got := translateIngestErr(rej)
	if got == nil || !strings.Contains(got.Error(), "载荷不合法-坏载荷标记") {
		t.Errorf("坏载荷应译成 400 且保留文案，实得 %v", got)
	}
	unk := &eventsrc.RejectError{Reason: "未登记的原因", Message: "原样返回标记"}
	if got := translateIngestErr(unk); !errors.Is(got, unk) {
		t.Errorf("未登记原因应原样返回，实得 %v", got)
	}
}

// TestWebhookMustParseFiltersFallback 坏 JSON 过滤回落成「永不命中」条目（deny）。
func TestWebhookMustParseFiltersFallback(t *testing.T) {
	if fs := mustParseFilters("   "); fs != nil {
		t.Errorf("空 filters 应为 nil（不过滤），实得 %+v", fs)
	}
	fs := mustParseFilters("{不是数组")
	if len(fs) != 1 {
		t.Fatalf("坏 JSON 应回落成 1 条永不命中条目，实得 %d 条", len(fs))
	}
	if fs[0].Path != "" || fs[0].Op != "exists" || fs[0].Value != "true" {
		t.Errorf("回落条目形态不对: %+v", fs[0])
	}
	hit, reason := matchFilters("{不是数组", map[string]any{"a": 1})
	if hit {
		t.Error("坏 JSON 的过滤应判不命中")
	}
	if reason != "exists" {
		t.Errorf("未命中原因 = %q，期望 exists", reason)
	}
}

// TestWebhookValidateSourceRejectsOutOfDomain 源配置校验的数值/JSON 域。
func TestWebhookValidateSourceRejectsOutOfDomain(t *testing.T) {
	if _, err := validateSource(WebhookSourceInput{Name: "ok-src", Entry: "incident"}); err != nil {
		t.Fatalf("合法源不应报错: %v", err)
	}
	cases := []struct {
		name string
		in   WebhookSourceInput
		want string
	}{
		{"rate 负数", WebhookSourceInput{Name: "ok-src", Entry: "incident", RatePerMin: -1}, "rate_per_min 越界"},
		{"rate 超上限", WebhookSourceInput{Name: "ok-src", Entry: "incident", RatePerMin: eventsrc.MaxRatePerMin + 1}, "rate_per_min 越界"},
		{"filters 非数组", WebhookSourceInput{Name: "ok-src", Entry: "incident", Filters: "{不是数组"}, "filters 必须是 JSON 数组"},
		{"过滤缺 path", WebhookSourceInput{Name: "ok-src", Entry: "incident", Filters: `[{"op":"eq","value":"x"}]`}, "过滤 path 必填"},
		{"template 过长", WebhookSourceInput{Name: "ok-src", Entry: "incident", Template: strings.Repeat("x", webhookInputCap+1)}, "template 过长"},
	}
	for _, c := range cases {
		_, err := validateSource(c.in)
		if err == nil {
			t.Errorf("%s：应被拒", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s：err = %q，期望含 %q", c.name, err.Error(), c.want)
		}
	}
}

// TestWebhookSourceStoreWriteFaceRefused 适配器不提供写面（写面在本包 CRUD）。
func TestWebhookSourceStoreWriteFaceRefused(t *testing.T) {
	_, db := newWhSvc(t)
	st := webhookSourceStore{db: db}
	if err := st.Create(context.Background(), &eventsrc.Source{}); !errors.Is(err, ErrSourceWriteUnsupported) {
		t.Errorf("Create 应拒绝写面，实得 %v", err)
	}
	if err := st.Save(context.Background(), &eventsrc.Source{}); !errors.Is(err, ErrSourceWriteUnsupported) {
		t.Errorf("Save 应拒绝写面，实得 %v", err)
	}
	ok, err := st.Delete(context.Background(), "src-a")
	if ok || !errors.Is(err, ErrSourceWriteUnsupported) {
		t.Errorf("Delete 应拒绝写面，实得 ok=%v err=%v", ok, err)
	}
}

// TestWebhookSourceStoreListReadsRows 管道读面：源列表按行映射成上游形态。
func TestWebhookSourceStoreListReadsRows(t *testing.T) {
	svc, db := newWhSvc(t)
	ctx := context.Background()
	mustSource(t, svc, WebhookSourceInput{Name: "src-a", Entry: "incident", Host: "localhost",
		Filters: `[{"path":"level","op":"eq","value":"critical"}]`})
	st := webhookSourceStore{db: db}
	srcs, err := st.List(ctx)
	if err != nil {
		t.Fatalf("List 失败: %v", err)
	}
	if len(srcs) != 1 {
		t.Fatalf("应读到 1 个源，实得 %d", len(srcs))
	}
	if srcs[0].Name != "src-a" {
		t.Errorf("源名 = %q，期望 src-a", srcs[0].Name)
	}
	if len(srcs[0].Filters) != 1 || srcs[0].Filters[0].Path != "level" {
		t.Errorf("过滤条目未映射: %+v", srcs[0].Filters)
	}
}

// TestWebhookSourceStoreListRejectsBadFilters 行内 filters 非法 ⇒ 读面报错（不放行）。
func TestWebhookSourceStoreListRejectsBadFilters(t *testing.T) {
	_, db := newWhSvc(t)
	ctx := context.Background()
	if err := db.Create(&model.WebhookSource{Name: "src-bad", Entry: "incident", Secret: "s", Filters: "{坏"}).Error; err != nil {
		t.Fatalf("插行失败: %v", err)
	}
	st := webhookSourceStore{db: db}
	_, err := st.List(ctx)
	if err == nil {
		t.Fatal("坏 filters 行应报错")
	}
	if !strings.Contains(err.Error(), "filters 非法") {
		t.Errorf("err = %q，期望含「filters 非法」", err.Error())
	}
}

// TestWebhookEventStoreListAndPrune 留痕读面与清理面。
func TestWebhookEventStoreListAndPrune(t *testing.T) {
	_, db := newWhSvc(t)
	ctx := context.Background()
	now := time.Now()
	if err := db.Create(&model.WebhookEvent{Source: "src-a", Status: "accepted", SessionID: "sess-1",
		Payload: `{"a":1}`, CreatedAt: now}).Error; err != nil {
		t.Fatalf("插事件失败: %v", err)
	}
	es := webhookEventStore{db: db}
	evs, err := es.List(ctx, "src-a", 10)
	if err != nil {
		t.Fatalf("List 失败: %v", err)
	}
	if len(evs) != 1 {
		t.Fatalf("应读到 1 条事件，实得 %d", len(evs))
	}
	if evs[0].DeliveryID != "sess-1" {
		t.Errorf("DeliveryID = %q，期望 sess-1", evs[0].DeliveryID)
	}
	n, err := es.Prune(ctx, "src-a", now.Add(time.Minute))
	if err != nil {
		t.Fatalf("Prune 失败: %v", err)
	}
	if n != 1 {
		t.Errorf("清理行数 = %d，期望 1", n)
	}
}

// TestWebhookSvcPruneEventsDropsExpired 启动清扫只清保留窗口（7 天）外的事件。
func TestWebhookSvcPruneEventsDropsExpired(t *testing.T) {
	svc, db := newWhSvc(t)
	ctx := context.Background()
	old := time.Now().Add(-8 * 24 * time.Hour)
	if err := db.Create(&model.WebhookEvent{Source: "src-a", Status: "accepted", SessionID: "sess-old",
		CreatedAt: old}).Error; err != nil {
		t.Fatalf("插过期事件失败: %v", err)
	}
	if err := db.Create(&model.WebhookEvent{Source: "src-a", Status: "accepted", SessionID: "sess-fresh",
		CreatedAt: time.Now()}).Error; err != nil {
		t.Fatalf("插新事件失败: %v", err)
	}
	n, err := svc.PruneEvents(ctx)
	if err != nil {
		t.Fatalf("PruneEvents 失败: %v", err)
	}
	if n != 1 {
		t.Errorf("清理行数 = %d，期望 1（只清窗口外）", n)
	}
	var left int64
	if err := db.Model(&model.WebhookEvent{}).Count(&left).Error; err != nil {
		t.Fatalf("计数失败: %v", err)
	}
	if left != 1 {
		t.Errorf("剩余事件 = %d，期望 1（窗口内的那条应保留）", left)
	}
}
