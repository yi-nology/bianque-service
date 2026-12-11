// Session 聚合数据访问：会话生命周期/输入队列/消歧挂起/粘性锚点/用量累加/认领与摘要投影。
package repo

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/oekit/gormx"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/policyver"
	"github.com/oekit/authx/uidgen"
	"github.com/oekit/pkg/timex"
	"github.com/yi-nology/goagent-kernel/contract"
	kstaskboard "github.com/yi-nology/goagent-kernel/taskboard"
	"gorm.io/gorm"
)

// CreateSession 插入会话。
// CreateSession 插入会话。
//
// 授权策略版本在**诞生点**快照（批次五百一十八）：此后策略怎么变都不回写——这一列
// 的价值就是「当时那一版」。「落后了」由诊断面按当前版本比对算出来，不写进列里
// （写进去等于给同一事实留两份会各自漂移的表述）。
func CreateSession(ctx context.Context, db *gorm.DB, s *model.Session) error {
	if s.PolicyVersion == "" {
		s.PolicyVersion = policyver.Current().Version.String()
	}
	return db.WithContext(ctx).Create(s).Error
}

// GetSession 按 session_id 取会话。
func GetSession(ctx context.Context, db *gorm.DB, sessionID string) (*model.Session, error) {
	return getOr404[model.Session](ctx, db, func(q *gorm.DB) *gorm.DB {
		return q.Where("session_id = ?", sessionID)
	}, fmt.Sprintf("会话 %s 不存在", sessionID))
}

// UpdateSessionStatus 条件更新会话状态（from 空 = 不限前置态，仅恢复循环强收敛保留）。
// 迁移合法性由 model.SessionTransitions 白名单校验（非法迁移报错而非静默零行）。
func UpdateSessionStatus(ctx context.Context, db *gorm.DB, sessionID, from, to string) (bool, error) {
	return TransitionSessionStatus(ctx, db, sessionID, to, from)
}

// TransitionSessionStatus 会话状态迁移统一入口（状态机显式化）：froms 为空 = 不限前置
// （恢复循环强收敛语义）；非法 from→to 组合（不在 model.SessionTransitions 白名单）
// 返回错误——调用方代码 bug 在此暴露，而不是静默零行被竞态逻辑吞掉。
func TransitionSessionStatus(ctx context.Context, db *gorm.DB, sessionID, to string, froms ...string) (bool, error) {
	for _, from := range froms {
		if !model.CanTransitionSession(from, to) {
			return false, ekiterrors.Newf("非法会话状态迁移 %q→%q（session=%s）——见 model.SessionTransitions 白名单", from, to, sessionID)
		}
	}
	q := db.WithContext(ctx).Model(&model.Session{}).Where("session_id = ?", sessionID)
	switch {
	case len(froms) == 1:
		if froms[0] != "" {
			q = q.Where("status = ?", froms[0])
		}
	case len(froms) > 1:
		q = q.Where("status IN ?", froms)
	}
	res := q.Update("status", to)
	return res.RowsAffected > 0, res.Error
}

// ConvergeSessionStatus 会话状态收敛写（多起点依次尝试，批次五百四十四）。
//
// 为什么需要它：终态写此前只认 running 一个起点，而「等待审批态」是审批/提问挂起的
// **唯一停留点**——挂起期的会话状态迁移写（进入 waiting_approval / 回迁 running）一旦
// 丢失（DB 抖动，或编排 ctx 已死导致 GORM 直接丢写），会话就永久滞留在该态 ⇒ 终态写
// 零行 ⇒ 会话永不入终态。超时收尾早有双起点先例（running → waiting_approval），
// 成功/失败收尾缺同款 = 同族两处一种纪律一种没有。
//
// 语义（三种结局必须可分辨，混在一起就等于「什么都没说」）：
//   - 命中某档起点：返回该起点（from）与 ok=true；
//   - 某档写失败（DB 故障）：立即返回 err —— **不吞**：吞掉会让「写不进去」（故障）
//     与「他方已处理」（正常竞态）不可分辨，调用方也就无法记账；
//   - 全档零行：他方已处理（from=""、ok=false、err=nil）。
//
// err 非空时返回的 from 是**尝试失败的那一档起点**（供调用方给指标打标签）。
func ConvergeSessionStatus(ctx context.Context, db *gorm.DB, sessionID, to string, froms ...string) (from string, ok bool, err error) {
	for _, f := range froms {
		hit, terr := TransitionSessionStatus(ctx, db, sessionID, to, f)
		if terr != nil {
			return f, false, terr
		}
		if hit {
			return f, true, nil
		}
	}
	return "", false, nil
}

// CountStalledWaitingSessions 滞留等待审批态会话数（诊断面用，批次五百四十四）。
//
// 判据：会话仍在 waiting_approval，而它的审批单**已终态**（不再是 pending）且决策
// 时间已过宽限期（grace）——按定义这是挂起期状态迁移写丢失留下的滞留：正常流程在
// 决策落地后毫秒级回迁 running，随后的终态写从 running 起。审批单自身过期（expired）
// 时 decided_at 可能为空，故用 COALESCE(decided_at, expires_at) 兜住过期面。
//
// grace=0 时只按「审批单已终态」计数（决策刚落地、尚未回迁的正常窗口会被计入）。
func CountStalledWaitingSessions(ctx context.Context, db *gorm.DB, grace time.Duration) (int64, error) {
	cutoff := time.Now().Add(-grace)
	var n int64
	err := db.WithContext(ctx).Model(&model.Session{}).
		Where("status = ?", model.SessionWaitingApproval).
		Where("EXISTS (SELECT 1 FROM bq_approval a WHERE a.session_id = bq_session.session_id "+
			"AND a.status <> ? AND COALESCE(a.decided_at, a.expires_at) < ?)", model.ApprovalPending, cutoff).
		Count(&n).Error
	return n, err
}

// ReopenTerminalSession 终态续跑（InjectInput）：终态→created + 清认领标记单写。输入
// 单源化后本函数不再回写 pending_input 列——新输入已在 bq_session_input（admitted），
// 认领条件含 EXISTS admitted，状态回 created 即有工可领。timed_out 不在白名单（超时
// 产出存疑，须人工复核后走取消→续跑显性路径）。
func ReopenTerminalSession(ctx context.Context, db *gorm.DB, sessionID string) (bool, error) {
	res := db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ? AND status IN ?", sessionID, model.SessionReopenableStatuses).
		Updates(map[string]any{"status": model.SessionCreated, "owner": ""})
	return res.RowsAffected > 0, res.Error
}

// SetSessionConvMode 会话对话模式（批次三十九）：auto|quick|deep；单列直写。
func SetSessionConvMode(ctx context.Context, db *gorm.DB, sessionID, mode string) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Update("conv_mode", mode).Error
}

