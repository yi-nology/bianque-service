// diag_svc 一键诊断包（批次二百七十五，企业级 P1 运维支持面）：售后/支持取证单 JSON
// ——版本/配置摘要（脱敏）/存储与表计数/迁移账本/审计链校验/健康/近期错误事件/24h 会话
// 统计。admin-only（handler 守卫）；导出动作本身入审计链（diagnostics.export——
// 配置摘要离边界同敏感度于用户导出，批268 user.export 同律）。
//
// 脱敏红线：配置摘要由装配期手工收白名单字段（run.go 收集），**不整配置序列化**——
// webhook URL/密钥引用/DNS 含 token 一律不进包（URL 记非空布尔，批266 同律）。
package hostdiag

import (
	"context"
	"maps"
	"os"
	"runtime"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/effects"
	"git.enjoye.top/enjoydream/bianque/internal/mandate"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/policyver"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
)

// AuditDiagnosticsExport 诊断包导出动作（审计词表）。
const AuditDiagnosticsExport = "diagnostics.export"

// stalledWaitGrace 滞留等待审批态的宽限期：决策落地后编排侧回迁 running 是毫秒级的，
// 超过宽限期仍停在 waiting_approval 才算滞留（正常等待期不误报）。
const stalledWaitGrace = time.Minute

// DiagSvc 诊断包服务。
type DiagSvc struct {
	db      *gorm.DB
	audit   *audit.AuditSvc
	version string
	// effects 统一副作用队列（nil=未装配 ⇒ 只报库内统计，不报进程内健康）。
	effects *effects.Queue
	// summary 配置摘要（装配期手工收白名单字段，脱敏已过）。
	summary map[string]any
}

// NewDiagSvc 构造（version=构建注入版本号）。
func NewDiagSvc(db *gorm.DB, version string) *DiagSvc {
	return &DiagSvc{db: db, version: version, summary: map[string]any{}}
}

// SetAudit 注入审计面（nil=no-op）。
func (s *DiagSvc) SetAudit(a *audit.AuditSvc) { s.audit = a }

// SetEffects 注入副作用队列（nil=no-op）。
func (s *DiagSvc) SetEffects(q *effects.Queue) { s.effects = q }

// SetConfigSummary 装配期收配置摘要（白名单字段；调用方保证脱敏）。
func (s *DiagSvc) SetConfigSummary(m map[string]any) {
	maps.Copy(s.summary, m)
}

