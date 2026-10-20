// 团队分层的用例（内核 v0.6.0 的归属维度在宿主的落地）。
//
// 钉的是**两条读路径同一口径**：
//
//   - 注入面（RecallForTeam）：进 prompt 的事实卡正文；
//   - 工具面（memory_search）：检索工具返回的条目。
//
// 两处读的是同一张表、同一个 team_id 列，一处过滤一处不过滤，
// 失效形态是「模型/用户看到别组的事实卡」——而内容看着完全正常。
package content

import (
	"context"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// newScopeDB 造一张带会话表的小库（团队解析要读会话）。
func newScopeDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.MemoryAtom{}, &model.MemoryEntity{}, &model.Session{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db
}

// mkScopedAtom 落一张带团队的事实卡。
func mkScopedAtom(t *testing.T, db *gorm.DB, subject, teamID, assertion string) {
	t.Helper()
	row := &model.MemoryAtom{SubjectKind: model.MemorySubjectHost, Subject: subject,
		Assertion: assertion, Kind: model.MemoryAtomKindFact, Importance: "medium",
		Status: model.MemoryAtomActive, CreatedBy: "user", TeamID: teamID}
	if _, _, err := repo.CreateMemoryAtom(context.Background(), db, row); err != nil {
		t.Fatalf("落卡失败: %v", err)
	}
}

// TestMemorySearchToolRespectsSessionTeam 工具面按**会话团队**过滤。
//
// 团队从 ctx 的会话解析，不从工具入参取——
// 入参由模型填，模型可以填别人的团队 slug，那不是分层而是提权。
func TestMemorySearchToolRespectsSessionTeam(t *testing.T) {
	db := newScopeDB(t)
	svc := NewMemorySvc(db, nil)
	ctx := context.Background()
	mkScopedAtom(t, db, "web-03", "", "磁盘长期偏小")
	mkScopedAtom(t, db, "web-03", "team-a", "内存占用偏高")
	mkScopedAtom(t, db, "web-03", "team-b", "内核版本 5.15")

	// 会话 s1 挂 team-a。
	if err := repo.CreateSession(ctx, db, &model.Session{SessionID: "s1", TeamID: "team-a"}); err != nil {
		t.Fatalf("建会话失败: %v", err)
	}
	toolCtx := mcpclient.WithRequestMeta(ctx, map[string]any{mcpclient.MetaSessionID: "s1"})

	it, ok := svc.SearchTool().(tool.InvokableTool)
	if !ok {
		t.Fatal("memory_search 应为 InvokableTool")
	}
	out, err := it.InvokableRun(toolCtx, `{"query":"内存","subject":"web-03"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "内存占用偏高") {
		t.Fatalf("本队的事实应命中: %s", out)
	}
	if strings.Contains(out, "内核版本") {
		t.Fatalf("别队的事实不该出现在结果里: %s", out)
	}
}

// TestMemorySearchToolWithoutSessionSeesOnlyGlobal 无会话时只看 global。
//
// 无团队那一态若放开成「全量」，等于把各队事实发给任何一路调用。
func TestMemorySearchToolWithoutSessionSeesOnlyGlobal(t *testing.T) {
	db := newScopeDB(t)
	svc := NewMemorySvc(db, nil)
	ctx := context.Background()
	mkScopedAtom(t, db, "web-03", "", "磁盘长期偏小")
	mkScopedAtom(t, db, "web-03", "team-a", "内存占用偏高")

	it := svc.SearchTool().(tool.InvokableTool)
	out, err := it.InvokableRun(ctx, `{"query":"内存","subject":"web-03"}`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "内存占用偏高") {
		t.Fatalf("无会话时不该看到任一队的事实: %s", out)
	}
}

// TestRecallForTeamExcludesOtherTeams 注入面按团队分层。
func TestRecallForTeamExcludesOtherTeams(t *testing.T) {
	db := newScopeDB(t)
	svc := NewMemorySvc(db, nil)
	ctx := context.Background()
	mkScopedAtom(t, db, "web-03", "", "磁盘长期偏小")
	mkScopedAtom(t, db, "web-03", "team-a", "内存占用偏高")
	mkScopedAtom(t, db, "web-03", "team-b", "内核版本 5.15")

	out := svc.RecallForTeam(ctx, "web-03", "", "team-a")
	if !strings.Contains(out, "磁盘长期偏小") {
		t.Fatalf("global 事实应可见: %s", out)
	}
	if !strings.Contains(out, "内存占用偏高") {
		t.Fatalf("本队事实应可见: %s", out)
	}
	if strings.Contains(out, "内核版本") {
		t.Fatalf("别队事实不该出现: %s", out)
	}
}

// TestSameAssertionInTwoTeamsAreTwoCards 跨团队的同一条断言是**两张卡**。
//
// 签名含团队之前，唯一索引会让第二个团队的同名事实**建不出来**
// （按签名查重后直接返回别人那张卡）——于是这条事实对建它的团队不可见、
// 对别的团队可见：内容泄漏，不是去重。
func TestSameAssertionInTwoTeamsAreTwoCards(t *testing.T) {
	db := newScopeDB(t)
	mkScopedAtom(t, db, "web-03", "team-a", "磁盘长期偏小")
	mkScopedAtom(t, db, "web-03", "team-b", "磁盘长期偏小")

	var n int64
	if err := db.Model(&model.MemoryAtom{}).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("两个团队的同一条断言应是两张卡，实得 %d 张", n)
	}
}
