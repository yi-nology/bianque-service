package writeowner

// 判据面用例。核心纪律：**坏实现必须能被打红**——所以每条用例都对着「门禁真正读取
// 的那个量」断言（表名/列名/写者包/判据码），不断言实现细节（函数名、遍历顺序）。

import (
	"os"
	"path/filepath"
	"testing"
)

// realModelDir 真实 model 包源码目录（测试工作目录 = 本包目录）。
const realModelDir = "../../../internal/model"

// realRoot 仓根。
const realRoot = "../../.."

// writeFile 落一个夹具文件（父目录按需创建）。
func writeFile(t *testing.T, dir, rel, body string) string {
	t.Helper()
	path := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("建夹具目录失败: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("写夹具失败: %v", err)
	}
	return path
}

// scanFixture 在临时目录里落夹具并扫描。
func scanFixture(t *testing.T, files map[string]string) *Scan {
	t.Helper()
	dir := t.TempDir()
	for rel, body := range files {
		writeFile(t, dir, rel, body)
	}
	scan, err := ScanWrites(dir, filepath.Join(realRoot, "internal", "model"))
	if err != nil {
		t.Fatalf("扫描夹具失败: %v", err)
	}
	return scan
}

// TestLoadTableMapFromModelPackage 表名单源来自 model 源码（AST），不是本包硬编码。
func TestLoadTableMapFromModelPackage(t *testing.T) {
	tables, err := LoadTableMap(realModelDir)
	if err != nil {
		t.Fatalf("读 model 表名失败: %v", err)
	}
	if got := tables["Session"]; got != "bq_session" {
		t.Fatalf("Session 的表名 = %q，期望 bq_session", got)
	}
	// 数量兜底：表名解析一旦静默失效（例如 TableName 改成返回变量），扫描面整体
	// 退化成「什么都不认识」而门禁照样绿——所以这里钉住规模。
	if len(tables) < 40 {
		t.Fatalf("只解析出 %d 张表，明显偏少（TableName 解析失效？）", len(tables))
	}
}

// TestScanDetectsChainedModel 单条链上的写点。
func TestScanDetectsChainedModel(t *testing.T) {
	scan := scanFixture(t, map[string]string{
		"pkg/chain.go": `package pkg

func chain(db any) {
	db.Model(&model.Session{}).Where("session_id = ?", "s1").Update("status", "running")
}
`,
	})
	if len(scan.Writes) != 1 {
		t.Fatalf("写点 = %d，期望 1（%+v）", len(scan.Writes), scan.Writes)
	}
	w := scan.Writes[0]
	if w.Table != "bq_session" || w.Column != "status" || w.Form != "update" {
		t.Fatalf("写点 = %+v，期望 bq_session.status [update]", w)
	}
}

// TestScanDetectsBuildThenUse 「先建后用」的变量绑定（repo 层状态迁移的主要写法）。
//
// 这条是**最容易被写漏**的形态：只认同一条链的扫描器会漏掉它，而漏掉的恰好是本仓
// 最关键的那处写点（repo.TransitionSessionStatus）——门禁会「绿着」却毫无牙。
func TestScanDetectsBuildThenUse(t *testing.T) {
	scan := scanFixture(t, map[string]string{
		"pkg/bound.go": `package pkg

func bound(db any, to string) {
	q := db.Model(&model.Session{}).Where("session_id = ?", "s1")
	q.Update("status", to)
}
`,
	})
	if len(scan.Writes) != 1 {
		t.Fatalf("写点 = %d，期望 1（盲区：%v）", len(scan.Writes), scan.Unresolved)
	}
	if got := scan.Writes[0]; got.Table != "bq_session" || got.Column != "status" {
		t.Fatalf("写点 = %+v，期望 bq_session.status", got)
	}
}

// TestScanDetectsUpdatesMapLiteral Updates(map 字面量) 的每个键都算一列。
func TestScanDetectsUpdatesMapLiteral(t *testing.T) {
	scan := scanFixture(t, map[string]string{
		"pkg/m.go": `package pkg

func m(db any) {
	db.Model(&model.Approval{}).Where("id = ?", 1).Updates(map[string]any{"status": "approved", "decided_by": "u1"})
}
`,
	})
	if len(scan.Writes) != 2 {
		t.Fatalf("写点 = %d，期望 2（%+v）", len(scan.Writes), scan.Writes)
	}
	cols := map[string]bool{}
	for _, w := range scan.Writes {
		cols[w.Column] = true
		if w.Table != "bq_approval" {
			t.Fatalf("表名 = %q，期望 bq_approval", w.Table)
		}
	}
	if !cols["status"] || !cols["decided_by"] {
		t.Fatalf("列集合 = %v，期望含 status 与 decided_by", cols)
	}
}

