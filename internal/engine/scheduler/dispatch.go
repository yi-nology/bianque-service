// 专家调度面（专家调度设计 2026-09-24 阶段一/三）：调度策略解析（条目→表级→conf→代码
// 四级回落）、改派错误分类（瞬态重试/权限类不重试的主流共识）、能力画像排序（bq_case_step
// 聚合，成功率优先——同级冲突时让历史表现说话）。
package scheduler

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 代码级最终缺省：同域改派一次（存量行为）、不跨域。条目/表级/conf 均未声明时生效。
const (
	defaultSameDomainFailover = 1
	capabilityCacheTTL        = 30 * time.Second
)

// resolveDispatchPolicy 解析专家调度策略：条目 dispatch > conf 覆盖 > 表级 dispatch_defaults
// > 代码缺省。conf（Deps.FailoverSameDomain/CrossDomain）作为运维全局旋钮置顶——仅覆盖
// 未在条目显式声明的字段。
func (s *Scheduler) resolveDispatchPolicy(slug string) (sameDomain int, crossDomain bool) {
	def := agents.DispatchPolicy{}
	if tbl := s.d().Reg.Routing(); tbl != nil {
		if tbl.DispatchDefaults != nil {
			def = tbl.DispatchDefaults.Effective(def)
		}
		if e, ok := tbl.BySlug(slug); ok && e.Dispatch != nil {
			def = e.Dispatch.Effective(def)
		}
	}
	if s.d().FailoverSameDomain != nil && def.SameDomainFailover == nil {
		v := *s.d().FailoverSameDomain
		def.SameDomainFailover = &v
	}
	if s.d().FailoverCrossDomain != nil && def.CrossDomain == nil {
		v := *s.d().FailoverCrossDomain
		def.CrossDomain = &v
	}
	return def.Resolved()
}

// dispatchErrorClass 改派错误分类（主流重试共识）：transient=瞬态（超时/连接类）可跨域
// 兜底；fatal=权限/审批/治理类换专家也是白跑，直接终态；other=不确定，仅同域重试。
func dispatchErrorClass(errMsg string) string {
	l := strings.ToLower(errMsg)
	transient := []string{"timeout", "deadline", "context canceled", "connection", "connect", "refused", "unavailable", "temporarily", "502", "503", "504", "429"}
	for _, m := range transient {
		if strings.Contains(l, m) {
			return "transient"
		}
	}
	fatal := []string{"权限", "未授权", "unauthorized", "forbidden", "403", "401", "审批", "黑名单", "拒绝", "checksum", "身份校验"}
	for _, m := range fatal {
		if strings.Contains(l, m) {
			return "fatal"
		}
	}
	return "other"
}

// expertCapability 专家能力画像（阶段三）：bq_case_step 聚合的成功率，调度排序用。
type expertCapability struct {
	Runs        int
	SuccessRate float64
}

// capabilityCache 画像快照（TTL 缓存；查询失败沿用旧快照，无快照时排序退化为表序）。
type capabilityCache struct {
	mu      sync.Mutex
	at      time.Time
	cap     map[string]expertCapability
	queried bool
}

func (s *Scheduler) capabilities(ctx context.Context, db *gorm.DB) map[string]expertCapability {
	s.capMu.Lock()
	if s.cap != nil && s.cap.queried && time.Since(s.cap.at) < capabilityCacheTTL {
		defer s.capMu.Unlock()
		return s.cap.cap
	}
	s.capMu.Unlock()

	if db == nil { // 直构 Scheduler（tests）无 DB：无画像，排序退化表序
		s.capMu.Lock()
		defer s.capMu.Unlock()
		if s.cap == nil {
			s.cap = &capabilityCache{}
		}
		return s.cap.cap
	}

	// 查询在锁外做：TTL 过期后的首个触发者承担查询耗时，其余派发请求不再在锁上排队
	// （结果覆盖写，并发窗口内多查一次可接受）。
	stats, err := repo.ListExpertCapabilities(ctx, db)

	s.capMu.Lock()
	defer s.capMu.Unlock()
	if s.cap == nil {
		s.cap = &capabilityCache{}
	}
	s.cap.queried = true
	s.cap.at = time.Now()
	if err != nil {
		s.logf("能力画像查询失败（沿用旧快照/表序）: %v", err)
		return s.cap.cap
	}
	m := make(map[string]expertCapability, len(stats))
	for _, c := range stats {
		m[c.Slug] = expertCapability{Runs: int(c.Runs), SuccessRate: c.SuccessRate}
	}
	s.cap.cap = m
	return m
}

