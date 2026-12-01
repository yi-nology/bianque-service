package verify

import (
	"context"
	"encoding/json"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fakeAskTool 假 ask-ops run_approved_command：记录逐次调用入参，返回预置文本。
type fakeAskTool struct {
	calls    []map[string]any
	resps    []string // 逐次弹出；耗尽回最后一条
	lastResp string
}

func (f *fakeAskTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "run_approved_command"}, nil
}

func (f *fakeAskTool) InvokableRun(_ context.Context, args string, _ ...tool.Option) (string, error) {
	var m map[string]any
	_ = json.Unmarshal([]byte(args), &m)
	f.calls = append(f.calls, m)
	if len(f.resps) > 0 {
		f.lastResp = f.resps[0]
		f.resps = f.resps[1:]
	}
	return f.lastResp, nil
}

func okPayload(out string, exit int) string {
	b, _ := json.Marshal(map[string]any{
		"command": "x", "approval_id": "a1", "output": out,
		"exit_code": exit, "truncated": false,
	})
	return string(b)
}
func TestApprovedExecAdapterHappyPath(t *testing.T) {
	ask := &fakeAskTool{resps: []string{
		okPayload("restarted\n", 0), okPayload("active (exit 0)\n", 0),
	}}
	adapter := &approvedExecTool{ask: ask, approvalID: "appr-1", host: "web-1",
		tokens: []string{"tok-1", "tok-2"}, timeoutSec: 120}
	for i, cmd := range []string{"systemctl restart nginx", "systemctl is-active nginx"} {
		args, _ := json.Marshal(map[string]string{"host": "web-1", "command": cmd})
		out, err := adapter.InvokableRun(context.Background(), string(args))
		if err != nil {
			t.Fatalf("第 %d 步: %v", i+1, err)
		}
		var r struct {
			Success bool `json:"success"`
			Data    struct {
				Stdout   string `json:"stdout"`
				ExitCode int    `json:"exit_code"`
			} `json:"data"`
		}
		if json.Unmarshal([]byte(out), &r) != nil || !r.Success || r.Data.ExitCode != 0 {
			t.Fatalf("第 %d 步译回形态不符: %s", i+1, out)
		}
	}
	if len(ask.calls) != 2 {
		t.Fatalf("应两次调用 ask 工具, got %d", len(ask.calls))
	}
	for i, wantTok := range []string{"tok-1", "tok-2"} {
		if ask.calls[i]["token"] != wantTok || ask.calls[i]["approval_id"] != "appr-1" {
			t.Fatalf("第 %d 次调用凭据/审批号不符: %+v", i+1, ask.calls[i])
		}
		if _, ok := ask.calls[i]["timeout_seconds"].(float64); !ok {
			t.Fatalf("第 %d 次调用应带 timeout_seconds: %+v", i+1, ask.calls[i])
		}
	}
}

func TestApprovedExecAdapterRejections(t *testing.T) {
	cases := []struct {
		name    string
		resp    string
		wantErr bool
		code    string
	}{
		{"凭据拒绝（带码）", `{"error": "invalid execution token signature", "error_code": "INVALID_TOKEN"}`, true, "INVALID_TOKEN"},
		{"灾难恒拒（带码）", `{"error": "catastrophic pattern rejected", "error_code": "BLACKLISTED"}`, true, "BLACKLISTED"},
		{"超时（带码）", `{"error": "执行超时", "error_code": "EXECUTION_TIMEOUT"}`, true, "EXECUTION_TIMEOUT"},
		{"旧版包无 error_code → 回落 INVALID_TOKEN（反例钉点）",
			`{"error": "catastrophic pattern rejected"}`, true, "INVALID_TOKEN"},
		{"非零退出码", okPayload("failed", 3), true, ""},
		{"不可解析", "plain text garbage", true, "NOT_SUPPORTED"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			adapter := &approvedExecTool{ask: &fakeAskTool{lastResp: tc.resp},
				approvalID: "a", host: "h", tokens: []string{"t"}, timeoutSec: 30}
			args, _ := json.Marshal(map[string]string{"host": "h", "command": "cmd"})
			out, err := adapter.InvokableRun(context.Background(), string(args))
			if err != nil {
				t.Fatalf("协议层错误应译回业务失败形态: %v", err)
			}
			var r struct {
				Success bool `json:"success"`
				Error   *struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if json.Unmarshal([]byte(out), &r) != nil || r.Success {
				t.Fatalf("应译失败形态: %s", out)
			}
			if tc.code != "" && (r.Error == nil || r.Error.Code != tc.code) {
				t.Fatalf("错误码不符 want %s: %s", tc.code, out)
			}
		})
	}
}