// SetSessionCustomInstruction 会话级自定义设定（批次二百三十五「灵魂设定」）：单列直写，
// 空串=清除。归一/限长在服务层（normalizeCustomInstruction），repo 不复读校验。
func SetSessionCustomInstruction(ctx context.Context, db *gorm.DB, sessionID, instruction string) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Update("custom_instruction", instruction).Error
}

// SetSessionPolicyMode 执行策略模式运行中切换（批次二百五十）：单列直写。归一/枚举
// 校验/审批分离钳制在服务层（SetPolicyMode），repo 不复读校验。
func SetSessionPolicyMode(ctx context.Context, db *gorm.DB, sessionID, mode string) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Update("policy_mode", mode).Error
}

// SetSessionModelProfile 会话级选模档案（批次二百五十二）：单列直写，空串=清除回落
// 平台角色路由。存在性校验在服务层（SetModel provider 单源），repo 不复读校验。
func SetSessionModelProfile(ctx context.Context, db *gorm.DB, sessionID, profile string) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Update("model_profile", profile).Error
}

// FinalizeSession 收敛会话终态：终报（含协议投影）+ 状态迁移**同一条 UPDATE**落库
// （终报与终态同生共死：条件迁移零行 ⇒ 终报也不写）。
//
// from 空 = 不限前置态；返回迁移是否命中（false = 前置态不匹配 = 他方已处理）。
// reportJSON 语义与 SetSessionFinal 同契约（nil=文案轮清投影/非 nil=协议轮双写）。
//
// ⚠️ 批次三百七十四（P3-c 缺陷修复，2026-10-21）：此前终报写入**无条件**、状态迁移
// **有条件** ⇒ 调用方把「条件迁移零行」当 CAS 用时，**loser 仍会覆写 winner 的终报**
// （实测：status 仍 failed，而 final_report 已被换成 loser 文案；failed 报告与 succeeded
// 报告撞车可留下「status=succeeded 但终报写着『## 会话失败』」的不一致态）。
// 修法：终报两列与 status 并入**同一条带 from 条件的 UPDATE** ⇒ 终报写进入 CAS 之内。
// 事务边界不变（单事务 ⇒ crash 不会落在「状态已改、终报未写」的中间态）。
func FinalizeSession(ctx context.Context, db *gorm.DB, sessionID, from, to, report string, reportJSON *string) (bool, error) {
	var ok bool
	err := gormx.InTransactionContext(ctx, db, func(tx *gorm.DB) error {
		cols := finalColumns(report, reportJSON)
		cols["status"] = to
		q := tx.Model(&model.Session{}).Where("session_id = ?", sessionID)
		if from != "" {
			q = q.Where("status = ?", from)
		}
		res := q.Updates(cols)
		ok = res.RowsAffected > 0
		return res.Error
	})
	return ok, err
}

// SetSessionFinal 终报唯一普通写边界（批次一百四十一，自 SetSessionFinalReport/
// SetSessionFinalReportWithJSON 坍缩）：Markdown 用户面 + 协议 JSON 机器投影
// （model.FinalReportJSON）恒双列单 UPDATE，不存在只写一列的代码路径。
//
//	reportJSON == nil  → 文案轮：失败/取消/超时/接管/预算收敛说明，清协议投影
//	reportJSON != nil  → 协议轮：成功收尾，双写（内容含在本轮协议产物）
//
// status 恒不动（实弹修复 2026-09-08 语义延续：绝不顺带动终态，终态由调用方
// UpdateSessionStatus / FinalizeSession 显式迁移）。
func SetSessionFinal(ctx context.Context, db *gorm.DB, sessionID, report string, reportJSON *string) error {
	return updateFinalColumns(db.WithContext(ctx), sessionID, report, reportJSON)
}

// finalColumns 终报两列的写值构造（**写边界单源**）：nil 投影清空、非 nil 双写。
// SetSessionFinal 与 FinalizeSession 共用 ⇒ 两处的列集合不会漂移。
func finalColumns(report string, reportJSON *string) map[string]any {
	jsonValue := ""
	if reportJSON != nil {
		jsonValue = *reportJSON
	}
	return map[string]any{"final_report": report, "final_report_json": jsonValue}
}

// updateFinalColumns 终报两列的普通更新（**不**动 status）：nil 投影清空、非 nil 双写。
// 新写点一律经 SetSessionFinal / FinalizeSession，禁直写 final_report 列。
func updateFinalColumns(exec *gorm.DB, sessionID, report string, reportJSON *string) error {
	return exec.Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Updates(finalColumns(report, reportJSON)).Error
}

// SetSessionPendingAsk 目标/标准化反问待确认卡数据（批次一百三十八）：question 空=清除
// （消解/逃逸轮调用；仅在有数据时才发 UPDATE，未挂过卡的会话零写放大）。
func SetSessionPendingAsk(ctx context.Context, db *gorm.DB, sessionID, question, options string) error {
	if question == "" {
		res := db.WithContext(ctx).Model(&model.Session{}).
			Where("session_id = ? AND pending_question <> ''", sessionID).
			Updates(map[string]any{"pending_question": "", "pending_options": ""})
		return res.Error
	}
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Updates(map[string]any{"pending_question": question, "pending_options": options}).Error
}

// SetSessionPendingClarify 设置/清除消歧澄清挂起态（keyword 空 = 清除；幂等写，无状态守卫）。
// 跨轮澄清衔接：上一轮路由反问的关键词存这里，下一轮输入先按它做确定性分支匹配。
func SetSessionPendingClarify(ctx context.Context, db *gorm.DB, sessionID, keyword string) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Update("pending_clarify", keyword).Error
}

// SetSessionPinned 会话粘性锚点回写（专家粘性会话）：slug 空=清空。单列 update，
// 单会话单编排协程调用，无并发面；失败由调用方告警（锚点是优化不丢功能）。
func SetSessionPinned(ctx context.Context, db *gorm.DB, sessionID, slug string) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Update("pinned_expert", slug).Error
}

// UpdateSessionEndpoint 目标端点写回（目标确认消解，scheduler/target.go）：host/cluster
// 二态互斥写回 + 目标待确认位清除。单会话单编排协程调用，无并发面；失败由调用方告警
// （反问轮的消解写回是编排主路径而非纯优化，失败仅告警与 SetSessionPinned 同款取舍——
// 下一轮回答仍会重新走消解状态机兜底）。
func UpdateSessionEndpoint(ctx context.Context, db *gorm.DB, sessionID, host, cluster string, pending bool) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Updates(map[string]any{"host": host, "cluster": cluster, "target_pending": pending}).Error
}

// ListEnabledKubeconfigNames 启用的 kubeconfig 凭证实例名（调度器目标确认的集群候选；
// engine 经 repo 直查凭证明细，不上溯 service）。
func ListEnabledKubeconfigNames(ctx context.Context, db *gorm.DB) ([]string, error) {
	var names []string
	err := db.WithContext(ctx).Model(&model.Credential{}).
		Where("type = ? AND enabled = ?", "kubeconfig", true).
		Order("name").Pluck("name", &names).Error
	return names, err
}

