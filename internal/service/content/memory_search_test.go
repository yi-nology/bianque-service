// 记忆语义检索测试（批次一百九十五 R1）：余弦计算、双轨归并（语义+词面并集去重）、
// embedder 缺席/失败旁路（包含匹配兜底）。
package content

import (
	"context"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func TestCosine(t *testing.T) {
	if got := cosine([]float32{1, 0}, []float32{1, 0}); got < 0.99 {
		t.Fatalf("同向应≈1: %v", got)
	}
	if got := cosine([]float32{1, 0}, []float32{0, 1}); got > 0.01 {
		t.Fatalf("正交应≈0: %v", got)
	}
	if got := cosine([]float32{1, 0}, []float32{-1, 0}); got > -0.99 {
		t.Fatalf("反向应≈-1: %v", got)
	}
	if got := cosine([]float32{1}, []float32{1, 0}); got != 0 {
		t.Fatalf("维度不齐应=0: %v", got)
	}
}

func TestParseVec(t *testing.T) {
	if parseVec("") != nil || parseVec("not-json") != nil || parseVec(`[]`) != nil {
		t.Fatal("空/坏数据应 nil")
	}
	if v := parseVec(`[1,2]`); len(v) != 2 || v[0] != 1 {
		t.Fatalf("合法解析不符: %v", v)
	}
}

func TestMemorySearchDualTrack(t *testing.T) {
	// 向量约定：文本含「磁盘」→ [1,0]；含「内存」→ [0,1]（正交，语义轨可分）。
	embedder := func(ctx context.Context, text string) ([]float32, error) {
		if strings.Contains(text, "磁盘") {
			return []float32{1, 0}, nil
		}
		if strings.Contains(text, "内存") {
			return []float32{0, 1}, nil
		}
		return []float32{0.7, 0.7}, nil
	}
	db := newMemorySvcDB(t)
	svc := NewMemorySvc(db, nil)
	svc.SetEmbedder(embedder)

	ctx := context.Background()
	disk := &model.MemoryAtom{SubjectKind: model.MemorySubjectHost, Subject: "h1",
		Assertion: "磁盘满导致写入失败", Kind: "fact", Importance: "high", Status: model.MemoryAtomActive, CreatedBy: "user"}
	svc.embedAtom(ctx, disk)
	if disk.Embedding == "" {
		t.Fatal("embedAtom 未存向量")
	}
	if _, _, err := repo.CreateMemoryAtom(ctx, db, disk); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repo_tCreate(ctx, svc, "h1", "内存OOM已扩容"); err != nil {
		t.Fatal(err)
	}

	// 语义查询「存储容量不足」：词面 token 与两卡均无精确包含（「磁盘」「内存」都不在
	// query 里），仅语义轨（存储≈磁盘 [0.7,0.7]·[1,0]≈0.82）能命中 disk 卡。
	st := svc.SearchTool()
	it, ok := st.(tool.InvokableTool)
	if !ok {
		t.Fatal("memory_search 应为 InvokableTool")
	}
	out, err := it.InvokableRun(ctx, `{"query":"存储容量不足的过往记录","subject":"h1"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "磁盘满") {
		t.Fatalf("语义轨应命中 disk 卡（存储≈磁盘）: %s", out)
	}

	// embedder 缺席（旁路）：同查询词面无命中 → 空结果不报错（包含匹配兜底形态）
	svc2 := NewMemorySvc(newMemorySvcDB(t), nil)
	st2 := svc2.SearchTool().(tool.InvokableTool)
	out2, err := st2.InvokableRun(ctx, `{"query":"存储容量不足的过往记录","subject":"h1"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out2, "未检索到") {
		t.Fatalf("旁路应回落词面（无命中）: %s", out2)
	}
}

// repo_tCreate 经 CreateFromEvent 建卡（走 embedAtom 挂点二）。
func repo_tCreate(ctx context.Context, svc *MemorySvc, subject, assertion string) (*model.MemoryAtom, bool, error) {
	return svc.CreateFromEvent(ctx, model.MemorySubjectHost, subject, assertion, "")
}