// TestScanSkipsTestFiles 测试文件不参与判定（否则「测试里造状态」会被当成写者漂移）。
func TestScanSkipsTestFiles(t *testing.T) {
	scan := scanFixture(t, map[string]string{
		"pkg/prod.go": `package pkg

func prod(db any) {
	db.Model(&model.Session{}).Update("status", "running")
}
`,
		"pkg/prod_test.go": `package pkg

func inTest(db any) {
	db.Model(&model.Session{}).Update("status", "succeeded")
}
`,
	})
	if len(scan.Writes) != 1 {
		t.Fatalf("写点 = %d，期望 1（测试文件被扫进来了？）", len(scan.Writes))
	}
	if scan.Files != 1 {
		t.Fatalf("解析文件数 = %d，期望 1", scan.Files)
	}
}

// TestScanReportsUnresolved 认不出的写点必须显形（盲区不能静默）。
func TestScanReportsUnresolved(t *testing.T) {
	scan := scanFixture(t, map[string]string{
		"pkg/u.go": `package pkg

func u(db any, cols map[string]any, ctx any) {
	db.Model(&model.Session{}).Updates(cols)
	ctx.Exec("UPDATE bq_session SET status = 1")
}
`,
	})
	if len(scan.Unresolved) != 1 {
		t.Fatalf("盲区 = %d 条，期望 1（%v）", len(scan.Unresolved), scan.Unresolved)
	}
	if len(scan.Writes) != 0 {
		t.Fatalf("可识别写点 = %d，期望 0（结构体 Updates 不该被当成列写入）", len(scan.Writes))
	}
}

// TestScanResolvesMapVariable 局部 map 变量（含条件补键）必须认得出列。
//
// 这是本仓 repo 层状态迁移的主力写法，也是批次五百一十七之前最大的盲区源：
// FinalizeSession / DecideApproval / TransitionStep 三个**已登记列**的关键写点全在这
// 个形态里。只认字面量实参的扫描器把它们判成「认不出列」，等于这几列没有约束。
func TestScanResolvesMapVariable(t *testing.T) {
	scan := scanFixture(t, map[string]string{
		"pkg/mv.go": `package pkg

func mv(db any, to string, extra bool) {
	ups := map[string]any{"status": to}
	if extra {
		ups["next_action"] = "x"
	}
	db.Model(&model.Session{}).Where("id = ?", 1).Updates(ups)
}
`,
	})
	cols := map[string]bool{}
	for _, w := range scan.Writes {
		if w.Table != "bq_session" {
			t.Fatalf("表名 = %q，期望 bq_session", w.Table)
		}
		cols[w.Column] = true
	}
	if !cols["status"] || !cols["next_action"] {
		t.Fatalf("列集合 = %v，期望含 status 与 next_action（条件补键也要算）", cols)
	}
	if len(scan.Unresolved) != 0 {
		t.Fatalf("局部 map 变量不该留盲区：%v", scan.Unresolved)
	}
}

// TestScanResolvesMapHelperColumnSet 列集合由「单 return map 字面量」的 helper 构造。
//
// finalColumns 这类把「列定义」收在 helper 里的写法：列的**定义**在 helper、写点在
// 调用者。两种调用形态（变量中转、直接传调用）都要认。
func TestScanResolvesMapHelperColumnSet(t *testing.T) {
	scan := scanFixture(t, map[string]string{
		"pkg/h.go": `package pkg

func finalCols(r string) map[string]any {
	return map[string]any{"final_report": r}
}

func viaVar(db any, to string) {
	cols := finalCols(to)
	cols["status"] = to
	db.Model(&model.Session{}).Where("id = ?", 1).Updates(cols)
}

func direct(db any, to string) {
	db.Model(&model.Session{}).Where("id = ?", 1).Updates(finalCols(to))
}
`,
	})
	got := map[string]int{}
	for _, w := range scan.Writes {
		got[w.Column]++
	}
	// 两次写调用：viaVar 应给出 status+final_report，direct 应给出 final_report。
	if got["status"] != 1 || got["final_report"] != 2 {
		t.Fatalf("列命中 = %v，期望 status×1 final_report×2", got)
	}
	if len(scan.Unresolved) != 0 {
		t.Fatalf("helper 构造的列集合不该留盲区：%v", scan.Unresolved)
	}
}

