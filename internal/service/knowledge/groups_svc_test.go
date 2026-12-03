package knowledge

// 知识组治理台（A2）与案例提升（A3）判据（批次四百四十九）。
//
// 钉的是**组键语义**与**折叠/提升的行为边界**——两组最容易出事的地方：
//
//  1. 组键必须与飞轮饱和闸**同口径**（internal/kbgroup 单源）：键漂移 ⇒ 治理台
//     把不同组当同组（误删）或同组当不同组（漏删）。
//  2. 折叠语义：保最新删其余，且**至少保留一条**——全删不是折叠是清空。
//  3. 提升：只允许提升**案例**（手册→手册无意义），且同名手册**拒绝**而非覆盖
//     （手册是人工资产，覆盖等于丢内容）。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// timeNow 当前时刻（测试用；不引 time.Now 到多处）。
func timeNow() time.Time { return time.Now() }

// contains 子串包含（读起来比 strings.Contains 直白）。
func contains(s, sub string) bool { return strings.Contains(s, sub) }

// writeCase 造一个案例文件（标题行形态与飞轮归档一致：
// 「# 案例 <caseID>：<用户输入>」）。
func writeCase(t *testing.T, dir, name, title string) string {
	t.Helper()
	p := filepath.Join(dir, "cases", name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	content := "# 案例 " + name + "：" + title + "\n\n- 会话：s1（入口 a，主机 h）\n- 状态：succeeded\n\n## 处理报告\n\n正文内容\n"
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("写案例失败: %v", err)
	}
	return p
}

// TestGroupsOfGroupKeySemantics 组键口径：同用户输入的案例归一组，
// 不同输入分不同组；组键取自 kbgroup（去空白+小写）。
func TestGroupsOfGroupKeySemantics(t *testing.T) {
	dir := t.TempDir()
	writeCase(t, dir, "c1.md", "OOM 排查")
	writeCase(t, dir, "c2.md", "OOM 排查") // 同输入⇒同组
	writeCase(t, dir, "c3.md", "oom排查")  // 大小写+空格差异⇒同组（kbgroup 口径）
	writeCase(t, dir, "c4.md", "磁盘告警")   // 不同输入⇒不同组

	view := GroupsOf(dir, 5)
	if view.TotalGroups != 2 {
		t.Fatalf("组数应=2: %d（%+v）", view.TotalGroups, view.Groups)
	}
	if view.TotalCases != 4 {
		t.Fatalf("案例数应=4: %d", view.TotalCases)
	}
	// 组键归一化后「OOM 排查」与「oom排查」同键。
	found := false
	for _, g := range view.Groups {
		if g.Key == "oom排查" {
			found = true
			if g.Cases != 3 {
				t.Fatalf("同键组应有 3 个案例: %d", g.Cases)
			}
		}
	}
	if !found {
		t.Fatalf("未找到归一化组键 oom排查: %+v", view.Groups)
	}
}

// TestGroupsOfTitleIsUserInput 组标题用**用户输入段**而非案例 id 前缀——
// 治理者要看的是「用户当时说了什么」，「案例 0930-7vfs：」这类 id 前缀无意义
// （目视复核发现：标题被 id 淹没，真正有用的输入被挤到副行且被截断）。
func TestGroupsOfTitleIsUserInput(t *testing.T) {
	dir := t.TempDir()
	writeCase(t, dir, "c1.md", "执行健康自检两步命令")
	view := GroupsOf(dir, 5)
	if len(view.Groups) != 1 {
		t.Fatalf("应=1 组: %+v", view.Groups)
	}
	if view.Groups[0].Title != "执行健康自检两步命令" {
		t.Fatalf("组标题应是用户输入段: %q", view.Groups[0].Title)
	}
	// 键仍是归一化形态（标题与键同源同处，不各持一份冒号解析规则）。
	if view.Groups[0].Key != "执行健康自检两步命令" {
		t.Fatalf("组键应=归一化输入: %q", view.Groups[0].Key)
	}
}

