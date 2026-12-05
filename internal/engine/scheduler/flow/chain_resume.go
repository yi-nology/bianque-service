package flow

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
	"encoding/json"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"sort"
	"strings"

	"github.com/oekit/pkg/encoding"
	"gorm.io/gorm"

	"time"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// chainInputHash 断点匹配锚：原始用户输入 sha256。不可用 flowInput——它含对话历史与
// 标准化注入，逐轮漂移；路由层保证「同链 + 同原始输入」才可能命中同一锚。
func chainInputHash(raw string) string {
	return encoding.Sha256(raw)
}

// liveGraphNodeIDs 图模型当前定义里存在的全部节点 id（spec 2026-10-22 §5.1）。
//
// 图模型的续跑锚点是 node_id（稳定，不随节点增删漂移）——这是图模型相对 v2 层级
// path 的一处实打实的改进：v2 里在中间插一个节点，后面所有 path 全变，锚点全部作废。
func liveGraphNodeIDs(g *agents.GraphDef) map[string]struct{} {
	out := make(map[string]struct{})
	if g == nil {
		return out
	}
	for _, n := range g.Nodes {
		out[n.ID] = struct{}{}
	}
	return out
}

// loadChainResume 链启动时调：取会话锚点并裁决——行存在且 chain+hash 双匹配 → 返回
// path→节点凭据 复用表；行存在但不匹配（换了链或换了输入）→ 删旧行从零记；无行 → 本轮
// 从零记（首个节点完成时才建行，避免空行噪音）。
//
// 陈旧条目裁剪：锚点按 path 覆盖写、只在跑完/换链/换输入时才整体删除，而「链定义被
// 编辑」（节点增删）既不改 chainSlug 也不改输入哈希——旧路径会一直躺在复用表和落库
// 行里，随链编辑次数单调膨胀。消费侧有 path+ref 双重比对兜底（陈旧条目不会被误复用），
// 但行体积与语义失真无人回收，故按当前链定义裁一次并告警留痕（只告警不裁决：
// 裁剪只影响复用表，不影响本轮执行路径）。
//
// 读失败 ≠ 无锚点（两态必须分开）：repo.firstOrNil 已按契约区分「无记录」返回
// (nil, nil) 与真错误返回 (nil, err)。早前把两者都归成 row=nil，于是 DB 抖一下就会
// 造一条空行继续跑，末尾 recordChainResume 的 upsert 会**用空行覆盖用户已有的续跑
// 进度**——告警只在日志里，存量锚点就此丢失。故读失败时返回 nil 行（recordChainResume
// 见 nil 即不落库），本轮照常执行、只是没有续跑面，锚点原样留在库里等下次重跑接上。
func (e *Engine) loadChainResume(ctx context.Context, db *gorm.DB, sessionID,
	chainSlug, rawInput string, live map[string]struct{}) (map[string]*repo.ChainResumeNode, *model.ChainResume) {
	hash := chainInputHash(rawInput)
	row, err := repo.GetChainResume(ctx, db, sessionID)
	if err != nil {
		// 真读失败：绝不造行。本轮不记续跑，避免覆盖库中存量锚点。
		e.c.LogWarn("session=%s 链续跑锚点读取失败（本轮禁用续跑记录，保住存量锚点）: %v", sessionID, err)
		return map[string]*repo.ChainResumeNode{}, nil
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
	// 命中并开始消费：解除退回重跑锚点保护（#26）——旧轮收尾靠它保命，新一轮
	// 一旦接住就必须恢复正常「跑完/闸门终止即删」语义，否则锚点永驻。
	if row.Pinned {
		row.Pinned = false
		if err := repo.SaveChainResume(ctx, db, row); err != nil {
			e.c.LogWarn("session=%s 解除续跑锚点保护失败（本轮继续，锚点可能在收尾被清）: %v", sessionID, err)
		}
	}
	nodes := repo.ChainResumeNodes(row)
	out := make(map[string]*repo.ChainResumeNode)
	kept := make([]repo.ChainResumeNode, 0, len(nodes))
	var dropped []string
	for _, n := range nodes {
		if _, ok := live[n.Path]; !ok {
			dropped = append(dropped, n.Path)
			continue
		}
		kept = append(kept, n)
		if json.Valid([]byte(n.Report)) {
			out[n.Path] = &repo.ChainResumeNode{Path: n.Path, Ref: n.Ref, Report: n.Report}
		}
	}
	if len(dropped) > 0 {
		sort.Strings(dropped)
		// 裁掉的是「锚点里有、当前链图里没有」的条目——链定义被编辑过（节点增删），
		// chainSlug 与输入哈希都不变，故走不到上面的整体重置分支。
		e.c.LogWarn("session=%s 链续跑锚点裁掉 %d 条已不在链图内的陈旧条目（链定义被编辑）: %s",
			sessionID, len(dropped), strings.Join(dropped, ","))
		repo.SetChainResumeNodes(row, kept)
	}
	return out, row
}

// recordChainResume 只读节点成功后调：path 覆盖写（同 path 换 ref = 链定义被编辑，
// 旧条目作废）+ 整行落库。best-effort：失败只告警，不阻断链。
func (e *Engine) recordChainResume(sess *model.Session, st *contract.ChainRunState, path, ref string, rep *protocol.Report) {
	if st.ResumeRow == nil || rep == nil {
		return
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		return
	}
	nodes := repo.ChainResumeNodes(st.ResumeRow)
	kept := nodes[:0]
	for _, n := range nodes {
		if n.Path != path {
			kept = append(kept, n)
		}
	}
	kept = append(kept, repo.ChainResumeNode{Path: path, Ref: ref, Report: string(raw)})
	repo.SetChainResumeNodes(st.ResumeRow, kept)
	if err := repo.SaveChainResume(context.Background(), e.c.Deps().DB, st.ResumeRow); err != nil {
		e.c.LogWarn("session=%s 链续跑进度落库失败（节点 %s）: %v", sess.SessionID, path, err)
	}
}

// clearChainResume 链正常跑完（含人工闸门终止——重跑需重新触发，不沿用旧进度）后删锚点。
func (e *Engine) clearChainResume(sessionID string) {
	ctx := context.Background()
	db := e.c.Deps().DB
	row, err := repo.GetChainResume(ctx, db, sessionID)
	if err != nil || row == nil {
		return
	}
	if row.Pinned {
		// 退回重跑：旧轮收尾不得删掉为下一轮准备的锚点（#26）。
		return
	}
	_ = repo.DeleteChainResume(ctx, db, sessionID)
}

// recordChainNodeResult 节点产物持久（M3-C2）：链成功收尾后 bq_chain_resume 即删，
// 事件 ID 区间随行落库（LoopForge 节点日志面：精确到本次节点执行窗口）。
// 节点重跑需要已完成节点的产物——另落 bq_chain_node_result（生命周期与锚点相反：
// 成功后仍留存，供「重跑某节点、其余复用」读取）。best-effort：失败只告警，不阻断链。
func (e *Engine) recordChainNodeResult(sess *model.Session, chainSlug, nodeID, status, ref string, rep *protocol.Report, eventStart, eventEnd uint64) {
	if rep == nil || ref == "" {
		return
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		return
	}
	if err := repo.SaveChainNodeResult(context.Background(), e.c.Deps().DB, &model.ChainNodeResult{
		SessionID: sess.SessionID, NodeID: nodeID, ChainSlug: chainSlug, Ref: ref,
		Report: string(raw), Status: status, EventIDStart: eventStart, EventIDEnd: eventEnd, UpdatedAt: time.Now(),
	}); err != nil {
		e.c.LogWarn("session=%s 链节点产物落库失败（node=%s）: %v", sess.SessionID, nodeID, err)
	}
}
