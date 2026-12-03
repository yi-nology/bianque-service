// event_frames_test.go —— 主 API events 端点 frames=report 帧闸的线缆级契约钉（批C1）。
//
// # 这个门禁拦什么
//
// 报告档帧过滤此前不存在：JSON 回填与 SSE 流两路都全量吐帧，报告档消费方
// （终报渲染/导出面）要自行丢弃 text_delta/tool_call 等过程帧。本批把
// frames=report 落成主 API 参数，白名单判定单源在 internal/engine/events/filter.go
// （AllowReportFrame 四帧），本用例钉住两路接线：
//
//	JSON 回填（format=json）frames=report → 只回四帧白名单
//	SSE 流式（缺省 format）frames=report → 只推四帧白名单（真监听器真流）
//	缺省（无 frames 参数）                → 全量语义不变（老前端/A6 契约面零回归）
//	frames=foo                           → 400 + REQ_INVALID（批B4 定参器惯例）
//
// 变异验证：
//   - JSON 回填两处或 SSE emit 任一接线点漏挂闸 → 对应子测红；
//   - 缺省语义被收紧（无参数也过滤）→ default 全量子测红；
//   - 非法值被静默放行 → 400 子测红。
package bianque

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/errcode"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// framesSeedTypes 造帧类型表：报告档四帧 + 必须拦下的过程帧三类 + 审批卡
// （白名单外但真实存在的对照组）。会话创建可能自带 session_created 落库，
// 断言一律押「白名单外必不在场 + 白名单四帧必在场」，不押精确全集。
var framesSeedTypes = []string{
	"text_delta", "tool_call", "tool_result", "approval_requested",
	"report_delta", "turn_started", "step_finished", "turn_ended",
}

// framesReportAllowed 白名单四帧字面量（与 filter_test.go 独立同表——线缆级互证）。
var framesReportAllowed = []string{"turn_started", "report_delta", "step_finished", "turn_ended"}

// framesBanned 白名单外必须拦下的代表帧（含审批卡对照组）。
var framesBanned = []string{"text_delta", "tool_call", "tool_result", "approval_requested"}

func seedFramesEvents(t *testing.T, db *gorm.DB, sessionID string) {
	t.Helper()
	for _, typ := range framesSeedTypes {
		if err := db.Create(&model.Event{SessionID: sessionID, Type: typ, Level: "info",
			Payload: repo.MustPayload(nil)}).Error; err != nil {
			t.Fatalf("seed %s: %v", typ, err)
		}
	}
}

func TestEventsFramesReportParam(t *testing.T) {
	svc, db, h := queryFixture(t)
	sess := createSess(t, svc, "批C1 frames=report 契约")
	seedFramesEvents(t, db, sess.SessionID)
	get := func(path string) *ut.ResponseRecorder {
		return ut.PerformRequest(h.Engine, http.MethodGet, path, nil)
	}
	frameTypes := func(w *ut.ResponseRecorder) map[string]bool {
		if w.Code != http.StatusOK {
			t.Fatalf("应 200，实得 %d: %s", w.Code, w.Body.String())
		}
		env := decodeEnvelope(t, w.Body.Bytes())
		arr, ok := env["data"].([]any)
		if !ok {
			t.Fatalf("events 回填 data 应为数组: %#v", env["data"])
		}
		seen := map[string]bool{}
		for _, row := range arr {
			m, ok := row.(map[string]any)
			if !ok {
				t.Fatalf("回填行应为对象: %#v", row)
			}
			typ, _ := m["type"].(string)
			seen[typ] = true
		}
		return seen
	}

	// ── 1. frames=report JSON 回填：只回白名单四帧，text_delta/tool_call/tool_result
	//    （及审批卡）必不在场 ──
	t.Run("json_report_filtered", func(t *testing.T) {
		seen := frameTypes(get("/api/v1/sessions/" + sess.SessionID + "/events?format=json&frames=report"))
		for _, want := range framesReportAllowed {
			if !seen[want] {
				t.Fatalf("frames=report 应含白名单帧 %q，实得 %v", want, keysOf(seen))
			}
		}
		for _, banned := range framesBanned {
			if seen[banned] {
				t.Fatalf("frames=report 不应含 %q，实得 %v", banned, keysOf(seen))
			}
		}
	})

	// ── 2. 缺省（无 frames）全量语义不变：八类帧全部在场 ──
	t.Run("json_default_full", func(t *testing.T) {
		seen := frameTypes(get("/api/v1/sessions/" + sess.SessionID + "/events?format=json"))
		for _, want := range framesSeedTypes {
			if !seen[want] {
				t.Fatalf("缺省全量应含 %q（老前端零回归），实得 %v", want, keysOf(seen))
			}
		}
	})

	// ── 3. frames=foo → 400 + REQ_INVALID（JSON 与 SSE 两模式同口径）──
	t.Run("json_frames_bad_400", func(t *testing.T) {
		assertCodedWire(t, get("/api/v1/sessions/"+sess.SessionID+"/events?format=json&frames=foo"),
			http.StatusBadRequest, errcode.ReqInvalid, -1)
	})
	t.Run("sse_frames_bad_400", func(t *testing.T) {
		assertCodedWire(t, get("/api/v1/sessions/"+sess.SessionID+"/events?frames=foo"),
			http.StatusBadRequest, errcode.ReqInvalid, -1)
	})
}

