// 召回截断必须显式（收 agent-harness/memorypipe「裁剪必须说出来」判据，批次五百零三）：
// 静默截断会让模型以为「记忆里只有这些」，而真相是「更多被挤掉了」——被裁掉的
// 那条恰恰可能是否定当前判断的那条，而报告读起来完全正常。
package content

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func TestRecallMarksTruncation(t *testing.T) {
	db := newMemorySvcDB(t)
	ctx := context.Background()
	s := NewMemorySvc(db, nil)
	// 建够超预算的条目：每条 assertion 40 rune × 20 条 ⇒ 远超 memoryRecallBudget。
	for i := 0; i < 20; i++ {
		_, _, err := repo.CreateMemoryAtom(ctx, db, &model.MemoryAtom{
			SubjectKind: model.MemorySubjectHost, Subject: "h9", Kind: "fact", Importance: "low",
			// 断言串必须逐条不同：同串会被 CreateMemoryAtom 判成同一事实的版本链而合并。
			Assertion: fmt.Sprintf("%s#%02d", strings.Repeat("历史结论", 10), i), Status: model.MemoryAtomActive,
			CreatedBy: "user", SourceCaseID: "C-T",
		})
		if err != nil {
			t.Fatalf("建条目 %d: %v", i, err)
		}
	}
	out := s.RecallForTeam(ctx, "h9", "", "")
	if !strings.Contains(out, "未注入") {
		t.Fatalf("预算截断必须显式标注，实得：%q", out)
	}
	// 负对照：预算内全部注入时不加该行（否则每条召回都拖着一条无意义噪音）。
	if _, _, err := repo.CreateMemoryAtom(ctx, db, &model.MemoryAtom{
		SubjectKind: model.MemorySubjectHost, Subject: "h10", Kind: "fact", Importance: "high",
		Assertion: "单条", Status: model.MemoryAtomActive, CreatedBy: "user", SourceCaseID: "C-1",
	}); err != nil {
		t.Fatal(err)
	}
	if got := s.RecallForTeam(ctx, "h10", "", ""); strings.Contains(got, "未注入") {
		t.Fatalf("未截断时不得标注：%q", got)
	}
}
