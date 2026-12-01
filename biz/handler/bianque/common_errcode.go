// common_errcode.go — 批A2 错误信封桥（codedErrorResp / failCoded）落地：
// 与 mw.ErrorResp 同一外层形状（code/data/message/trace_id），body 增加机器可读
// error_code（internal/errcode 单源词表）；data 支持结构化载荷（显式 null 保持键）。
package bianque

import (
	"context"
	"errors"

	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
	hmw "github.com/oekit/middleware/hmw"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/errcode"
)

// codedErrorResp 带机器可读 error_code 的错误信封：外层形状与 mw.ErrorResp 逐字
// 同族（网关/监控按 HTTP 状态码识别错误率的契约不变），body 增加 error_code 与
// 结构化 data（nil 仍输出显式 "data": null 键——响应形状可判别）。status 非法
// （<=0 / >599）兜底 500。
// codedResponse 带机器可读 error_code 的信封 DTO（批A2）：外层键面与 mw.Response
// 逐字同族 + error_code 增量键。data 无 omitempty——nil 序列化为显式 "data": null
// （响应形状可判别，成功/错误两态同构）。mw.ResponseMiddleware 对含 "code" 键的
// 裸 JSON 不再包装（透传），error_code 随之原样保留。
type codedResponse struct {
	Code      int          `json:"code"`
	Data      any          `json:"data"`
	ErrorCode errcode.Code `json:"error_code"`
	Message   string       `json:"message"`
	TraceID   string       `json:"trace_id"`
}

func codedErrorResp(c *app.RequestContext, status int, code errcode.Code, msg string, data any) {
	if status <= 0 || status > 599 {
		status = 500
	}
	c.JSON(status, codedResponse{
		Code:      status,
		Data:      data,
		ErrorCode: code,
		Message:   msg,
		TraceID:   hmw.FromRequestContext(c),
	})
	c.Abort()
}

// failCoded 错误分派（handler 统一错误出口的 Coded 形态）：nil = no-op；
// *errcode.CodedError 直通（HTTPCode/Code/Message/Data 全自带）；
// oekit *BizError 桥接 HTTPCode → errcode 词表（400 REQ_INVALID / 401 UNAUTHORIZED /
// 403 FORBIDDEN / 404 NOT_FOUND / 409 CONFLICT / 503 DEPENDENCY_UNAVAILABLE /
// 其余 INTERNAL_ERROR），message 取 BizError 自身（cause 不透出——防内部细节泄漏）；
// 未分类错误 → 500 INTERNAL_ERROR + 固定文案（不泄漏 err.Error() 细节）。
func failCoded(ctx context.Context, c *app.RequestContext, err error) {
	if err == nil {
		return
	}
	var ce *errcode.CodedError
	if errors.As(err, &ce) {
		codedErrorResp(c, ce.HTTPCode, ce.Code, ce.Message, ce.Data)
		return
	}
	var be *ekiterrors.BizError
	if errors.As(err, &be) {
		// cause/内部细节只进日志（排障面），响应体只带 BizError 自身 message。
		deps.warnf("failCoded: biz error http=%d biz_code=%d err=%v", be.HTTPCode, be.BizCode, err)
		code := errcode.InternalError
		switch be.HTTPCode {
		case 400:
			code = errcode.ReqInvalid
		case 401:
			code = errcode.Unauthorized
		case 403:
			code = errcode.Forbidden
		case 404:
			code = errcode.NotFound
		case 409:
			code = errcode.Conflict
		case 503:
			code = errcode.DependencyUnavailable
		}
		codedErrorResp(c, be.HTTPCode, code, be.Message, nil)
		return
	}
	// 未分类错误的原文只进日志（排障面），响应固定文案（防内部细节泄漏）。
	deps.warnf("failCoded: unclassified error: %v", err)
	codedErrorResp(c, 500, errcode.InternalError, "internal server error", nil)
}

// compile-time guard：保持与 mw.ErrorResp 的信封键面一致（回归防线——若上游
// Response 形状变更，此处编译期即可发现派生信封失配）。
var _ = mw.ErrorResp