// keysOf 断言信息用（map 键 → 排序列表）。
func keysOf(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TestEventsFramesSSEStream SSE 流式帧闸（真监听器 + 真流读）：frames=report 只推
// 白名单四帧，缺省全量。ut.PerformRequest 是同步回放（SSE handler 不返回会挂死），
// 故本用例起真 TCP 监听，net/http 读帧至白名单收齐即断连（handler ctx.Done 收尾）。
func TestEventsFramesSSEStream(t *testing.T) {
	svc, db, _ := queryFixture(t)
	sess := createSess(t, svc, "批C1 SSE frames=report")
	seedFramesEvents(t, db, sess.SessionID)
	// SSE 路径要求 Hub 装配（nil=503 DependencyUnavailable）：直构测试夹具补挂进程内总线。
	deps.Hub = eventbus.NewHub()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	h := server.New(server.WithListener(ln),
		// 感知客户端断连 ⇒ 客户端 cancel() 后 handler ctx.Done 立即收尾（否则 SSE
		// 循环不退出：ut/hertz 默认不感知对端关闭，泄漏的流 goroutine 会与后续
		// queryFixture 的 deps 复原构成 -race 竞态）。
		server.WithSenseClientDisconnection(true))
	h.GET("/api/v1/sessions/:session_id/events", GetSessionEvents)
	go h.Spin()
	// 同步关停：SSE handler 是服务端 goroutine，客户端断连到 ctx.Done 收尾存在时间差；
	// 原异步 Shutdown 与 queryFixture 的 `deps = old`（cleanup LIFO 紧随其后）构成
	// 读写竞态（-race 实锤：queryFixture cleanup vs GetSessionEvents 的 deps.DB 读）。
	// 这里在关停返回后才让 deps 复原——Shutdown 会等在途 handler 退出（3s 上限）。
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = h.Shutdown(ctx)
	})

	// readFrames 读 SSE 流收集帧类型（data JSON 的 type 字段），收齐 stopAfter 集
	// 或 5s 超时即断连返回。
	readFrames := func(tb *testing.T, path string, stopAfter map[string]bool) map[string]bool {
		tb.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+ln.Addr().String()+path, nil)
		if err != nil {
			tb.Fatalf("new req: %v", err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			tb.Fatalf("SSE 请求失败: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			tb.Fatalf("SSE 应 200，实得 %d", resp.StatusCode)
		}
		seen := map[string]bool{}
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			line := sc.Text()
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			var ev struct {
				Type string `json:"type"`
			}
			if json.Unmarshal([]byte(strings.TrimPrefix(line, "data:")), &ev) != nil || ev.Type == "" {
				continue // 心跳/空 data 帧不计
			}
			seen[ev.Type] = true
			if stopAfter[ev.Type] {
				delete(stopAfter, ev.Type)
				if len(stopAfter) == 0 {
					break
				}
			}
		}
		cancel() // 断连 → handler ctx.Done → 流收尾
		return seen
	}

	t.Run("sse_report_filtered", func(t *testing.T) {
		resetSSE()
		defer resetSSE()
		seen := readFrames(t, "/api/v1/sessions/"+sess.SessionID+"/events?frames=report",
			map[string]bool{"turn_ended": true})
		for _, want := range framesReportAllowed {
			if !seen[want] {
				t.Fatalf("SSE frames=report 应含白名单帧 %q，实得 %v", want, keysOf(seen))
			}
		}
		for _, banned := range framesBanned {
			if seen[banned] {
				t.Fatalf("SSE frames=report 不应含 %q（emit 闸未挂？），实得 %v", banned, keysOf(seen))
			}
		}
	})

	t.Run("sse_default_full", func(t *testing.T) {
		resetSSE()
		defer resetSSE()
		seen := readFrames(t, "/api/v1/sessions/"+sess.SessionID+"/events",
			map[string]bool{"turn_ended": true})
		for _, want := range framesSeedTypes {
			if !seen[want] {
				t.Fatalf("SSE 缺省全量应含 %q（老前端零回归），实得 %v", want, keysOf(seen))
			}
		}
	})
}
