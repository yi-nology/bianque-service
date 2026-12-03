package repo

// 访问行为日志聚合的行为判定（覆盖率补齐批次）：
//
// 钉的是**过滤口径与保留期清扫**：
//  1. InsertAccessLogs 空批 no-op（异步 worker 空队列不触库）；
//  2. ListAccessLogs 的过滤口径：identity/ip 精确匹配、pathPrefix 前缀匹配，
//     均空 = 不过滤；pathPrefix 走 LIKE + ESCAPE（用户可控前缀含 %/_ 时按字面量
//     匹配，不得构造任意匹配模式）；limit<=0 ⇒ 缺省 100；offset>0 才生效；
//     排序恒为 id DESC（新→旧）；
//  3. DeleteAccessLogsBefore 返回**删除行数**（严格小于 cutoff 者才删）。

import (
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func seedAccessLog(t *testing.T, db *gorm.DB, identity, ip, path string, ts time.Time) {
	t.Helper()
	row := model.AccessLog{Identity: identity, IP: ip, Path: path, Method: "GET", Ts: ts}
	if err := InsertAccessLogs(t.Context(), db, []model.AccessLog{row}); err != nil {
		t.Fatalf("落访问日志失败: %v", err)
	}
}

// 判据 1：空批 no-op（不报错、不触库）。
func TestInsertAccessLogsEmptyBatchIsNoop(t *testing.T) {
	db, ctx := repoFixture(t)
	if err := InsertAccessLogs(ctx, db, nil); err != nil {
		t.Fatalf("空批应 no-op: %v", err)
	}
	var n int64
	if err := db.WithContext(ctx).Model(&model.AccessLog{}).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("空批不应落库: %d", n)
	}
}

// 判据 2：过滤口径——精确匹配 + 前缀匹配（LIKE 转义）+ 缺省 limit + 排序。
func TestListAccessLogsFiltersAndDefaults(t *testing.T) {
	db, ctx := repoFixture(t)
	base := time.Now()
	seedAccessLog(t, db, "alice", "10.0.0.1", "/api/sessions/s1", base)
	seedAccessLog(t, db, "alice", "10.0.0.2", "/api/sessions/s2", base.Add(time.Second))
	seedAccessLog(t, db, "bob", "10.0.0.1", "/api/agents", base.Add(2*time.Second))

	// 全量（均空 = 不过滤），id DESC 新→旧
	all, err := ListAccessLogs(ctx, db, AccessLogFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("不过滤应返 3 条: %d", len(all))
	}
	if all[0].Identity != "bob" {
		t.Fatalf("应按 id 倒序: %+v", all)
	}

	// identity 精确
	byIdent, err := ListAccessLogs(ctx, db, AccessLogFilter{Identity: "alice"})
	if err != nil {
		t.Fatal(err)
	}
	if len(byIdent) != 2 {
		t.Fatalf("identity 过滤应返 2 条: %d", len(byIdent))
	}
	// ip 精确
	byIP, err := ListAccessLogs(ctx, db, AccessLogFilter{IP: "10.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(byIP) != 2 {
		t.Fatalf("ip 过滤应返 2 条: %d", len(byIP))
	}
	// path 前缀
	byPath, err := ListAccessLogs(ctx, db, AccessLogFilter{PathPrefix: "/api/sessions/"})
	if err != nil {
		t.Fatal(err)
	}
	if len(byPath) != 2 {
		t.Fatalf("path 前缀过滤应返 2 条: %d", len(byPath))
	}
	// 前缀里的 % 按字面量匹配（不得命中全部）
	literal, err := ListAccessLogs(ctx, db, AccessLogFilter{PathPrefix: "/api/%"})
	if err != nil {
		t.Fatal(err)
	}
	if len(literal) != 0 {
		t.Fatalf("前缀中的 %% 应按字面量匹配: %d 条", len(literal))
	}
	// offset 生效
	off, err := ListAccessLogs(ctx, db, AccessLogFilter{Offset: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(off) != 2 {
		t.Fatalf("offset 应生效: %d", len(off))
	}
	// limit 生效
	lim, err := ListAccessLogs(ctx, db, AccessLogFilter{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(lim) != 1 {
		t.Fatalf("limit 应生效: %d", len(lim))
	}
}

// 判据 3：保留期清扫返回删除行数（严格小于 cutoff）。
func TestDeleteAccessLogsBeforeReturnsCount(t *testing.T) {
	db, ctx := repoFixture(t)
	base := time.Now()
	seedAccessLog(t, db, "alice", "1.1.1.1", "/a", base.Add(-2*time.Hour))
	seedAccessLog(t, db, "alice", "1.1.1.2", "/b", base.Add(-time.Hour))
	seedAccessLog(t, db, "alice", "1.1.1.3", "/c", base)

	cutoff := base.Add(-time.Minute)
	n, err := DeleteAccessLogsBefore(ctx, db, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("应删 2 条（严格小于 cutoff）: %d", n)
	}
	left, err := ListAccessLogs(ctx, db, AccessLogFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].Path != "/c" {
		t.Fatalf("只应保留 cutoff 之后的: %+v", left)
	}
}

// 判据 4（批702）：时间窗过滤——From/To 闭区间；零值=不过滤。
func TestListAccessLogsTimeWindow(t *testing.T) {
	db, ctx := repoFixture(t)
	base := time.Now()
	seedAccessLog(t, db, "alice", "1.1.1.1", "/a", base.Add(-3*time.Hour))
	seedAccessLog(t, db, "alice", "1.1.1.2", "/b", base.Add(-time.Hour))
	seedAccessLog(t, db, "alice", "1.1.1.3", "/c", base)

	// 只 From：左闭，含边界行。
	got, err := ListAccessLogs(ctx, db, AccessLogFilter{From: base.Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Path != "/c" || got[1].Path != "/b" {
		t.Fatalf("From 应含边界（/b /c 新→旧）: %+v", got)
	}
	// From+To：双边界闭区间。
	got, err = ListAccessLogs(ctx, db, AccessLogFilter{From: base.Add(-time.Hour), To: base.Add(-30 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Path != "/b" {
		t.Fatalf("闭区间应只含 /b: %+v", got)
	}
	// 窗外=空清单（不报错）。
	got, err = ListAccessLogs(ctx, db, AccessLogFilter{From: base.Add(2 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("窗外应空: %+v", got)
	}
}