// KubeconfigCredMeta kubeconfig 凭证候选行投影（批次三百三十：名称+标签 JSON 原文，
// 供调度器拼集群反问选项的辅助提示；标签解析/截断归 engine 侧，repo 只取数）。
type KubeconfigCredMeta struct {
	Name   string
	Labels string
}

// ListEnabledKubeconfigCreds 启用的 kubeconfig 凭证（名称+标签，name 升序=反问序号
// 语义稳定，与 ListEnabledKubeconfigNames 同序同源）。
func ListEnabledKubeconfigCreds(ctx context.Context, db *gorm.DB) ([]KubeconfigCredMeta, error) {
	var rows []KubeconfigCredMeta
	err := db.WithContext(ctx).Model(&model.Credential{}).
		Select("name", "labels").
		Where("type = ? AND enabled = ?", "kubeconfig", true).
		Order("name").Scan(&rows).Error
	return rows, err
}

// ListRecentSessionHosts 历史会话去重主机（最近优先）：目标确认「远程主机」反问的
// 快捷候选。Raw+Pluck（GORM Group+Order 聚合排序两方言同构；Scan(&any) 会 panic 的
// 坑见 memory——Pluck 到 []string 不走那条路）。
func ListRecentSessionHosts(ctx context.Context, db *gorm.DB, limit int) ([]string, error) {
	var hosts []string
	err := db.WithContext(ctx).
		Raw("SELECT host FROM "+model.Session{}.TableName()+
			" WHERE host <> '' AND host <> 'localhost' GROUP BY host ORDER BY max(updated_at) DESC LIMIT ?", limit).
		Pluck("host", &hosts).Error
	return hosts, err
}

// AddSessionUsage 会话用量汇总列累加（C2；调度进程是唯一写方）。gorm.Expr 原子自增，
// faultChain 并行专家并发 UPDATE 同一行由 PG/SQLite 行锁排队串行化。costUSD 为按
// conf llm.pricing 计价的单次成本（未配价=0）。
func AddSessionUsage(ctx context.Context, db *gorm.DB, sessionID string, prompt, completion int64, costUSD float64) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Updates(map[string]any{
			"prompt_tokens":     gorm.Expr("prompt_tokens + ?", prompt),
			"completion_tokens": gorm.Expr("completion_tokens + ?", completion),
			"llm_calls":         gorm.Expr("llm_calls + ?", 1),
			"cost_usd":          gorm.Expr("cost_usd + ?", costUSD),
		}).Error
}

// AddSessionUnpricedUsage 未配价调用的汇总累加（#29）：tokens/calls 照常计，
// cost_usd 不加（没有数字），cost_unpriced_calls +1（口径缺口显形）。
func AddSessionUnpricedUsage(ctx context.Context, db *gorm.DB, sessionID string, prompt, completion int64) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Updates(map[string]any{
			"prompt_tokens":       gorm.Expr("prompt_tokens + ?", prompt),
			"completion_tokens":   gorm.Expr("completion_tokens + ?", completion),
			"llm_calls":           gorm.Expr("llm_calls + ?", 1),
			"cost_unpriced_calls": gorm.Expr("cost_unpriced_calls + ?", 1),
		}).Error
}

// ListSessionsByStatus 按状态列会话（审批中断恢复扫描用）。
func ListSessionsByStatus(ctx context.Context, db *gorm.DB, status string, limit int) ([]model.Session, error) {
	var out []model.Session
	err := db.WithContext(ctx).Where("status = ?", status).Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}

// ListAllRunningSessions 全部 running 会话（含他副本 owner）——跨副本死主回收扫描用。
// 调用方须对 owner≠本副本的会话施加更长静默阈值，避免与存活副本碰撞。
// ListAllRunningSessions running 会话扫描（恢复循环用）：按「最近事件 ID 升序」排列，
// 最久无事件的会话排最前（无事件者 NULL 排最首，恰是最需回收的孤儿）。此前按 id ASC
// 固定取前 limit：running 会话超过 limit 时头部活跃会话恒占扫描窗口，尾部搁浅会话
// 永远进不了扫描、收敛被饿死。事件 ID 单调递增，MAX(id) 与「最近事件时间」同序，
// 且绕开 SQLite 聚合时间字符串的驱动转换坑（见 LastEventAt）。
func ListAllRunningSessions(ctx context.Context, db *gorm.DB, limit int) ([]model.Session, error) {
	var out []model.Session
	err := db.WithContext(ctx).
		Where("status = ?", model.SessionRunning).
		Order("(SELECT MAX(e.id) FROM bq_event e WHERE e.session_id = bq_session.session_id) ASC").
		Limit(limit).Find(&out).Error
	return out, err
}

// ListAllPausedSessions 全部暂停会话（#28 恢复面）：暂停态不在 running 扫描内，
// 死副本名下的暂停必须另行收敛，否则永久卡 paused（无人轮询、也无人收尾）。
// 排序口径与 ListAllRunningSessions 同源（最久无事件在前）。
func ListAllPausedSessions(ctx context.Context, db *gorm.DB, limit int) ([]model.Session, error) {
	var out []model.Session
	err := db.WithContext(ctx).
		Where("status = ?", model.SessionPaused).
		Order("(SELECT MAX(e.id) FROM bq_event e WHERE e.session_id = bq_session.session_id) ASC").
		Limit(limit).Find(&out).Error
	return out, err
}

