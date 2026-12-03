// common_errcode_test.go — 批A2 错误信封桥（codedErrorResp / failCoded）与 ResponseMiddleware 兼容单测。
package bianque

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/oekit/logx"
	mw "github.com/oekit/middleware"
	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/tracing/traceid"

	"git.enjoye.top/enjoydream/bianque/internal/errcode"
)

func decodeEnvelope(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("unmarshal envelope failed: %v, raw=%s", err, string(body))
	}
	return m
}

func TestCodedErrorRespEnvelope(t *testing.T) {
	c := &app.RequestContext{}
	c.Set(traceid.Key, "tr-abc123")
	payload := map[string]any{"can_delegate": true, "candidates": []string{"admin1"}}

	codedErrorResp(c, 403, errcode.ApprovalForbidden, "审批分离已开启", payload)

	if !c.IsAborted() {
		t.Fatal("codedErrorResp must call c.Abort()")
	}
	if got := c.Response.StatusCode(); got != 403 {
		t.Fatalf("HTTP status = %d, want 403", got)
	}
	env := decodeEnvelope(t, c.Response.Body())
	if got := env["code"]; got != float64(403) {
		t.Errorf("code = %v, want 403", got)
	}
	if got := env["error_code"]; got != string(errcode.ApprovalForbidden) {
		t.Errorf("error_code = %v, want %s", got, errcode.ApprovalForbidden)
	}
	if got := env["message"]; got != "审批分离已开启" {
		t.Errorf("message = %v, want 审批分离已开启", got)
	}
	if got := env["trace_id"]; got != "tr-abc123" {
		t.Errorf("trace_id = %v, want tr-abc123", got)
	}
	dataMap, ok := env["data"].(map[string]any)
	if !ok || dataMap["can_delegate"] != true {
		t.Errorf("data = %#v, want can_delegate=true", env["data"])
	}
}

func TestCodedErrorRespInvalidStatusFallback(t *testing.T) {
	c := &app.RequestContext{}
	codedErrorResp(c, 0, errcode.InternalError, "fallback", nil)
	if got := c.Response.StatusCode(); got != 500 {
		t.Fatalf("HTTP status = %d, want 500", got)
	}
	env := decodeEnvelope(t, c.Response.Body())
	if got := env["code"]; got != float64(500) {
		t.Errorf("code = %v, want 500", got)
	}
	if _, exists := env["data"]; !exists || env["data"] != nil {
		t.Errorf("data = %#v (exists=%v), want explicit null", env["data"], exists)
	}
}

