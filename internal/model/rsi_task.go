// RSI 进化生命周期（M5-C1，spec §7.3）：改进任务从问题到发布/回滚的状态机底座。
//
// 生命周期（闭集）：
//
//	proposed → drafting → verifying → trial → published → observing → published（观察期通过收口）
//	任意未终态 → cancelled；published|observing → rolled_back（回滚）
//	verifying 失败回 drafting（回放验证不通过是修改稿问题，不是任务失败）
//
// 与既有面关系：回放验证复用 M3-C 节点重跑/回放（VerifyEvalRunID 指向 evals 运行）；
// 发布态 LiveHash 为 drift 判定锚（与 M4 工作流版本 drifted 同口径：线上内容哈希 ≠
// 发布哈希 ⇒ 版本核对三态显形）。
//
// 归属：治理域（admin 操作），created_by 仅审计不参与 creator 谓词（目录型）。
package model

import "time"

// RSI 任务状态词表（闭集）。
const (
	RSIStateProposed   = "proposed"
	RSIStateDrafting   = "drafting"
	RSIStateVerifying  = "verifying"
	RSIStateTrial      = "trial"
	RSIStatePublished  = "published"
	RSIStateObserving  = "observing"
	RSIStateRolledBack = "rolled_back"
	RSIStateCancelled  = "cancelled"
)

// 目标类型词表（被改进的资产面）。
const (
	RSITargetExpert = "expert"
	RSITargetSkill  = "skill"
	RSITargetChain  = "chain"
)

// ValidRSITargetKind 目标类型守卫。
func ValidRSITargetKind(k string) bool {
	switch k {
	case RSITargetExpert, RSITargetSkill, RSITargetChain:
		return true
	}
	return false
}

// RSITask 改进任务行（表 bq_rsi_task）。
type RSITask struct {
	ID      uint64 `gorm:"primaryKey" json:"id"`
	Title   string `gorm:"size:200;not null" json:"title"`
	Problem string `gorm:"type:text" json:"problem"` // 问题描述（触发改进的实据）
	// TargetKind/TargetRef 被改进资产（expert/skill 用 slug；chain 用 workflow slug）。
	TargetKind string `gorm:"size:16;not null;index" json:"target_kind"`
	TargetRef  string `gorm:"size:128;not null" json:"target_ref"`
	// DraftRef 修改稿引用（资产版本/pack 版本/修订号；verifying 起必填）。
	DraftRef string `gorm:"size:128" json:"draft_ref,omitempty"`
	// State 生命周期态（见包注释状态机）。
	State string `gorm:"size:16;not null;index" json:"state"`
	// VerifyEvalRunID 回放验证的 eval run（trial 起必填；evals 页消费）。
	VerifyEvalRunID string `gorm:"size:64" json:"verify_eval_run_id,omitempty"`
	// TrialScope 小范围试用范围（team:<slug>|user:<name>|global；trial/published 显形）。
	TrialScope string `gorm:"size:64" json:"trial_scope,omitempty"`
	// PublishedVersion 发布版本标识（资产版本/pack 版本）。
	PublishedVersion string `gorm:"size:64" json:"published_version,omitempty"`
	// LiveHash 发布时刻线上内容哈希（drift 判定锚）。
	LiveHash string `gorm:"size:64" json:"live_hash,omitempty"`
	// RollbackReason 回滚原因（rolled_back 必填，审计人读）。
	RollbackReason string    `gorm:"size:512" json:"rollback_reason,omitempty"`
	CreatedBy      string    `gorm:"size:64" json:"created_by,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func (RSITask) TableName() string { return "bq_rsi_task" }

// rsiTransition 状态机闭集（from → allowed to 集合）。
var rsiTransition = map[string]map[string]bool{
	RSIStateProposed:  {RSIStateDrafting: true, RSIStateCancelled: true},
	RSIStateDrafting:  {RSIStateVerifying: true, RSIStateCancelled: true},
	RSIStateVerifying: {RSIStateTrial: true, RSIStateDrafting: true, RSIStateCancelled: true},
	RSIStateTrial:     {RSIStatePublished: true, RSIStateDrafting: true, RSIStateCancelled: true},
	RSIStatePublished: {RSIStateObserving: true, RSIStateRolledBack: true},
	RSIStateObserving: {RSIStatePublished: true, RSIStateRolledBack: true},
	// rolled_back / cancelled 终态
}

// RSITransitionOK 迁移是否合法（闭集单源）。
func RSITransitionOK(from, to string) bool { return rsiTransition[from][to] }

// RSITerminal 终态判定。
func RSITerminal(state string) bool { return state == RSIStateRolledBack || state == RSIStateCancelled }
