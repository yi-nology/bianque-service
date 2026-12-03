// im_gate.go — 入口准入闸的 IM 适配（批次五百二十五，方案 §3.2）。
//
// 事实面每一格都从既有数据取，不新造信号：
//
//	Scope            im_group（群聊与单聊同属「IM 入口」这一个作用域）
//	Actor            msg.Sender（通道侧发送者；空 = 该通道没给发送者）
//	Addressed        ChatType == p2p —— 私聊天然是「对着 bot 说的」
//	Allowlisted      true —— 通道已被治理面接上（bq_im_channel 行 / 回环已注册）
//	ScopeTakesAll    true —— IM 通道收全部消息，不是只收指派
//
// 「白名单」的粒度就是**通道**，本仓没有 per-sender 白名单；编一个出来等于凭空造
// 授权面（而假信号比没有信号更坏：它会让复盘得出「这个人被拒过」的假结论）。
// 所以 enforce 档真实的收窄手段是配 listed_unaddressed=ignore（群聊不点名不接）。
package im

import (
	"context"
	"encoding/json"

	"git.enjoye.top/enjoydream/bianque/internal/admission"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	channel "git.enjoye.top/enjoydream/bianque/internal/im"
	"git.enjoye.top/enjoydream/bianque/internal/intake"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/policyver"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"gorm.io/gorm"
)

// NewIntakeGateFromConf 装配期构造（production 入口）：档位与三格取 conf 单源，
// 策略版本取 policyver 的单源快照（**函数**而不是值——装配早于规则登记时，
// 值拷贝会把空版本永久钉进台账）。
func NewIntakeGateFromConf(cfg *conf.Config, db *gorm.DB) channel.IntakeGate {
	if cfg == nil {
		return nil
	}
	mode := intake.ParseMode(cfg.IntakeMode())
	if mode == intake.ModeLegacy {
		// 缺省档不装配：装了也是每次空转，而「装配了」会让读代码的人以为闸在生效。
		return nil
	}
	gate := intake.NewGate(mode,
		admission.Config{
			ListedUnaddressed:   admission.Disposition(cfg.Intake.Matrix.ListedUnaddressed),
			UnlistedAddressed:   admission.Disposition(cfg.Intake.Matrix.UnlistedAddressed),
			UnlistedUnaddressed: admission.Disposition(cfg.Intake.Matrix.UnlistedUnaddressed),
		}, db, func() string { return policyver.Current().Version.String() })
	return NewIntakeGate(gate)
}

// NewIntakeGate 构造 IM 侧适配。nil 闸 = 恒放行（不判）。
func NewIntakeGate(g *intake.Gate) channel.IntakeGate {
	if g == nil || g.Mode() == intake.ModeLegacy {
		// legacy 档不装配：装上去也是每次调用多一层空转，而「装配了」会让
		// 后续读代码的人以为闸在生效——档位与装配面必须一致。
		return nil
	}
	return &intakeAdapter{gate: g, db: g.DB()}
}

type intakeAdapter struct {
	gate *intake.Gate
	db   *gorm.DB
}

func (a *intakeAdapter) AdmitInbound(ctx context.Context, msg channel.InboundMessage) channel.IntakeVerdict {
	res := a.gate.Admit(ctx, intake.Facts{
		Source:                msg.Channel,
		Scope:                 admission.ScopeIMGroup,
		Actor:                 msg.Sender,
		Addressed:             msg.ChatType == "p2p",
		Allowlisted:           true,
		ScopeTakesAllMessages: true,
	})
	// 强度存判定**原话**（explicit/inferred/ignore），不翻译成「有权/无权」：
	// 翻译就是第二个判定。observe 档会把 ignore 格也接下，快照如实记 ignore。
	v := channel.IntakeVerdict{
		Allow:    res.Allow,
		LogID:    res.LogID,
		Strength: string(res.Decision.Disposition),
		Basis:    "admission:" + string(res.Decision.Cell),
		Scope:    scopeSnapshot(msg),
	}
	if !res.Allow {
		v.Reason = intake.RefuseText(res.Decision)
	}
	return v
}

// scopeSnapshot 作用域快照（只留证，不参与判定；不含消息正文——台账不存内容）。
func scopeSnapshot(msg channel.InboundMessage) string {
	b, err := json.Marshal(map[string]string{
		"source": msg.Channel, "scope": string(admission.ScopeIMGroup), "chat_type": msg.ChatType,
	})
	if err != nil {
		return ""
	}
	return string(b)
}

// OnAccepted 接单落地：回填台账 session_id + 立授权快照（§3.3）。
//
// 两件事同钩子的理由：它们都是「接单已成事实」之后的记账，且都必须用同一个会话 id。
// 快照**只登记准入面**（本授权由准入判定派生），这样改角色矩阵不会连坐它——
// 方案 §3.3 判据 1「只影响受影响的」就落在这个面清单上。
func (a *intakeAdapter) OnAccepted(ctx context.Context, v channel.IntakeVerdict, sessionID string) error {
	var firstErr error
	if err := repo.BackfillAdmissionSession(ctx, a.db, v.LogID, sessionID); err != nil {
		firstErr = err
	}
	if sessionID == "" {
		return firstErr
	}
	// 已有快照（追问同一会话）⇒ 不动：不可变，扩大范围只能是新会话。
	if existing, err := repo.GetMandate(ctx, a.db, "session", sessionID); err == nil && existing != nil {
		return firstErr
	}
	surf := policyver.Current().Surface
	// 只钉 admission 单面是**故意的**（批717/718 裁定）：Recheck 按「快照登记的面」
	// 逐块比——没登记的面不因变更失效（部分快照=设计语义）。会话授权只依赖准入面，
	// 改用全量面序列化会把会话单绑到所有面的变更上（更严=行为变更，非等价收编）。
	facets, err := json.Marshal(map[string]string{
		string(policyver.FacetAdmission): surf.FacetVersions()[policyver.FacetAdmission].String(),
	})
	if err != nil {
		return firstErr
	}
	if err := repo.GrantMandate(ctx, a.db, &model.Mandate{
		SubjectKind: "session", SubjectID: sessionID,
		Strength: v.Strength, Basis: v.Basis, ScopeJSON: v.Scope,
		PolicyVersion: policyver.Current().Version.String(),
		FacetsJSON:    string(facets),
	}); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}