// ClaimPendingSessions 认领待编排会话（worker 拉起语义，Phase③ WP-C1）：
// status=created 且**存在 admitted 队列行**（输入单源不变式：created 必有工可领——
// 无工不认领，接管/续跑竞态窗口不再产出空轮）+ owner 未占/本副本。认领只打 owner
// 标记，created→running 迁移由 HandleTask 二次条件守卫。
// 方言：PG 走单语句 CTE（FOR UPDATE SKIP LOCKED——多副本认领不重合不互阻，替代旧
// 「SELECT 后逐行 UPDATE」N+1）；SQLite（tests）保持先 SELECT 后逐行条件 UPDATE 的
// 同语义路径。
func ClaimPendingSessions(ctx context.Context, db *gorm.DB, owner string, limit int) ([]model.Session, error) {
	if db.Name() == "postgres" {
		var claimed []model.Session
		now := time.Now()
		err := db.WithContext(ctx).Raw(`
			UPDATE bq_session SET owner = ?, claim_token = ?, lease_until = ?
			WHERE id IN (
				SELECT id FROM bq_session
				WHERE status = ? AND (owner = '' OR owner IS NULL OR owner = ?)
				  AND EXISTS (
					SELECT 1 FROM bq_session_input
					WHERE bq_session_input.session_id = bq_session.session_id
					  AND bq_session_input.status = ?
				  )
				ORDER BY priority ASC, id ASC LIMIT ?
				FOR UPDATE SKIP LOCKED
			) RETURNING *`,
			owner, uidgen.RandomHex(12), now.Add(ClaimLeaseTTL), model.SessionCreated, owner, InputAdmitted, limit).
			Scan(&claimed).Error
		return claimed, err
	}
	var candidates []model.Session
	if err := db.WithContext(ctx).
		Where("status = ? AND (owner = '' OR owner IS NULL OR owner = ?) AND EXISTS (?)",
			model.SessionCreated, owner,
			db.Model(&model.SessionInput{}).Select("1").
				Where("bq_session_input.session_id = bq_session.session_id").
				Where("bq_session_input.status = ?", InputAdmitted)).
		Order("priority ASC, id ASC").Limit(limit).Find(&candidates).Error; err != nil {
		return nil, err
	}
	var claimed []model.Session
	for _, s := range candidates {
		token := uidgen.RandomHex(12)
		until := time.Now().Add(ClaimLeaseTTL)
		res := db.WithContext(ctx).Model(&model.Session{}).
			Where("id = ? AND status = ? AND (owner = '' OR owner IS NULL OR owner = ?)", s.ID, model.SessionCreated, owner).
			Updates(map[string]any{"owner": owner, "claim_token": token, "lease_until": until})
		if res.Error == nil && res.RowsAffected > 0 {
			s.Owner = owner
			s.ClaimToken = token
			s.LeaseUntil = until
			claimed = append(claimed, s)
		}
	}
	return claimed, nil
}

