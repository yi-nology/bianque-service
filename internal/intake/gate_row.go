package intake

import (
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/admission"
	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// admissionLogRow Facts + Decision → 台账行。
//
// would_accept 直接由处置档推出（不以 ignore 为准）：判定已消费全部输入，
// 再存一个「另一种算法」的结论就是第二套判定——本仓反复记录的漂移形态。
func admissionLogRow(f Facts, dec admission.Decision, policyVersion string) *model.AdmissionLog {
	return &model.AdmissionLog{
		Source:        f.Source,
		Scope:         string(f.Scope),
		Actor:         f.Actor,
		Addressed:     f.Addressed,
		Allowlisted:   f.Allowlisted,
		IsBot:         f.IsBot,
		Cell:          string(dec.Cell),
		Disposition:   string(dec.Disposition),
		WouldAccept:   dec.Disposition != admission.DispositionIgnore,
		ReasonCode:    string(dec.Reason),
		PolicyVersion: policyVersion,
		CreatedAt:     time.Now(),
	}
}