// Bundle 组装诊断包（v 视角归因；actor 归因于调用者）。
func (s *DiagSvc) Bundle(ctx context.Context, actor string) (map[string]any, error) {
	if s == nil || s.db == nil {
		return map[string]any{}, nil
	}
	host, _ := os.Hostname()
	out := map[string]any{
		"generated_at": time.Now().UTC().Format(time.RFC3339),
		"version":      s.version,
		"hostname":     host,
		"go_version":   runtime.Version(),
		"config":       s.summary,
	}

	// 存储面：方言+关键表计数（行数量级是排障第一眼信息）。
	tables := map[string]any{}
	for name, model := range map[string]any{
		"bq_session": &model.Session{}, "bq_event": &model.Event{}, "bq_user": &model.User{},
		"bq_audit_log": &model.AuditLog{}, "bq_approval": &model.Approval{},
		"bq_credential": &model.Credential{}, "bq_plugin": &model.Plugin{},
		"bq_schema_migrations": &model.SchemaMigration{},
	} {
		var n int64
		if err := s.db.WithContext(ctx).Model(model).Count(&n).Error; err == nil {
			tables[name] = n
		}
	}
	out["storage"] = map[string]any{"dialect": s.db.Name(), "tables": tables}

	// 迁移账本对账视图（status 同款；孤/orphan 与不可逆态直接可见）。
	if rows, err := repo.MigrateStatus(ctx, s.db); err == nil {
		ms := make([]map[string]any, 0, len(rows))
		for _, r := range rows {
			ms = append(ms, map[string]any{
				"version": r.Version, "name": r.Name, "applied": r.Applied,
				"applied_at": r.AppliedAt, "irreversible": r.Irreversible,
			})
		}
		out["migrations"] = ms
	} else {
		out["migrations_error"] = err.Error()
	}

	// 审计链校验（开启时）：断链/截断档直接进包，支持侧一眼定性。
	if s.audit != nil {
		if res, err := s.audit.Verify(ctx, 0, s.audit.GenesisAnchored()); err == nil {
			out["audit_chain"] = res
		} else {
			out["audit_chain_error"] = err.Error()
		}
	}

	// 健康快探：db ping。
	if err := s.db.WithContext(ctx).Exec("SELECT 1").Error; err != nil {
		out["health"] = map[string]any{"db": "fail: " + err.Error()}
	} else {
		out["health"] = map[string]any{"db": "ok"}
	}

	// 近期错误/告警事件（截 20 条；payload 截 300 字防包体爆炸）。
	var evs []model.Event
	if err := s.db.WithContext(ctx).
		Where("level IN ?", []string{"error", "warn", "warning"}).
		Order("id DESC").Limit(20).Find(&evs).Error; err == nil {
		out["recent_errors"] = compactEvents(evs, 300)
	}

	// 24h 会话统计（终态分布=排障常用面）。
	stats := map[string]any{}
	var total int64
	s.db.WithContext(ctx).Model(&model.Session{}).
		Where("created_at > ?", time.Now().Add(-24*time.Hour)).Count(&total)
	stats["created_24h"] = total
	for _, st := range []string{"running", "succeeded", "failed", "cancelled"} {
		var n int64
		s.db.WithContext(ctx).Model(&model.Session{}).
			Where("status = ? AND updated_at > ?", st, time.Now().Add(-24*time.Hour)).Count(&n)
		stats[st+"_24h"] = n
	}
	// 等待审批态现状与滞留面（批次五百四十四）：waiting_approval 是审批/提问挂起的唯一
	// 停留点，挂起期的会话状态迁移写（进入 waiting_approval / 回迁 running）一旦丢失，
	// 会话就永久滞留在该态 ⇒ 终态写只认 running 起点 ⇒ 会话永不入终态。
	//
	// 两个数分开报：**在等人决策**（waiting_approval）与**等不到人了**（stalled_waiting）
	// ——前者是正常态，后者是故障态，混成一个数就看不出故障。
	// 口径：stalled = 会话仍在 waiting_approval，而其审批单已终态且决策已过宽限期。
	var waiting int64
	s.db.WithContext(ctx).Model(&model.Session{}).
		Where("status = ?", model.SessionWaitingApproval).Count(&waiting)
	stats["waiting_approval"] = waiting
	if n, err := repo.CountStalledWaitingSessions(ctx, s.db, stalledWaitGrace); err == nil {
		stats["stalled_waiting"] = n
	} else {
		stats["stalled_waiting_error"] = err.Error()
	}
	// 滞留环节行自检（批次五百四十五）：终态会话仍挂着未收口的环节行 = 结算兜底没生效
	// （结算写失败或该会话走了没兜底的终态路径）。正常路径恒 0。
	if n, err := repo.CountOrphanStepsOfTerminalSessions(ctx, s.db); err == nil {
		stats["orphan_steps"] = n
	} else {
		stats["orphan_steps_error"] = err.Error()
	}
	out["sessions"] = stats

	// 授权策略面（批次五百一十八）：当前版本 + 四块摘要 + 落后会话数。
	//
	// 为什么进诊断包而不是新端点：它回答的是「这台机器的授权规则是哪一版、历史会话差
	// 几代」，与版本/配置摘要/迁移账本属同一族问题（支持取证第一眼要看的东西）；单开
	// 端点会让「策略可追」变成又一个没人打开的面。
	out["policy"] = s.policySection(ctx)

	// 在途会话的阶段分布（批次五百二十）：阶段表（internal/model/stage.go）的
	// **第一处生产消费**——批次五百一十三只落了判定核，没有任何调用方，属典型
	// 「声明了但没接执行体」。这一段把它接上，顺带回答排障第一问：这台机器此刻
	// 有几个会话在等人、几个在自己跑。
	out["stages"] = s.stagesSection(ctx)

	// 入口准入台账（批次五百二十五，方案 §3.2）：最近 24h 的入站判定分布。
	//
	// 为什么进诊断包而不是新开端点：它回答的是「现在拦掉了什么 / 放开会接哪些活」，
	// 与 policy / stages 同属排障第一眼；单开端点只会变成又一个没人打开的面。
	// 数据源**只读 bq_admission**，不按当前规则重算——重算就是第二套判定。
	out["admission"] = s.admissionSection(ctx)

	// 授权快照面（批次五百二十六，方案 §3.3）：快照数 / 已吊销 / **受影响**数。
	// 「受影响」不是「版本落后」——落后只是候选，是否失效要按快照依赖的面逐条重校验。
	// 这一段就是方案里 policyEffects 的等价物：只报告受影响的，不做批量吊销。
	out["mandate"] = s.mandateSection(ctx)

	// 统一副作用队列面（批次五百二十八，方案 §4.2）：逐 kind 的积压/死信/连续失败。
	// 「积压」与「连续失败」必须分开报：前者是「还有多少事没做完」，后者是「做的事
	// 全失败了」——合成一个健康度就会丢掉这个区别，而后者才是故障。
	out["effects"] = s.effectsSection(ctx)

	s.audit.Record(audit.AuditEntry{Actor: actor, Action: AuditDiagnosticsExport,
		ResourceType: "diagnostics", ResourceID: "bundle"})
	return out, nil
}