func TestFailCodedDispatch(t *testing.T) {
	t.Run("nil error is no-op", func(t *testing.T) {
		c := &app.RequestContext{}
		failCoded(context.Background(), c, nil)
		if c.IsAborted() || len(c.Response.Body()) != 0 {
			t.Fatalf("nil error should be no-op, aborted=%v body=%q", c.IsAborted(), string(c.Response.Body()))
		}
	})

	cases := []struct {
		name         string
		err          error
		wantStatus   int
		wantBodyCode int // 0 表示与 wantStatus 相同
		wantCode     errcode.Code
		wantMsg      string
		wantData     bool
	}{
		{
			name:       "CodedError direct with data",
			err:        errcode.New(errcode.ApprovalForbidden, 403, "需委派").WithData(map[string]any{"can_delegate": true}),
			wantStatus: 403,
			wantCode:   errcode.ApprovalForbidden,
			wantMsg:    "需委派",
			wantData:   true,
		},
		{
			name:       "CodedError wrapped with cause",
			err:        fmt.Errorf("outer: %w", &errcode.CodedError{Code: errcode.SessionNotFound, HTTPCode: 404, Message: "会话不存在", Cause: errors.New("db row missing")}),
			wantStatus: 404,
			wantCode:   errcode.SessionNotFound,
			wantMsg:    "会话不存在",
		},
		{
			name:       "BizError 400 bridged",
			err:        ekiterrors.NewBadRequestError("非法参数"),
			wantStatus: 400,
			wantCode:   errcode.ReqInvalid,
			wantMsg:    "非法参数",
		},
		{
			name:       "BizError 404 bridged",
			err:        ekiterrors.NewNotFoundError("资源不存在"),
			wantStatus: 404,
			wantCode:   errcode.NotFound,
			wantMsg:    "资源不存在",
		},
		{
			name:       "BizError 409 with cause bridged without leaking cause",
			err:        ekiterrors.WrapBizErrorWithStatus(409, 409, "状态冲突", errors.New("secret-sql-detail")),
			wantStatus: 409,
			wantCode:   errcode.Conflict,
			wantMsg:    "状态冲突",
		},
		{
			name:         "BizError separated BizCode 4090 preserved in envelope code (HTTP 409)",
			err:          ekiterrors.NewBizErrorWithStatus(4090, 409, "会话已终态"),
			wantStatus:   409,
			wantBodyCode: 4090,
			wantCode:     errcode.Conflict,
			wantMsg:      "会话已终态",
		},
		{
			name:         "BizError zero BizCode falls back to HTTPCode",
			err:          ekiterrors.NewBizErrorWithStatus(0, 503, "依赖未装配"),
			wantStatus:   503,
			wantBodyCode: 503,
			wantCode:     errcode.DependencyUnavailable,
			wantMsg:      "依赖未装配",
		},
		{
			name:       "BizError 503 bridged",
			err:        ekiterrors.NewBizErrorWithStatus(503, 503, "服务未就绪"),
			wantStatus: 503,
			wantCode:   errcode.DependencyUnavailable,
			wantMsg:    "服务未就绪",
		},
		{
			name:       "Plain error falls back to 500 INTERNAL_ERROR without leaking detail",
			err:        errors.New("raw db connection refused"),
			wantStatus: 500,
			wantCode:   errcode.InternalError,
			wantMsg:    "internal server error",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &app.RequestContext{}
			c.Set(traceid.Key, "tr-fail-1")
			failCoded(context.Background(), c, tc.err)

			if !c.IsAborted() {
				t.Fatal("expected c.Abort()")
			}
			if got := c.Response.StatusCode(); got != tc.wantStatus {
				t.Fatalf("HTTP status = %d, want %d", got, tc.wantStatus)
			}
			wantBodyCode := tc.wantBodyCode
			if wantBodyCode == 0 {
				wantBodyCode = tc.wantStatus
			}
			env := decodeEnvelope(t, c.Response.Body())
			if got := env["code"]; got != float64(wantBodyCode) {
				t.Errorf("code = %v, want %d", got, wantBodyCode)
			}
			if got := env["error_code"]; got != string(tc.wantCode) {
				t.Errorf("error_code = %v, want %s", got, tc.wantCode)
			}
			if got := env["message"]; got != tc.wantMsg {
				t.Errorf("message = %v, want %q", got, tc.wantMsg)
			}
			if got := env["trace_id"]; got != "tr-fail-1" {
				t.Errorf("trace_id = %v, want tr-fail-1", got)
			}
			if tc.wantData && env["data"] == nil {
				t.Errorf("expected non-nil data")
			}
			if !tc.wantData && env["data"] != nil {
				t.Errorf("expected nil data, got %#v", env["data"])
			}
		})
	}
}

