// chainmigrate 入口面补测（补 pkgcov ratchet 里 chainmigrate 的 48.1% vs 基线 53.2%）。
//
// 工具入口的契约：参数错 ⇒ 2；配置装载失败 ⇒ 1（不得开库）。这批只碰参数面与
// 配置装载面，**不开库**（迁移主流程要真库，另由 e2e 覆盖）。
package chainmigrate

import (
	"testing"
)

func TestMainRejectsBadFlag(t *testing.T) {
	if code := Main([]string{"-no-such-flag"}); code != 2 {
		t.Errorf("Main(非法参数) 退出码 = %d，期望 2", code)
	}
}

func TestMainFailsWhenConfigCannotLoad(t *testing.T) {
	// 未知环境名 ⇒ 配置装载失败 ⇒ 退出码 1（且不得走到开库）
	if code := Main([]string{"-env", "no-such-env-xyz"}); code != 1 {
		t.Errorf("Main(未知环境) 退出码 = %d，期望 1", code)
	}
}
