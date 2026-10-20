package repo

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"testing"
)

// TestMigrationChecksumValueStable 账本校验和的**值**必须恒等。
//
// 形态：本仓的 MigrationChecksum 原本是自造的
// `sha256.Sum256` + `hex.EncodeToString` 三行，批次三百六十四改接
// `oekit/pkg/encoding.Sha256`。**值一旦变了，已落库的 bq_schema_migrations
// 行全部报「checksum 漂移」→ 平台拒绝启动**——而那些行是历史数据，改不回来。
//
// 故此处钉的不是「函数能跑」，而是「**输出逐字等于旧算法**」：用标准库
// 现场算一遍旧算法，与本函数输出比对。任何人再改算法（或再换一次框架包）
// 都会在这里红。
func TestMigrationChecksumValueStable(t *testing.T) {
	cases := []struct {
		version int
		name    string
	}{
		{1, "drop_session_pending_input"},
		{0, ""},
		{2, "add_bq_alert_route"},
		{99, "名字带|竖线与中文"},
	}
	for _, tc := range cases {
		got := MigrationChecksum(tc.version, tc.name)
		// 旧算法（自造时逐字如此）：sha256 hex 小写。
		sum := sha256.Sum256([]byte(strconv.Itoa(tc.version) + "|" + tc.name))
		want := hex.EncodeToString(sum[:])
		if got != want {
			t.Fatalf("MigrationChecksum(%d,%q) 值变了：got=%s want=%s（已落库账本行会全量报 checksum 漂移）",
				tc.version, tc.name, got, want)
		}
	}
}
