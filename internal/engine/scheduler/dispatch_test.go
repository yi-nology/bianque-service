// 专家调度面单测（专家调度设计 2026-09-24 阶段一）：策略四级回落、错误分类、
// 候选排序（画像优先/无画像退化表序）、调度上下文注入。
package scheduler

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestDispatchPolicyEffective(t *testing.T) {
	// 全缺省：代码缺省（同域 1/不跨域）
	if n, c := (agents.DispatchPolicy{}).Effective(agents.DispatchPolicy{}).Resolved(); n != 1 || c {
		t.Fatalf("缺省应=同域1不跨域: %d %v", n, c)
	}
	// 条目显式覆盖缺省
	n, c := (agents.DispatchPolicy{SameDomainFailover: intPtr(3)}).Effective(agents.DispatchPolicy{}).Resolved()
	if n != 3 || c {
		t.Fatalf("条目覆盖失败: %d %v", n, c)
	}
	// 条目显式关闭改派（0）不被表级覆盖
	n, c = (agents.DispatchPolicy{SameDomainFailover: intPtr(0)}).Effective(agents.DispatchPolicy{SameDomainFailover: intPtr(5)}).Resolved()
	if n != 0 {
		t.Fatalf("条目显式 0 应生效: %d", n)
	}
	// 条目未声明的字段回落表级
	n, c = (agents.DispatchPolicy{}).Effective(agents.DispatchPolicy{CrossDomain: boolPtr(true)}).Resolved()
	if !c {
		t.Fatal("表级 cross_domain 应回落生效")
	}
	// 负数钳 0
	n, _ = (agents.DispatchPolicy{SameDomainFailover: intPtr(-2)}).Resolved()
	if n != 0 {
		t.Fatalf("负数应钳 0: %d", n)
	}
}

func TestDispatchErrorClass(t *testing.T) {
	for _, m := range []string{"context deadline exceeded", "连接 refused", "HTTP 503 unavailable", "dial tcp: connection timeout"} {
		if got := dispatchErrorClass(m); got != "transient" {
			t.Fatalf("%q 应为 transient，得到 %s", m, got)
		}
	}
	for _, m := range []string{"凭证权限不足", "unauthorized", "审批被拒", "命令黑名单拒绝执行", "checksum mismatch"} {
		if got := dispatchErrorClass(m); got != "fatal" {
			t.Fatalf("%q 应为 fatal，得到 %s", m, got)
		}
	}
	if got := dispatchErrorClass("磁盘空间不足"); got != "other" {
		t.Fatalf("普通错误应为 other: %s", got)
	}
}

func TestDispatchContextNote(t *testing.T) {
	sess := &model.Session{Host: "web-01"}
	dec := Decision{Slots: Slots{
		SlotTarget:   {Value: "host", Source: "llm"},
		SlotStandard: {Value: "disk_space", Source: "rule", Evidence: "磁盘"},
	}}
	dec.Slots = withSlot(dec.Slots, SlotPlan, Slot{Value: "true", Source: "keyword-hard", Evidence: "执行"})
	note := dispatchContextNote(sess, dec)
	for _, want := range []string{"诊断目标: web-01", "目标类型: 远程主机（llm）", "症状维度: disk_space", "方案意图: 是"} {
		if !strings.Contains(note, want) {
			t.Fatalf("调度上下文缺 %q: %s", want, note)
		}
	}
	// 集群目标优先展示
	sess2 := &model.Session{Cluster: "106"}
	if n2 := dispatchContextNote(sess2, Decision{}); !strings.Contains(n2, "K8s 集群 106") {
		t.Fatalf("集群目标渲染失败: %s", n2)
	}
}

func intPtr(v int) *int    { return &v }
func boolPtr(v bool) *bool { return &v }
