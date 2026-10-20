// 专家调度面单测（专家调度设计 2026-09-24 阶段一）：策略四级回落、错误分类、
// 候选排序（画像优先/无画像退化表序）、调度上下文注入。
package experts

import (
	"errors"
	"fmt"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/agent-harness/toolfail"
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
	n, _ = (agents.DispatchPolicy{SameDomainFailover: intPtr(0)}).Effective(agents.DispatchPolicy{SameDomainFailover: intPtr(5)}).Resolved()
	if n != 0 {
		t.Fatalf("条目显式 0 应生效: %d", n)
	}
	// 条目未声明的字段回落表级
	_, c = (agents.DispatchPolicy{}).Effective(agents.DispatchPolicy{CrossDomain: boolPtr(true)}).Resolved()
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
		if got := dispatchErrorClass(errors.New(m)); got != "transient" {
			t.Fatalf("%q 应为 transient，得到 %s", m, got)
		}
	}
	for _, m := range []string{"凭证权限不足", "unauthorized", "审批被拒", "命令黑名单拒绝执行", "checksum mismatch"} {
		if got := dispatchErrorClass(errors.New(m)); got != "fatal" {
			t.Fatalf("%q 应为 fatal，得到 %s", m, got)
		}
	}
	if got := dispatchErrorClass(errors.New("磁盘空间不足")); got != "other" {
		t.Fatalf("普通错误应为 other: %s", got)
	}
}

// error 链优先判定（批次三百五十三）：链上有类型时读类型，无类型时回落文本。
//
// 回归保护两件事：
//  1. 链上有 *Failure → 分类由它决定，**即使文本里没有对应关键词**（这正是
//     「生产者给类型、消费方读类型」的收益：判定不再受文案影响）。
//  2. 链上无类型 → 文本兜底逐字不变（阶段一以来的行为不得塌方）。
func TestDispatchErrorClassErrorChainFirst(t *testing.T) {
	// 链上有类型：文本无任何关键词，仍应判出 transient。
	typed := fmt.Errorf("运行失败: %w", toolfail.ClassifyAs(toolfail.ClassTransient, errors.New("连接被重置")))
	if got := dispatchErrorClass(typed); got != "transient" {
		t.Fatalf("链上 transient 应判 transient，得到 %s", got)
	}
	// 链上有类型：文本无关键词，应判出 fatal。
	typedFatal := fmt.Errorf("运行失败: %w", toolfail.ClassifyAs(toolfail.ClassPermissionDenied, errors.New("acl")))
	if got := dispatchErrorClass(typedFatal); got != "fatal" {
		t.Fatalf("链上 permission_denied 应判 fatal，得到 %s", got)
	}
	// 链上无类型：文本兜底仍生效（阶段一行为不得塌方）。
	if got := dispatchErrorClass(errors.New("dial tcp: connection timeout")); got != "transient" {
		t.Fatalf("无类型时文本兜底应判 transient，得到 %s", got)
	}
	// nil 输入不炸。
	if got := dispatchErrorClass(nil); got != "other" {
		t.Fatalf("nil 应为 other，得到 %s", got)
	}
}

// 数字状态码的词边界回归（批次三百四十六）：裸 Contains("403") 会被字节数/行号/PID
// 里的更长数字误命中，而 runner 会把工具原始输出片段（%.600s）拼进错误消息再交给
// 本判定——误判会让瞬态跨域兜底被错误抑制，或让普通失败白烧一次跨域改派。
func TestDispatchErrorClassStatusCodeWordBoundary(t *testing.T) {
	// 误命中形态：状态码只是更长数字的一部分，一律不应命中
	for _, m := range []string{
		"…【输出超预算已截断：省略中段 4032 字节（全长 524288）…",
		"读取 40320 字节失败",
		"第 4013 行解析出错",
		"进程 5041 退出",
	} {
		if got := dispatchErrorClass(errors.New(m)); got != "other" {
			t.Fatalf("%q 含更长数字不应命中状态码，得到 %s", m, got)
		}
	}
	// 真命中形态：独立成词的状态码仍须命中（回归保护，防修过头）
	for _, m := range []string{"HTTP 403", "HTTP 401", "status=503", "HTTP 429"} {
		want := "fatal"
		if strings.Contains(m, "503") || strings.Contains(m, "429") {
			want = "transient"
		}
		if got := dispatchErrorClass(errors.New(m)); got != want {
			t.Fatalf("%q 应为 %s，得到 %s", m, want, got)
		}
	}
}

func TestDispatchContextNote(t *testing.T) {
	sess := &model.Session{Host: "web-01"}
	dec := contract.Decision{Slots: contract.Slots{
		contract.SlotTarget:   {Value: "host", Source: "llm"},
		contract.SlotStandard: {Value: "disk_space", Source: "rule", Evidence: "磁盘"},
	}}
	dec.Slots = contract.WithSlot(dec.Slots, contract.SlotPlan, contract.Slot{Value: "true", Source: "keyword-hard", Evidence: "执行"})
	note := contract.DispatchContextNote(sess, dec)
	for _, want := range []string{"诊断目标: web-01", "目标类型: 远程主机（llm）", "症状维度: disk_space", "方案意图: 是"} {
		if !strings.Contains(note, want) {
			t.Fatalf("调度上下文缺 %q: %s", want, note)
		}
	}
	// 集群目标优先展示
	sess2 := &model.Session{Cluster: "106"}
	if n2 := contract.DispatchContextNote(sess2, contract.Decision{}); !strings.Contains(n2, "K8s 集群 106") {
		t.Fatalf("集群目标渲染失败: %s", n2)
	}
}

func intPtr(v int) *int    { return &v }
func boolPtr(v bool) *bool { return &v }
