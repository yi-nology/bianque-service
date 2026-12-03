package flow

// 产物声明 / 依赖门（M4-D）：节点执行前的 needs 判定与成功后的 produces 登记。
//
// 边界（M4-D 打磨）：依赖门按「未知 ≠ 满足」**fail-closed**——读取失败时节点
// 不启动，事件带读取错误；安全判定仍由 approval/execute/toolgate 承担。
import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// missingNodeNeeds 返回节点 needs 中尚未满足的键（声明 ∪ 会话产物标题）。
// 读失败返回 error（调用方 fail-closed：未知 ≠ 满足）。
func (e *Engine) missingNodeNeeds(ctx context.Context, sess *model.Session, node *agents.GraphNode) ([]string, error) {
	if len(node.Needs) == 0 {
		return nil, nil
	}
	if e.c.Deps() == nil || e.c.Deps().DB == nil {
		return nil, nil
	}
	return repo.MissingChainArtifactKeys(ctx, e.c.Deps().DB, sess.SessionID, node.Needs)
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
