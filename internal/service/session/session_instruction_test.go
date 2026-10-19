package session

// 会话级自定义设定服务面（批次二百三十五「灵魂设定」）：Set 正常落列/TrimSpace/空串清除/
// 超长拒/存在性；Create 入参落列与限长拒。assemble 注入语义归 runner 包单测。

import (
	"context"
	"strings"
	"testing"
)

func TestSetSessionInstruction(t *testing.T) {
	svc := newIsoSvc(t, false, nil)
	ctx := context.Background()
	sess, err := svc.Create(ctx, "incident", "排查磁盘", "h1", "", "", "", "", "alice", vAlice)
	if err != nil {
		t.Fatalf("建会话: %v", err)
	}
	// 设置：TrimSpace 落列
	got, err := svc.SetSessionInstruction(ctx, sess.SessionID, "  答复口吻从简，先给一句话结论。 ")
	if err != nil {
		t.Fatal(err)
	}
	if got.CustomInstruction != "答复口吻从简，先给一句话结论。" {
		t.Fatalf("设定应 TrimSpace 落列: %q", got.CustomInstruction)
	}
	// 清除（空串）
	got, err = svc.SetSessionInstruction(ctx, sess.SessionID, "   ")
	if err != nil {
		t.Fatal(err)
	}
	if got.CustomInstruction != "" {
		t.Fatalf("空串应清除设定: %q", got.CustomInstruction)
	}
	// 超长拒
	long := strings.Repeat("长", MaxCustomInstruction+1)
	if _, err := svc.SetSessionInstruction(ctx, sess.SessionID, long); err == nil {
		t.Fatal("超长设定应拒")
	}
	// 不存在会话
	if _, err := svc.SetSessionInstruction(ctx, "nope", "x"); err == nil {
		t.Fatal("不存在会话应报错")
	}
}

func TestCreateWithCustomInstruction(t *testing.T) {
	svc := newIsoSvc(t, false, nil)
	ctx := context.Background()
	sess, err := svc.Create(ctx, "incident", "排查磁盘", "h1", "", "", "", "  口吻从简。 ", "alice", vAlice)
	if err != nil {
		t.Fatalf("建会话: %v", err)
	}
	if sess.CustomInstruction != "口吻从简。" {
		t.Fatalf("创建入参设定应落列: %q", sess.CustomInstruction)
	}
	// 超长拒（创建入口同口径）
	long := strings.Repeat("长", MaxCustomInstruction+1)
	if _, err := svc.Create(ctx, "incident", "x", "h1", "", "", "", long, "alice", vAlice); err == nil {
		t.Fatal("超长设定创建应拒")
	}
	// 空设定=存量行为零漂移
	plain, err := svc.Create(ctx, "incident", "x", "h1", "", "", "", "", "alice", vAlice)
	if err != nil || plain.CustomInstruction != "" {
		t.Fatalf("空设定应零漂移: %+v err=%v", plain, err)
	}
}