// TestScanResolvesModelVariableRow 「先读一行、再按主键写」的行变量形态。
//
// 两种声明（函数内 var / 形参）都要认：只认 &model.X{} 字面量的话，这类写点连**表**
// 都认不出（bq_session_input.status、bq_audit_log.hash 因此恒在盲区）。
func TestScanResolvesModelVariableRow(t *testing.T) {
	scan := scanFixture(t, map[string]string{
		"pkg/row.go": `package pkg

func byVar(db any) {
	var row model.SessionInput
	db.Where("id = ?", 1).First(&row)
	db.Model(&row).Updates(map[string]any{"status": "admitted"})
}

func byParam(db any, row *model.AuditLog) {
	db.Model(row).Update("hash", "h")
}
`,
	})
	got := map[string]string{}
	for _, w := range scan.Writes {
		got[w.Table+"."+w.Column] = w.Pkg
	}
	if _, ok := got["bq_session_input.status"]; !ok {
		t.Fatalf("应认出 bq_session_input.status（var 声明）：%v / 盲区 %v", got, scan.Unresolved)
	}
	if _, ok := got["bq_audit_log.hash"]; !ok {
		t.Fatalf("应认出 bq_audit_log.hash（形参声明）：%v / 盲区 %v", got, scan.Unresolved)
	}
}

// TestScanIgnoresNonGORMArity 元数与 GORM 契约不符的「Update」不是 GORM 写调用。
//
// 把它算成「认不出表的盲区」是噪声，而盲区清单一旦有噪声就没人看了——那等于把盲区
// 重新变成不可见（credentials.Store.Update(ctx, instance, fields, nil) 是活例）。
func TestScanIgnoresNonGORMArity(t *testing.T) {
	scan := scanFixture(t, map[string]string{
		"pkg/arity.go": `package pkg

type store struct{}

func (store) Update(ctx any, instance string, fields any, rev any) error { return nil }

func other(s store, ctx any) {
	s.Update(ctx, "i", nil, nil)
}
`,
	})
	if scan.WriteCalls != 0 {
		t.Fatalf("写调用数 = %d，期望 0（四参 Update 不是 GORM）", scan.WriteCalls)
	}
	if len(scan.Unresolved) != 0 {
		t.Fatalf("不该留盲区：%v", scan.Unresolved)
	}
}

// TestScanFailsOnEmptySurface 扫描面为空即失败：门禁最安静的失效形态是「什么都没扫到
// 然后说没问题」。
func TestScanFailsOnEmptySurface(t *testing.T) {
	dir := t.TempDir()
	if _, err := ScanWrites(dir, filepath.Join(realRoot, "internal", "model")); err == nil {
		t.Fatal("空目录应报错，实际通过（门禁会静默空转）")
	}
}

// TestCheckFlagsUnlistedWriter 写者不在 writers 里即违规。
func TestCheckFlagsUnlistedWriter(t *testing.T) {
	reg := &Registry{Version: 1, Owners: []Owner{{
		Column: "bq_session.status", Writers: []string{"internal/repo"}, Why: "状态机单点",
	}}}
	scan := &Scan{Writes: []Write{
		{Table: "bq_session", Column: "status", Pkg: "internal/repo", File: "a.go", Line: 1},
		{Table: "bq_session", Column: "status", Pkg: "internal/service/session", File: "b.go", Line: 9},
	}}
	got := Check(scan, reg)
	if len(got) != 1 || got[0].Rule != RuleUnlisted {
		t.Fatalf("违规 = %+v，期望 1 条 write-owner-unlisted", got)
	}
	if got[0].Column != "bq_session.status" {
		t.Fatalf("违规列 = %q", got[0].Column)
	}
}