func TestCodedErrorRespNoDoubleWrapByResponseMiddleware(t *testing.T) {
	// 验证 codedErrorResp 与 200 codedResponse（如 CANCEL_ACCEPTED）经 ResponseMiddleware 后均不发生二次包壳。
	rmw := mw.ResponseMiddleware()

	t.Run("error status skipped", func(t *testing.T) {
		c := &app.RequestContext{}
		c.Set(traceid.Key, "tr-mw-1")
		c.SetHandlers([]app.HandlerFunc{
			rmw,
			func(ctx context.Context, rc *app.RequestContext) {
				codedErrorResp(rc, 429, errcode.StreamQuotaExceeded, "连接数超限", nil)
			},
		})
		c.Next(context.Background())

		env := decodeEnvelope(t, c.Response.Body())
		if env["code"] != float64(429) || env["error_code"] != string(errcode.StreamQuotaExceeded) {
			t.Fatalf("unexpected envelope: %#v", env)
		}
		if nested, ok := env["data"].(map[string]any); ok {
			if _, hasCode := nested["code"]; hasCode {
				t.Fatalf("double wrapped response detected: %#v", env)
			}
		}
	})

	t.Run("200 codedResponse skipped by top-level code field", func(t *testing.T) {
		c := &app.RequestContext{}
		c.Set(traceid.Key, "tr-mw-2")
		c.SetHandlers([]app.HandlerFunc{
			rmw,
			func(ctx context.Context, rc *app.RequestContext) {
				rc.JSON(200, codedResponse{
					Code:      0,
					ErrorCode: errcode.CancelAccepted,
					Data:      map[string]any{"accepted": true},
					Message:   "accepted",
					TraceID:   "tr-mw-2",
				})
			},
		})
		c.Next(context.Background())

		env := decodeEnvelope(t, c.Response.Body())
		if env["code"] != float64(0) || env["error_code"] != string(errcode.CancelAccepted) {
			t.Fatalf("unexpected envelope: %#v", env)
		}
		dataMap, ok := env["data"].(map[string]any)
		if !ok || dataMap["accepted"] != true {
			t.Fatalf("expected un-rewrapped data={accepted:true}, got %#v", env["data"])
		}
		if _, hasNestedCode := dataMap["code"]; hasNestedCode {
			t.Fatalf("double wrapped response detected: %#v", env)
		}
	})
}

func TestFailCodedLogsInternalAndCause(t *testing.T) {
	var buf bytes.Buffer
	oldLog := deps.Log
	deps.Log = logx.NewSlogLogger("test-bianque", logx.WithHandler(slog.NewJSONHandler(&buf, nil)))
	defer func() { deps.Log = oldLog }()

	// 500 兜底路径必须落日志且不把内部原因回显给客户端
	c := &app.RequestContext{}
	failCoded(context.Background(), c, errors.New("secret-internal-failure"))
	if !strings.Contains(buf.String(), "secret-internal-failure") {
		t.Fatalf("expected 500 fallback to log raw error, got log=%q", buf.String())
	}
	if strings.Contains(string(c.Response.Body()), "secret-internal-failure") {
		t.Fatalf("500 response must not leak raw error: %s", string(c.Response.Body()))
	}

	// BizError 带 Cause 路径必须落日志且不回显 Cause
	buf.Reset()
	c2 := &app.RequestContext{}
	failCoded(context.Background(), c2, ekiterrors.WrapBizErrorWithStatus(503, 503, "上游不可用", errors.New("secret-upstream-dial")))
	if !strings.Contains(buf.String(), "secret-upstream-dial") {
		t.Fatalf("expected BizError cause to be logged, got log=%q", buf.String())
	}
	if strings.Contains(string(c2.Response.Body()), "secret-upstream-dial") {
		t.Fatalf("BizError response must not leak cause: %s", string(c2.Response.Body()))
	}

	// CodedError 带 Cause 路径必须落日志且不回显 Cause
	buf.Reset()
	c3 := &app.RequestContext{}
	failCoded(context.Background(), c3, &errcode.CodedError{
		Code:     errcode.SessionNotFound,
		HTTPCode: 404,
		Message:  "会话不存在",
		Cause:    errors.New("secret-coded-cause"),
	})
	if !strings.Contains(buf.String(), "secret-coded-cause") {
		t.Fatalf("expected CodedError cause to be logged, got log=%q", buf.String())
	}
	if strings.Contains(string(c3.Response.Body()), "secret-coded-cause") {
		t.Fatalf("CodedError response must not leak cause: %s", string(c3.Response.Body()))
	}
}
