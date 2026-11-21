// TS 类型契约一致性测试（批次一百六十五）：web/src/types/api 生成物必须与
// idl/*.thrift 当前内容逐字一致——改 IDL 忘跑 `make ts-gen` 在此被拦截
// （与 contract_test.go 的「IDL↔Go 路由」检查同族，合称前后端双门）。
// envelope.ts 是唯一手写豁免件（Envelope 为 ekit 中间件包壳，IDL 不覆盖）。
package bianque_test

import (
	"os"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/tscodegen"
)

// TestContractTSTypesFresh 批六四六拆仓后：生成物住前端兄弟仓（FRONTEND_DIR ?=
// ../bianque-frontend）。兄弟仓在位（本地开发惯例）⇒ 全检（IDL↔TS 逐字一致）；
// 缺失（CI 只 checkout 本仓）⇒ 明确跳过——契约面由前端仓 CI 的「生成件已提交 +
// api-body-types 门禁」承接，此处不装作检查过（静默假绿比跳过更糟）。
func TestContractTSTypesFresh(t *testing.T) {
	const frontendDir = "../../../../bianque-frontend/src/types/api"
	if _, err := os.Stat(frontendDir); err != nil {
		t.Skipf("前端兄弟仓不在位（%s）——TS 契约面由 bianque-frontend 仓 CI 承接", frontendDir)
	}
	if err := tscodegen.Check("../../../idl", frontendDir); err != nil {
		t.Fatalf("%v", err)
	}
}
