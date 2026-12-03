package flow

// 产物声明 / 依赖门（M4-D）：节点执行前的 needs 判定与成功后的 produces 登记。
//
// 边界：依赖门是**协调门**不是安全门——DB 读失败时 fail-open（warn 留痕），
// 由后续节点自己的错误策略兜底；安全判定仍由 approval/execute/toolgate 承担。
import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// missingNodeNeeds 返回节点 needs 中尚未满足的键（声明 ∪ 会话产物标题）。
func (e *Engine) missingNodeNeeds(ctx context.Context, sess *model.Session, node *agents.GraphNode) []string {
	if len(node.Needs) == 0 {
		return nil
	}
	if e.c.Deps() == nil || e.c.Deps().DB == nil {
		return nil
	}
	missing, err := repo.MissingChainArtifactKeys(ctx, e.c.Deps().DB, sess.SessionID, node.Needs)
	if err != nil {
		e.c.LogWarn("session=%s 依赖门读取失败（降级放行，node=%s）: %v", sess.SessionID, node.ID, err)
		return nil
	}
	return missing
}

// recordNodeProduces 登记节点声明的产物键（best-effort：失败只告警，不阻断链）。
func (e *Engine) recordNodeProduces(sess *model.Session, node *agents.GraphNode) {
	if len(node.Produces) == 0 || e.c.Deps() == nil || e.c.Deps().DB == nil {
		return
	}
	if err := repo.SaveChainArtifactDecls(context.Background(), e.c.Deps().DB, sess.SessionID, node.ID, node.Produces); err != nil {
		e.c.LogWarn("session=%s 产物声明落库失败（node=%s）: %v", sess.SessionID, node.ID, err)
	}
}
