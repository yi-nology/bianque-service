package content

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 画像按队分页（批次三百八十九）：**队页只讲本队**、**注入面只带可见队的页**。
//
// # 这条钉的是原来的缺口
//
// 宿主此前的画像表按 (锚点, 锚点值) 唯一、**没有 team_id** ⇒ 画像是「全部事实卡
// （含各队的）的摘要」⇒ 而画像正文随注入面进 prompt ⇒ **各队事实在画像里互相可见**
// （宿主自己在 GenerateSubjectPage 的注释里把它记成「已知缺口」）。
//
// ⇒ 现在：画像按 (锚点, 队) 分行 ✓ ⇒ 队页只汇总本队事实 ✓
// ⇒ 注入面取「全局页 + 读者所属队的页」✓ ⇒ 与事实卡面的可见口径同款 ✓。
func TestSubjectPageTeamIsolation(t *testing.T) {
	db := newMemorySvcDB(t)
	if err := db.AutoMigrate(&model.MemorySubjectPage{}); err != nil {
		t.Fatalf("迁移画像表失败: %v", err)
	}
	ctx := context.Background()
	s := NewMemorySvc(db, nil)
	yes := true
	s.mockOverride = &yes

	// 同一锚点下三个队的事实（外加一条全局事实）。
	seeds := []model.MemoryAtom{
		{SubjectKind: model.MemorySubjectHost, Subject: "h1", TeamID: "", Kind: "fact",
			Importance: "high", Assertion: "全局事实：该机已扩容至 64G", Status: model.MemoryAtomActive, CreatedBy: "user"},
		{SubjectKind: model.MemorySubjectHost, Subject: "h1", TeamID: "team-a", Kind: "fact",
			Importance: "high", Assertion: "A 队事实：A 队专用压测机", Status: model.MemoryAtomActive, CreatedBy: "user"},
		{SubjectKind: model.MemorySubjectHost, Subject: "h1", TeamID: "team-b", Kind: "fact",
			Importance: "high", Assertion: "B 队事实：B 队专用压测机", Status: model.MemoryAtomActive, CreatedBy: "user"},
	}
	for _, a := range seeds {
		if _, _, err := repo.CreateMemoryAtom(ctx, db, &a); err != nil {
			t.Fatal(err)
		}
	}

	// 生成各队的页。
	if _, err := s.GenerateSubjectPageForTeam(ctx, "host", "h1", "team-a"); err != nil {
		t.Fatalf("A 队页生成失败: %v", err)
	}
	if _, err := s.GenerateSubjectPageForTeam(ctx, "host", "h1", "team-b"); err != nil {
		t.Fatalf("B 队页生成失败: %v", err)
	}
	if _, err := s.GenerateSubjectPageForTeam(ctx, "host", "h1", ""); err != nil {
		t.Fatalf("全局页生成失败: %v", err)
	}

	// ① 队页**只讲本队**。
	pageA, err := repo.GetSubjectPage(ctx, db, "host", "h1", "team-a")
	if err != nil || pageA == nil {
		t.Fatalf("取不到 A 队页: %v", err)
	}
	if !strings.Contains(pageA.Content, "A 队事实") {
		t.Errorf("A 队页应含 A 队事实: %q", pageA.Content)
	}
	if strings.Contains(pageA.Content, "B 队事实") {
		t.Errorf("A 队页混进了 B 队事实（跨队泄漏）: %q", pageA.Content)
	}
	if strings.Contains(pageA.Content, "全局事实") {
		t.Errorf("A 队页混进了全局事实（全局事实归全局页）: %q", pageA.Content)
	}

	// ② 全局页**只讲全局事实**。
	pageG, err := repo.GetSubjectPage(ctx, db, "host", "h1", "")
	if err != nil || pageG == nil {
		t.Fatalf("取不到全局页: %v", err)
	}
	if !strings.Contains(pageG.Content, "全局事实") {
		t.Errorf("全局页应含全局事实: %q", pageG.Content)
	}
	if strings.Contains(pageG.Content, "A 队事实") || strings.Contains(pageG.Content, "B 队事实") {
		t.Errorf("全局页混进了队事实（跨队泄漏）: %q", pageG.Content)
	}

	// ③ 注入面：A 队读者看到「全局页 + A 队页」，**看不到 B 队页**。
	digestA := s.SubjectPageDigest(ctx, "h1", "", []string{"team-a"})
	if !strings.Contains(digestA, "A 队事实") {
		t.Errorf("A 队读者的摘要应含 A 队页: %q", digestA)
	}
	if !strings.Contains(digestA, "全局事实") {
		t.Errorf("A 队读者的摘要应含全局页: %q", digestA)
	}
	if strings.Contains(digestA, "B 队事实") {
		t.Errorf("A 队读者的摘要带出了 B 队事实（跨队泄漏）: %q", digestA)
	}

	// ④ 无队读者只看全局页。
	digestNone := s.SubjectPageDigest(ctx, "h1", "", nil)
	if strings.Contains(digestNone, "A 队事实") || strings.Contains(digestNone, "B 队事实") {
		t.Errorf("无队读者的摘要带出了队事实（跨队泄漏）: %q", digestNone)
	}
}

// 事实卡变更 ⇒ **本队**的页置脏（不是全局页、也不是别队的页）。
//
// 为什么钉这条：置脏带错队 ⇒ 该队的页永远不刷新（停在旧版）✓，
// 而症状是「画像内容不更新」⇒ 看着像生成链坏了 ⇒ 根因却在置脏那行的队参数 ✓。
func TestSubjectPageDirtyIsPerTeam(t *testing.T) {
	db := newMemorySvcDB(t)
	if err := db.AutoMigrate(&model.MemorySubjectPage{}); err != nil {
		t.Fatalf("迁移画像表失败: %v", err)
	}
	ctx := context.Background()
	s := NewMemorySvc(db, nil)
	yes := true
	s.mockOverride = &yes

	// 先给两个队各建一条事实并生成一页（生成后都不脏）。
	//
	// ⚠️ 建卡必须走**服务层** ✓：置脏挂在服务层的建卡动作上 ✓
	// ⇒ 直接调 repo 建卡 ⇒ 置脏钩子根本不跑 ✓ ⇒ 用例会「因为另一个机制」绿 ✗。
	for _, team := range []string{"team-a", "team-b"} {
		if _, _, err := s.CreateManual(ctx, MemoryManualInput{
			SubjectKind: model.MemorySubjectHost, Subject: "h1", TeamID: team,
			Kind: "fact", Importance: "high", Assertion: team + " 的事实",
		}, "user"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.GenerateSubjectPageForTeam(ctx, "host", "h1", team); err != nil {
			t.Fatalf("%s 队页生成失败: %v", team, err)
		}
	}

	// A 队来了一条新事实 ⇒ 只该 A 队的页变脏。
	if _, _, err := s.CreateManual(ctx, MemoryManualInput{
		SubjectKind: model.MemorySubjectHost, Subject: "h1", TeamID: "team-a",
		Kind: "fact", Importance: "high", Assertion: "A 队新增事实",
	}, "user"); err != nil {
		t.Fatal(err)
	}

	pageA, _ := repo.GetSubjectPage(ctx, db, "host", "h1", "team-a")
	if pageA == nil || !pageA.Dirty {
		t.Errorf("A 队页应置脏: %+v", pageA)
	}
	pageB, _ := repo.GetSubjectPage(ctx, db, "host", "h1", "team-b")
	if pageB != nil && pageB.Dirty {
		t.Errorf("B 队页不该被 A 队的事实置脏: %+v", pageB)
	}
}
