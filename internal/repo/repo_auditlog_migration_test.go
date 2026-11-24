package repo

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// TestAuditCanonicalIdenticalToLegacy 迁移到 pkg/auditchain 后，canonical
// 串必须与**迁移前的手搓实现**逐字节相同。
//
// 为什么要有这条：审计链的哈希是 sha256(canonical)，canonical 变一个字节
// ⇒ 存量行的链校验全断（历史审计记录不可信）。已有的
// TestAuditHashOfValueStable 只钉住「哈希函数是 sha256 hex」，钉不住
// 「canonical 的字段序与分隔符没变」——而后者才是迁移真正的风险面。
//
// 这里的 legacyCanonical 是**迁移前**那份实现的逐字拷贝（历史行由它产出）。
func TestAuditCanonicalIdenticalToLegacy(t *testing.T) {
	legacyCanonical := func(row *model.AuditLog) string {
		return strings.Join([]string{
			strconv.FormatUint(row.ID, 10),
			strconv.FormatInt(row.Ts.UnixNano(), 10),
			row.Actor, row.Role, row.Action,
			row.ResourceType, row.ResourceID, row.IP,
			string(row.Detail), row.PrevHash,
		}, "\x1f")
	}

	ts := time.Date(2026, 10, 20, 12, 34, 56, 123456000, time.UTC)
	cases := []model.AuditLog{
		{ID: 1, Ts: ts, Actor: "alice", Role: "admin", Action: "team.create",
			ResourceType: "team", ResourceID: "42", IP: "10.0.0.1",
			Detail: []byte("created"), PrevHash: AuditGenesisHash},
		{ID: 999999, Ts: ts.Add(time.Hour), Actor: "中文用户", Role: "ops",
			Action: "host.exec", ResourceType: "host", ResourceID: "h-1",
			IP: "::1", Detail: []byte("含\x1f分隔符的详情"),
			PrevHash: "abc123"},
		{ID: 0, Ts: time.Unix(0, 0).UTC(), Actor: "", Role: "", Action: "",
			ResourceType: "", ResourceID: "", IP: "", Detail: nil, PrevHash: ""},
	}
	for _, row := range cases {
		r := row
		got := AuditCanonical(&r)
		want := legacyCanonical(&r)
		if got != want {
			t.Fatalf("canonical 与迁移前不一致：\n got=%q\nwant=%q", got, want)
		}
		// 哈希也必须逐字节相同（存量行的链校验依赖它）
		if AuditHashOf(got) != AuditHashOf(want) {
			t.Fatalf("行哈希与迁移前不一致（存量链会断）")
		}
	}
}