// failoverCandidates 改派候选（有序）：sameDomain=true 限同 route_group；false=跨域
// 全表。均排除 tried、仅 kind=llm 且启用中，按能力画像（成功率降序，无画像退化为
// 优先级+slug 表序）排序。
func (s *Scheduler) failoverCandidates(from string, tried map[string]bool, sameDomain bool) []string {
	def, ok := s.d().Reg.Get(from)
	if !ok || def.Kind != agents.KindLLM {
		return nil
	}
	tbl := s.d().Reg.Routing()
	if tbl == nil {
		return nil
	}
	group := ""
	if e, ok := tbl.BySlug(from); ok {
		group = e.RouteGroup
	}
	if sameDomain && group == "" {
		return nil
	}
	type cand struct {
		slug, prio string
	}
	var cands []cand
	for _, e := range tbl.Entries() {
		if tried[e.Slug] || e.Slug == from {
			continue
		}
		if sameDomain && e.RouteGroup != group {
			continue
		}
		if d, ok := s.d().Reg.Get(e.Slug); !ok || d.Kind != agents.KindLLM {
			continue
		}
		if !s.d().Plug.Enabled(e.Slug) {
			continue
		}
		cands = append(cands, cand{e.Slug, e.RoutePriority})
	}
	if len(cands) == 0 {
		return nil
	}
	caps := s.capabilities(context.Background(), s.d().DB)
	// 稳定排序：成功率降序 → 优先级 → slug（无画像数据=0 分，退化为既有表序语义）。
	rank := func(c cand) (float64, string, string) {
		if cp, ok := caps[c.slug]; ok && cp.Runs > 0 {
			return cp.SuccessRate, c.prio, c.slug
		}
		return -1, c.prio, c.slug // 无画像排最后，保守让位给有数据者
	}
	for i := 1; i < len(cands); i++ {
		for j := i; j > 0; j-- {
			ri, pi, si := rank(cands[j-1])
			rj, pj, sj := rank(cands[j])
			if ri < rj || (ri == rj && (pi > pj || (pi == pj && si > sj))) {
				cands[j-1], cands[j] = cands[j], cands[j-1]
				continue
			}
			break
		}
	}
	out := make([]string, 0, len(cands))
	for _, c := range cands {
		out = append(out, c.slug)
	}
	return out
}

// dispatchContextNote 调度上下文结构化注入（阶段一·交接载荷结构化）：意图槽位/目标端点
// 以结构段随 flowInput 下发——此前交接=裸文本拼接，槽位证据（target_kind/standard/plan）
// 只活在台账里，下游专家看不到。追加式不替换原文；反问轮不注入（调用方闸）。
func dispatchContextNote(sess *model.Session, dec Decision) string {
	var b strings.Builder
	// 禁复述纪律（批次一百五十七）：模型曾把本段原文复述进报告（展示层 sanitizeReportMd
	// 兜底存量，此处收敛源头行为）。
	b.WriteString("【调度上下文】（结构化补充，仅供分析参考，以用户原始表述为准；禁止原样复述进报告）")
	target := "本机"
	if sess.Cluster != "" {
		target = "K8s 集群 " + sess.Cluster
	} else if sess.Host != "" {
		target = sess.Host
	}
	b.WriteString("\n诊断目标: " + target)
	if st, ok := dec.Slots[SlotTarget]; ok && st.Value != "" {
		b.WriteString("\n目标类型: " + map[string]string{"host": "远程主机", "k8s": "K8s 集群/Pod", "local": "本机"}[st.Value] + "（" + st.Source + "）")
	}
	if st, ok := dec.Slots[SlotStandard]; ok && st.Value != "" {
		b.WriteString("\n症状维度: " + st.Value + "（" + st.Source + "）")
	}
	if dec.Slots.PlanTrue() {
		b.WriteString("\n方案意图: 是（含处置/修复诉求，产出须落到可执行方案）")
	}
	return b.String()
}

