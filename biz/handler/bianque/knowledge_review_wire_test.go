// 知识审核流 wire 面（M5-D）：提交→列表→详情→批准写盘+索引→驳回理由必填，
// 以及「提交面普通用户可用 / 审核面 admin 限定」的权限边界。
package bianque

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	kbsvc "git.enjoye.top/enjoydream/bianque/internal/service/knowledge"
)

func reviewWireFixture(t *testing.T) (*gorm.DB, string, *[]string) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.KnowledgeReview{}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	indexed := &[]string{}
	old := deps
	t.Cleanup(func() { deps = old })
	deps = Deps{
		DB:               db,
		KBDir:            dir,
		KnowledgeReviews: kbsvc.NewReviewSvc(db, dir, func(rel string) { *indexed = append(*indexed, rel) }),
	}
	return db, dir, indexed
}

// 已删除/不存在的文档=404（43 实弹：批准后删除的文档再读曾落 500 internal error）。
func TestGetKnowledgeDocMissing404(t *testing.T) {
	reviewWireFixture(t)
	c := jsonCtx("GET", "/api/v1/knowledge/doc?path=cases/nope.md", nil)
	GetKnowledgeDoc(context.Background(), c)
	if got := c.Response.StatusCode(); got != 404 {
		t.Fatalf("缺失文档应 404, got %d body=%s", got, c.Response.Body())
	}
	if !strings.Contains(string(c.Response.Body()), "不存在") {
		t.Fatalf("404 文案应明示不存在: %s", c.Response.Body())
	}
}

// jsonCtx 构造 handler 直调请求上下文（body=JSON；query 经 URI 传入）。
func jsonCtx(method, uri string, body any) *app.RequestContext {
	c := &app.RequestContext{}
	c.Request.SetMethod(method)
	c.Request.SetRequestURI(uri)
	if body != nil {
		b, _ := json.Marshal(body)
		c.Request.SetBody(b)
		c.Request.Header.SetContentTypeBytes([]byte("application/json"))
		// hertz preBindBody 以 ContentLength()<=0 为「无 body」直接跳过 ⇒ 必须显式给长度
		// （alert_route_update_wire_test.go 已钉的同一坑）。
		c.Request.Header.SetContentLength(len(b))
	}
	return c
}

func withRole(c *app.RequestContext, operator, role string) *app.RequestContext {
	c.Set(auth.OperatorContextKey, operator)
	c.Set(auth.RoleContextKey, role)
	return c
}

