// 账号目录分页 + 关键字过滤判据（批次四百四十二：企业级规模面）。
//
// 为什么需要：账号目录此前**一次性全量返回**——万级账号在内存（DB 取全量 +
// JSON 序列化）、传输（响应体）与前端渲染三处都撑不住。⇒ 服务端分页 + 关键字
// 过滤（LIKE 通配符按字面匹配，否则搜 "%" 命中全部＝分页被绕掉）。
package identity

import (
	"context"
	"fmt"
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

// seedUsers 造 n 个账号（用户名 user000…）。
func seedUsers(t *testing.T, ctx context.Context, db *gorm.DB, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if err := db.Create(&model.User{Username: fmt.Sprintf("user%03d", i)}).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func TestListPagePaginatesAndSearches(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	seedUsers(t, ctx, db, 25)
	// 一个停用账号（管理台面才可见）。
	if err := db.Create(&model.User{Username: "zzz-disabled", DisabledAt: ptrTime()}).Error; err != nil {
		t.Fatal(err)
	}

	svc := NewUserSvc(db, 0)

	// ① 分页：首页 10 条 + total=25（不含停用账号——默认面）。
	rows, total, err := svc.ListPage(ctx, UserQuery{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 10 || total != 25 {
		t.Fatalf("首页应 10 条、total=25，实得 %d/%d", len(rows), total)
	}
	// 按用户名升序。
	if rows[0].Username != "user000" || rows[9].Username != "user009" {
		t.Fatalf("应按用户名升序: %s..%s", rows[0].Username, rows[9].Username)
	}
	// ② 第二页接着走。
	rows2, _, err := svc.ListPage(ctx, UserQuery{Page: 2, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows2) != 10 || rows2[0].Username != "user010" {
		t.Fatalf("第二页应从 user010 起: %+v", rows2[0])
	}
	// ③ 关键字过滤（用户名模糊）。
	_, total3, err := svc.ListPage(ctx, UserQuery{Keyword: "user01", Page: 1, PageSize: 50})
	if err != nil {
		t.Fatal(err)
	}
	if total3 != 10 { // user010..user019
		t.Fatalf("关键字应命中 10 条，实得 %d", total3)
	}
	// ④ 停用账号默认面不可见，管理台面可见。
	_, totActive, _ := svc.ListPage(ctx, UserQuery{Page: 1, PageSize: 50})
	_, totAll, _ := svc.ListPage(ctx, UserQuery{IncludeDisabled: true, Page: 1, PageSize: 50})
	if totAll != totActive+1 {
		t.Fatalf("管理台面应多出停用账号: %d vs %d", totAll, totActive)
	}
	// ⑤ 通配符按字面匹配（搜 "%" 不应命中全部）。
	_, totPct, err := svc.ListPage(ctx, UserQuery{Keyword: "%", Page: 1, PageSize: 50})
	if err != nil {
		t.Fatal(err)
	}
	if totPct != 0 {
		t.Fatalf("通配符应按字面匹配（无账号名含 %%），实得 %d", totPct)
	}
	// ⑥ page_size 上限钳制（防「一页拉全量」绕过分页）。
	_, totBig, err := svc.ListPage(ctx, UserQuery{Page: 1, PageSize: 100000})
	if err != nil {
		t.Fatal(err)
	}
	if totBig != 25 {
		t.Fatalf("total 不受 page_size 影响: %d", totBig)
	}
	rowsBig, _, _ := svc.ListPage(ctx, UserQuery{Page: 1, PageSize: 100000})
	if len(rowsBig) != 25 {
		t.Fatalf("page_size 超上限应钳到 200（25 条全出）: %d", len(rowsBig))
	}
}

// TestListUsersPageRepoDirect 仓储层直调（分页判据不经服务层也要成立）。
func TestListUsersPageRepoDirect(t *testing.T) {
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	seedUsers(t, ctx, db, 12)
	rows, total, err := repo.ListUsersPage(ctx, db, false, "user01", 1, 5)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 { // 12 个账号里 user010 / user011 命中
		t.Fatalf("total 应为 2，实得 %d", total)
	}
	if len(rows) != 2 || rows[0].Username != "user010" || rows[1].Username != "user011" {
		t.Fatalf("应按用户名升序命中 user010/user011: %+v", rows)
	}
}

// ptrTime 取当前时刻指针（停用账号夹具）。
func ptrTime() *time.Time {
	now := time.Now()
	return &now
}