// policySection 授权策略面：当前版本 + 四块摘要 + 落后会话数。
func (s *DiagSvc) policySection(ctx context.Context) map[string]any {
	snap := policyver.Current()
	out := map[string]any{"version": snap.Version.String(), "assigned": !snap.Version.IsZero()}
	if snap.Version.IsZero() {
		// 未装配：如实报「没有登记过策略面」，**不伪造版本**——伪造会让「两机同版」
		// 的对比变成假绿，而那正是这个段存在的意义。
		return out
	}

	roles := make(map[string]int, len(snap.Surface.Roles))
	for role, perms := range snap.Surface.Roles {
		roles[role] = len(perms)
	}
	eff := snap.Surface.EffectiveAdmission()
	out["surfaces"] = map[string]any{
		"roles": roles,
		"admission": map[string]any{
			"listed_unaddressed":   string(eff.ListedUnaddressed),
			"unlisted_addressed":   string(eff.UnlistedAddressed),
			"unlisted_unaddressed": string(eff.UnlistedUnaddressed),
		},
		"tenancy_rules": len(snap.Surface.Tenancy),
		"guards":        guardsSummary(snap.Surface.Guards),
	}

	if n, err := s.staleSessionCount(ctx, snap.Version.String()); err == nil {
		out["stale_sessions"] = n
	} else {
		out["stale_sessions_error"] = err.Error()
	}
	return out
}

// staleSessionCount 已结束但策略版本落后的会话数。
//
// 口径三选一里最保守的那个：只数**终态且带版本**的会话。运行中的会话本来就在旧策略
// 下跑完，把它们算进「落后」会让数字恒为正（每改一次策略都在途一批），指标随即失去
// 意义；未带版本的存量会话（本列上线前创建）同理不计——它们不是「落后」，是「没有
// 版本」，混在一起就等于把「迁移欠账」和「策略漂移」合并成同一个数。
func (s *DiagSvc) staleSessionCount(ctx context.Context, cur string) (int64, error) {
	if cur == "" {
		return 0, nil
	}
	var n int64
	err := s.db.WithContext(ctx).Model(&model.Session{}).
		Where("policy_version <> ? AND policy_version <> ''", cur).
		Where("status IN ?", []string{model.SessionSucceeded, model.SessionFailed, model.SessionCancelled, model.SessionTimedOut}).
		Count(&n).Error
	return n, err
}

// admissionSection 入口准入台账（批次五百二十五）：窗口内判定总数 / 判定为正数 /
// 按 (scope, disposition, reason_code, cell) 分桶的前 N 行。
//
// 只读台账，不带 mode：mode 是「闸开不开」（行为开关），台账是「判成了什么」。
// 把 mode 混进这一段会让「0 条台账」有两种解释（没开闸 / 开了但没入站）——
// 而诊断面最忌讳的就是一个数字有两种成因。
func (s *DiagSvc) admissionSection(ctx context.Context) map[string]any {
	since := time.Now().Add(-24 * time.Hour)
	sec := map[string]any{"window": "24h"}
	accept, total, err := repo.AdmissionWouldAccept(ctx, s.db, since)
	if err != nil {
		// 观测面故障如实显形，不伪造成 0（0 会被读成「没有入站」）。
		sec["error"] = err.Error()
		return sec
	}
	sec["total"] = total
	sec["would_accept"] = accept
	rows, err := repo.AdmissionBuckets(ctx, s.db, since, 20)
	if err != nil {
		sec["buckets_error"] = err.Error()
		return sec
	}
	buckets := make([]map[string]any, 0, len(rows))
	for _, b := range rows {
		buckets = append(buckets, map[string]any{
			"scope": b.Scope, "disposition": b.Disposition,
			"reason_code": b.ReasonCode, "cell": b.Cell, "count": b.Count,
		})
	}
	sec["buckets"] = buckets
	return sec
}