func TestKnowledgeReviewWireLifecycle(t *testing.T) {
	_, dir, indexed := reviewWireFixture(t)
	ctx := context.Background()

	// 提交：普通用户可用。
	c := withRole(jsonCtx("POST", "/api/v1/knowledge/reviews", map[string]any{
		"doc_path": "cases/c1.md", "title": "案例 c1", "content": "# 内容",
	}), "alice", auth.RoleUser)
	SubmitKnowledgeReview(ctx, c)
	if got := c.Response.StatusCode(); got != 200 {
		t.Fatalf("提交 HTTP=%d body=%s", got, c.Response.Body())
	}
	var subEnv map[string]any
	if err := json.Unmarshal(c.Response.Body(), &subEnv); err != nil {
		t.Fatalf("提交响应非法: %v", err)
	}
	data := subEnv["data"].(map[string]any)
	if data["status"] != model.ReviewPending {
		t.Fatalf("提交后状态=%v", data["status"])
	}
	id := data["id"].(float64)
	if id <= 0 {
		t.Fatalf("提交未回 id: %v", data)
	}

	// 列表：admin（无 role 的受信形态视同放行）可见；普通用户 403。
	c = jsonCtx("GET", "/api/v1/knowledge/reviews?status=pending&limit=10", nil)
	ListKnowledgeReviews(ctx, c)
	if got := c.Response.StatusCode(); got != 200 {
		t.Fatalf("列表 HTTP=%d body=%s", got, c.Response.Body())
	}
	var listEnv map[string]any
	_ = json.Unmarshal(c.Response.Body(), &listEnv)
	listData := listEnv["data"].(map[string]any)
	if listData["total"].(float64) != 1 || len(listData["items"].([]any)) != 1 {
		t.Fatalf("待审列表不符: %v", listData)
	}
	c = withRole(jsonCtx("GET", "/api/v1/knowledge/reviews", nil), "alice", auth.RoleUser)
	ListKnowledgeReviews(ctx, c)
	if got := c.Response.StatusCode(); got != 403 {
		t.Fatalf("普通用户列表应 403, got %d", got)
	}

	// 详情：含全文。
	c = jsonCtx("GET", "/api/v1/knowledge/review?id="+strconv.FormatInt(int64(id), 10), nil)
	GetKnowledgeReview(ctx, c)
	if got := c.Response.StatusCode(); got != 200 {
		t.Fatalf("详情 HTTP=%d body=%s", got, c.Response.Body())
	}
	var detailEnv map[string]any
	_ = json.Unmarshal(c.Response.Body(), &detailEnv)
	detail := detailEnv["data"].(map[string]any)
	if detail["content"] != "# 内容" {
		t.Fatalf("详情全文不符: %v", detail["content"])
	}

	// 批准：写盘 + 索引 + 状态收敛。
	c = withRole(jsonCtx("POST", "/api/v1/knowledge/review/approve", map[string]any{
		"id": id, "note": "通过",
	}), "boss", auth.RoleAdmin)
	ApproveKnowledgeReview(ctx, c)
	if got := c.Response.StatusCode(); got != 200 {
		t.Fatalf("批准 HTTP=%d body=%s", got, c.Response.Body())
	}
	if b, err := os.ReadFile(filepath.Join(dir, "cases", "c1.md")); err != nil || string(b) != "# 内容" {
		t.Fatalf("批准未写盘: %q err=%v", string(b), err)
	}
	if len(*indexed) != 1 || (*indexed)[0] != "cases/c1.md" {
		t.Fatalf("批准未触发索引: %v", *indexed)
	}

	// 驳回：理由必填；无理由 400，有理由 200 且不写盘。
	c = withRole(jsonCtx("POST", "/api/v1/knowledge/reviews", map[string]any{
		"doc_path": "cases/c2.md", "title": "c2", "content": "内容2",
	}), "alice", auth.RoleUser)
	SubmitKnowledgeReview(ctx, c)
	var sub2 map[string]any
	_ = json.Unmarshal(c.Response.Body(), &sub2)
	id2 := sub2["data"].(map[string]any)["id"].(float64)

	c = jsonCtx("POST", "/api/v1/knowledge/review/reject", map[string]any{"id": id2})
	RejectKnowledgeReview(ctx, c)
	if got := c.Response.StatusCode(); got != 400 {
		t.Fatalf("缺理由驳回应 400, got %d body=%s", got, c.Response.Body())
	}
	c = jsonCtx("POST", "/api/v1/knowledge/review/reject", map[string]any{"id": id2, "note": "不合规"})
	RejectKnowledgeReview(ctx, c)
	if got := c.Response.StatusCode(); got != 200 {
		t.Fatalf("驳回 HTTP=%d body=%s", got, c.Response.Body())
	}
	if _, err := os.Stat(filepath.Join(dir, "cases", "c2.md")); !os.IsNotExist(err) {
		t.Fatal("驳回不得写盘")
	}

	// 同名目标已存在 ⇒ 409（一期只收新文档）。
	c = withRole(jsonCtx("POST", "/api/v1/knowledge/reviews", map[string]any{
		"doc_path": "cases/c1.md", "title": "dup", "content": "x",
	}), "alice", auth.RoleUser)
	SubmitKnowledgeReview(ctx, c)
	if got := c.Response.StatusCode(); got != 200 {
		t.Fatalf("同路径已批准文档应幂等返回, HTTP=%d body=%s", got, c.Response.Body())
	}
	c = withRole(jsonCtx("POST", "/api/v1/knowledge/reviews", map[string]any{
		"doc_path": "cases/dup.md", "title": "dup", "content": "x",
	}), "alice", auth.RoleUser)
	if err := os.WriteFile(filepath.Join(dir, "cases", "dup.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	SubmitKnowledgeReview(ctx, c)
	if got := c.Response.StatusCode(); got != 409 {
		t.Fatalf("同名文档应 409, got %d body=%s", got, c.Response.Body())
	}
}
