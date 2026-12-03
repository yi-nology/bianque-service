// session_mandate.go 唤醒时的授权重校验（批次五百二十六，方案 §3.3）。
//
// # 为什么这是本批最重要的一处接线
//
// 会话被人的消息唤醒时，此前**没有任何重校验点**：规则收紧之后，昨天按旧规则接下的
// 活今天照样继续跑，而系统对此一无所知。§3.3 的三件事在这里落地：唤醒前按**今天的**
// 策略重校验、不成立就保持结束并把消息退回入口、并把这件事落成事件（不静默）。
//
// 三条取舍（都是「不伪造结论」的方向）：
//
//	没有快照 ⇒ 放行 + 事件 mandate_weak。存量会话与非接单入口本来就没有快照；
//	凭「没有快照」拒唤醒会把大量正常追问一起废掉，那不是保守，是把新机制当开关。
//
//	observe 档接的单（strength=ignore）⇒ 放行 + 事件。observe 的定义就是「判定但不改
//	行为」；在这里拦下来等于把它变成事实上的 enforce。
//
//	读快照出错 ⇒ 放行 + 事件（载荷带错误）。数据库抖动不该表现为「用户追问被拒」，
//	但也不能当没发生——事件就是那条账。
package session

import (
	"context"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
	"git.enjoye.top/enjoydream/bianque/internal/mandate"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/policyver"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
)

// 事件类型单源回填（批728）：常量定义移至 internal/engine/events/kinds.go（owned 区，
// 与本仓其他自有事件同一单源——此前 service 层手写常量绕过单源，前端 eventkinds 词表
// 缺这两条，帧落 unknown 桶=批727 控制台「未知事件」芯片）。此处保留别名引用，
// 消费方按既有名零改动。
const (
	// EventMandateRevoked 唤醒被重校验拒绝（已落吊销）。
	EventMandateRevoked = events.KindMandateRevoked
	// EventMandateWeak 放行了，但该会话的授权依据缺失或本就为 ignore（显形）。
	EventMandateWeak = events.KindMandateWeak
)

// recheckMandate 唤醒前的授权重校验。返回 (回投文案, 是否拒绝)。
//
// 拒绝时**先吊销再返回**：吊销是事实（这条授权按今天的规则不成立），若只拒这一次
// 唤醒而不落吊销，下一条消息会重新走一遍判定，且诊断面永远看不出「这个会话的授权
// 已经废了」。
func (s *SessionSvc) recheckMandate(ctx context.Context, sess *model.Session) (string, bool) {
	m, err := repo.GetMandate(ctx, s.db, "session", sess.SessionID)
	if err != nil {
		s.emitMandateEvent(ctx, sess, EventMandateWeak, map[string]any{
			"outcome": "read_error", "error": err.Error(),
			"note": "授权快照读取失败，按无快照处理（放行并留痕）",
		})
		return "", false
	}

	dec := mandate.Recheck(m, policyver.Current().Surface)
	if dec.Allow {
		if dec.Outcome != mandate.OutcomeOK {
			s.emitMandateEvent(ctx, sess, EventMandateWeak, map[string]any{
				"outcome": string(dec.Outcome), "note": dec.Note,
			})
		}
		return "", false
	}

	reason := model.MandateRevokePolicyChanged
	if dec.Outcome == mandate.OutcomeCorrupt {
		reason = model.MandateRevokeCorrupt
	}
	if _, err := repo.RevokeMandate(ctx, s.db, "session", sess.SessionID, reason, time.Now()); err != nil {
		// 吊销失败不改变本次判定方向（本授权已被判为不成立）；但必须显形。
		s.emitMandateEvent(ctx, sess, EventMandateWeak, map[string]any{
			"outcome": "revoke_failed", "error": err.Error(), "note": dec.Note,
		})
	}
	payload := map[string]any{"outcome": string(dec.Outcome), "reason": reason, "note": dec.Note}
	if len(dec.Changed) > 0 {
		changed := make([]string, 0, len(dec.Changed))
		for _, f := range dec.Changed {
			changed = append(changed, string(f))
		}
		payload["changed"] = changed
	}
	s.emitMandateEvent(ctx, sess, EventMandateRevoked, payload)
	return "授权已失效，本轮不再续跑：" + dec.Note, true
}

// emitMandateEvent 落一条授权面事件（无 bus 广播：只落库 + 可被诊断面读到）。
func (s *SessionSvc) emitMandateEvent(ctx context.Context, sess *model.Session, typ string, payload map[string]any) {
	common.PublishEvent(s.db, nil, sess.SessionID, sess.CaseID, nil, typ, "warn", payload, nil)
}
