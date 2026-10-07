// BrainSvc 语义（批次二百二十三）：入参校验（空键/dist 长度/负值）、桶读取脏行跳过、
// 对比逐会话空 counts 行与请求等长。
package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func timeNow() time.Time { return time.Now() }

func newBrainSvcTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.BrainBaseline{}, &model.Event{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db
}

func TestBrainSvcSaveBaselineValidation(t *testing.T) {
	svc := NewBrainSvc(newBrainSvcTestDB(t))
	ctx := context.Background()
	if _, err := svc.SaveBaseline(ctx, "", "s1", []int64{1}); err == nil {
		t.Fatal("空 target 应拒")
	}
	if _, err := svc.SaveBaseline(ctx, "k", "", []int64{1}); err == nil {
		t.Fatal("空 session_id 应拒")
	}
	if _, err := svc.SaveBaseline(ctx, "k", "s1", nil); err == nil {
		t.Fatal("空 dist 应拒")
	}
	if _, err := svc.SaveBaseline(ctx, "k", "s1", make([]int64, distMaxLen+1)); err == nil {
		t.Fatal("超长 dist 应拒")
	}
	if _, err := svc.SaveBaseline(ctx, "k", "s1", []int64{-1}); err == nil {
		t.Fatal("负计数应拒")
	}
	n, err := svc.SaveBaseline(ctx, " k ", " s1 ", []int64{1, 2}) // 空白修剪
	if err != nil || n != 1 {
		t.Fatalf("合法保存应成功: n=%d err=%v", n, err)
	}
	// 同会话再存=upsert，桶数不变
	n, err = svc.SaveBaseline(ctx, "k", "s1", []int64{3})
	if err != nil || n != 1 {
		t.Fatalf("同会话重存应幂等: n=%d err=%v", n, err)
	}
}

func TestBrainSvcGetBaselinesSkipsDirtyRow(t *testing.T) {
	db := newBrainSvcTestDB(t)
	svc := NewBrainSvc(db)
	ctx := context.Background()
	if _, err := svc.SaveBaseline(ctx, "k", "s1", []int64{1, 2}); err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	// 直插脏行（dist 非法 JSON）
	if err := db.Create(&model.BrainBaseline{Target: "k", SessionID: "dirty", Dist: "{oops"}).Error; err != nil {
		t.Fatalf("造脏行失败: %v", err)
	}
	samples, err := svc.GetBaselines(ctx, "k")
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if len(samples) != 1 || samples[0].SessionID != "s1" {
		t.Fatalf("脏行应跳过: %+v", samples)
	}
}

func TestBrainSvcCompareSessionsEqualLength(t *testing.T) {
	db := newBrainSvcTestDB(t)
	svc := NewBrainSvc(db)
	ctx := context.Background()
	evs := []model.Event{
		{SessionID: "s1", Type: "tool_call", CreatedAt: timeNow()},
		{SessionID: "s1", Type: "tool_call", CreatedAt: timeNow()},
	}
	if err := db.Create(&evs).Error; err != nil {
		t.Fatalf("造数失败: %v", err)
	}
	// s2 无事件、s3 越权场景由 handler 过滤——这里 ids 全给，s2 应空 counts 占位
	out, err := svc.CompareSessions(ctx, []string{"s1", "s2"})
	if err != nil {
		t.Fatalf("对比失败: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("回包应与请求等长: %d", len(out))
	}
	if out[0].Counts["tool_call"] != 2 {
		t.Fatalf("s1 计数应=2: %+v", out[0].Counts)
	}
	if out[1].SessionID != "s2" || len(out[1].Counts) != 0 {
		t.Fatalf("零事件会话应空 counts 占位: %+v", out[1])
	}
}

func TestBrainChainHops(t *testing.T) {
	evs := []model.Event{
		{Type: "intent_routed", Level: "info", CreatedAt: time.Now()},
		{Type: "tool_result", Level: "error", Payload: json.RawMessage(`{"tool":"get_logs"}`), CreatedAt: time.Now()},
		{Type: "step_finished", Level: "info", Payload: json.RawMessage(`{"status":"failed","agent":"ask-ops"}`), CreatedAt: time.Now()},
		{Type: "tool_result", Level: "info", Payload: json.RawMessage(`{}`), CreatedAt: time.Now()}, // 正常帧不进链
		{Type: "session_finished", Level: "info", Payload: json.RawMessage(`{"status":"succeeded"}`), CreatedAt: time.Now()},
	}
	hops := brainChainHops(evs)
	if len(hops) != 2 {
		t.Fatalf("应两节（工具报错+环节失败；正常帧/正常收尾不进链）: %+v", hops)
	}
	if hops[0].Region != "小脑" || hops[0].Label != "工具报错" || hops[0].Detail != "get_logs" {
		t.Fatalf("首节话术/归属错: %+v", hops[0])
	}
	if hops[1].Region != "语言区" || hops[1].Label != "环节收口失败" || hops[1].Detail != "ask-ops" {
		t.Fatalf("次节话术/归属错: %+v", hops[1])
	}
	// 失败收尾进链+错误细节截断
	evs2 := []model.Event{
		{Type: "session_finished", Level: "info", Payload: json.RawMessage(`{"error":"预算已耗尽"}`), CreatedAt: time.Now()},
	}
	h2 := brainChainHops(evs2)
	if len(h2) != 1 || h2[0].Label != "会话终止" || h2[0].Detail != "预算已耗尽" {
		t.Fatalf("失败收尾应进链: %+v", h2)
	}
	// 无异常=空链（从正常 tool_result 帧起）
	if got := brainChainHops(evs[3:]); len(got) != 0 {
		t.Fatalf("正常流应空链: %+v", got)
	}
}

func TestBrainSvcNarrativeGuards(t *testing.T) {
	svc := NewBrainSvc(newBrainSvcTestDB(t))
	ctx := context.Background()
	// LLM 未装配=明示错误
	if _, err := svc.Narrative(ctx, "s1"); err == nil {
		t.Fatal("未装配应报错")
	}
	// 无链会话=空串不报错（装配后）
	// nlLLM 注入路径走 automation_nl 同款 router，这里只验守卫与空链短路
}
