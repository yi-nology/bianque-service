// 历史运行回放（#19 残留）：以**当前配置**重跑一条历史会话的首条输入，产出成对样本
// （源运行 vs 回放运行）供评测/RSI 对比。
//
// 语义边界：
//   - 只复制**输入与目标**（entry/host/cluster/pinned_expert/policy_mode），资产版本取
//     当前线上版本——这正是「换新参数重跑」的意图；
//   - 回放运行是**新会话**（新 session_id），原会话/产物不动；
//   - 源会话目标待确认（TargetPending）时按原形态留空目标，让反问卡照常出现；
//   - 权限沿会话管理面（handler manageGuard），新会话归属回放发起人。
package session

import (
	"context"
	"strings"

	"github.com/oekit/gormx/tenant"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

// tenant:iso 源会话可见性由 handler manageGuard（属主/admin）判定；新会话经
// Create/admitSessionPolicy 归属回放发起人——本方法不跨租户读列表，只按 session_id 定点复制。
//
// Replay 回放历史会话（inputOverride 空=用源会话首条 user_input）。
func (s *SessionSvc) Replay(ctx context.Context, v identity.Viewer, sourceSessionID, inputOverride string) (*model.Session, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	src, err := repo.GetSession(ctx, s.db, strings.TrimSpace(sourceSessionID))
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(inputOverride)
	if text == "" {
		text, err = repo.FirstUserInput(ctx, s.db, src.SessionID)
		if err != nil {
			return nil, err
		}
	}
	if text == "" {
		return nil, ekiterrors.NewBadRequestError("源会话没有可回放的输入（请显式提供 input）")
	}
	creator := strings.TrimSpace(v.Identity)
	if creator == "" {
		return nil, ekiterrors.NewForbiddenError("回放需要登录态（新会话归属发起人）")
	}
	host, cluster := src.Host, src.Cluster
	if src.TargetPending {
		// 原会话目标尚未确认：回放也走反问卡，不把兜底 localhost 当成用户选择。
		host, cluster = "", ""
	}
	return s.Create(ctx, src.Entry, text, host, cluster, src.PinnedExpert, src.PolicyMode, "", creator, v)
}
