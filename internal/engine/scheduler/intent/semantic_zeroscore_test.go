package intent

// SetSemanticFace 阈值语义（批次四百七十二）：0 是合法值=全命中（治理显式 0 的
// 业务语义），防御归一只拦非法区间。旧 `<=0` 归一把显式 0 偷换成缺省 0.5——
// 「0 兼任回落信号」的下游残留（缺省归一已在 settings.govBase 生产者侧完成）。
// 内部包测试直读 semFace.minScore：外部包观测不到存储值，行为面（过线判定）
// 由 settings 侧闭包断言 + golden 路由覆盖。

import (
	"context"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// zeroStub 最小 Embedder 桩（面构建向量维度自洽即可，不参与打分断言）。
type zeroStub struct{}

func (zeroStub) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range out {
		v := make([]float32, 16)
		v[i%16] = 1
		out[i] = v
	}
	return out, nil
}

func (zeroStub) Dim() int { return 16 }

func newRouterForScore(t *testing.T) *IntentRouter {
	t.Helper()
	loaded, err := agents.LoadExperts(agents.SeedFS(), 5)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewIntentRouter(nil, loaded.Reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// 显式 0 存活：不被改写成缺省 0.5。
func TestSemanticFaceKeepsExplicitZeroScore(t *testing.T) {
	r := newRouterForScore(t)
	if err := r.SetSemanticFace(zeroStub{}, 0, ""); err != nil {
		t.Fatal(err)
	}
	face := r.semFace.Load()
	if face == nil {
		t.Fatal("语义面未装配")
	}
	if face.minScore != 0 {
		t.Fatalf("显式 0（全命中）被改写成 %v——0 是合法阈值", face.minScore)
	}
}

// 非法区间仍防御归一到缺省（负值/≥1 不放行）。
func TestSemanticFaceNormalizesIllegalScore(t *testing.T) {
	for _, bad := range []float64{-0.5, 1, 1.5} {
		r := newRouterForScore(t)
		if err := r.SetSemanticFace(zeroStub{}, bad, ""); err != nil {
			t.Fatal(err)
		}
		if got := r.semFace.Load().minScore; got != DefaultSemanticMinScore {
			t.Fatalf("非法阈值 %v 应归一到 %v, got %v", bad, DefaultSemanticMinScore, got)
		}
	}
}
