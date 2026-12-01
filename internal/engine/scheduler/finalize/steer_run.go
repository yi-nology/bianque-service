package finalize

// steer_run.go -- FinalizeSteered rewritten onto kernel steer.Run (M1d).
// Host keeps text (Header / FailReport) and event emission; kernel owns the
// queue-aware Decide + write-order discipline.

import (
	"context"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	kcontract "github.com/yi-nology/goagent-kernel/contract"
	"github.com/yi-nology/goagent-kernel/eventbus"
	ksteer "github.com/yi-nology/goagent-kernel/steer"
)

// steerHeader host title line for the takeover summary (kernel prepends it to
// its mechanical per-step body).
const steerHeader = "## 已按新指令接管"

// steerFailReport host text for the kernel fail arm (queue empty after
// takeover: the takeover input was consumed by the interrupted turn -- fail
// convergence, no empty turn).
const steerFailReport = "## 接管后无可续跑条目\n\n接管输入已被被中断轮消费（或不在队列中），无可续跑条目，会话按失败收敛。可注入新输入重新触发。"

// FinalizeSteered takeover finalization (kernel issue #205 write order:
// arbitrate first, report only on hit; concurrent feeding has exactly one
// winner, the loser stays silent -- no report write, no event).
func (f *Finalizer) FinalizeSteered(ctx context.Context, db *gorm.DB, sess *model.Session) (string, error) {
	store := &steerStore{db: db, sid: sess.SessionID, f: f}
	out, err := ksteer.Run(ctx, store, ksteer.Spec{
		Header:     steerHeader,
		FailReport: steerFailReport,
		Caps:       steerCaps(),
	})
	if err != nil {
		return "", err
	}
	if !out.Hit {
		// 0 rows = another path took over: write nothing, publish nothing.
		return "", nil
	}
	switch out.Status {
	case kcontract.StatusCreated:
		f.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info",
			map[string]any{"status": model.SessionCancelled, "steered": true, "continued": true})
		return model.SessionCreated, nil
	case kcontract.StatusFailed:
		f.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventSessionFinished, "info",
			map[string]any{"status": model.SessionFailed, "steered": true, "continued": false})
		return model.SessionFailed, nil
	}
	return "", nil
}
