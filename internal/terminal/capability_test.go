// 终端面能力探测端点的端到端测试（批次四百七十一）。
//
// 缺陷本体：此前前端只有「换票」一条路——终端面缺省硬关时换票 403，用户看到的是
// ①一个**可点的主按钮**「连接」②点完才知失败③状态显示误导性的「连接失败」
//
//	（服务端从未尝试连接，压根没开）④面板主体是一片**空白黑区**。
//
// ⇒ 新增能力探测端点：前端据此**禁用按钮 + 给可行动说明**，而不是让用户撞墙。
//
// ⚠️ 判据要点：
//
//	① 探测端点在**终端关闭时也要 200**（不是 403）——它是「查询状态」不是「用功能」；
//	   403 会让前端拿不到 enabled/reason ⇒ 又回到「只能靠撞墙」。
//	② 返回体必须含 enabled/authorized/usable/reason 四个字段（前端据此渲染）。
//	③ reason 在不可用时**非空**（前端要显示原因），可用时为空。
//
// @vitest-environment jsdom
package terminal

import (
	"encoding/json"
	nethttp "net/http"
	"testing"
	"time"

	"github.com/oekit/logx"
)

// capabilityBody 拉能力探测端点并解出 data 段。
func capabilityBody(t *testing.T, addr string) (int, map[string]any) {
	t.Helper()
	client := &nethttp.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("http://" + addr + CapabilityPath) //nolint:gosec // 测试内固定本地地址
	if err != nil {
		t.Fatalf("请求失败：%v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var env struct {
		Code int            `json:"code"`
		Data map[string]any `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatalf("解码失败：%v", err)
	}
	return resp.StatusCode, env.Data
}

func Test能力探测_终端关闭时返回200且标明不可用与原因(t *testing.T) {
	m := New(Config{}, logx.Nop()) // 缺省关闭
	addr, stop := startTestServer(t, m)
	defer stop()

	status, data := capabilityBody(t, addr)
	// ① 探测是「查询状态」⇒ 关闭时也必须 200（403 会让前端拿不到原因）
	if status != 200 {
		t.Fatalf("探测端点在终端关闭时应返回 200（供前端展示原因），实得 %d", status)
	}
	// ② 字段齐全
	if data["enabled"] != false {
		t.Fatalf("enabled 应为 false，实得 %v", data["enabled"])
	}
	if data["usable"] != false {
		t.Fatalf("usable 应为 false，实得 %v", data["usable"])
	}
	// ③ 原因非空且指明配置项（前端要照此显示可行动指引）
	reason, _ := data["reason"].(string)
	if reason == "" {
		t.Fatal("不可用时 reason 不得为空（前端要显示原因，否则用户无从下手）")
	}
	if !contains(reason, "console.terminal.enabled") {
		t.Fatalf("reason 应指明配置项 console.terminal.enabled，实得 %q", reason)
	}
	// ws_path 随行返回（路径单源在后端，前端不再硬编码）
	if data["ws_path"] != WSPath {
		t.Fatalf("ws_path 应为 %q，实得 %v", WSPath, data["ws_path"])
	}
}

func Test能力探测_终端开启时可用且原因为空(t *testing.T) {
	m := New(Config{Enabled: true}, logx.Nop())
	addr, stop := startTestServer(t, m)
	defer stop()

	status, data := capabilityBody(t, addr)
	if status != 200 {
		t.Fatalf("探测端点应返回 200，实得 %d", status)
	}
	if data["enabled"] != true {
		t.Fatalf("enabled 应为 true，实得 %v", data["enabled"])
	}
	// startTestServer 注入的是 admin 角色 ⇒ authorized 应为 true
	if data["authorized"] != true {
		t.Fatalf("authorized 应为 true（admin 角色），实得 %v", data["authorized"])
	}
	if data["usable"] != true {
		t.Fatalf("usable 应为 true，实得 %v", data["usable"])
	}
	if reason, _ := data["reason"].(string); reason != "" {
		t.Fatalf("可用时 reason 应为空，实得 %q", reason)
	}
}

// contains 极简子串判定（避免为断言引入额外依赖）。
func contains(s, sub string) bool {
	if len(sub) == 0 {
		return true
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
