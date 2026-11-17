package publish

// 终态事件 Outbox 的投递面（kernel `reconcile.FinalizeStore` #272 收编，批 596）。
//
// 投递 = 同一条 Pub 管线（RedactPayload → 落库 → 广播 → Hub 直投）。
// Outbox 行的 Payload 写入时已经 RedactPayload 脱敏，重投时再走一遍管线是幂等的。
//
// 失败可判：投递走 PubErr（落库失败 ⇒ 返回错误 ⇒ Outbox 行保留待补做）。
// pub 不实现 PubErr（测试桩等）时显式降级为 fire-and-forget 的 Pub——降级必须可见
// （kernel FinalizeGuarantee 同口径），降级形态下「已投递」只按调用成功推定。

import (
	"context"
	"encoding/json"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// errPublisher 可判投递结果的发布面（宿主 *publish.Publisher 实现；测试桩可不实现）。
type errPublisher interface {
	PubErr(sessionID, caseID string, stepID *uint64, typ, level string, payload map[string]any) error
}

// DeliverFinalizeOutbox 幂等补做终态事件投递（kernel FlushFinalizeOutbox 同名语义）。
//
//   - 逐行投递（保序）：一条失败就停在它，不越过它投后面的行；
//   - 投递成功才标记已投递；标记失败行保留（下一轮重投，EventID 稳定幂等）；
//   - 「已投递」= bq_event 落库成功（SSE 回放与审计的持久真相已就位）。
//
// finalize（终态写入现场）与 recovery（恢复循环每轮开始）都调它——补做幂等，
// 两侧同调无害。
func DeliverFinalizeOutbox(ctx context.Context, db *gorm.DB, pub contract.Publisher) (int, error) {
	deliver := func(ev model.FinalizeOutbox) error {
		var payload map[string]any
		if len(ev.Payload) > 0 {
			if err := json.Unmarshal(ev.Payload, &payload); err != nil {
				return err
			}
		}
		if ep, ok := pub.(errPublisher); ok {
			return ep.PubErr(ev.SessionID, ev.CaseID, nil, ev.Type, ev.Level, payload)
		}
		// 显式降级：fire-and-forget（见文件头）。
		pub.Pub(ev.SessionID, ev.CaseID, nil, ev.Type, ev.Level, payload)
		return nil
	}
	return repo.FlushFinalizeOutbox(ctx, db, repo.FinalizeOutboxBatch, deliver)
}