func TestApprovedExecAdapterTokenExhaustion(t *testing.T) {
	adapter := &approvedExecTool{ask: &fakeAskTool{lastResp: okPayload("x", 0)},
		approvalID: "a", host: "h", tokens: []string{"t1"}, timeoutSec: 30}
	args, _ := json.Marshal(map[string]string{"host": "h", "command": "one"})
	if out, _ := adapter.InvokableRun(context.Background(), string(args)); !strings.Contains(out, "success") {
		t.Fatalf("首步应正常: %s", out)
	}
	out2, _ := adapter.InvokableRun(context.Background(), string(args))
	if !strings.Contains(out2, "INVALID_TOKEN") || !strings.Contains(out2, "凭据已耗尽") {
		t.Fatalf("第二步应凭据耗尽拒: %s", out2)
	}
}

func TestApprovedTimeoutSecondsClamp(t *testing.T) {
	cases := []struct {
		in   time.Duration
		want int
	}{{0, 120}, {3 * time.Second, 5}, {30 * time.Second, 30}, {900 * time.Second, 600}}
	for _, tc := range cases {
		if got := approvedTimeoutSeconds(tc.in); got != tc.want {
			t.Errorf("approvedTimeoutSeconds(%s)=%d want %d", tc.in, got, tc.want)
		}
	}
}

func TestExecutorShortName(t *testing.T) {
	if got := contract.ExecutorShortName("ask-ops/run_approved_command"); got != "run_approved_command" {
		t.Fatalf("短名不符: %s", got)
	}
	if got := contract.ExecutorShortName("shell_execute"); got != "shell_execute" {
		t.Fatalf("裸名应原样: %s", got)
	}
}

type fakeMCPTool struct {
	calls []string
}

func (f *fakeMCPTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: "insights_pcap_start"}, nil
}

func (f *fakeMCPTool) InvokableRun(_ context.Context, args string, _ ...tool.Option) (string, error) {
	f.calls = append(f.calls, args)
	return `{"status":"waiting","taskId":"p1"}`, nil
}

func TestApprovedMCPToolApproveWhatYouExecute(t *testing.T) {
	step := `mcp:kylin-insight/insights_pcap_start {"planId":"p1","userConfirmed":true}`
	inner := &fakeMCPTool{}
	toolExec := &approvedMCPTool{
		inner: inner, approvalID: "a1", server: "kylin-insight", tool: "insights_pcap_start", step: step,
	}
	ctx := context.Background()
	mismatch, _ := json.Marshal(map[string]string{"command": `mcp:kylin-insight/insights_pcap_start {"planId":"tampered"}`})
	out, err := toolExec.InvokableRun(ctx, string(mismatch))
	if err != nil || !strings.Contains(out, "PLAN_MISMATCH") {
		t.Fatalf("篡改动作应被拒: out=%s err=%v", out, err)
	}
	if len(inner.calls) != 0 {
		t.Fatal("篡改动作不得调用 MCP 工具")
	}
	approved, _ := json.Marshal(map[string]string{"command": step})
	out, err = toolExec.InvokableRun(ctx, string(approved))
	if err != nil || !strings.Contains(out, `"success":true`) {
		t.Fatalf("合法动作应成功: out=%s err=%v", out, err)
	}
	if len(inner.calls) != 1 || inner.calls[0] != `{"planId":"p1","userConfirmed":true}` {
		t.Fatalf("MCP 入参=%v", inner.calls)
	}
}

func TestParseMCPAction(t *testing.T) {
	server, name, payload, err := parseMCPAction(`mcp:kylin-insight/insights_pcap_status {"taskId":"p1"}`)
	if err != nil || server != "kylin-insight" || name != "insights_pcap_status" || payload != `{"taskId":"p1"}` {
		t.Fatalf("parse=%s/%s/%s err=%v", server, name, payload, err)
	}
	for _, bad := range []string{"", "cmd x", "mcp:only-server", "mcp:s/t not-json"} {
		if _, _, _, err := parseMCPAction(bad); err == nil {
			t.Fatalf("非法动作应拒: %q", bad)
		}
	}
}

