// Package errcode 是扁鹊 Go 端机器可读错误码枚举的单一事实源（批A2），
// 负责维护稳定 error_code 词表、结构化 CodedError，以及 oekit BizError 桥接。
//
// 纯叶子层：只依赖 stdlib 与 github.com/oekit/pkg/errors，零仓内模块依赖。
//
// ── 批A1 ErrorResp 全量盘点与分档定稿（2026-12-01 实测，**盘点期快照**）─────────
//
// 扫描范围：biz/handler/ + cmd/bianque/ + internal/extapi/（含装饰接线面
// run_http.go / anonlimit.go / overview_extra.go，防批718 漏扫），盘点期共 100 处
// ErrorResp 调用（bianque_api.go 94、run_http.go 2、common.go 1、views.go 1、
// overview_extra.go 1、anonlimit.go 1、extapi/ 0；extapi 走独立 writeErr/writeJSON
// 且按红线只加不删，不迁入本信封）；另 biz/handler/bianque/ 盘点期含 239 处 mw.Fail。
// 注意：以下分档计数与上述两处均为**盘点期快照，非现状**——批A2/A3 已把扫描范围
// 内调用全量迁入 coded 信封出口（codedRespOfStatus/failCoded 系），2026-12-02 终审
// 复核 grep 实测：原扫描范围 mw.ErrorResp/mw.Fail 生产残留 0 处；mw.ErrorResp 仅剩
// 装饰面挂账 internal/auth 4 处 + internal/terminal 6 处（即本头 401 段所述挂账面），
// mw.Fail 仅剩 internal/service 各 *_http_test.go 8 处测试面直写（验证 FromBizError
// 桥接口径用，非生产出口）。
//
// 按 HTTP 状态码分档结论（高频 ≥3 处 + 设计点名站点入首版；罕见 <3 处归通用码并挂账）：
//   - 400（47 处，高频+点名）→ REQ_INVALID（通用） / PAGINATION_INVALID_COMBINATION（events before+after 互斥）
//   - 403（20 处，高频+点名）→ FORBIDDEN（通用，含 run_http.go:104 viewer 闸） / APPROVAL_FORBIDDEN（审批 4 处）
//   - 503（13 处，高频）     → DEPENDENCY_UNAVAILABLE（Hub/工作区/用户可用面/知识面等未装配）
//   - 404（ 8 处，高频+点名）→ NOT_FOUND（通用 404 补齐：8 处 ErrorResp 全为非会话资源，服务层另有 57 处 NewNotFoundError）
//     / SESSION_NOT_FOUND（会话端点 404 显式重发）
//   - 500（ 3 处，高频）     → INTERNAL_ERROR（含 failCoded 未分类错误兜底）
//   - 429（ 3 处，高频+点名）→ STREAM_QUOTA_EXCEEDED（SSE 连接上限 2 处） / RATE_LIMITED（anonlimit.go:56 及服务层 429）
//   - 409（ 3 处，高频+点名）→ APPROVAL_ALREADY_DECIDED（审批条件更新零行） / CONFLICT（凭证/知识重名及 4090-4092 冲突）
//   - 200（设计点名语义码）   → CANCEL_ACCEPTED（CancelSession 跨副本 accepted=true，写 code:0 + error_code:"CANCEL_ACCEPTED"）
//   - 502（ 2 处，罕见 <3）  → 归通用码 DEPENDENCY_UNAVAILABLE（市场来源不可用 bianque_api.go:6601,6761，挂账后续批）
//   - 401（ 1 处，罕见 <3）  → 补通用码 UNAUTHORIZED（run_http.go:232 metrics 令牌及装饰面 internal/auth、internal/terminal
//     挂账后续批；服务层 7 处 NewUnauthorizedError 经 FromBizError 桥接至此，避免误落 INTERNAL_ERROR）
package errcode

import (
	"errors"
	"net/http"

	ekiterrors "github.com/oekit/pkg/errors"
)

// Code 机器可读错误/语义码（UPPER_SNAKE_CASE，对外契约稳定）。
type Code string