// TestGroupsOfSaturation 饱和度口径：案例数达上限即饱和（飞轮闸会拦截新归档）。
func TestGroupsOfSaturation(t *testing.T) {
	dir := t.TempDir()
	for i := 1; i <= 3; i++ {
		writeCase(t, dir, "c"+string(rune('0'+i))+".md", "重复输入")
	}
	view := GroupsOf(dir, 3)
	if len(view.Groups) != 1 {
		t.Fatalf("应=1 组: %+v", view.Groups)
	}
	g := view.Groups[0]
	if !g.Saturated {
		t.Fatal("案例数达上限应判饱和")
	}
	if g.Redundant != 2 {
		t.Fatalf("可折叠数应=2（保最新一条）: %d", g.Redundant)
	}
	// cap=0（闸关闭）⇒ 不判饱和。
	view0 := GroupsOf(dir, 0)
	if view0.Groups[0].Saturated {
		t.Fatal("cap=0 时不应判饱和")
	}
}

// TestCollapsePlanKeepsNewest 折叠语义：保最新删其余，且至少保留一条。
func TestCollapsePlanKeepsNewest(t *testing.T) {
	dir := t.TempDir()
	writeCase(t, dir, "old.md", "重复输入")
	writeCase(t, dir, "new.md", "重复输入")
	// 手工改 mtime 让 new 更新。
	oldP := filepath.Join(dir, "cases", "old.md")
	newP := filepath.Join(dir, "cases", "new.md")
	now := timeNow()
	os.Chtimes(oldP, now.Add(-3600), now.Add(-3600))
	os.Chtimes(newP, now, now)

	view := GroupsOf(dir, 5)
	if len(view.Groups) != 1 {
		t.Fatalf("应=1 组: %+v", view.Groups)
	}
	g := view.Groups[0]
	kept, removed := CollapsePlan(g, 1)
	if len(kept) != 1 || kept[0].Name != "new.md" {
		t.Fatalf("应保留最新一条 new.md: %+v", kept)
	}
	if len(removed) != 1 || removed[0].Name != "old.md" {
		t.Fatalf("应折叠掉 old.md: %+v", removed)
	}
	// keep=0 ⇒ 视为 1（至少留一条）。
	kept0, removed0 := CollapsePlan(g, 0)
	if len(kept0) != 1 || len(removed0) != 1 {
		t.Fatalf("keep=0 应等同 keep=1: kept=%d removed=%d", len(kept0), len(removed0))
	}
	// keep >= 组内数 ⇒ 全留、无删除。
	keptAll, removedAll := CollapsePlan(g, 99)
	if len(keptAll) != 2 || len(removedAll) != 0 {
		t.Fatalf("keep 超量应全留: kept=%d removed=%d", len(keptAll), len(removedAll))
	}
}

// TestPromoteCaseStripsScaffold 提升：手册正文剥掉案例脚手架（标题行 + 会话
// 元信息），保留处理报告正文。
func TestPromoteCaseStripsScaffold(t *testing.T) {
	dir := t.TempDir()
	writeCase(t, dir, "c1.md", "OOM 排查")

	res, err := PromoteCase(dir, "cases/c1.md", "oom-manual.md", "")
	if err != nil {
		t.Fatalf("提升失败: %v", err)
	}
	if res.Path != "oom-manual.md" {
		t.Fatalf("落盘路径应=oom-manual.md: %s", res.Path)
	}
	b, err := os.ReadFile(filepath.Join(dir, "oom-manual.md"))
	if err != nil {
		t.Fatalf("读手册失败: %v", err)
	}
	body := string(b)
	if contains(body, "# 案例") {
		t.Fatalf("手册不该含案例标题行: %q", body)
	}
	if contains(body, "- 会话：") || contains(body, "- 状态：") {
		t.Fatalf("手册不该含会话脚手架: %q", body)
	}
	if !contains(body, "处理报告") || !contains(body, "正文内容") {
		t.Fatalf("手册应保留处理报告正文: %q", body)
	}
}

