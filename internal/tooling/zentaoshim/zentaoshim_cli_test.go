// zentao-shim CLI 参数面补测（补 pkgcov ratchet 里 zentaoshim 的 67.8%，
// 低于新包下限 70%）。
//
// 垫片的契约：参数错一律退出码 2（与 tooling 族其它子命令一致）；真实桥起不来
// 退出码 1。这两条是 CI/门禁判红绿的面，故单独钉住。
//
// （透传环境变量名与包凭证契约的一致性另有既有用例 TestDefaultPassEnvMatchesPackCredentials
//
//	钉住，此处不重复。）
package zentaoshim

import (
	"testing"
)

func TestMainRejectsBadArguments(t *testing.T) {
	cases := [][]string{
		{},                 // 缺 "--" 分隔符
		{"--unknown-flag"}, // 未知参数
		{"--"},             // "--" 后缺真实桥命令
		{"--pass-env"},     // --pass-env 缺值
	}
	for _, args := range cases {
		if code := Main(args); code != 2 {
			t.Errorf("Main(%v) 退出码 = %d，期望 2", args, code)
		}
	}
}

func TestMainFailsWhenRealBridgeCannotStart(t *testing.T) {
	// 真实桥不存在 ⇒ 子进程起不来 ⇒ 退出码 1（不是 2：参数本身合法）
	code := Main([]string{"--", "zentao-shim-no-such-binary-xyz"})
	if code != 1 {
		t.Errorf("真实桥起不来时退出码 = %d，期望 1", code)
	}
}
