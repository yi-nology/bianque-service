// 检索路选择器单测（批三百一十五 R10 对拍面）：三路路由/降级不冒充（mode_used 回显
// 实有路）/非法 mode 拒绝（对拍面静默错路=数据不可信）。
package bianque

import (
	"strings"
	"testing"

	"github.com/oagentkit/rag"
)

func TestSelectKBFace(t *testing.T) {
	kw, kerr := rag.NewLocal(t.TempDir())
	if kerr != nil {
		t.Fatal(kerr)
	}
	// Milvus 面用非 nil 哨兵不可行（类型 *MilvusStore）——选择器只判 nil/非 nil，
	// 这里用真构造失败面留 nil，vector 路的回退分支即测；命中分支由集成面覆盖。
	plane := &KBMeta{Local: kw, Milvus: nil}
	def, derr := rag.NewHybrid(kw, kw) // 形态标签=hybrid（构造只需非 nil 依赖）
	if derr != nil {
		t.Fatalf("NewHybrid 哨兵构造失败: %v", derr)
	}

	// 缺省=装配形态（hybrid）
	kb, used, err := selectKBFace(def, plane, "")
	if err != nil || used != "hybrid" || kb == nil {
		t.Fatalf("缺省路不符: kb=%v used=%q err=%v", kb, used, err)
	}
	_, used, err = selectKBFace(def, plane, "hybrid")
	if err != nil || used != "hybrid" {
		t.Fatalf("hybrid 显式不符: used=%q err=%v", used, err)
	}

	// keyword 路=词料面直选
	kb, used, err = selectKBFace(def, plane, "keyword")
	if err != nil || used != "keyword" || kb != kw {
		t.Fatalf("keyword 路不符: kb=%p used=%q err=%v", kb, used, err)
	}

	// vector 请求但向量面缺席=回落实有路，mode_used 不冒充
	kb, used, err = selectKBFace(def, plane, "vector")
	if err != nil || used != "hybrid" || kb != def {
		t.Fatalf("vector 降级不冒充不符: used=%q err=%v", used, err)
	}

	// 非法 mode 拒绝不猜
	if _, _, err := selectKBFace(def, plane, "fuzzy"); err == nil || !strings.Contains(err.Error(), "非法 mode") {
		t.Fatalf("非法 mode 应拒绝: %v", err)
	}
}