const (
	// ── 设计点名业务码（批A1/A2 必选）──
	SessionNotFound              Code = "SESSION_NOT_FOUND"
	ApprovalAlreadyDecided       Code = "APPROVAL_ALREADY_DECIDED"
	ApprovalForbidden            Code = "APPROVAL_FORBIDDEN"
	StreamQuotaExceeded          Code = "STREAM_QUOTA_EXCEEDED"
	RateLimited                  Code = "RATE_LIMITED"
	CancelAccepted               Code = "CANCEL_ACCEPTED"
	PaginationInvalidCombination Code = "PAGINATION_INVALID_COMBINATION"

	// ── 高频通用码（批A1/A2 必选 + 盘点补齐）──
	ReqInvalid            Code = "REQ_INVALID"
	Unauthorized          Code = "UNAUTHORIZED" // 盘点补齐：桥接服务层 7 处 NewUnauthorizedError，避免 401 误落 INTERNAL_ERROR
	Forbidden             Code = "FORBIDDEN"
	NotFound              Code = "NOT_FOUND" // 盘点补齐：8 处非会话 ErrorResp(404) + 57 处非会话 NewNotFoundError 的通用 404 码
	Conflict              Code = "CONFLICT"
	DependencyUnavailable Code = "DEPENDENCY_UNAVAILABLE" // 含罕见单点市场 502（<3 处，挂账后续批细分）
	InternalError         Code = "INTERNAL_ERROR"
)

// CodedError 携带机器可读 error_code、HTTP 状态码与可选结构化载荷的错误类型。
type CodedError struct {
	Code     Code
	HTTPCode int
	Message  string
	Data     any
	Cause    error
}

// Error 实现 error 接口；对 typed-nil 接收者安全返回哨兵文本。
func (e *CodedError) Error() string {
	if e == nil {
		return "<nil *CodedError>"
	}
	return e.Message
}

// Unwrap 实现 errors.Unwrap，保留底层错误链供 errors.Is / errors.As 匹配。
func (e *CodedError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// WithData 附加面向调用方的结构化错误数据（如审批委派候选人清单）并返回自身；对 nil 接收者安全返回 nil。
func (e *CodedError) WithData(d any) *CodedError {
	if e == nil {
		return nil
	}
	e.Data = d
	return e
}

// New 构造不带底层 Cause 的 CodedError。
func New(c Code, httpStatus int, msg string) *CodedError {
	return &CodedError{Code: c, HTTPCode: httpStatus, Message: msg}
}

// As 从错误链提取非空 *CodedError（拒绝 typed-nil，与 oekit AsBizError 同防御口径）。
func As(err error) (*CodedError, bool) {
	var ce *CodedError
	if errors.As(err, &ce) && ce != nil {
		return ce, true
	}
	return nil, false
}

// FromBizError 将错误链中的 *CodedError 原样返回，或将 *ekiterrors.BizError 桥接为
// *CodedError（按 HTTP 状态码映射默认 Code，并通过 Cause 保留原始错误链）。
// 非 CodedError 且非 BizError 时返回 nil。
func FromBizError(err error) *CodedError {
	if ce, ok := As(err); ok {
		return ce
	}
	if be, ok := ekiterrors.AsBizError(err); ok {
		st := be.HTTPCode
		if st == 0 {
			if be.BizCode >= 100 && be.BizCode < 600 {
				st = be.BizCode
			} else {
				st = http.StatusBadRequest
			}
		}
		return &CodedError{
			Code:     codeByHTTP(st),
			HTTPCode: st,
			Message:  be.Message,
			Cause:    err,
		}
	}
	return nil
}

// codeByHTTP 将 HTTP 状态码映射为首版通用 error_code。
// 罕见上游网关码（502/504，如市场来源不可用 2 处）归入 DEPENDENCY_UNAVAILABLE，挂账后续批按需细分。
func codeByHTTP(st int) Code {
	switch st {
	case http.StatusBadRequest:
		return ReqInvalid
	case http.StatusUnauthorized:
		return Unauthorized
	case http.StatusForbidden:
		return Forbidden
	case http.StatusNotFound:
		return NotFound
	case http.StatusConflict:
		return Conflict
	case http.StatusTooManyRequests:
		return RateLimited
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return DependencyUnavailable
	default:
		return InternalError
	}
}
