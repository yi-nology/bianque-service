// 主密钥命令失败时的错误面测试（补 keychain.go 里 errKeyCommandFailed 的零覆盖——
// pkgcov ratchet 里该错误类型整块无覆盖）。
//
// 这条文案是**用户可见**的：主密钥取不到时，运维在日志/界面看到的就是它，
// 「stderr 透传 + 保留错误链」两件事都要有判据（错误链丢了就没法 errors.Is 判
// 底层原因，stderr 丢了就只能看到一句无用的「执行失败」）。
package credentials

import (
	"errors"
	"strings"
	"testing"
)

func TestErrKeyCommandFailedKeepsStderrAndChain(t *testing.T) {
	inner := errors.New("exit status 1")
	e := errKeyCommandFailed{err: inner, stderr: "permission denied"}
	msg := e.Error()
	if !strings.Contains(msg, "exit status 1") {
		t.Errorf("错误文案 = %q，期望含底层错误", msg)
	}
	if !strings.Contains(msg, "permission denied") {
		t.Errorf("错误文案 = %q，期望透传 stderr", msg)
	}
	if !errors.Is(e, inner) {
		t.Error("Unwrap 未保留错误链（errors.Is 应能判到底层原因）")
	}
}