// TestPromoteCaseRejectsDuplicateName 同名手册拒绝（不覆盖——人工资产不能丢）。
func TestPromoteCaseRejectsDuplicateName(t *testing.T) {
	dir := t.TempDir()
	writeCase(t, dir, "c1.md", "OOM 排查")
	if err := os.WriteFile(filepath.Join(dir, "exists.md"), []byte("人工手册"), 0o644); err != nil {
		t.Fatalf("写既有手册失败: %v", err)
	}
	if _, err := PromoteCase(dir, "cases/c1.md", "exists.md", ""); err == nil {
		t.Fatal("同名手册应拒绝")
	}
	// 既有内容不能被改。
	b, _ := os.ReadFile(filepath.Join(dir, "exists.md"))
	if string(b) != "人工手册" {
		t.Fatalf("既有手册内容被改: %q", b)
	}
}

// TestPromoteCaseRejectsNonCase 只能提升案例（手册→手册无意义）。
func TestPromoteCaseRejectsNonCase(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "manual.md"), []byte("# 已有手册\n\n内容\n"), 0o644); err != nil {
		t.Fatalf("写手册失败: %v", err)
	}
	if _, err := PromoteCase(dir, "manual.md", "copy.md", ""); err == nil {
		t.Fatal("非案例源应拒绝提升")
	}
	if _, err := PromoteCase(dir, "cases/none.md", "copy.md", ""); err == nil {
		t.Fatal("源不存在应拒绝")
	}
}

// TestPromoteCaseCustomContent 自定义正文优先于案例正文。
func TestPromoteCaseCustomContent(t *testing.T) {
	dir := t.TempDir()
	writeCase(t, dir, "c1.md", "OOM 排查")
	res, err := PromoteCase(dir, "cases/c1.md", "custom.md", "# 手写手册\n\n精炼内容\n")
	if err != nil {
		t.Fatalf("提升失败: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, res.Path))
	if string(b) != "# 手写手册\n\n精炼内容\n" {
		t.Fatalf("应落自定义正文: %q", b)
	}
}

// TestPromoteCaseRejectsPathTraversal 手册名禁止路径穿越：名被**消毒成基名**
// （与既有新建文档面同款 sanitizeKnowledgeDocName 口径），且绝不写到
// knowledge 根之外。
func TestPromoteCaseRejectsPathTraversal(t *testing.T) {
	dir := t.TempDir()
	writeCase(t, dir, "c1.md", "OOM 排查")
	res, err := PromoteCase(dir, "cases/c1.md", "../evil.md", "内容")
	if err != nil {
		t.Fatalf("提升应成功（名被消毒）: %v", err)
	}
	if res.Path != "evil.md" {
		t.Fatalf("路径穿越应被消毒成基名: %s", res.Path)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "evil.md")); err == nil {
		t.Fatal("不得写到 knowledge 根之外")
	}
	// 绝对路径同样被消毒。
	res2, err := PromoteCase(dir, "cases/c1.md", "/etc/passwd", "内容")
	if err != nil {
		t.Fatalf("提升应成功（名被消毒）: %v", err)
	}
	if res2.Path != "passwd.md" {
		t.Fatalf("绝对路径应被消毒成基名: %s", res2.Path)
	}
}

// TestListDocsPackSource 包知识来源派生：packs/<pack>/ 下的文档标 Source=pack，
// 且不参与案例组（组键来自案例标题格式）。
func TestListDocsPackSource(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "packs", "kylin-insight", "a.md")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("# KylinInsight 指标\n\n正文\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	docs := ListDocs(dir)
	var found *DocEntry
	for i := range docs {
		if docs[i].Path == "packs/kylin-insight/a.md" {
			found = &docs[i]
		}
	}
	if found == nil {
		t.Fatalf("未列出包知识: %+v", docs)
	}
	if found.Source != "pack" || found.Pack != "kylin-insight" {
		t.Fatalf("来源派生错误: %+v", found)
	}
	if found.Group != "" {
		t.Fatalf("包知识不应有案例组键: %q", found.Group)
	}
}
