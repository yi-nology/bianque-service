package contract

// 极小的共享工具（跨簇共用的零依赖实现）。
//
// 为什么在契约包：这些工具被两个以上的簇消费（脱钩写入 ctx、执行超时预算、
// 系统提示防伪包裹、调度上下文注入……），放任何一簇都会让另外的簇反向依赖它。
// 规模纪律：只收**极小**的实现（个位到十行）——契约包一旦开始放实现，
// 就会重新长成杂物袋（internal/service 拆包已验证过这条）。

import (
	"context"
	"github.com/oekit/gormx/tenant"
	"strings"
	"time"

	injectband "github.com/oagentkit/guardx/injectband"
	hdelta "github.com/yi-nology/goagent-kernel/delta"
	hdrain "github.com/yi-nology/goagent-kernel/drain"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func DetachTurnCtx(ctx context.Context, drainTimeout time.Duration) context.Context {
	// 经 Budget 解析：负值原样透传（=不脱钩，关闭轮排水），0 补缺省——
	// v0.17.0 起 DetachCtx 只收 DrainBudget，裸 time.Duration 不再是合法实参。
	return hdrain.DetachCtx(ctx, hdrain.Budget(drainTimeout))
}

// Queue 输入队列面窄接口（排队续跑 + 预算闸）：收尾面与恢复面消费。
//
// 队列簇（queue 子包）只依赖本包与 model/repo——它本身已独立成包，故本接口是
// 「上层看队列」的唯一窗口：方法集按收尾面/恢复面的真实调用面收敛。

// NewDeltaPacer 构造增量节流器（契约单源：agent-harness/delta 内核）。

var NewDeltaPacer = hdelta.New

// DetachedCtx 与编排生命周期无关的短超时写入上下文（取消/停机收敛路径的终态落库专用）。
//
// 为什么在契约包：治理闭环簇与编排簇都要用（终态落库不能被编排 ctx 的取消连坐），
// 它是**跨簇共用的零依赖小工具**（纯 stdlib 五行）——契约包除类型与接口外，
// 也收这类极小的共享实现。

func DetachedCtx() (context.Context, context.CancelFunc) {
	// 批734：编排 detached 面 = 跨会话治理面， WithoutScope（tenant 谓词按「当前
	// 请求用户」过滤，而编排写目标由 sessionID 显式定位、与用户查询面无关；裸
	// ctx 会落 default 桶把终态/恢复/收敛写面全部静默拦成 0 行——rev48 实弹）。
	return context.WithTimeout(tenant.WithoutScope(context.Background()), 5*time.Second)
}

// DetachedFinalizeCtx 终态落库专用上下文（比 DetachedCtx 宽裕）。
//
// ⚠️ **为什么终态落库要更宽**（2026-10-22 生产环境实弹）：`DetachedCtx` 的 5 秒
// 对**短报告**够用，但成功收尾的写序列是「终报落库 → 排队/目标续跑判定 →
// 终态 UPDATE → 回读」共数次 DB RTT；且本轮曾把 **SSE 报告分片下发**（40ms/片，
// 29490 字符 ≈ 169 片 ≈ 6.8 秒）排在终态落库**之前** ⇒ 5 秒预算被展示面吃光
// ⇒ 终态 UPDATE 被 ctx 取消（`context deadline exceeded`）⇒ **会话永久滞留
// running**（终报已落、终态未落、无 session_finished 事件）。
//
// 修法是**双管**（缺一不可）：
//  1. **顺序**：终态落库排在分片下发**之前**（展示面不得排在状态收敛面之前）；
//  2. **预算**：终态落库用本函数（30 秒）——即使前序写序列本身较慢，
//     收敛面也不该被一个固定小预算卡住。
//
// 30 秒的取舍：它是**上限**而非常态耗时（正常终态落库是毫秒级），
// 作用是给「DB 慢 / 竞争激烈」留余量；不影响会话级时限（另由
// `contract.ErrSessionDeadline` 与 shared wall-clock 锚点管）。
func DetachedFinalizeCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(tenant.WithoutScope(context.Background()), 30*time.Second) // 批734 同上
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
	if _, after, ok := strings.CutLast(name, "/"); ok {
		return after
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

var SystemReminder = injectband.Wrap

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