// SessionSummary 会话列表 API 的摘要投影——避免拖 final_report/pending_input 大字段；
// 用量三列与成本估算供列表页摘要展示。
type SessionSummary struct {
	// ID 行主键（批B1 keyset 分页决胜键）：不透出 wire（json:"-"），只作
	// (updated_at, id) 游标的第二键位——同 updated_at 的会话以 id 定序续页。
	ID            uint64 `json:"-"`
	SessionID     string `json:"session_id"`
	CaseID        string `json:"case_id"`
	Status        string `json:"status"`
	Title         string `json:"title"`
	Host          string `json:"host"`
	Cluster       string `json:"cluster"`
	TargetPending bool   `json:"target_pending"`
	TeamID        string `json:"team_id"`
	// ProjectID 项目空间归属（0.23；空=未归属）。
	ProjectID        string  `json:"project_id"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	LLMCalls         int64   `json:"llm_calls"`
	CostUSD          float64 `json:"cost_usd"`
	// CostUnpricedCalls 未配价调用数（#29 成本 unknown 语义；>0 ⇒ cost_usd 只是已配价部分）。
	CostUnpricedCalls int64 `json:"cost_unpriced_calls"`
	// UpdatedAt 侧栏会话历史时间分组锚点（今天/昨天/7 天内/更早）。
	UpdatedAt time.Time `json:"updated_at"`
	// PinnedExpert 所属工作流 slug（批次一百七十四：链运行全局视图列；会话列表 API 不映射不透出）。
	PinnedExpert string `json:"pinned_expert"`
	// ExpertSlug 处理本会话的专家（批六四四列表身份位）：最后环节的 agent_slug，与
	// 头部专家徽标 fallback 同源（pinned_expert 为空时头部也用它）；列表行单机场景的
	// host 恒为 localhost（零信息量），此字段让身份位显示「谁在处理」。子查询走
	// idx_bq_case_step_session_id，200 行列表代价可忽略。
	ExpertSlug string `json:"expert_slug"`
	// ReadAt 请求者（viewer）的已读游标（批六四八未读标记）：零值=从未打开过。
	// 与 UpdatedAt 一起在投影处折算 Unread（SQL 面不折算，保持查询可读）。
	ReadAt time.Time `json:"-"`
	// Unread 未读标记：终态 && 未打开过或打开早于最后一次内容写。viewer 为空
	// （匿名/鉴权关）恒 false——未读是 per-user 语义，没有身份就没有「谁没读过」。
	Unread bool `json:"unread"`
	// Creator 触发来源（批次一百七十七：user:<id>/automation:<id>/alerts:webhook；字段名
	// 对齐 bq_session.creator 列供 gorm 直扫；链运行全局视图列，会话列表 API 不映射不透出）。
	Creator string `json:"creator"`
}

// sessionSummarySelect 会话摘要投影列单源（ListSessionSummaries 与
// ListSessionSummariesPage 同源传给 GORM Select 的静态串；无绑定参数，故不受
// SQLite Select 带参绑定不可靠问题影响，双方言列名无需引号）。批B1 增补首列 id：
// 行主键是 keyset 游标的第二键位（SessionSummary.ID，json:"-" 不透出 wire）。
// 末列批六四四：处理本会话的专家 = 最后一个带 agent_slug 的环节（id 序即环节
// 创建序，与详情接口 steps 快照顺序一致）。关联子查询走 session_id 索引。
const sessionSummarySelect = "id, session_id, case_id, status, title, host, " +
	"prompt_tokens, completion_tokens, llm_calls, cost_usd, cost_unpriced_calls, updated_at, cluster, target_pending, team_id, project_id, " +
	"(SELECT agent_slug FROM bq_case_step WHERE session_id = bq_session.session_id AND COALESCE(agent_slug, '') != '' ORDER BY id DESC LIMIT 1) AS expert_slug"

// ListSessionSummaries 最近 limit 条会话摘要（新→旧，id 序）。owner 非空时只取该归属的
// 会话 + 所属团队共享会话（批次九十四：creator=owner OR team_id IN 本人团队；admin/
// 关=owner 空串全量，系统/存量无主会话不出现）。
//
// viewer 请求者身份键（批六四八未读标记）：非空时逐行带出其已读游标并折算 unread；
// 空（匿名/鉴权关）=不做未读折算（Unread 恒 false，子查询参数空串仍安全）。与 owner
// 参数正交——owner 管「列表范围」（本人+团队共享），viewer 管「未读折算视角」。
//
// 批B1 起列表 API 走 ListSessionSummariesPage（(updated_at,id) keyset 分页）；本函数
// 保留给非分页消费方（行为不变，仅投影多带 id 列）。
func ListSessionSummaries(ctx context.Context, db *gorm.DB, limit int, owner, viewer string, teamSlugs []string) ([]SessionSummary, error) {
	var out []SessionSummary
	q := db.WithContext(ctx).Model(&model.Session{}).Select(sessionSummarySelect)
	if owner != "" {
		if len(teamSlugs) > 0 {
			q = q.Where("creator = ? OR team_id IN ?", owner, teamSlugs)
		} else {
			q = q.Where("creator = ?", owner)
		}
	}
	if err := q.Order("id DESC").Limit(limit).Find(&out).Error; err != nil {
		return nil, err
	}
	foldSessionUnread(ctx, db, viewer, out)
	return out, nil
}

// SessionCursor 会话列表 keyset 分页游标（批B1）：(updated_at, id) 双键位，与查询
// 全序 ORDER BY updated_at DESC, id DESC 严格对应——时间并列由行主键 id 决胜，
// 同刻会话翻页不重不漏。
type SessionCursor struct {
	UpdatedAt time.Time
	ID        uint64
}

// EncodeSessionCursor 编码游标为 base64url(rfc3339nano|id)：RawURLEncoding 无 +/=
// 填充符（URL query 安全免转义）；rfc3339nano 保留纳秒精度。恒编码**库读回值**
// （非内存原值），故等值条件不会因存储精度截断而失配。
func EncodeSessionCursor(c SessionCursor) string {
	raw := c.UpdatedAt.UTC().Format(time.RFC3339Nano) + "|" + strconv.FormatUint(c.ID, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// DecodeSessionCursor 解析游标；任何畸形输入（非 base64url、缺分隔符、时间不可
// 解析、id 段非数字）返回错误——调用方须回 400 REQ_INVALID，不得静默按首页处理
// （静默会把「脏游标」伪装成「回到列表顶部」，翻页跳变且老游标永久失效无解释）。
func DecodeSessionCursor(s string) (SessionCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return SessionCursor{}, ekiterrors.Wrap(err, "游标不是合法 base64url")
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 {
		return SessionCursor{}, errors.New("游标载荷缺 rfc3339nano|id 分隔符")
	}
	ts, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return SessionCursor{}, ekiterrors.Wrap(err, "游标时间段不可解析")
	}
	id, err := strconv.ParseUint(parts[1], 10, 64)
	if err != nil {
		return SessionCursor{}, ekiterrors.Wrap(err, "游标 id 段非数字")
	}
	return SessionCursor{UpdatedAt: ts, ID: id}, nil
}

// SessionListOpts 会话列表 keyset 分页查询参数（批B2 自 B1 位置参数收口成结构体——
// 过滤维度继续长，位置参数串已到可读性边界）。字段语义：
//   - Cursor: nil=首页（无游标条件）；否则自 (updated_at, id) 游标严格续页；
//   - Limit: 页大小（调用方钳制；repo 只按 Limit+1 探测取页）；
//   - Owner/Viewer/TeamSlugs: 隔离三件套，语义同 ListSessionSummaries（owner 管
//     「列表范围」本人+团队共享，viewer 管未读折算视角，teamSlugs 是 owner 的共享面）；
//   - TeamFilter: 团队切片（批次二百四十前端面，批B2 下沉）：非空=追加 team_id 等值
//     条件，与隔离条件同层 AND——keyset 分页在**过滤后集合**上翻页，页恒满 limit
//     （原 handler 内存后滤会把交错页滤成稀疏页，页大小 < limit 甚至空页）。
type SessionListOpts struct {
	Cursor     *SessionCursor
	Limit      int
	Owner      string
	Viewer     string
	TeamSlugs  []string
	TeamFilter string
	// ProjectFilter 项目切片（0.23）：空=全量；"none"=未归属；其余=project_id 等值。
	ProjectFilter string
}

// ListSessionSummariesPage 会话列表 keyset 分页（批B1，GET /api/v1/sessions 数据面；
// 批B2 参数收口 SessionListOpts 并下沉 team 过滤）。owner/viewer/teamSlugs 语义同
// ListSessionSummaries；opts.TeamFilter 非空时与隔离条件同层叠加 team_id 等值。
//
// limit+1 探测式取页：多取 1 条只为判定 hasMore，实际返回截断为 limit 条——
// 「本页内容」与「还有没有下一页」一次查询同时确定，避免额外 COUNT。
// 返回 items（≤limit 条）与 hasMore；next_cursor 由服务层对末条
// (UpdatedAt, ID) 调 EncodeSessionCursor 编码（hasMore=false ⇒ 空串=已尽）。
//
// 双方言安全形态：游标条件写成 OR 展开的等值/比较谓词（不依赖 PG 的行构造
// 比较 (updated_at,id) < (?,?)——SQLite 无该语法），time.Time 绑定参数两侧
// 同驱动同精度，SQLite（测试）与 PG（产线）语义一致。
func ListSessionSummariesPage(ctx context.Context, db *gorm.DB, opts SessionListOpts) ([]SessionSummary, bool, error) {
	var out []SessionSummary
	q := db.WithContext(ctx).Model(&model.Session{}).Select(sessionSummarySelect)
	if opts.Cursor != nil {
		q = q.Where("(updated_at < ?) OR (updated_at = ? AND id < ?)", opts.Cursor.UpdatedAt, opts.Cursor.UpdatedAt, opts.Cursor.ID)
	}
	if opts.Owner != "" {
		if len(opts.TeamSlugs) > 0 {
			q = q.Where("creator = ? OR team_id IN ?", opts.Owner, opts.TeamSlugs)
		} else {
			q = q.Where("creator = ?", opts.Owner)
		}
	}
	// 批B2：team 切片与隔离条件同层 AND——过滤先行，分页游标锚在过滤后集合的
	// (updated_at,id) 上，翻页不稀疏不丢行（handler 内存后滤退役）。
	if opts.TeamFilter != "" {
		q = q.Where("team_id = ?", opts.TeamFilter)
	}
	// 0.23 项目切片：与 team 同层 AND；"none" 含空串与 NULL（AutoMigrate 加列的历史行）。
	if opts.ProjectFilter != "" {
		if opts.ProjectFilter == "none" {
			q = q.Where("project_id = '' OR project_id IS NULL")
		} else {
			q = q.Where("project_id = ?", opts.ProjectFilter)
		}
	}
	if err := q.Order("updated_at DESC, id DESC").Limit(opts.Limit + 1).Find(&out).Error; err != nil {
		return nil, false, err
	}
	hasMore := len(out) > opts.Limit
	if hasMore {
		out = out[:opts.Limit]
	}
	foldSessionUnread(ctx, db, opts.Viewer, out)
	return out, hasMore, nil
}

// foldSessionUnread 已读游标内存合并与未读折算（批六四八；自 ListSessionSummaries
// 抽出，两条列表查询同源）。viewer 空（匿名/鉴权关）=不做未读折算（Unread 恒 false）。
//
// 为什么内存合并而非 SELECT 子查询：GORM Select 的 `?` 带参绑定在 SQLite 不可靠
// （实测「no such column: <value>」——占位符没被替换成绑定参数而是裸拼进了 SQL），
// 参数化 SELECT 子查询弃用；bq_session_read 是复合主键小表，viewer 单键全量取出
// 与逐行子查询代价同量级，且双方言一致。
func foldSessionUnread(ctx context.Context, db *gorm.DB, viewer string, out []SessionSummary) {
	readAts := map[string]time.Time{}
	if viewer != "" {
		var reads []model.SessionRead
		if err := db.WithContext(ctx).Where("user_id = ?", viewer).Find(&reads).Error; err == nil {
			for _, r := range reads {
				readAts[r.SessionID] = r.ReadAt
			}
		}
	}
	for i := range out {
		out[i].ReadAt = readAts[out[i].SessionID]
		// 终态词表单源=kernel contract（会话级终态：succeeded/failed/cancelled/timed_out
		// ——与前端 utils/sessionStatus 的 TERMINAL_STATUSES 同族，两语言各持词表、契约面由
		// e2e/走查兜）；Unread=终态 && 未打开过或打开早于最后一次内容写。
		st := out[i].Status
		terminal := st == contract.StatusSucceeded || st == contract.StatusFailed ||
			st == contract.StatusCancelled || st == "timed_out"
		out[i].Unread = viewer != "" && terminal && (out[i].ReadAt.IsZero() || out[i].UpdatedAt.After(out[i].ReadAt))
	}
}

// MarkSessionRead 打开即落已读游标（upsert，SQLite/PG 双方言 Save 语义一致：
// 复合主键全匹配时 UPDATE，否则 INSERT）。
func MarkSessionRead(ctx context.Context, db *gorm.DB, userID, sessionID string) error {
	return db.WithContext(ctx).Save(&model.SessionRead{UserID: userID, SessionID: sessionID, ReadAt: time.Now()}).Error
}

// SetSessionTeamID 会话挂/摘团队（批次九十四；服务层已完成守卫与存在性校验）。
func SetSessionTeamID(ctx context.Context, db *gorm.DB, sessionID, teamSlug string) error {
	return db.WithContext(ctx).Model(&model.Session{}).Where("session_id = ?", sessionID).
		Update("team_id", teamSlug).Error
}

// SetSessionTraceID 回写会话链路 ID（M6：自动化拍 trace 贯穿 run→会话→日志面）。
func SetSessionTraceID(ctx context.Context, db *gorm.DB, sessionID, traceID string) error {
	return db.WithContext(ctx).Model(&model.Session{}).Where("session_id = ?", sessionID).
		Update("trace_id", traceID).Error
}

// LatestSessionByCreatorSince 取某创建者身份在 since 之后创建的最新会话（M6 接管认领：
// winner 建会话成功但未回写 run 就崩溃时，接管方按 creator=automation:<id> + 时间下界
// 认出孤儿会话，避免再建一条）。created_at 两侧均由 winner 时钟写入，跨副本时钟偏差
// 不影响本比较（同一行数据库的时间序列）。
func LatestSessionByCreatorSince(ctx context.Context, db *gorm.DB, creator string, since time.Time) (*model.Session, error) {
	var sess model.Session
	err := db.WithContext(ctx).
		Where("creator = ? AND created_at >= ?", creator, since).
		Order("created_at desc, id desc").First(&sess).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sess, nil
}

// chainRunQuery 链运行查询条件单源（列表/总数/状态计数三处共用，避免筛选口径漂移）。
// slug 空=全工作流；status 空=全部状态（支持逗号分隔多值）；q 空=不搜索；
// owner 非空=本人 + 本队共享（fail-closed）。
func chainRunQuery(ctx context.Context, db *gorm.DB, slug, status, q, owner string, teamSlugs []string) *gorm.DB {
	dbq := db.WithContext(ctx).Model(&model.Session{}).Where("entry = ?", "chain")
	if slug != "" {
		dbq = dbq.Where("pinned_expert = ?", slug)
	}
	if status != "" {
		vals := make([]string, 0, 2)
		for _, s := range strings.Split(status, ",") {
			if s = strings.TrimSpace(s); s != "" {
				vals = append(vals, s)
			}
		}
		switch len(vals) {
		case 0:
		case 1:
			dbq = dbq.Where("status = ?", vals[0])
		default:
			dbq = dbq.Where("status IN ?", vals)
		}
	}
	if q = strings.TrimSpace(q); q != "" {
		// LIKE 通配符转义单源 = gormx.LikeContains（q 含 %/_ 按**字面**匹配；q=% 不再
		// 放大成全量——2026-12-11 43 回归电池实弹抓出，与 2026-09-22 安全批同族，
		// 是 LIKE 单源化波的漏网之鱼；sqlite 须显式 ESCAPE 子句）。
		like := strings.ToLower(gormx.LikeContains(q))
		dbq = dbq.Where(
			`LOWER(title) LIKE ? ESCAPE '\' OR LOWER(case_id) LIKE ? ESCAPE '\' OR LOWER(pinned_expert) LIKE ? ESCAPE '\' OR LOWER(host) LIKE ? ESCAPE '\'`,
			like, like, like, like)
	}
	// 归属过滤（2026-10-23 安全评测补）：此前本查询**只按 entry 过滤** ⇒ 任意登录用户
	// 拿到全平台链运行历史（他人 session_id/host/token 用量/成本/用户名）。
	// 与 ListSessionSummaries 同款：owner 非空时只取本人 + 本队共享。
	if owner != "" {
		if len(teamSlugs) > 0 {
			dbq = dbq.Where("creator = ? OR team_id IN ?", owner, teamSlugs)
		} else {
			dbq = dbq.Where("creator = ?", owner)
		}
	}
	return dbq
}

