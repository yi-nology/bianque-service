package compact

// 跨轮结论滚动压缩（批次三十六，对标 ZCode compaction 的扁鹊简版）。
//
// 问题：FinalReport 是单列——每轮成功收尾覆写时上一轮结论即丢失；dialogueHistory 只能
// 喂「近 8 条用户输入 + 上一轮结论截 1600 字」，多轮诊断的中期发现滚动蒸发，LLM 重复
// 探查或自相矛盾。ZCode 的解法是 token 压力触发的两级压缩（microcompact 清旧工具结果 +
// 全量摘要保留最近一轮），扁鹊取其骨架：
//
//   - 折叠时机 = FinalReport 即将被覆写之前（成功收尾/接管/超时/失败四路，见 HandleTask
//     与 finalizeXxx 调用点）——被覆写的旧结论追加进 bq_session_compact.Pendings（原文
//     保留，零 LLM 成本）；
//   - 压力触发 = 摘要+Pendings 估算 token 超过 CompactThresholdTokens 时，起一个
//     【历史压缩】judge 只读环节把旧摘要+更早结论折叠为结构化摘要（对标 ZCode summary
//     compaction），保留最近一轮结论原文（preserved tail）；
//   - 熔断 = 压缩环节连续失败 CompactFailLimit 次停用本会话 LLM 折叠（继续追加原文，
//     由 MaxCompactPendings 容量护栏兜底），对标 ZCode failureCount 熔断；
//   - 装配 = dialogueHistory 追加【此前诊断摘要】+【更早结论】槽位，读取失败静默降级
//     （fail-open：压缩面任何异常都不阻断编排，最坏退化为现状行为）。
//
// 成本纪律：不超压力阈值不动 LLM——常规会话每轮只多一行 upsert；折叠环节是收尾路径上
// 的同步调用（下一轮认领以状态迁移为界，时序天然串行），仅在长会话偶发。

