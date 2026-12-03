package errcode_test

import (
	"errors"
	"fmt"
	"testing"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/errcode"
)

func TestRequiredCodes(t *testing.T) {
	// 批A1 盘点定稿：12 个必选枚举 + 2 个高频/桥接通用码（NOT_FOUND / UNAUTHORIZED），
	// 值必须稳定、非空且互不重复。
	want := map[errcode.Code]string{
		errcode.SessionNotFound:              "SESSION_NOT_FOUND",
		errcode.ApprovalAlreadyDecided:       "APPROVAL_ALREADY_DECIDED",
		errcode.ApprovalForbidden:            "APPROVAL_FORBIDDEN",
		errcode.StreamQuotaExceeded:          "STREAM_QUOTA_EXCEEDED",
		errcode.RateLimited:                  "RATE_LIMITED",
		errcode.CancelAccepted:               "CANCEL_ACCEPTED",
		errcode.ReqInvalid:                   "REQ_INVALID",
		errcode.PaginationInvalidCombination: "PAGINATION_INVALID_COMBINATION",
		errcode.DependencyUnavailable:        "DEPENDENCY_UNAVAILABLE",
		errcode.Forbidden:                    "FORBIDDEN",
		errcode.Conflict:                     "CONFLICT",
		errcode.InternalError:                "INTERNAL_ERROR",
		errcode.NotFound:                     "NOT_FOUND",
		errcode.Unauthorized:                 "UNAUTHORIZED",
	}
	seen := make(map[string]errcode.Code, len(want))
	for c, literal := range want {
		if string(c) != literal {
			t.Errorf("code %q != expected literal %q", c, literal)
		}
		if prev, dup := seen[literal]; dup {
			t.Errorf("duplicate code literal %q for %v and %v", literal, prev, c)
		}
		seen[literal] = c
	}
}

func TestNewWithDataAndAs(t *testing.T) {
	payload := map[string]any{"can_delegate": true, "candidates": []string{"alice"}}
	ce := errcode.New(errcode.ApprovalForbidden, 403, "审批分离已开启").WithData(payload)
	if ce.Error() != "审批分离已开启" {
		t.Fatalf("Error() = %q, want 审批分离已开启", ce.Error())
	}
	if ce.Unwrap() != nil {
		t.Fatalf("Unwrap() = %v, want nil", ce.Unwrap())
	}
	if ce.Code != errcode.ApprovalForbidden || ce.HTTPCode != 403 {
		t.Fatalf("unexpected fields: %+v", ce)
	}
	if ce.Data == nil {
		t.Fatal("expected Data to be set by WithData")
	}

	wrapped := fmt.Errorf("handler wrap: %w", ce)
	got, ok := errcode.As(wrapped)
	if !ok || got != ce {
		t.Fatalf("As(wrapped) = (%v, %v), want (%v, true)", got, ok, ce)
	}

	// 普通错误不应命中 As
	if got, ok := errcode.As(errors.New("plain")); ok || got != nil {
		t.Fatalf("As(plain) = (%v, %v), want (nil, false)", got, ok)
	}

	// typed-nil 防御：不应判命中，Error/Unwrap 不应 panic
	var nilCE *errcode.CodedError
	var errVal error = nilCE
	if got, ok := errcode.As(errVal); ok || got != nil {
		t.Fatalf("As(typed-nil) = (%v, %v), want (nil, false)", got, ok)
	}
	if nilCE.Error() == "" {
		t.Fatal("nil CodedError.Error() should return non-empty sentinel string")
	}
	if nilCE.Unwrap() != nil {
		t.Fatalf("nil CodedError.Unwrap() = %v, want nil", nilCE.Unwrap())
	}
	if got := nilCE.WithData(map[string]any{"k": "v"}); got != nil {
		t.Fatalf("nil CodedError.WithData() = %v, want nil", got)
	}
}