// ListChainRunSummaries 链运行历史（entry=chain；新→旧）。链会话由 ChainSvc.Run 经
// sessionCreator 把链 slug 落在 expertSlug 位（PinnedExpert 列），该列即「这条会话属于
// 哪条链」的查询键。批次一百七十四：空 slug=跳过该过滤（全工作流运行统一视图）。
// 2026-12 运行记录真分页：status（多值）+ q 搜索 + offset/limit（前端「共 N 条」不再按截断假总数）。
func ListChainRunSummaries(ctx context.Context, db *gorm.DB, slug, status, q string, limit, offset int, owner string, teamSlugs []string) ([]SessionSummary, error) {
	var out []SessionSummary
	err := chainRunQuery(ctx, db, slug, status, q, owner, teamSlugs).
		Select("session_id", "case_id", "status", "title", "host",
			"prompt_tokens", "completion_tokens", "llm_calls", "cost_usd", "cost_unpriced_calls", "updated_at", "pinned_expert", "creator").
		Order("id DESC").Limit(limit).Offset(offset).
		Find(&out).Error
	return out, err
}

// CountChainRunSummaries 当前 slug+status+q 筛选下的总条数（真分页依据）。
func CountChainRunSummaries(ctx context.Context, db *gorm.DB, slug, status, q, owner string, teamSlugs []string) (int64, error) {
	var n int64
	err := chainRunQuery(ctx, db, slug, status, q, owner, teamSlugs).Count(&n).Error
	return n, err
}