// TestApprovedStepsFromRow 部分放行判据单源（批736）：行带子集→set；行空串/缺失/
// 库 nil→nil（全量放行 fail-open，与 plan.approvedStepFilter 同口径）。
func TestApprovedStepsFromRow(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE bq_approval (approval_id TEXT PRIMARY KEY, approved_steps TEXT)`).Error; err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if got := approvedStepsFromRow(ctx, nil, "a1"); got != nil {
		t.Fatalf("nil db 应全量放行: %v", got)
	}
	db.Exec(`INSERT INTO bq_approval VALUES ('a1', '')`)
	if got := approvedStepsFromRow(ctx, db, "a1"); got != nil {
		t.Fatalf("空串应全量放行: %v", got)
	}
	db.Exec(`INSERT INTO bq_approval VALUES ('a2', '[1,3]')`)
	got := approvedStepsFromRow(ctx, db, "a2")
	if !got[1] || !got[3] || got[2] {
		t.Fatalf("子集应 {1,3}: %v", got)
	}
	if approvedStepsFromRow(ctx, db, "missing") != nil {
		t.Fatal("行缺失应全量放行")
	}
}

// TestApprovedExecToolSkipSlot 部分放行的 SKIPPED 形态（批736）：空凭据位 ⇒
// 成功形态携带 [skipped] 前缀（执行器循环跳过继续，不调 ask 工具不落目标机）。
func TestApprovedExecToolSkipSlot(t *testing.T) {
	// 全 skip 位（skip 分支不触 ask 工具=可零依赖直测；放行步正常形态已由 askops
	// 受审通道生产实测背书）。
	at := &approvedExecTool{tokens: []string{"", ""}, approvalID: "a1", host: "h1"}
	out1, err := at.InvokableRun(context.Background(), `{"host":"h1","command":"step-one"}`)
	if err != nil || !strings.Contains(out1, "[skipped]") || !strings.Contains(out1, `"success":true`) {
		t.Fatalf("未放行步应 SKIPPED 成功形态: %s err=%v", out1, err)
	}
	out2, err := at.InvokableRun(context.Background(), `{"host":"h1","command":"step-two"}`)
	if err != nil || !strings.Contains(out2, "[skipped]") {
		t.Fatalf("第二空位应同形态: %s err=%v", out2, err)
	}
	if at.next != 2 {
		t.Fatalf("凭据游标应推进到 2: %d", at.next)
	}
	// 耗尽防线在 skip 位之后照常生效。
	out3, _ := at.InvokableRun(context.Background(), `{"host":"h1","command":"step-three"}`)
	if !strings.Contains(out3, "INVALID_TOKEN") {
		t.Fatalf("耗尽应 INVALID_TOKEN 拒绝: %s", out3)
	}
}

// redeemGateStub M1d 派发闸桩：只实现核销（其余经既有 gateStub 兜底或内嵌接口）。
type redeemGateStub struct {
	results               []bool
	contract.ApprovalGate // 内嵌 nil 接口：仅 RedeemExecNonce 被派发闸调用
}

func (g *redeemGateStub) RedeemExecNonce(_ context.Context, _, _, _, _ string) (bool, error) {
	r := g.results[0]
	g.results = g.results[1:]
	return r, nil
}

// TestApprovedExecAdapterReplayRefusal M1d 派发站闸：核销 false = 重放拒，
// 不触达 ask-ops 子进程；nil gate = 旧形态零行为变化。
func TestApprovedExecAdapterReplayRefusal(t *testing.T) {
	ask := &fakeAskTool{resps: []string{okPayload("ran", 0)}}
	adapter := &approvedExecTool{ask: ask, approvalID: "appr-1", host: "web-1",
		tokens: []string{"tok-1"}, timeoutSec: 120,
		gate: &redeemGateStub{results: []bool{false}}}
	args, _ := json.Marshal(map[string]string{"host": "web-1", "command": "cmd"})
	out, err := adapter.InvokableRun(context.Background(), string(args))
	if err != nil {
		t.Fatalf("refusal must be deterministic (no transport error): %v", err)
	}
	if !strings.Contains(out, "INVALID_TOKEN") || !strings.Contains(out, "重放拒绝") {
		t.Fatalf("want INVALID_TOKEN replay refusal, got %s", out)
	}
	if len(ask.calls) != 0 {
		t.Fatalf("subprocess must not be reached, calls=%v", len(ask.calls))
	}

	// nil gate = 旧行为（直接派发，不经核销）
	legacy := &approvedExecTool{ask: &fakeAskTool{resps: []string{okPayload("ran", 0)}},
		approvalID: "appr-1", host: "web-1", tokens: []string{"tok-1"}, timeoutSec: 120}
	out, err = legacy.InvokableRun(context.Background(), string(args))
	if err != nil || !strings.Contains(out, "success") {
		t.Fatalf("nil gate must dispatch directly: %v %s", err, out)
	}
}