// stepCall runAgentStep 的静态调用参数束（stickyFailover 改派重入同参换 slug 用）。
type stepCall struct {
	ctx         context.Context
	wctx        context.Context // 编排 ctx 已死时的终态写句柄（detached）
	db          *gorm.DB
	sess        *model.Session
	parent      *uint64
	seq         int
	caller      string
	stepType    string
	instruction string
	depth       int
	artifacts   []protocol.Report
}

// stickyFailover 粘性失败改派（专家调度设计 2026-09-24 泛化，自 steps.go 拆出）：策略
// 数据化——条目 dispatch > 表级 dispatch_defaults > conf 旋钮 > 代码缺省（同域一次/
// 不跨域，=存量 a 方案行为）。候选按能力画像（成功率降序，无画像退化表序）排序；错误
// 分类对齐主流共识：瞬态（超时/连接类）同域耗尽后允许跨域兜底一次，权限/审批类换专家
// 也是白跑（不跨域）。每个候选自立环节显形；引擎（kind=engine）与链顶不经此路径。
// 返回 (rep, err)：rep 非 nil=改派成功；rep nil=未改派或全部仍失败，err 为累计错误
// （无路径=原样返回），调用方据此走降级占位。
func (s *Scheduler) stickyFailover(c stepCall, slug string, stepID uint64, runErr error) (*protocol.Report, error) {
	sameDomain, crossDomain := s.resolveDispatchPolicy(slug)
	tried := map[string]bool{slug: true}
	sameCands := s.failoverCandidates(slug, tried, true)
	sid, cid := c.sess.SessionID, c.sess.CaseID
	if len(sameCands) > 0 || (crossDomain && dispatchErrorClass(runErr.Error()) == "transient") {
		_, _ = repo.SetStepError(c.wctx, c.db, stepID, runErr.Error())
		_, _ = repo.TransitionStep(c.wctx, c.db, stepID, stepRunning, stepFailed)
		s.pubStepFinished(sid, cid, stepID, slug, stepFailed)
	}
	for i := 0; i < sameDomain && i < len(sameCands); i++ {
		sib := sameCands[i]
		tried[sib] = true
		s.pub(sid, cid, &stepID, eventbus.EventReportViolation, "warn",
			map[string]any{"error": runErr.Error(), "fallback": "同域改派 → " + sib})
		_, rep2, err2 := s.runAgentStep(c.ctx, c.sess, c.parent, c.seq, c.caller, sib, c.stepType, c.instruction, c.depth, c.artifacts)
		if err2 == nil {
			return rep2, nil
		}
		runErr = fmt.Errorf("%w（已同域改派 %s 仍失败）", runErr, sib)
	}
	if crossDomain && dispatchErrorClass(runErr.Error()) == "transient" {
		if cands := s.failoverCandidates(slug, tried, false); len(cands) > 0 {
			sib := cands[0]
			s.pub(sid, cid, nil, eventbus.EventReportViolation, "warn",
				map[string]any{"error": runErr.Error(), "fallback": "瞬态跨域兜底 → " + sib})
			_, rep2, err2 := s.runAgentStep(c.ctx, c.sess, c.parent, c.seq, c.caller, sib, c.stepType, c.instruction, c.depth, c.artifacts)
			if err2 == nil {
				return rep2, nil
			}
			runErr = fmt.Errorf("%w（已跨域兜底 %s 仍失败）", runErr, sib)
		}
	}
	return nil, runErr
}