// CountChainRunStatuses 当前 slug+q 下各状态全量计数（不受 status 筛选影响，供筛选标签）。
func CountChainRunStatuses(ctx context.Context, db *gorm.DB, slug, q, owner string, teamSlugs []string) (map[string]int64, error) {
	type statusRow struct {
		Status string
		N      int64
	}
	var rows []statusRow
	err := chainRunQuery(ctx, db, slug, "", q, owner, teamSlugs).
		Select("status, count(*) as n").Group("status").Scan(&rows).Error
	out := make(map[string]int64, len(rows))
	for _, r := range rows {
		out[r.Status] = r.N
	}
	return out, err
}

// SettleOrphanSteps 会话收敛后把仍处 created/running 的环节行批量收 failed（消除
// 时间线永久「卡顿条」与环节统计面的永久污染）。返回收敛行数。
//
// 为什么口径从「只收 running」放宽到「created + running」（批次五百四十五）：两类残留
// 同源——都是**环节迁移写丢失**的产物：`created → running` 的启动迁移丢了留下
// created 行，`running → 终态` 的收口迁移丢了留下 running 行。只收 running 会让
// created 残留永久滞留（取消路径同样漏）。
//
// 为什么需要它：环节行的状态迁移写散落在 plan/flow/experts/recovery 四簇且**丢弃
// 返回值**，写一丢（DB 抖动或编排 ctx 已死）就留下永久残留 ⇒ 时间线永久「卡顿条」+
// 环节统计面永久污染，且 failed 环节计数系统性偏低（资源图谱与 needs_review 都按
// failed 计数，残留的 running 环节两头不靠）。
func SettleOrphanSteps(ctx context.Context, db *gorm.DB, sessionID, note string) (int64, error) {
	res := db.WithContext(ctx).Model(&model.CaseStep{}).
		Where("session_id = ? AND status IN ?", sessionID, []string{contract.StatusCreated, contract.StatusRunning}).
		Updates(map[string]any{"status": contract.StatusFailed, "error": note})
	return res.RowsAffected, res.Error
}

// CountOrphanStepsOfTerminalSessions 终态会话仍挂着的未收口环节行数（created/running）。
//
// 这是**结算兜底的自检面**（批次五百四十五）：终态收敛会结算滞留环节，正常路径恒 0；
// 非零 = 有终态会话的环节行没被收口（结算写失败，或该会话走了没兜底的终态路径）。
func CountOrphanStepsOfTerminalSessions(ctx context.Context, db *gorm.DB) (int64, error) {
	var n int64
	err := db.WithContext(ctx).Model(&model.CaseStep{}).
		Where("status IN ?", []string{contract.StatusCreated, contract.StatusRunning}).
		Where("EXISTS (SELECT 1 FROM bq_session s WHERE s.session_id = bq_case_step.session_id AND s.status IN ?)",
			model.SessionTerminalStatuses).
		Count(&n).Error
	return n, err
}

// UpdateSessionTitle 会话标题重命名（任意状态；标题列单写，不动首条输入事件）。
func UpdateSessionTitle(ctx context.Context, db *gorm.DB, sessionID, title string) error {
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("session_id = ?", sessionID).
		Update("title", title).Error
}

// cascadeSessionTable 一张会话派生表 + 它的**会话引用列**（空 = session_id）。
//
// 为什么带列：会话引用并不总落在裸 session_id 上——工具调用账本（批691）的
// session_id 列存的是「会话#环节」作用域（同一环节的重试共用一个账本），
// 裸等值删不掉它 ⇒ 按基会话列（model.InvocationBaseSession 落库）删。
type cascadeSessionTable struct {
	name string
	col  string
}

// cascadeSessionTables 会话派生表清单（DeleteSessionCascade 据此清理；反射守卫测试
// repo_session_cascade_test.go 强制每个带 SessionID 的模型在此表或 keepSessionRefTables
// 显式登记——新增会话派生表漏级联会在测试期暴露，而不是留下孤儿行）。
// 附件（Attachment）不在此清单：service 层 Delete 走 atts.DeleteForSession 连盘上文件
// 一并清，库行删除跟随文件面。
var cascadeSessionTables = []cascadeSessionTable{
	{name: model.Event{}.TableName()},
	{name: model.CaseStep{}.TableName()},
	{name: model.Approval{}.TableName()},
	{name: model.SessionInput{}.TableName()},
	{name: model.SessionTarget{}.TableName()},
	{name: model.SessionShare{}.TableName()},
	{name: model.SessionCompact{}.TableName()},
	{name: model.ChainResume{}.TableName()},
	{name: model.SessionTodo{}.TableName()},
	{name: model.Feedback{}.TableName()},
	{name: model.SessionGrant{}.TableName()},
	{name: model.ImBinding{}.TableName()},
	{name: model.TicketLink{}.TableName()},
	{name: model.Artifact{}.TableName()},
	// 工具调用账本：作用域列含环节后缀 ⇒ 按基会话列删（见 cascadeSessionTable 注释）。
	{name: model.Invocation{}.TableName(), col: "base_session_id"},
	// ArtifactVersion 无 session_id 列（经 artifact_id 关联），删除前先按会话产物
	// id 清版本（见 DeleteSessionCascade）——不入本清单。
}

// keepSessionRefTables 带 session_id 引用但**不随会话删除**的台账/审计表（显式登记，
// 与级联清单互斥）：评测回放台账/自动化 run 台账/告警台账/访问审计/知识面溯源/
// 事件源留痕（自带保留窗口清扫）/自动化规则的最后会话指针。
var keepSessionRefTables = []string{
	model.EvalCaseResult{}.TableName(), model.AutomationRun{}.TableName(),
	model.Alert{}.TableName(), model.AccessLog{}.TableName(),
	model.MemoryAtom{}.TableName(), model.WebhookEvent{}.TableName(),
	model.Automation{}.TableName(),
}

