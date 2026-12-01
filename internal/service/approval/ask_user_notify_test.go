package approval

// 批次二百五十六 ask_user IM 推送（text_render 消费）单测：提问卡提交即推
// （问题+编号选项+会话深链）、决策/超窗结局推收口卡；审批卡形态不回归
// （ask_user 分族只换文案形态，管道同一入口）。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

type captured struct {
	mu   sync.Mutex
	text string
}

func (c *captured) serve(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		// raw 通道契约（NotifyPayloadBuilders["raw"]）：markdown 为字符串键。
		text, _ := body["markdown"].(string)
		c.mu.Lock()
		if c.text == "" {
			c.text = text
		}
		c.mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"errcode":0}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (c *captured) got(t *testing.T, want bool) string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		g := c.text
		c.mu.Unlock()
		if g != "" == want {
			return g
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("推送文本等待失败 want=%v", want)
	return ""
}

func TestAskUserPushLifecycle(t *testing.T) {
	db := openAskDB(t)
	cap1 := &captured{}
	srv := cap1.serve(t)
	n := common.NewNotifier(srv.URL, "raw", "http://console.example")
	n.SkipOutboundGuard = true
	svc := NewApprovalSvc(db, eventbus.New(), time.Minute, "secret").WithNotifier(n)
	sess := &model.Session{SessionID: "ask-push", CaseID: "c-push", Status: "running"}
	if err := db.Create(sess).Error; err != nil {
		t.Fatal(err)
	}

	aid, err := svc.AskUserSubmit(t.Context(), sess, 0, "目标是 A 还是 B？", []string{"A 机", "B 机"}, "缺省按 A")
	if err != nil {
		t.Fatal(err)
	}
	md := cap1.got(t, true)
	for _, want := range []string{"扁鹊向你提问", "目标是 A 还是 B？", "A 机", "B 机", "console#session=ask-push"} {
		if !containsStr(md, want) {
			t.Fatalf("提问推送应含 %q，实得:\n%s", want, md)
		}
	}

	// 回答后收口推送。
	cap2 := &captured{}
	srv2 := cap2.serve(t)
	svc.notifier = common.NewNotifier(srv2.URL, "raw", "http://console.example")
	svc.notifier.SkipOutboundGuard = true
	if okDec, err := svc.Decide(t.Context(), aid, model.ApprovalApproved, "zhangyi", "B 机", "", nil); err != nil || !okDec {
		t.Fatalf("回答决策失败: %v", err)
	}
	md2 := cap2.got(t, true)
	if !containsStr(md2, "扁鹊提问已收口") || !containsStr(md2, "已回答") || !containsStr(md2, "zhangyi") {
		t.Fatalf("收口推送形态不符:\n%s", md2)
	}
}

func containsStr(h, needle string) bool {
	return len(h) >= len(needle) && (h == needle || indexOf(h, needle) >= 0)
}

func indexOf(h, n string) int {
	for i := 0; i+len(n) <= len(h); i++ {
		if h[i:i+len(n)] == n {
			return i
		}
	}
	return -1
}
