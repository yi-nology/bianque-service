package session

// session_pause.go 运行暂停/继续（#28 对标 LoopForge LOOP pause/resume）。
//
// 语义：暂停是**协作式**的——API 只落 status=paused，图/链执行引擎在**波次边界**
// （当前波内节点全部跑完后、调度下一波之前）观察到该状态并让行；恢复把状态写回
// running，引擎下一拍（1s DB 轮询）继续同一轮。跨副本天然成立：状态在 DB，执行副本
// 不需要是本进程。暂停不丢任何已完成节点的产物（波次状态在内存里保活）。
//
// 边界：只对 entry=chain（工作流/诊断链）放行——普通对话的执行面是 agentloop 迭代，
// 没有可安全让行的波次边界，接受暂停只会「永远停不住」。

import (
	"context"

	"github.com/oekit/gormx/tenant"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
)

// Pause 暂停工作流运行（幂等：已暂停直接返回）。条件迁移 running→paused，零行按
// 事实重读分类（已被他路收敛 → stale；恰好已 paused → 幂等成功）。
func (s *SessionSvc) Pause(ctx context.Context, sessionID string) (*model.Session, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return nil, err
	}
	if sess.Entry != "chain" {
		return nil, ekiterrors.NewBadRequestError("仅工作流（链式）运行支持暂停；普通对话没有可让行的波次边界")
	}
	switch sess.Status {
	case model.SessionPaused:
		return sess, nil
	case model.SessionRunning:
	default:
		return nil, common.ErrStaleState("仅运行中的工作流可暂停，当前状态：" + sess.Status)
	}
	ok, err := repo.UpdateSessionStatus(ctx, s.db, sessionID, model.SessionRunning, model.SessionPaused)
	if err != nil {
		return nil, err
	}
	if !ok {
		cur, gerr := repo.GetSession(ctx, s.db, sessionID)
		if gerr != nil {
			return nil, gerr
		}
		if cur.Status == model.SessionPaused {
			return cur, nil
		}
		return nil, common.ErrStaleState("会话状态已变化，请刷新后重试")
	}
	s.sched.PublishSessionPaused(sessionID, sess.CaseID)
	got, err := repo.GetSession(ctx, s.db, sessionID)
	return got, err
}

// Resume 继续已暂停的工作流（幂等：running 直接返回——暂停尚未在波次边界生效时
// 用户又点了继续）。条件迁移 paused→running，零行按事实重读分类。
func (s *SessionSvc) Resume(ctx context.Context, sessionID string) (*model.Session, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return nil, err
	}
	switch sess.Status {
	case model.SessionRunning:
		return sess, nil
	case model.SessionPaused:
	default:
		return nil, common.ErrStaleState("仅已暂停的工作流可继续，当前状态：" + sess.Status)
	}
	ok, err := repo.UpdateSessionStatus(ctx, s.db, sessionID, model.SessionPaused, model.SessionRunning)
	if err != nil {
		return nil, err
	}
	if !ok {
		cur, gerr := repo.GetSession(ctx, s.db, sessionID)
		if gerr != nil {
			return nil, gerr
		}
		if cur.Status == model.SessionRunning {
			return cur, nil
		}
		return nil, common.ErrStaleState("会话状态已变化，请刷新后重试")
	}
	s.sched.PublishSessionResumed(sessionID, sess.CaseID)
	got, err := repo.GetSession(ctx, s.db, sessionID)
	return got, err
}