// DeleteSessionCascade 终态会话硬删（列表清理用）：级联清全部会话派生表（清单见
// cascadeSessionTables），单事务——半删状态比不删更糟。仅终态可删的校验在 service 层。
func DeleteSessionCascade(ctx context.Context, db *gorm.DB, sessionID string) error {
	return gormx.InTransactionContext(ctx, db, func(tx *gorm.DB) error {
		// 产物版本经 artifact_id 关联（无 session_id 列），先查后删。
		var artifactIDs []string
		if err := tx.Model(&model.Artifact{}).Where("session_id = ?", sessionID).
			Pluck("artifact_id", &artifactIDs).Error; err != nil {
			return err
		}
		if len(artifactIDs) > 0 {
			if err := tx.Where("artifact_id IN ?", artifactIDs).Delete(&model.ArtifactVersion{}).Error; err != nil {
				return err
			}
		}
		// 副作用闸（批694）：两表都没有 session_id 列，按各自的关联面清——
		// 动作行的 key = 调用 ID ⇒ 经账本 base_session_id 圈定（必须在账本
		// 级联删除**之前**取）；资源行是「会话#环节/工具」串 ⇒ 前缀清。
		var callIDs []string
		if err := tx.Model(&model.Invocation{}).Where("base_session_id = ?", sessionID).
			Pluck("call_id", &callIDs).Error; err != nil {
			return err
		}
		if len(callIDs) > 0 {
			if err := tx.Where("key IN ?", callIDs).Delete(&model.EffectAction{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("resource = ? OR resource LIKE ?", sessionID, sessionID+"#step:%").
			Delete(&model.EffectResource{}).Error; err != nil {
			return err
		}
		for _, table := range cascadeSessionTables {
			col := table.col
			if col == "" {
				col = "session_id"
			}
			if err := tx.Exec("DELETE FROM "+table.name+" WHERE "+col+" = ?", sessionID).Error; err != nil {
				return err
			}
		}
		return tx.Where("session_id = ?", sessionID).Delete(&model.Session{}).Error
	})
}

// CopyChainResume 链锚点随 fork 接管（批次九十八）：原会话的 bq_chain_resume 行复制到
// 新会话名下（chain+nodes 原样；input_sha 同源沿用——fork 后以同输入续跑即命中锚点，
// 换输入由 loadChainResume 既有语义自动重置）。原会话无锚点=无操作。
func CopyChainResume(ctx context.Context, db *gorm.DB, fromSessionID, toSessionID string) error {
	var row model.ChainResume
	err := db.WithContext(ctx).Where("session_id = ?", fromSessionID).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	row.SessionID = toSessionID
	return db.WithContext(ctx).Create(&row).Error
}

// CountSessionsByTeamToday 当日（本地时区零点起）挂团会话计数（批次一百二十团队配额
// 闸：created_at >= 今日零点 AND team_id=X）。
func CountSessionsByTeamToday(ctx context.Context, db *gorm.DB, teamSlug string) (int64, error) {
	start := localDayStart(time.Now())
	var n int64
	err := db.WithContext(ctx).Model(&model.Session{}).
		Where("team_id = ? AND created_at >= ?", teamSlug, start).
		Count(&n).Error
	return n, err
}

// localDayStart 该时刻**所在本地日**的零点（本地时区）。
//
// # 为什么不能写 time.Now().Local().Truncate(24 * time.Hour)
//
// `time.Time.Truncate` 落在**绝对时间**上（Go 的 zero time = 公元 1 年 **UTC** 零点）
// ⇒ 24h 的整数倍是 **UTC 午夜**，**不是本地午夜**。本仓时区 UTC+8 ⇒ 窗口起点实为
// **当地 08:00** ⇒ 团队日配额闸漏算当地 00:00–08:00 创建的会话
// ⇒ 配额实际比规定**松最多 8 小时/天**（非整小时偏移区偏 5.5h；含 DST 的区 23/25 小时日
// 同样错）。
//
// 抽成独立函数还让判据可以**确定性地**钉住它（不依赖运行时刻、不受 SQLite 时间精度影响）。
//
// # 实现已交给上游（批次三百八十九）
//
// 自然日边界的**口径单源**是 `oekit/pkg/timex.BeginningOfDay`（本地时区零点，
// 与本函数逐字同构）——本仓另写一份等于把同一口径复制到第二处：上游修了时区
// 语义而本仓那份不跟着改，差异会以「配额闸算错自然日」的形式出现。
// 故本函数保留为**薄壳**（语义解释留在这里，判据继续钉行为），实现转发上游。
func localDayStart(t time.Time) time.Time {
	return timex.BeginningOfDay(t)
}

// ListRecentHostExperts 同主机近期终态会话的非空粘性专家（批次一百六十一 记忆先读
// 路由提示面的数据面）：只取 succeeded 且 pinned_expert 非空，按 updated_at 降序取
// 窗口 limit 条——调用侧按次数聚合（平票取最近）。主机为空/limit 非正返回空。
func ListRecentHostExperts(ctx context.Context, db *gorm.DB, host, excludeSessionID string, limit int) ([]string, error) {
	if host == "" || limit <= 0 {
		return nil, nil
	}
	var out []string
	err := db.WithContext(ctx).Model(&model.Session{}).
		Where("host = ? AND session_id <> ? AND pinned_expert <> '' AND status = ?",
			host, excludeSessionID, model.SessionSucceeded).
		Order("updated_at DESC").Limit(limit).
		Pluck("pinned_expert", &out).Error
	return out, err
}

// ClaimLeaseTTL 认领租约缺省时限（M1d）：派发循环每拍续期（30s ≈ 100 拍 @300ms），
// 持有者进程死亡后租约过期 → SessionLeaseHeld=false（摘门裁定的活判据）。
const ClaimLeaseTTL = 30 * time.Second

// SessionLeaseHeld 认领租约活持有判据（M1d）：**单源 = kernel taskboard.LeaseHeld**
// （issue #335 的跨实现单点判据；宿主把会话行折成 Task 适配形状调用，不另写第二份
// 等价判据）。owner 非空=claimed 态；LeaseUntil 零值=不限期按在持判。
func SessionLeaseHeld(s *model.Session, now time.Time) bool {
	state := kstaskboard.StateOpen
	if s.Owner != "" {
		state = kstaskboard.StateClaimed
	}
	return kstaskboard.LeaseHeld(kstaskboard.Task{
		State: state,
		Lease: kstaskboard.Lease{Until: s.LeaseUntil},
	}, now)
}

// RenewSessionLeases 本副本在飞会话租约批量续期（M1d 派发循环每拍调用）：
// owner=本副本且在飞态（running/waiting_approval）的行延长 lease_until。
// 只续本副本在飞行——续期不是接管（taskboard renew 语义），claim_token 不动。
//
// **节流**（2026-12-04 prod-home 实弹）：只在剩余租期不足 1/3 时写。此前每拍
// （300ms）无条件 UPDATE ⇒ 3.3 次写/秒；慢盘（rpi/USB）单次 0.5–0.9s，SQLite
// 单写者被续期打满，事件流 INSERT 排队到 ~10s，读请求等锁触发 API 超时。
// 30s TTL 下约每 20s 一次写；续期阈值留 1/3 余量——即使连续两拍续期失败，
// 租约仍未过期。
func RenewSessionLeases(ctx context.Context, db *gorm.DB, owner string, ttl time.Duration) error {
	if ttl <= 0 {
		ttl = ClaimLeaseTTL
	}
	now := time.Now()
	return db.WithContext(ctx).Model(&model.Session{}).
		Where("owner = ? AND status IN ?", owner, []string{model.SessionRunning, model.SessionWaitingApproval}).
		Where(db.Where("lease_until IS NULL").Or("lease_until < ?", now.Add(ttl/3))).
		Update("lease_until", now.Add(ttl)).Error
}
