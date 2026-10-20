package repo

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

// TestAuditHashOfValueStable 审计链哈希的**值**必须恒等。
//
// 形态：AuditHashOf 是审计链的链哈希（bq_audit_log 落库）。批次三百六十四
// 改接 oekit/pkg/encoding 后，**值一旦变了，历史审计行的链校验全断**
// ——审计链是「改了就得能查出来」的底线面，链断了等于历史记录不可信。
//
// 故钉住「输出逐字等于旧算法」，而不是「函数能跑」。
func TestAuditHashOfValueStable(t *testing.T) {
	for _, canonical := range []string{
		"",
		"2026-10-20T00:00:00Z|action|actor",
		"含中文与换行\n第二行",
	} {
		got := AuditHashOf(canonical)
		sum := sha256.Sum256([]byte(canonical))
		want := hex.EncodeToString(sum[:])
		if got != want {
			t.Fatalf("AuditHashOf(%q) 值变了：got=%s want=%s（历史审计行的链校验会断）",
				canonical, got, want)
		}
	}
}