func TestFromBizErrorMapping(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode errcode.Code
		wantHTTP int
		wantMsg  string
	}{
		{
			name:     "400 BadRequest",
			err:      ekiterrors.NewBadRequestError("参数非法"),
			wantCode: errcode.ReqInvalid,
			wantHTTP: 400,
			wantMsg:  "参数非法",
		},
		{
			name:     "401 Unauthorized",
			err:      ekiterrors.NewUnauthorizedError("未登录"),
			wantCode: errcode.Unauthorized,
			wantHTTP: 401,
			wantMsg:  "未登录",
		},
		{
			name:     "403 Forbidden",
			err:      ekiterrors.NewForbiddenError("无权访问"),
			wantCode: errcode.Forbidden,
			wantHTTP: 403,
			wantMsg:  "无权访问",
		},
		{
			name:     "404 NotFound",
			err:      ekiterrors.NewNotFoundError("资源不存在"),
			wantCode: errcode.NotFound,
			wantHTTP: 404,
			wantMsg:  "资源不存在",
		},
		{
			name:     "409 Conflict",
			err:      ekiterrors.NewConflictError("资源冲突"),
			wantCode: errcode.Conflict,
			wantHTTP: 409,
			wantMsg:  "资源冲突",
		},
		{
			name:     "409 BizError with separated BizCode 4090",
			err:      ekiterrors.NewBizErrorWithStatus(4090, 409, "会话已终态"),
			wantCode: errcode.Conflict,
			wantHTTP: 409,
			wantMsg:  "会话已终态",
		},
		{
			name:     "429 TooManyRequests",
			err:      ekiterrors.NewBizErrorWithStatus(429, 429, "请求过于频繁"),
			wantCode: errcode.RateLimited,
			wantHTTP: 429,
			wantMsg:  "请求过于频繁",
		},
		{
			name:     "502 BadGateway maps to generic DependencyUnavailable",
			err:      ekiterrors.NewBizErrorWithStatus(502, 502, "市场来源不可用"),
			wantCode: errcode.DependencyUnavailable,
			wantHTTP: 502,
			wantMsg:  "市场来源不可用",
		},
		{
			name:     "503 ServiceUnavailable",
			err:      ekiterrors.NewBizErrorWithStatus(503, 503, "依赖未装配"),
			wantCode: errcode.DependencyUnavailable,
			wantHTTP: 503,
			wantMsg:  "依赖未装配",
		},
		{
			name:     "500 InternalError",
			err:      ekiterrors.NewBizErrorWithStatus(500, 500, "内部失败"),
			wantCode: errcode.InternalError,
			wantHTTP: 500,
			wantMsg:  "内部失败",
		},
		{
			name:     "HTTPCode=0 falls back to HTTP-aligned BizCode 404",
			err:      ekiterrors.NewBizError(404, "单码 404"),
			wantCode: errcode.NotFound,
			wantHTTP: 404,
			wantMsg:  "单码 404",
		},
		{
			name:     "HTTPCode=0 with custom BizCode 1001 falls back to HTTP 400",
			err:      ekiterrors.NewBizError(1001, "自定义业务码"),
			wantCode: errcode.ReqInvalid,
			wantHTTP: 400,
			wantMsg:  "自定义业务码",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := errcode.FromBizError(tc.err)
			if got == nil {
				t.Fatalf("FromBizError(%v) = nil, want non-nil", tc.err)
			}
			if got.Code != tc.wantCode {
				t.Errorf("Code = %q, want %q", got.Code, tc.wantCode)
			}
			if got.HTTPCode != tc.wantHTTP {
				t.Errorf("HTTPCode = %d, want %d", got.HTTPCode, tc.wantHTTP)
			}
			if got.Message != tc.wantMsg {
				t.Errorf("Message = %q, want %q", got.Message, tc.wantMsg)
			}
			if got.Unwrap() != tc.err {
				t.Errorf("Unwrap() = %v, want original err %v", got.Unwrap(), tc.err)
			}
			if !errors.Is(got, tc.err) {
				t.Errorf("errors.Is(got, orig) = false, want true")
			}
		})
	}
}

func TestFromBizErrorPreservesCodedErrorAndUnwrapChain(t *testing.T) {
	// 1. 已经是 CodedError：原样透传，不覆盖业务码
	origCE := errcode.New(errcode.SessionNotFound, 404, "会话不存在")
	wrappedCE := fmt.Errorf("outer: %w", origCE)
	if got := errcode.FromBizError(wrappedCE); got != origCE {
		t.Fatalf("FromBizError(wrapped CodedError) = %v, want %v", got, origCE)
	}

	// 2. WrapBizErrorWithStatus 带底层 sentinel：Unwrap 链完整保留
	sentinel := errors.New("upstream timeout")
	biz := ekiterrors.WrapBizErrorWithStatus(503, 503, "上游超时", sentinel)
	wrappedBiz := fmt.Errorf("svc call: %w", biz)
	got := errcode.FromBizError(wrappedBiz)
	if got == nil {
		t.Fatal("FromBizError(wrappedBiz) = nil")
	}
	if got.Code != errcode.DependencyUnavailable || got.HTTPCode != 503 {
		t.Fatalf("unexpected mapped CodedError: %+v", got)
	}
	if !errors.Is(got, sentinel) {
		t.Fatal("errors.Is(got, sentinel) = false, cause chain lost")
	}
	if !errors.Is(got, biz) {
		t.Fatal("errors.Is(got, biz) = false, BizError chain lost")
	}

	// 3. 非 BizError / nil：返回 nil
	if got := errcode.FromBizError(nil); got != nil {
		t.Fatalf("FromBizError(nil) = %v, want nil", got)
	}
	if got := errcode.FromBizError(errors.New("plain error")); got != nil {
		t.Fatalf("FromBizError(plain) = %v, want nil", got)
	}
}
