// Package intake 入口准入闸（批次五百二十五，方案 §3.2）：
// 把「判定」（admission.Decide）与「落台账」（bq_admission）接成**一次**调用，
// 并按 intake.mode 三档决定这次判定改不改变行为。
//
// 为什么要闸门而不是让每个入口自己调 Decide：本仓的教训是「两处判定必漂」。
// 五个入口各写一遍「调 Decide + 记台账 + 按档位取舍」，第一处照抄时会漏记台账、
// 第二处会把 observe 当成 enforce——而这两种错**都不会报错**，只会让复盘数据
// 悄悄失真。故入口只准调本包的 Admit，判定与记账的配对关系由本包独占。
//
// 三档语义（缺省 legacy，见 conf.IntakeMode 的理由）：
//
//	legacy   不判、不记，放行——与接线前**逐字一致**（唯一的回退开关）
//	observe  判 + 记台账，**行为不变**（放行）——「如果放权会接哪些活」的数据集
//	enforce  判 + 记台账，按处置档放行/拒绝——真正收口
//
// observe 与 enforce 的唯一差异就是放不放行；两者都写台账，因此同一份台账能回答
// 「现在拦了多少」和「强制之前会拦多少」。若 observe 不写台账，它就没有存在理由。
package intake

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/admission"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"gorm.io/gorm"
)

// Mode 入口准入档位。
type Mode string

const (
	// ModeLegacy 不判不记（接线前行为）。**缺省**：新机制必须显式开启。
	ModeLegacy Mode = "legacy"
	// ModeObserve 判 + 记台账，行为不变。
	ModeObserve Mode = "observe"
	// ModeEnforce 判 + 记台账，按处置档收口。
	ModeEnforce Mode = "enforce"
)

// ParseMode 解析配置档位。未知值一律 legacy。
//
// 方向性（与 admission.validate 相反，且必须相反）：判定核遇到非法档位 fail-closed，
// 因为那里错一步是**多放一单**；这里是**行为开关**，写错时最安全的是回到接线前，
// 而不是把所有入口一起收窄——那是线上事故，不是保守。
func ParseMode(s string) Mode {
	switch Mode(s) {
	case ModeObserve:
		return ModeObserve
	case ModeEnforce:
		return ModeEnforce
	}
	return ModeLegacy
}

// Facts 一次入站的事实面（调用方从既有数据填，本包不猜）。
type Facts struct {
	Source string
	Scope  admission.Scope
	Actor  string
	// Addressed 显式点名；Allowlisted 作用域白名单；IsBot 触发者是机器人。
	Addressed   bool
	Allowlisted bool
	IsBot       bool
	// ScopeTakesAllMessages 该作用域是否接收全部消息（只收指派的来源填 false）。
	ScopeTakesAllMessages bool
}

// Result 闸门结论。
type Result struct {
	// Allow 是否放行。legacy/observe 恒 true；enforce 见 Disposition。
	Allow bool
	// Decision 判定结果（legacy 档为零值 —— 没判就是没判，不伪造）。
	Decision admission.Decision
	// Logged 台账是否落成；LogErr 落库失败原因（观测面故障不阻断业务）。
	Logged bool
	LogErr error
	// LogID 台账行 id（接单后回填 session_id 用）。
	LogID uint64
}

// Gate 准入闸。零值或 nil 可用：等于 legacy（放行且不记账）。
type Gate struct {
	mode Mode
	cfg  admission.Config
	db   *gorm.DB
	// policyVersion 命中哪一版授权策略。取函数而不是值：装配期登记与入口判定
	// 之间有启动顺序，值拷贝会把「登记前的空版本」永久钉进台账。
	policyVersion func() string
}

// NewGate 构造。mode 由调用方 ParseMode 归一；cfg 为空 = 矩阵缺省。
func NewGate(mode Mode, cfg admission.Config, db *gorm.DB, policyVersion func() string) *Gate {
	if policyVersion == nil {
		policyVersion = func() string { return "" }
	}
	return &Gate{mode: mode, cfg: cfg, db: db, policyVersion: policyVersion}
}

// DB 台账库句柄（适配器回填用；nil=台账面缺失）。
func (g *Gate) DB() *gorm.DB {
	if g == nil {
		return nil
	}
	return g.db
}

// Mode 当前档位（诊断面/日志用）。
func (g *Gate) Mode() Mode {
	if g == nil {
		return ModeLegacy
	}
	return g.mode
}

// Admit 判定 + 记账 + 取舍，一次完成。
func (g *Gate) Admit(ctx context.Context, f Facts) Result {
	if g == nil || g.mode == ModeLegacy {
		// 不判不记：连 Decide 都不调。调了却不记等于白白多一条无人消费的判定路径，
		// 而「有判定就会被误读成有约束」——这正是本批要避免的假象。
		return Result{Allow: true}
	}
	dec := admission.Decide(admission.Input{
		Scope:                 f.Scope,
		Actor:                 f.Actor,
		Addressed:             f.Addressed,
		Allowlisted:           f.Allowlisted,
		IsBot:                 f.IsBot,
		ScopeTakesAllMessages: f.ScopeTakesAllMessages,
	}, g.cfg)

	row := admissionLogRow(f, dec, g.policyVersion())
	res := Result{Decision: dec}
	if g.db == nil {
		// 台账面缺失：不记，也不报错（观测面缺失不得阻断业务），但 Logged 必须如实
		// 为 false——谎称记了会让诊断面把「没有台账」读成「没有入站」，而这两个
		// 结论的处置方向完全相反。
	} else if err := repo.RecordAdmission(ctx, g.db, row); err != nil {
		res.LogErr = err
	} else {
		res.Logged = true
		res.LogID = row.ID
	}
	// 放行口径：observe 永远放行（它的存在理由就是「不改行为」）。
	res.Allow = g.mode == ModeObserve || dec.Disposition != admission.DispositionIgnore
	return res
}