// stagesSection 在途会话的阶段分布。
//
// **口径与边界（诚实记账，别让 0 骗人）**：本段只喂得到**会话自身列**的输入
// （status / pending_question / needs_review），因此三档本段**不作判定**——
// needs_input（要查 bq_session_input 终态）、needs_approval（要查 bq_approval 的
// pending 行）、blocked（要查环节报告）。它们的 0 表示「算不出来」而不是「没有」，
// 故显式列进 undetermined，消费方据此决定这几个数能不能看。宁可承认边界，也不让
// 缺输入的 0 伪装成「真的没有」——那是本仓假绿的同族形态。
//
// 判据面（stages_section_test.go 钉住）：8 档键齐全（漏一档即红）、undetermined
// 与实际喂入面对齐、终态会话不进统计、查询失败不冒充零在途。
func (s *DiagSvc) stagesSection(ctx context.Context) map[string]any {
	counts := make(map[string]int, len(model.AllStages()))
	for _, st := range model.AllStages() {
		counts[string(st)] = 0
	}

	var rows []model.Session
	err := s.db.WithContext(ctx).
		Where("status NOT IN ?", model.SessionTerminalStatuses).
		Find(&rows).Error
	if err != nil {
		// 不落零值 map 冒充「零在途」：查询失败与真零在途必须能分辨。
		return map[string]any{"error": err.Error()}
	}
	for _, r := range rows {
		counts[string(model.StageOf(model.StageInput{
			Status:          r.Status,
			PendingQuestion: r.PendingQuestion,
			NeedsReview:     r.NeedsReview,
			Queued:          r.Status == model.SessionCreated,
		}))]++
	}
	return map[string]any{
		"total":  len(rows),
		"counts": counts,
		// basis 是本段真正喂入的输入面；与 StageInput 的字段一一对应，
		// 少了哪个就必须出现在 undetermined 里（用例双向核对）。
		"basis": []string{"status", "pending_question", "needs_review", "queued"},
		"undetermined": []string{
			string(model.StageNeedsInput),
			string(model.StageNeedsApproval),
			string(model.StageBlocked),
		},
	}
}

// guardsSummary 只展开「排障会问」的几项——全展开等于把配置摘要搬第二遍。
func guardsSummary(g policyver.Guards) map[string]any {
	return map[string]any{
		"auth_enabled":               g.AuthEnabled,
		"isolation_enabled":          g.IsolationEnabled,
		"approval_default_mode":      g.ApprovalDefaultMode,
		"approval_separate_approver": g.ApprovalSeparateApprover,
		"anon_daily_questions":       g.AnonDailyQuestions,
	}
}

// compactEvents 事件瘦身（type/level/created_at+payload 截断字符串）。
func compactEvents(evs []model.Event, maxPayload int) []map[string]any {
	out := make([]map[string]any, 0, len(evs))
	for _, e := range evs {
		p := string(e.Payload)
		if len(p) > maxPayload {
			p = p[:maxPayload] + "…"
		}
		out = append(out, map[string]any{
			"id": e.ID, "session_id": e.SessionID, "type": e.Type,
			"level": e.Level, "created_at": e.CreatedAt, "payload": p,
		})
	}
	return out
}

