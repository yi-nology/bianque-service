package scheduler

// 链断点续跑（批次三十八，对标 ZCode dynamic-workflow 的 journal 短路重放，取扁鹊简版）：
// 链运行中每完成一个只读节点（agent/tool）即把 {path, ref, report} 增量落进
// bq_chain_resume（一会话一行）——进程崩溃后行保留（恢复循环的 deny-by-default 收敛
// 语义不变），用户以「同链 + 同输入」显式重跑时按 path+ref 双重比对复用已完成节点的
// 报告，不重复烧 LLM、不产生重复环节行。链跑完或被人工闸门终止即删锚点；换链/换输入
// 的重跑直接重置。
//
// 边界（明确不做）：approval/execute/notify 节点不可复用——人工决策与新输入上下文绑定
// （重跑重新提审），副作用节点重跑即重新执行（用户显式续跑即知悉）；condition 节点
// 不落锚点（廉价重判，且复用上轮报告作判定域后路径天然自洽）。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// chainInputHash 断点匹配锚：原始用户输入 sha256。不可用 flowInput——它含对话历史与
// 标准化注入，逐轮漂移；路由层保证「同链 + 同原始输入」才可能命中同一锚。
func chainInputHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// loadChainResume 链启动时调：取会话锚点并裁决——行存在且 chain+hash 双匹配 → 返回
// path→节点凭据 复用表（行原样保留：复用节点本就是行内容，本轮新增节点完成时增量覆写，
// 续跑再崩仍接得上）；行存在但不匹配（换了链或换了输入）→ 删旧行从零记；无行 → 本轮
// 从零记（首个节点完成时才建行，避免空行噪音）。两态都返回可供增量落库的行。
func (s *Scheduler) loadChainResume(ctx context.Context, db *gorm.DB, sessionID,
	chainSlug, rawInput string) (map[string]*repo.ChainResumeNode, *model.ChainResume) {
	hash := chainInputHash(rawInput)
	row, err := repo.GetChainResume(ctx, db, sessionID)
	if err != nil {
		s.logWarn("session=%s 链续跑锚点读取失败（按无锚点从零记）: %v", sessionID, err)
		row = nil
	}
	if row != nil && (row.ChainSlug != chainSlug || row.InputSHA != hash) {
		_ = repo.DeleteChainResume(ctx, db, sessionID)
		row = nil
	}
	if row == nil {
		// 从零记：先造未落库的行，首个节点完成时 Save 自动建行
		row = &model.ChainResume{SessionID: sessionID, ChainSlug: chainSlug, InputSHA: hash}
		return map[string]*repo.ChainResumeNode{}, row
	}
	out := make(map[string]*repo.ChainResumeNode)
	for _, n := range repo.ChainResumeNodes(row) {
		if json.Valid([]byte(n.Report)) {
			out[n.Path] = &repo.ChainResumeNode{Path: n.Path, Ref: n.Ref, Report: n.Report}
		}
	}
	return out, row
}

// recordChainResume 只读节点成功后调：path 覆盖写（同 path 换 ref = 链定义被编辑，
// 旧条目作废）+ 整行落库。best-effort：失败只告警，不阻断链。
func (s *Scheduler) recordChainResume(sess *model.Session, st *chainRunState, path, ref string, rep *protocol.Report) {
	if st.resumeRow == nil || rep == nil {
		return
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		return
	}
	nodes := repo.ChainResumeNodes(st.resumeRow)
	kept := nodes[:0]
	for _, n := range nodes {
		if n.Path != path {
			kept = append(kept, n)
		}
	}
	kept = append(kept, repo.ChainResumeNode{Path: path, Ref: ref, Report: string(raw)})
	repo.SetChainResumeNodes(st.resumeRow, kept)
	if err := repo.SaveChainResume(context.Background(), s.d().DB, st.resumeRow); err != nil {
		s.logWarn("session=%s 链续跑进度落库失败（节点 %s）: %v", sess.SessionID, path, err)
	}
}

// clearChainResume 链正常跑完（含人工闸门终止——重跑需重新触发，不沿用旧进度）后删锚点。
func (s *Scheduler) clearChainResume(sessionID string) {
	_ = repo.DeleteChainResume(context.Background(), s.d().DB, sessionID)
}
