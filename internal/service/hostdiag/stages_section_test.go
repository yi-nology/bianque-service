// 诊断包阶段分布段（批次五百二十）：阶段表的第一处生产消费。
//
// 这批要还的债是「声明了但没接执行体」：批次五百一十三落了 internal/model/stage.go
// 的八阶段纯推导，却**没有任何生产调用方**（只有它自己的用例）。判定核就位而执行体
// 悬空的形态在本仓是要被当成债看的——它让「单一真相」变成一份没人读的文档。
//
// 本文件的四条判据里最要紧的是第三条：它把「basis（喂了哪些输入）」与
// 「undetermined（哪几档不判定）」这对**散文承诺**变成机器可判的事实——
// 若将来给本段补了某个输入却没同步缩小 undetermined，它立刻红。
package hostdiag

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service/servicetest"
)

// openStagesDB 只建会话表（本段只读 bq_session）。
func openStagesDB(t *testing.T) *DiagSvc {
	t.Helper()
	db := servicetest.OpenIsoDB(t)
	if err := db.AutoMigrate(&model.Session{}); err != nil {
		t.Fatalf("建会话表: %v", err)
	}
	return NewDiagSvc(db, "v")
}

// TestStagesSectionEmpty 空库：8 档键齐全且全 0。
//
// 键齐全这一条不是洁癖：前端与排障脚本按阶段名取数，缺一个键就静默少一档，
// 而「改了 AllStages 却忘了同步本段」正是这类漂移的典型入口。
func TestStagesSectionEmpty(t *testing.T) {
	sec := openStagesDB(t).stagesSection(context.Background())
	if e, ok := sec["error"]; ok {
		t.Fatalf("空库查询不应报错: %v", e)
	}
	if got, _ := sec["total"].(int); got != 0 {
		t.Fatalf("空库 total 应为 0, got %d", got)
	}
	counts, ok := sec["counts"].(map[string]int)
	if !ok {
		t.Fatalf("counts 类型不符: %#v", sec["counts"])
	}
	for _, st := range model.AllStages() {
		v, has := counts[string(st)]
		if !has {
			t.Fatalf("counts 缺阶段键 %q（改了 AllStages 却没同步本段）", st)
		}
		if v != 0 {
			t.Fatalf("空库阶段 %q 应为 0, got %d", st, v)
		}
	}
	if len(counts) != len(model.AllStages()) {
		t.Fatalf("counts 有 %d 个键，阶段全集 %d 个——多出来的键没人认领", len(counts), len(model.AllStages()))
	}
}

// TestStagesSectionSemantics 口径与优先级：终态不进统计，且优先级真实生效。
//
// 「优先级真实生效」这条是**反摆设**判据：若有人把 StageOf 换回裸 status 翻译，
// s-asking（running + 待回答）就会被算成 running，needs_answer 归零 ⇒ 红。
func TestStagesSectionSemantics(t *testing.T) {
	svc := openStagesDB(t)
	seed := []struct {
		id, status, question string
		needsReview          bool
	}{
		{"s-running", model.SessionRunning, "", false},
		{"s-asking", model.SessionRunning, "用哪个集群？", false},
		{"s-review", model.SessionRunning, "", true},
		{"s-queued", model.SessionCreated, "", false},
		// 两条终态夹具：一条干净、一条带历史残留（旧问题 + 存疑）。
		// 若去掉终态过滤，它们会被算成 done（2 条），total 立刻变 6。
		{"s-done", model.SessionSucceeded, "", false},
		{"s-failed", model.SessionFailed, "旧问题", true},
	}
	for _, s := range seed {
		row := &model.Session{SessionID: s.id, Status: s.status,
			PendingQuestion: s.question, NeedsReview: s.needsReview}
		if err := svc.db.Create(row).Error; err != nil {
			t.Fatalf("插入会话夹具 %s: %v", s.id, err)
		}
	}

	sec := svc.stagesSection(context.Background())
	if got, _ := sec["total"].(int); got != 4 {
		t.Fatalf("在途会话应为 4（两条终态必须排除）, got %d", got)
	}
	counts := sec["counts"].(map[string]int)
	want := map[string]int{
		string(model.StageRunning):     1,
		string(model.StageNeedsAnswer): 1,
		string(model.StageNeedsReview): 1,
		string(model.StageQueued):      1,
	}
	for k, w := range want {
		if counts[k] != w {
			t.Fatalf("阶段 %q 计数不符: got %d want %d（全量 %#v）", k, counts[k], w, counts)
		}
	}
	if counts[string(model.StageDone)] != 0 {
		t.Fatalf("终态会话不该进统计，done 应为 0, got %d", counts[string(model.StageDone)])
	}
}

