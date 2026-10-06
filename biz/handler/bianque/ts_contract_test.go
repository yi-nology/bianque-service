// TS 类型契约一致性测试（批次一百六十五）：web/src/types/api 生成物必须与
// idl/*.thrift 当前内容逐字一致——改 IDL 忘跑 `make ts-gen` 在此被拦截
// （与 contract_test.go 的「IDL↔Go 路由」检查同族，合称前后端双门）。
// envelope.ts 是唯一手写豁免件（Envelope 为 ekit 中间件包壳，IDL 不覆盖）。
package bianque_test

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/tscodegen"
)

func TestContractTSTypesFresh(t *testing.T) {
	if err := tscodegen.Check("../../../idl", "../../../web/src/types/api"); err != nil {
		t.Fatalf("%v", err)
	}
}