// TestCheckAllowsSubPackages writers 是目录前缀语义。
func TestCheckAllowsSubPackages(t *testing.T) {
	reg := &Registry{Version: 1, Owners: []Owner{{
		Column: "bq_session.status", Writers: []string{"internal/repo"}, Why: "状态机单点",
	}}}
	scan := &Scan{Writes: []Write{
		{Table: "bq_session", Column: "status", Pkg: "internal/repo/sqlite", File: "a.go", Line: 1},
	}}
	if got := Check(scan, reg); len(got) != 0 {
		t.Fatalf("子包应被前缀放行，实际违规 %+v", got)
	}
}

// TestCheckFlagsUnobservedColumn 登记了但一次可识别的写都没有 ⇒ 红（死声明/盲区）。
func TestCheckFlagsUnobservedColumn(t *testing.T) {
	reg := &Registry{Version: 1, Owners: []Owner{{
		Column: "bq_session.status", Writers: []string{"internal/repo"}, Why: "状态机单点",
	}}}
	scan := &Scan{Writes: []Write{
		{Table: "bq_session", Column: "final_report", Pkg: "internal/repo", File: "a.go", Line: 1},
	}}
	got := Check(scan, reg)
	if len(got) != 1 || got[0].Rule != RuleUnobserved {
		t.Fatalf("违规 = %+v，期望 1 条 write-owner-unobserved", got)
	}
}

// TestRegistryRejectsBadSchema 声明自身不合法一律失败（静默降级会让声明变死条文）。
func TestRegistryRejectsBadSchema(t *testing.T) {
	cases := map[string]string{
		"版本不对": `version: 2
owners:
  - column: bq_session.status
    writers: [internal/repo]
    why: x
`,
		"owners 为空": `version: 1
owners: []
`,
		"列名缺表前缀": `version: 1
owners:
  - column: status
    writers: [internal/repo]
    why: x
`,
		"表名非 bq_": `version: 1
owners:
  - column: session.status
    writers: [internal/repo]
    why: x
`,
		"writers 为空": `version: 1
owners:
  - column: bq_session.status
    writers: []
    why: x
`,
		"缺 why": `version: 1
owners:
  - column: bq_session.status
    writers: [internal/repo]
`,
		"重复登记": `version: 1
owners:
  - column: bq_session.status
    writers: [internal/repo]
    why: x
  - column: bq_session.status
    writers: [internal/service/session]
    why: y
`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "wo.yaml")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadRegistry(path); err == nil {
				t.Fatalf("声明应被判非法，实际通过：\n%s", body)
			}
		})
	}
}

// TestRealRepoIsClean 真实仓 × 真实声明必须零违规（否则门禁一上线就恒红）。
func TestRealRepoIsClean(t *testing.T) {
	scan, err := ScanWrites(realRoot, filepath.Join(realRoot, "internal", "model"))
	if err != nil {
		t.Fatalf("扫真实仓失败: %v", err)
	}
	reg, err := LoadRegistry(filepath.Join(realRoot, "docs", "write-owners.yaml"))
	if err != nil {
		t.Fatalf("读声明失败: %v", err)
	}
	if len(scan.Writes) < 100 {
		t.Fatalf("可识别写点只有 %d 处，扫描面明显偏窄（绑定追踪失效？）", len(scan.Writes))
	}
	if got := Check(scan, reg); len(got) != 0 {
		t.Fatalf("真实仓应零违规，实际 %d 处：\n%+v", len(got), got)
	}
	// 登记面兜底：清单被掏空（只剩一条）时上面的「零违规」会轻松成立。
	if len(reg.Owners) < 5 {
		t.Fatalf("登记列只有 %d 条，清单被掏空了？", len(reg.Owners))
	}
}

// TestMainExitCodes 退出码三档：0 通过 / 1 违规 / 2 自身失败。
func TestMainExitCodes(t *testing.T) {
	if rc := Main([]string{"--root", realRoot, "--policy", "docs/write-owners.yaml"}); rc != 0 {
		t.Fatalf("真实仓退出码 = %d，期望 0", rc)
	}
	// 声明缺失 ⇒ 2（不是 0，也不是 1）。
	if rc := Main([]string{"--root", realRoot, "--policy", "docs/does-not-exist.yaml"}); rc != 2 {
		t.Fatalf("声明缺失退出码 = %d，期望 2", rc)
	}
	// 声明合法但扫描面为空 ⇒ 2。
	if rc := Main([]string{"--root", t.TempDir(), "--policy", "../" + "docs/write-owners.yaml"}); rc != 2 {
		t.Fatalf("空扫描面退出码 = %d，期望 2", rc)
	}
}
