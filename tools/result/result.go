package result

import (
	"bytes"
	"encoding/json"
	"strings"
)

// 信封结构与 Python _ok/_err/_confirmation_required 逐字段对齐（key 序即 struct 字段序）。
type ErrBody struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	Suggestion string `json:"suggestion"`
}

type ErrEnvelope struct {
	Success bool    `json:"success"`
	Error   ErrBody `json:"error"`
}

type confirmData struct {
	Status      string `json:"status"`
	Token       string `json:"token"`
	Risk        string `json:"risk"`
	Description string `json:"description"`
}

type ConfirmEnvelope struct {
	Success bool        `json:"success"`
	Data    confirmData `json:"data"`
}

type OKEnvelope struct {
	Success bool `json:"success"`
	Data    any  `json:"data"`
}

// Marshal 与 Python json.dumps(..., ensure_ascii=False) 对齐：不转义 HTML、原样 UTF-8。
func Marshal(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

func OK(data any) string { return Marshal(OKEnvelope{true, data}) }

// BareError 裸错误 dict（`{"error":"..."}`）——ask-ops/script-assistant 等数据面工具
// 的业务错误形态（注意不是 terminal 三信封的 ErrEnvelope）。原在 askops/scriptx
// 各持一份 errPayload+errText/marshalStr 逐字拷贝，批次一百零九单源到本契约权威包。
type bareError struct {
	Error string `json:"error"`
}

func BareError(msg string) string { return Marshal(bareError{Error: msg}) }

// bareErrorCode 带码的裸错误（`{"error":"...","error_code":"..."}`）。
//
// 为什么给裸形态加码：ask-ops 的裸错误面向 LLM 读自然语言，但**受审执行**这一条路径
// 的消费方是 bianque 的审计门——它按码归类（凭据拒绝 / 黑名单 / 超时），此前拿不到码，
// 只能对 error 文本做子串判定（判 "catastrophic" 与 "timed out" 两个魔数）。文案一改
// 就静默误归类，且误归类会写进审计事件。码在生产者侧一次落定，消费侧按码读。
//
// 键名 error_code 而非把 error 改成对象：裸错误是本包与多个 server 共享的既有形态
// （数十处调用点与逐字节断言），改 error 的类型面代价远大于收益；加旁挂键是零破坏面。
type bareErrorCode struct {
	Error     string `json:"error"`
	ErrorCode string `json:"error_code"`
}

// BareErrorCode 带错误码的裸错误；code 走 terminal 系错误码全集
// （tool-envelope.md「新码须先入册」），msg 是给 LLM 读的自然语言。
func BareErrorCode(code, msg string) string {
	return Marshal(bareErrorCode{Error: msg, ErrorCode: code})
}

func Err(code, msg, sug string) string {
	return Marshal(ErrEnvelope{false, ErrBody{code, msg, sug}})
}

func ConfirmationRequired(token, risk, desc string) string {
	return Marshal(ConfirmEnvelope{false, confirmData{"confirmation_required", token, risk, desc}})
}

// terminal-assistant 错误码全集（Global Constraints）。
const (
	CodeBlacklisted      = "BLACKLISTED"
	CodeInvalidToken     = "INVALID_TOKEN"
	CodeHostUnreachable  = "HOST_UNREACHABLE"
	CodeSSHError         = "SSH_ERROR"
	CodeSessionNotFound  = "SESSION_NOT_FOUND"
	CodeInvalidParams    = "INVALID_PARAMS"
	CodeNotSupported     = "NOT_SUPPORTED"
	CodeSudoPassword     = "SUDO_PASSWORD_REQUIRED"
	CodeExecutionTimeout = "EXECUTION_TIMEOUT"
	CodeSessionExpired   = "SESSION_EXPIRED"
	CodeAuthFailed       = "AUTH_FAILED"
	CodeBackupFailed     = "BACKUP_FAILED"
)

// ShellData shell_execute 信封的 data 三键（契约：docs/contracts/tool-envelope.md）。
// 解析端（bianque executors）与构造端（工具）共用，键名/类型漂移在编译期暴露。
type ShellData struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exit_code"`
}

// ShellExec shell_execute 内层信封整体形态（解析端用：Data 零值表示缺失，
// Error 指针区分「无错误键」与「空错误」；success=false + error=BLACKLISTED 为安全门拦截）。
type ShellExec struct {
	Success bool      `json:"success"`
	Data    ShellData `json:"data"`
	Error   *ErrBody  `json:"error,omitempty"`
}