// mandateSection 授权快照面（批次五百二十六，方案 §3.3）：快照数 / 已吊销 / 受影响数。
//
// 「受影响」的口径必须逐条重校验（mandate.Recheck 按快照登记的面比），不能用
// 「policy_version != current」代替——后者是候选集，不是结论：一个只依赖准入面的
// 授权，在角色矩阵变更后依然成立，把它算进「受影响」会让这个数字失去意义
// （而失去意义的指标等于没有指标）。
// effectsSection 统一副作用队列面（批次五百二十八，方案 §4.2）。
//
// 逐 kind 两个口径并行上报：
//
//   - 库内：pending（队列行数，含在途与死信）/ due（此刻可执行）/ dead_letter（重试
//     耗尽，not_before 被推到哨兵时刻，永不再到期但**留行可见**）；
//   - 进程内：consecutive_failures / alerting（连续失败达阈值）/ delivered / deferred /
//     parked / claim_failures / claim_alerting（连续认领失败达阈值）。deferred 单独报
//     是因为「延后」不是失败——它涨得再高也不该告警（方案判据 3：Later 一万次 ⇒
//     attempts 仍 0）。
//
// state_write_failures（批次五百四十三）是第四组：效果做完了但结果没写进库。
// 它的后果在其余任何一列上都看不出来——成功送达时 delivered 照涨、失败时 pending
// 照涨，而「下轮会重跑」「attempts 永远到不了上限」两条都藏在库里看不出的地方。
//
// claim_* 三列（批次五百四十一）与执行侧那组**刻意分开**：库读不出来时 worker 连试都
// 没试，consecutive_failures 恒为 0——「故障越严重指标越正常」。此前这条路径只写一行
// WARN，队列静默停摆而本段一无所知。alert_after 对两个 streak 同值（同一个 3 次）。
func (s *DiagSvc) effectsSection(ctx context.Context) map[string]any {
	kinds := effects.Kinds()
	now := time.Now()
	sec := map[string]any{"alert_after": effects.DefaultAlertAfter}
	stats, err := repo.EffectStats(ctx, s.db, kinds, now)
	if err != nil {
		sec["error"] = err.Error()
	}
	health := map[string]effects.KindHealth{}
	for _, h := range s.effects.Health() { // nil 队列 => nil 切片
		health[h.Kind] = h
	}
	rows := make([]map[string]any, 0, len(kinds))
	for _, k := range kinds {
		row := map[string]any{"kind": k, "registered": false}
		if st, ok := stats[k]; ok {
			row["pending"] = st.Pending
			row["due"] = st.Due
			row["dead_letter"] = st.DeadLetter
			row["max_attempts_seen"] = st.MaxAttempts
		}
		if h, ok := health[k]; ok {
			row["registered"] = h.Registered
			row["concurrency"] = h.Concurrency
			row["consecutive_failures"] = h.ConsecutiveFailures
			row["alerting"] = h.Alerting
			// 认领失败与执行失败分开上报（批次五百四十一）：库读不出来时这一类的
			// consecutive_failures 恒为 0（压根没执行），**故障越严重指标越正常**——
			// 不把这一列摆出来，停摆只能靠人去读日志发现。
			row["claim_failures"] = h.ClaimFailures
			row["claim_alerting"] = h.ClaimAlerting
			if h.LastClaimError != "" {
				row["last_claim_error"] = h.LastClaimError
			}
			// 记账写失败（批次五百四十三）：成功送达但删行写不进去 ⇒ 下轮重跑（重复送达）；
			// 失败落库写不进去 ⇒ attempts 不增长、永远到不了死信上限。这两条后果在别的
			// 列上都看不出来（delivered 照涨、pending 照涨），所以必须单列。
			row["state_write_failures"] = h.StateWriteFailures
			if h.LastStateError != "" {
				row["last_state_error"] = h.LastStateError
			}
			row["delivered"] = h.Delivered
			row["deferred"] = h.Deferred
			row["parked"] = h.Parked
			if h.LastError != "" {
				row["last_error"] = h.LastError
			}
			if !h.LastSuccessAt.IsZero() {
				row["last_success_at"] = h.LastSuccessAt.Format(time.RFC3339)
			}
		}
		rows = append(rows, row)
	}
	sec["kinds"] = rows
	return sec
}

func (s *DiagSvc) mandateSection(ctx context.Context) map[string]any {
	cur := policyver.Current()
	sec := map[string]any{"policy_version": cur.Version.String(), "assigned": !cur.Version.IsZero()}
	total, revoked, stale, err := repo.MandateStats(ctx, s.db, cur.Version.String())
	if err != nil {
		sec["error"] = err.Error()
		return sec
	}
	sec["total"] = total
	sec["revoked"] = revoked
	sec["stale_candidates"] = stale

	rows, err := repo.ListStaleMandates(ctx, s.db, cur.Version.String(), 500)
	if err != nil {
		sec["candidates_error"] = err.Error()
		return sec
	}
	affected := 0
	for i := range rows {
		if dec := mandate.Recheck(&rows[i], cur.Surface); !dec.Allow {
			affected++
		}
	}
	sec["affected"] = affected
	// 扫描上限如实披露：超过上限时 affected 是下界，不是全量。
	if len(rows) >= 500 {
		sec["scanned"] = 500
		sec["truncated"] = true
	}
	return sec
}