// TestStagesUndeterminedMatchesBasis 「判不出来」的声明必须与喂入面一致。
//
// 这是本段唯一的**散文承诺**：undetermined 说「这三档我没喂输入、不作判定」。
// 若将来给本段补了某输入（例如查 pending 审批）却没把 needs_approval 从
// undetermined 移走，那份声明就变成「判得出来却宣称判不出来」——同样是假账。
//
// 判据：拿本段 basis 允许的输入组合去算，凡是**算得出**的档，一律不许出现在
// undetermined 里。
func TestStagesUndeterminedMatchesBasis(t *testing.T) {
	// 与本段 basis 一一对应的输入组合（新增输入时这里必须同步，否则本判据失效——
	// 这正是它要拦的漂移方向）。
	inputs := []model.StageInput{
		{},
		{Status: model.SessionRunning},
		{Status: model.SessionCreated},
		{Status: model.SessionCreated, Queued: true},
		{Status: model.SessionRunning, PendingQuestion: "q"},
		{Status: model.SessionRunning, NeedsReview: true},
		{Status: model.SessionRunning, PendingQuestion: "q", NeedsReview: true, Queued: true},
	}
	reachable := map[string]bool{}
	for _, in := range inputs {
		reachable[string(model.StageOf(in))] = true
	}

	sec := openStagesDB(t).stagesSection(context.Background())
	undet, ok := sec["undetermined"].([]string)
	if !ok {
		t.Fatalf("undetermined 类型不符: %#v", sec["undetermined"])
	}
	if len(undet) == 0 {
		t.Fatal("undetermined 为空：本段只喂了部分输入，不可能八档全判得出")
	}
	for _, name := range undet {
		if reachable[name] {
			t.Fatalf("阶段 %q 被声明为「不作判定」，但本段喂入面就能产出它——"+
				"声明已过期（补了输入却没缩小 undetermined）", name)
		}
	}
	// 反方向：本段算不出的档必须**如实登记**，不许悄悄少报。
	//
	// 少了这一向，undetermined 可以被一路缩到空数组而本用例照样绿——
	// 那正是「只做正方向验证会漏掉的失效」（本仓已记录的门禁失效形态）。
	// done 不在此列：终态被 SQL 口径排除，不是「判不出」而是「不统计」，
	// 混进来会让这两条完全不同的事实合成一条。
	for _, st := range model.AllStages() {
		name := string(st)
		if name == string(model.StageDone) || reachable[name] {
			continue
		}
		found := false
		for _, u := range undet {
			if u == name {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("阶段 %q 本段算不出，却没登记进 undetermined——"+
				"它的 0 会被读成「真的没有」，实际是「没喂输入」", name)
		}
	}
}

// TestStagesSectionErrorNotZero 查询失败不得冒充「零在途」。
//
// 失败与真零在途在运维决策上是相反结论（前者要查，后者是健康），混成同一个
// 数字是静默失真。
func TestStagesSectionErrorNotZero(t *testing.T) {
	svc := openStagesDB(t)
	if err := svc.db.Migrator().DropTable(&model.Session{}); err != nil {
		t.Fatalf("删表造错: %v", err)
	}
	sec := svc.stagesSection(context.Background())
	if _, ok := sec["error"]; !ok {
		t.Fatalf("查询失败必须报 error 而不是给零值, got %#v", sec)
	}
	if _, ok := sec["total"]; ok {
		t.Fatalf("查询失败不该给出 total（0 会被读成「没有在途会话」）: %#v", sec)
	}
}
