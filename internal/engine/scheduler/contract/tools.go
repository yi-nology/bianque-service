package contract

// 极小的共享工具（跨簇共用的零依赖实现）。
//
// 为什么在契约包：这些工具被两个以上的簇消费（脱钩写入 ctx、执行超时预算、
// 系统提示防伪包裹、调度上下文注入……），放任何一簇都会让另外的簇反向依赖它。
// 规模纪律：只收**极小**的实现（个位到十行）——契约包一旦开始放实现，
// 就会重新长成杂物袋（internal/service 拆包已验证过这条）。

import (
	"context"
	"strings"
	"time"

	hdelta "github.com/yi-nology/agent-harness/delta"
	hdrain "github.com/yi-nology/agent-harness/drain"
	"github.com/yi-nology/agent-harness/reminder"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func DetachTurnCtx(ctx context.Context, drainTimeout time.Duration) context.Context {
	return hdrain.DetachCtx(ctx, drainTimeout)
}

// Queue 输入队列面窄接口（排队续跑 + 预算闸）：收尾面与恢复面消费。
//
// 队列簇（queue 子包）只依赖本包与 model/repo——它本身已独立成包，故本接口是
// 「上层看队列」的唯一窗口：方法集按收尾面/恢复面的真实调用面收敛。

type DeltaPacer = hdelta.Pacer

// NewDeltaPacer 构造增量节流器（契约单源：agent-harness/delta 内核）。

var NewDeltaPacer = hdelta.New

// DetachedCtx 与编排生命周期无关的短超时写入上下文（取消/停机收敛路径的终态落库专用）。
//
// 为什么在契约包：治理闭环簇与编排簇都要用（终态落库不能被编排 ctx 的取消连坐），
// 它是**跨簇共用的零依赖小工具**（纯 stdlib 五行）——契约包除类型与接口外，
// 也收这类极小的共享实现。

func DetachedCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}

// ApprovalGateSpec 审批闸门环节参数（plan 提审与链内人工闸门共用同一生命周期骨架，
// 路径差异全部显式在此）。
//
// 放契约包的理由：它是**跨簇方法签名的一部分**（plan 的 RunApprovalGate 收它、
// 编排簇的链闸门造它）——不共享就没法共享方法。

func ApprovalToStep(status string) string {
	switch status {
	case "approved":
		return StepApproved
	case "rejected":
		return StepRejected
	case "expired":
		return StepExpired
	case "cancelled":
		return StepCancelled
	default:
		return StepFailed
	}
}

// ExecutorShortName 执行器短名（去掉路径前缀）——报错文案用。

func ExecutorShortName(name string) string {
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		return name[i+1:]
	}
	return name
}

// Verifier 后验校验面（编目变更落库 + 断点续跑回放 + 执行器装配 + 补救验证）。

func GuideTitles(c *GuideCard) []string {
	if c == nil {
		return nil
	}
	names := make([]string, 0, len(c.Types))
	for _, t := range c.Types {
		names = append(names, t.Title)
	}
	return names
}

var SystemReminder = reminder.Wrap

// pending kinds（决策链词表，宿主资产——内核不认识这些取值）。

func DispatchContextNote(sess *model.Session, dec Decision) string {
	var b strings.Builder
	// 禁复述纪律（批次一百五十七）：模型曾把本段原文复述进报告（展示层 sanitizeReportMd
	// 兜底存量，此处收敛源头行为）。
	b.WriteString("【调度上下文】（结构化补充，仅供分析参考，以用户原始表述为准；禁止原样复述进报告）")
	target := "本机"
	if sess.Cluster != "" {
		target = "K8s 集群 " + sess.Cluster
	} else if sess.Host != "" {
		target = sess.Host
	}
	b.WriteString("\n诊断目标: " + target)
	if st, ok := dec.Slots[SlotTarget]; ok && st.Value != "" {
		b.WriteString("\n目标类型: " + map[string]string{"host": "远程主机", "k8s": "K8s 集群/Pod", "local": "本机"}[st.Value] + "（" + st.Source + "）")
	}
	if st, ok := dec.Slots[SlotStandard]; ok && st.Value != "" {
		b.WriteString("\n症状维度: " + st.Value + "（" + st.Source + "）")
	}
	if dec.Slots.PlanTrue() {
		b.WriteString("\n方案意图: 是（含处置/修复诉求，产出须落到可执行方案）")
	}
	return b.String()
}

func ExecTimeout(d *Deps) time.Duration {
	if r := d.Runner; r != nil {
		return r.ToolTimeout()
	}
	return 0
}

// Compactor 上下文打包面窄接口：编排面（历史装配 / 覆写前折叠 / 报告增量流）与
// 用量面（计价）消费。
//
// 方法集按**真实跨簇调用面**收敛：
//   - DialogueHistory：跨轮对话历史装配（编排面首段消费）；
//   - FoldHistoryOnOverwrite：FinalReport 覆写前折叠旧结论（四路收尾各调一次）；
//   - StreamReportDeltas：定稿报告分片发布（SSE 真打字机）；
//   - PriceOf：按模型名估成本并返回计价状态（用量事件出口）；
//   - CompactNow：手动压缩（页面「立即压缩」，控制台公开面）。
//
// 簇内私有面（压缩环节构造、工具发现精选、阈值常量）**不进接口**。