import (
	"context"
	"encoding/json"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/adjudicate"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/pressure"
	"github.com/oekit/gormx/tenant"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oagentkit/textx/textutil"
	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// 上下文管理面（god object 分解 · 第 12 簇：Compactor 6 方法 / 四文件）。
//
// compact.go（跨轮结论滚动压缩）+ report_stream.go（报告流式分片）+ pricing.go（计价）+
// dialogue.go（跨轮历史装配）合为一簇：四者共同管理「喂进 LLM 的上下文是什么」——
// 压缩、拼装、流式下发、计量。拆开会把上下文这一件事摊成四个文件互相调用。
//
// Core 是**消费者侧窄接口**（宿主适配器实现）：本簇只认契约，不认宿主的具体类型——
// 换宿主实现不动簇内代码。
type Core interface {
	contract.PublisherAware // Deps() + Logf/LogWarn + Publisher()
	// Flow 编排引擎面（折叠环节要跑 judge 只读环节）。
	Flow() contract.Flow
	// PressureHot 压力高水位闸（usage 锚定：预折叠触发条件之一；读取失败恒 false）。
	//
	// 为什么就地声明而不进契约包：只有上下文打包簇消费它（编排面问的是另一组问题，
	// 见 contract.PressureMonitor）——**单消费者的能力面不是跨簇边界**。
	PressureHot(ctx context.Context, db *gorm.DB, sessionID string) bool
}

// Compactor 上下文打包面实现（宿主只经 contract.Compactor 窄接口消费）。
type Compactor struct{ Core }

// New 构造上下文打包面（宿主适配器接线点）。
func New(c Core) *Compactor { return &Compactor{Core: c} }

// ── 宿主对外面：finalizeCore 反向消费 ────────────────────────────────────

const (
	// DefaultCompactThresholdTokens 压力触发缺省阈值（估算 token）：摘要+近轮结论合计
	// 超过即折叠。2200 token ≈ 3300 汉字——约等于 2 轮完整结论+摘要的体量，普通 2~3 轮
	// 会话不触发。
	DefaultCompactThresholdTokens = 2200
	// CompactFailLimit 压缩环节连续失败停用阈值（对标 ZCode 熔断：连续失败 ≥3 跳过）。
	CompactFailLimit = 3
	// MaxCompactPendings 结论原文保留上限：折叠停用/失败时防 Pendings 无限增长；超限
	// 丢最旧（丢出来的信息量 ≤ 现状行为——现状只保留 1 轮）。
	MaxCompactPendings = 4
)

// compactStepMarker 【历史压缩】环节指令前缀（mock 嗅探标记，勿改字面）。
const compactStepMarker = "【历史压缩】"

// foldHistoryOnOverwrite FinalReport 覆写前调用：把 sess.FinalReport 里的旧结论折叠进
// 压缩面。四路覆写点（HandleTask 成功收尾 / 接管 / 超时 / 失败）各自在覆写前调用一次，
// 同一轮内恰好一处执行（各覆写路径互斥返回），无双折叠。best-effort：任何失败只告警，
// 不阻断收尾。
func (cx *Compactor) FoldHistoryOnOverwrite(db *gorm.DB, sess *model.Session) {
	if cx.Deps().CompactThresholdTokens < 0 { // 配置显式关闭：压缩面整体旁路（行为=现状）
		return
	}
	prev := strings.TrimSpace(sess.FinalReport)
	if prev == "" { // 首轮无旧结论可折叠
		return
	}
	ctx, cancel := contract.DetachedCtx()
	defer cancel()

	row, err := repo.GetSessionCompact(ctx, db, sess.SessionID)
	if err != nil {
		cx.LogWarn("session=%s 压缩面读取失败（本轮不折叠）: %v", sess.SessionID, err)
		return
	}
	if row == nil {
		row = &model.SessionCompact{SessionID: sess.SessionID}
	}
	pend := append(repo.SessionCompactPendings(row), textutil.TruncEllipsis(prev, contract.CapCompactPending))
	if len(pend) > MaxCompactPendings {
		pend = pend[len(pend)-MaxCompactPendings:]
	}

	summary := row.Summary
	threshold := cx.Deps().CompactThresholdTokens
	if threshold == 0 {
		threshold = DefaultCompactThresholdTokens
	}
	before := EstimateTokens(summary + strings.Join(pend, "\n"))
	trigger := before > threshold
	// 窗口高水位预折叠闸（批次二百八十七，dsh compaction「confirmed overflow 更激进」
	// 同意）：usage 锚定证明上一请求已顶到窗口 85%——即使压缩面未过自身阈值，只要有
	// 可折材料（≥pressure.PressureFoldFloor）也预折一轮，给下一轮历史槽瘦身。pressureHot 只信
	// usage 真值锚（折叠时点无装配语境），读取失败恒 false（fail-open 不误折）。
	if !trigger && before > pressure.PressureFoldFloor && cx.PressureHot(ctx, db, sess.SessionID) {
		trigger = true
	}
	if trigger && row.FailCount < CompactFailLimit {
		// 本轮工具关键发现（批次二百八十六）：折叠材料从「旧结论」扩为「旧结论+本轮
		// 工具产出异常精选」——中期工具级证据（报错栈/超时/拒绝行）不再只存在于
		// bq_event 死档，随折叠进摘要槽供后续轮 LLM 面消费。仅折叠触发时选取
		//（不触发=不查询，常规轮零额外读放大）。
		findings := cx.roundToolFindings(ctx, db, sess.SessionID)
		if folded, ferr := cx.compactSummaryStep(ctx, sess, summary, pend, findings); ferr != nil || strings.TrimSpace(folded) == "" {
			row.FailCount++
			cx.LogWarn("session=%s 历史压缩环节失败（fail_count=%d，连续 %d 次后停用折叠）: %v",
				sess.SessionID, row.FailCount, CompactFailLimit, ferr)
		} else {
			after := EstimateTokens(folded)
			summary = textutil.TruncEllipsis(strings.TrimSpace(folded), contract.CapCompactSummary)
			pend = pend[len(pend)-1:] // preserved tail：保留最近一轮结论原文
			row.FailCount = 0
			cx.Publisher().Pub(sess.SessionID, sess.CaseID, nil, eventbus.EventHistoryCompacted, "info", map[string]any{
				"before_tokens": before, "after_tokens": after,
				"summary_chars": len([]rune(summary)), "pending_count": len(pend),
			})
		}
	}
	row.Summary = summary
	repo.SetSessionCompactPendings(row, pend)
	if err := repo.SaveSessionCompact(ctx, db, row); err != nil {
		cx.LogWarn("session=%s 压缩面写入失败（本轮折叠丢弃）: %v", sess.SessionID, err)
	}
}

// FoldAndClearStaleReport 新轮开始时处理上一轮终报：**先折叠旧结论进压缩面，
// 再清空终报位**。
//
// # 为什么要有这个动作（2026-10-30 实弹，生产环境）
//
// 终态续跑时 `final_report` **不清** ⇒ 新轮在跑期间，读者（控制台 / extapi）
// 读到的是**上一轮**的终报。实弹形态：恢复循环写了「## 会话失败…请重新发起」，
// 而新轮其实正在跑（第 6 步 running、第 1/2 步都 succeeded）⇒
// 界面显示「已失败，请重新发起」与真实进展**相反**——用户据此以为要重来，实际在跑。
//
// # 为什么顺序是「先折叠再清」
//
// 裸清会**丢**上一轮结论：压缩面拿不到它 ⇒ 下一轮 LLM 看不到上一轮诊断 ⇒
// 多轮对话质量退化（上一轮的结论恰恰是「基于这次工作流结论继续追问」的价值所在）。
// ⇒ 先折叠（信息进压缩面，下一轮 LLM 仍能读到）→ 再清（终报位不再误导读者）。
//
// best-effort：折叠失败只告警（`FoldHistoryOnOverwrite` 内部语义），
// 但**清终报仍执行**——理由：旧结论在 bq_event 事件流里（report_delta）仍有留存，
// 而「读者看到上一轮失败结论」是**当下**的误导，比历史结论丢失更伤。
func (cx *Compactor) FoldAndClearStaleReport(db *gorm.DB, sess *model.Session) {
	if sess == nil || strings.TrimSpace(sess.FinalReport) == "" {
		return // 首轮无旧结论：no-op（零写放大）
	}
	// ① 旧结论进压缩面（保留给下一轮 LLM 读）。
	cx.FoldHistoryOnOverwrite(db, sess)
	// ② 清终报位（读者不再看到上一轮结论）。经 SetSessionFinal 走**写边界单源**
	// （禁直写 final_report 列），nil 投影 ⇒ 协议投影一并清空。
	if err := repo.SetSessionFinal(tenant.WithoutScope(context.Background()), db, sess.SessionID, "", nil); err != nil { // 批734 治理面豁免
		cx.LogWarn("session=%s 清旧终报失败（本轮读者仍会看到上一轮结论）: %v", sess.SessionID, err)
	}
}

// compactSummaryStep 历史压缩环节（judge 只读，留痕可回放、用量照常归因）：把旧摘要与
// 近轮结论折叠为结构化摘要，返回摘要正文。findings=本轮工具关键发现精选（批次二百
// 八十六，可空——CompactNow 手动路径无轮次语境传 nil）。指令前缀 compactStepMarker
// 是 mock 分派嗅探标记（llm/mock.go），不得改动字面。
func (cx *Compactor) compactSummaryStep(ctx context.Context, sess *model.Session, summary string, pend, findings []string) (string, error) {
	var b strings.Builder
	b.WriteString(compactStepMarker + "把以下多轮诊断历史折叠为一份摘要，供下一轮诊断作为背景。要求：保留用户核心诉求、关键发现（具体指标/主机/证据）、已做过的检查与结论、未决问题；丢弃重复表述与过程性叙述。输出统一报告 JSON，摘要正文写在 summary 字段（不超过 1200 字）。\n")
	if sm := strings.TrimSpace(summary); sm != "" {
		b.WriteString("【既有摘要】\n" + sm + "\n")
	}
	b.WriteString("【待折叠结论】")
	for _, p := range pend {
		b.WriteString("\n- " + p)
	}
	if len(findings) > 0 {
		b.WriteString("\n【本轮工具关键发现】（异常片段确定性精选，摘要中保留其证据细节：主机/指标/报错原文关键词）")
		for _, f := range findings {
			b.WriteString("\n- " + f)
		}
	}
	step, rep, err := cx.Flow().RunAgentStep(ctx, sess, nil, 1, "ops-scheduler", adjudicate.JudgeSlug, "readonly", b.String(), 1, nil)
	_ = step // 环节留痕已落库；降级判定走报告结构标记（step.Status 不随 DB 迁移回写内存值）
	if err != nil || rep == nil {
		return "", err
	}
	// LLM 失败在 RunAgentStep 内降级为占位报告（err==nil 返回）——占位文本不采信当摘要
	//（deny-by-default：失败的产出不可信），按失败计入熔断。
	if adjudicate.IsPlaceholder(*rep) || strings.TrimSpace(rep.Summary) == "" {
		return "", ekiterrors.Newf("压缩环节降级（%s），摘要不采信", adjudicate.DegradedMark)
	}
	return strings.TrimSpace(rep.Summary), nil
}

// CompactNow 手动压缩（页面「立即压缩」，对标 ZCode /compact 命令）：无视压力阈值，对
// 压缩面现有材料（摘要+近轮结论原文）强制折叠一轮。与自动折叠的差别：用户显式动作，
// 失败响亮返回（不静默降级不熔断计数）；且无视 CompactThresholdTokens 配置（负=只关
// 自动压力折叠，不剥夺显式操作）。running/waiting_approval 拒绝——与编排并发会竞写
// 压缩面。返回 (compacted, summary, pendingCount, error)；compacted=false=无待折叠材料。
func (cx *Compactor) CompactNow(ctx context.Context, db *gorm.DB, sessionID string) (bool, string, int, error) {
	sess, err := repo.GetSession(ctx, db, sessionID)
	if err != nil {
		return false, "", 0, err
	}
	if sess.Status == model.SessionRunning || sess.Status == model.SessionWaitingApproval {
		return false, "", 0, ekiterrors.NewBadRequestError("编排进行中，暂不能压缩（等本轮收尾后再试）")
	}
	row, err := repo.GetSessionCompact(ctx, db, sessionID)
	if err != nil {
		return false, "", 0, err
	}
	if row == nil {
		return false, "", 0, nil
	}
	pend := repo.SessionCompactPendings(row)
	if len(pend) <= 1 {
		// 无可折材料：preserved tail（最近一轮原文）不折——它是「摘要之外的原文底线」，
		// 折掉就退化为纯摘要（对标 ZCode Auto 压缩恒保留最近一组原样）。当前 FinalReport
		// 是活结论槽，也不属于折叠面。
		return false, row.Summary, len(pend), nil
	}
	folded, ferr := cx.compactSummaryStep(ctx, sess, row.Summary, pend, nil) // 手动路径无轮次语境：不带工具发现槽
	if ferr != nil {
		return false, "", 0, ekiterrors.Wrap(ferr, "压缩失败")
	}
	summary := textutil.TruncEllipsis(folded, contract.CapCompactSummary)
	pend = pend[len(pend)-1:] // preserved tail：与自动折叠同口径
	row.Summary = summary
	repo.SetSessionCompactPendings(row, pend)
	if serr := repo.SaveSessionCompact(ctx, db, row); serr != nil {
		return false, "", 0, serr
	}
	before := EstimateTokens(strings.Join(pend, "\n"))
	cx.Publisher().Pub(sessionID, sess.CaseID, nil, eventbus.EventHistoryCompacted, "info", map[string]any{
		"before_tokens": before, "after_tokens": EstimateTokens(summary),
		"summary_chars": len([]rune(summary)), "pending_count": len(pend), "manual": true,
	})
	return true, summary, len(pend), nil
}

// toolFindingMarkers 工具发现槽的异常判据（批次二百八十六）：结果文本命中任一标记即
// 进精选（大小写不敏感——英文标记按小写形态比对）。判据刻意偏宽（槽位自身有条数×
// 截断双钳）：宁可摘要环节多看几行可疑输出，不可丢关键报错；全文权威留痕仍在
// bq_event，精选只影响摘要材料。
var toolFindingMarkers = []string{
	"error", "failed", "failure", "fatal", "panic", "timeout", "timed out",
	"refused", "denied", "unreachable", "exception", "critical",
	"异常", "失败", "超时", "拒绝", "错误", "不可达", "无法",
}

// roundToolFindings 本轮工具产出确定性精选（批次二百八十六，压缩面扩容）：本轮
// turn_started（批次二百八十四轮括号）之后的 tool_result 事件里挑异常片段作折叠摘要
// 材料——「tool=片段」形态，单条截 contract.CapToolFinding、至多 contract.MaxToolFindings 条（取最新）。
// 无轮次锚点（存量会话/事件缺失）返回空：宁可不折，不可错折上一轮发现。读取失败
// 降级为空（fail-open，压缩面任何异常不阻断编排的既有纪律）。
func (cx *Compactor) roundToolFindings(ctx context.Context, db *gorm.DB, sessionID string) []string {
	starts, err := repo.ListEventsByType(ctx, db, sessionID, eventbus.EventTurnStarted, 1)
	if err != nil || len(starts) == 0 {
		return nil
	}
	sinceID := starts[0].ID // ListEventsByType limit=1 = 最新一条（本轮锚点）
	evs, err := repo.ListEventsByType(ctx, db, sessionID, eventbus.EventToolResult, 400)
	if err != nil {
		return nil
	}
	type toolPayload struct {
		Tool   string `json:"tool"`
		Result string `json:"result"`
	}
	var findings []string
	for i := range evs {
		ev := &evs[i]
		if ev.ID <= sinceID {
			continue // 更早轮次的事件：其发现在各自轮的折叠窗口已有机会入槽
		}
		var p toolPayload
		if json.Unmarshal(ev.Payload, &p) != nil || p.Result == "" {
			continue
		}
		lower := strings.ToLower(p.Result)
		hit := false
		for _, m := range toolFindingMarkers {
			if strings.Contains(lower, m) {
				hit = true
				break
			}
		}
		if !hit {
			continue
		}
		findings = append(findings, p.Tool+"="+textutil.TruncEllipsis(p.Result, contract.CapToolFinding))
	}
	if len(findings) > contract.MaxToolFindings {
		findings = findings[len(findings)-contract.MaxToolFindings:] // 取最新（evs 升序）
	}
	return findings
}
