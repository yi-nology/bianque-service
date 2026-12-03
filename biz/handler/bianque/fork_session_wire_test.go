package bianque

// 会话分叉端点的**绑定契约**（批次五百五十六 A 审查实弹）：
//
// 前端 forkSession(sessionId, input) 的 body 形态与「路径带 id」是同一族问题：
// 路径是 /api/v1/sessions/:session_id/fork，而 ForkSessionReq.SessionID 同时带
// `path:"session_id,required"` 与 `json:"session_id,required"`。
// ⇒ 必须证明 hertz 能用 path tag 把 :session_id 填进 req.SessionID，
// 否则 req.SessionID 为空 ⇒ sessGuard 失败 ⇒ 分叉入口点了没反应。
//
// 附带钉住「body 带不带 session_id 都成立」：前端 body 带（与 /enabled、/delete
// 同款形态），但路径本身已足够——两者并存时以路径为准（hertz 的 tag 顺序里 path
// 先于 json 命中，且 preBindBody 先落 body 再被 path 覆盖）。

import (
	"testing"

	"github.com/cloudwego/hertz/pkg/app/server/binding"
	"github.com/cloudwego/hertz/pkg/protocol"
	"github.com/cloudwego/hertz/pkg/route/param"

	session "git.enjoye.top/enjoydream/bianque/biz/model/session"
)

// TestForkSessionBindsSessionIDFromPath 路径参数填 session_id、body 填 input。
func TestForkSessionBindsSessionIDFromPath(t *testing.T) {
	body := []byte("{\"input\":\"接着查\"}")
	req := protocol.NewRequest("POST", "/api/v1/sessions/sess-7/fork", nil)
	req.Header.SetContentTypeBytes([]byte("application/json"))
	// ⚠️ 必须显式给 Content-Length：hertz 的 preBindBody 以 ContentLength()<=0 为
	// 「无 body」直接跳过 ⇒ 漏设它时 body 字段**静默不绑**。
	req.Header.SetContentLength(len(body))
	req.SetBody(body)
	var got session.ForkSessionReq
	if err := binding.BindAndValidate(req, &got, param.Params{{Key: "session_id", Value: "sess-7"}}); err != nil {
		t.Fatalf("绑定应成功: %v", err)
	}
	if got.SessionID != "sess-7" {
		t.Fatalf("路径参数 :session_id 应填进 req.SessionID，实得 %q", got.SessionID)
	}
	if got.Input != "接着查" {
		t.Fatalf("body 的 input 应正常绑定: %+v", got)
	}
}

// TestForkSessionBodyWithSessionIDDoesNotBreak body 额外带 session_id 时仍绑定成功，
// 且路径值与 body 值冲突时以路径为准（前端 body 带 session_id 是常态）。
func TestForkSessionBodyWithSessionIDDoesNotBreak(t *testing.T) {
	body := []byte("{\"session_id\":\"sess-body\",\"input\":\"x\"}")
	req := protocol.NewRequest("POST", "/api/v1/sessions/sess-path/fork", nil)
	req.Header.SetContentTypeBytes([]byte("application/json"))
	req.Header.SetContentLength(len(body))
	req.SetBody(body)
	var got session.ForkSessionReq
	if err := binding.BindAndValidate(req, &got, param.Params{{Key: "session_id", Value: "sess-path"}}); err != nil {
		t.Fatalf("绑定应成功: %v", err)
	}
	if got.SessionID != "sess-path" {
		t.Fatalf("路径值应覆盖 body 值（路径是权威），实得 %q", got.SessionID)
	}
}
