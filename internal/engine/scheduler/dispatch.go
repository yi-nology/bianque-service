// 专家调度面（专家调度设计 2026-09-24 阶段一/三）：调度策略解析（条目→表级→conf→代码
// 四级回落）、改派错误分类（瞬态重试/权限类不重试的主流共识）、能力画像排序（bq_case_step
// 聚合，成功率优先——同级冲突时让历史表现说话）。
package scheduler

import (
	"context"
	"fmt"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"regexp"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/agent-harness/eventbus"
	"github.com/yi-nology/agent-harness/protocol"
	"github.com/yi-nology/agent-harness/toolfail"
)

// 派发面子结构（god object 分解 · 第 9 簇：dispatch 8 方法 / 两文件 + 2 处自有状态）。
//
// dispatch.go + dispatch_route.go 合为一簇：能力画像（capabilities）与派发策略
// （resolveDispatchPolicy / failoverCandidates / stickyFailover / toolingDispatch）、
// 路由落点（classifyFor / updatePinned / isChainAnchor）共用同一份装配视图，
// 拆开会把簇内边变成簇外边。
//
// **状态一并下沉**：capMu/cap（能力画像缓存）此前挂在 Scheduler 上，但全部读写者都只
// 服务本簇——留在宿主等于把簇的私有缓存与它的锁暴露给其余方法。
//
// failoverCandidates / stickyFailover 被 flowCore 反向消费、isChainAnchor 被
// generalistCore 反向消费，宿主保留三个接口实现壳（依赖方向的必要端点）。
type dispatchCore interface {
	d() *Deps
	flow() *flowEngine
	logf(format string, args ...any)
	Publisher() contract.Publisher
}

// 代码级最终缺省：同域改派一次（存量行为）、不跨域。条目/表级/conf 均未声明时生效。
const (
	defaultSameDomainFailover = 1
	capabilityCacheTTL        = 30 * time.Second
)

type dispatcher struct {
	c dispatchCore

	mu  sync.Mutex // cap 缓存锁
	cap *capabilityCache
}

func newDispatcher(c dispatchCore) *dispatcher { return &dispatcher{c: c} }

// dispatch 惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。
func (s *Scheduler) dispatch() *dispatcher {
	s.dpOnce.Do(func() { s.dp = newDispatcher(s) })
	return s.dp
}

// resolveDispatchPolicy 解析专家调度策略：条目 dispatch > conf 覆盖 > 表级 dispatch_defaults
// > 代码缺省。conf（Deps.FailoverSameDomain/CrossDomain）作为运维全局旋钮置顶——仅覆盖
// 未在条目显式声明的字段。
func (dp *dispatcher) resolveDispatchPolicy(slug string) (sameDomain int, crossDomain bool) {
	def := agents.DispatchPolicy{}
	if tbl := dp.c.d().Reg.Routing(); tbl != nil {
		if tbl.DispatchDefaults != nil {
			def = tbl.DispatchDefaults.Effective(def)
		}
		if e, ok := tbl.BySlug(slug); ok && e.Dispatch != nil {
			def = e.Dispatch.Effective(def)
		}
	}
	if dp.c.d().FailoverSameDomain != nil && def.SameDomainFailover == nil {
		v := *dp.c.d().FailoverSameDomain
		def.SameDomainFailover = &v
	}
	if dp.c.d().FailoverCrossDomain != nil && def.CrossDomain == nil {
		v := *dp.c.d().FailoverCrossDomain
		def.CrossDomain = &v
	}
	return def.Resolved()
}

// ── 宿主对外面：flowCore / generalistCore 反向消费 ────────────────────────

// dispatchTransientStatus / dispatchFatalStatus：HTTP 状态码判定**必须带词边界**。
//
// 为什么不能用裸 strings.Contains("403")：本函数吃的 errMsg 来自
// internal/engine/runner 包装后的错误——runner.go 会把工具原始输出片段（%.600s）
// 拼进错误消息，而输出超预算的提示文案（harness/spill.TruncHint）是
// 「省略中段 %d 字节（全长 %d）」。字节数、行号、PID、端口里出现 3 位数字是常态，
// 「省略中段 4032 字节」会被裸 Contains("403") 命中判成 fatal → 瞬态跨域兜底被错误
// 抑制；「共 429 行」这类计数则会误升级为 transient → 白烧一次跨域改派（额外 LLM
// 调用与配额）。\b 词边界把「数字是更长数字的一部分」整类排除。
var (
	dispatchTransientStatus = regexp.MustCompile(`\b(429|502|503|504)\b`)
	dispatchFatalStatus     = regexp.MustCompile(`\b(401|403)\b`)
)

// dispatchErrorClass 改派错误分类（主流重试共识）：transient=瞬态（超时/连接类）可跨域
// 兜底；fatal=权限/审批/治理类换专家也是白跑，直接终态；other=不确定，仅同域重试。
//
// # 判定面：error 链优先，文本兜底（批次三百五十三）
//
// 本函数此前**只认文本**（吃 errMsg 字符串），而它的输入是 runner 层用 %w 逐层包裹
// 过来的错误链——链是完整的，判定却把它拍平了。这正是「生产者没给类型」病根的
// 消费侧症状：明明有一条链可读，却退回文本匹配，精度受限于上游文案
// （AGENTS.md「错误文本判定：第二个病根是生产者没给类型」）。
//
// 现在改为两级判定，**顺序不可调换**：
//
//  1. **error 链**（新）：先问 toolfail.Classify(err)。该包**零文本匹配**——只走
//     errors.As（链上已有的 *Failure / 错误自报 Retryable）与 errors.Is（哨兵集），
//     判不出才归 ClassUnknown。宿主侧的生产者一旦发出类型，判定立刻从「猜文案」
//     变成「读类型」；没发类型时逐级回落，行为与此前逐字一致。
//  2. **文本兜底**（旧逻辑原样保留）：链上判不出类型时的既有路径，一个字没改。
//
// # 为什么不能只留链判定
//
// 现阶段本仓的传输层错误**大多还没有类型**（生产者多在 mcpkit 等外仓，且
// errorAsObservation 把业务失败降级成文本观察——业务失败面刻意不落 toolfail，
// 见 AGENTS.md 推论 3）。只留链判定会让绝大多数真实瞬态落到 ClassUnknown，
// 跨域兜底整体失效。故文本兜底**必须留**，直到生产者侧普遍给型。
//
// # 为什么链判定放在文本之前
//
// 链判定是「生产者已经知道答案」的那一份，比文本更具体也更稳定：文本会被改写、
// 会被拼进工具输出片段（%.600s）、会被「已同域改派 X 仍失败」这类噪声污染，
// 链不会。生产者给型时优先用它，是把「已知答案」用上；生产者没给型时文本兜底
// 保持现状。两级并存不产生新的判定面，故不构成行为面变更。
func dispatchErrorClass(err error) string {
	if err == nil {
		return "other"
	}
	// 第一级：error 链。toolfail.Classify 全程走 errors.As/errors.Is，不碰文本。
	switch toolfail.Classify(err) {
	case toolfail.ClassTransient, toolfail.ClassRateLimited, toolfail.ClassSelfReported:
		return "transient"
	case toolfail.ClassAuthentication, toolfail.ClassNotFound,
		toolfail.ClassPermissionDenied, toolfail.ClassInvalidArgument:
		return "fatal"
	}
	// ClassPermanent 与 ClassUnknown 都落不到上面两档：永久性失败换专家也是白跑，
	// 但它与「不确定」不同——前者同域重试同样无益，跨域兜底更无益，归 other 即可
	//（other 的语义就是「不确定，仅同域重试」，不跨域）。
	//
	// 第二级：文本兜底（与批次三百四十六前的实现逐字一致）。
	l := strings.ToLower(err.Error())
	for _, m := range []string{"timeout", "deadline", "context canceled", "connection", "connect", "refused", "unavailable", "temporarily"} {
		if strings.Contains(l, m) {
			return "transient"
		}
	}
	if dispatchTransientStatus.MatchString(l) {
		return "transient"
	}
	for _, m := range []string{"权限", "未授权", "unauthorized", "forbidden", "审批", "黑名单", "拒绝", "checksum", "身份校验"} {
		if strings.Contains(l, m) {
			return "fatal"
		}
	}
	if dispatchFatalStatus.MatchString(l) {
		return "fatal"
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

func (dp *dispatcher) capabilities(ctx context.Context, db *gorm.DB) map[string]expertCapability {
	dp.mu.Lock()
	if dp.cap != nil && dp.cap.queried && time.Since(dp.cap.at) < capabilityCacheTTL {
		defer dp.mu.Unlock()
		return dp.cap.cap
	}
	dp.mu.Unlock()

	if db == nil { // 直构 Scheduler（tests）无 DB：无画像，排序退化表序
		dp.mu.Lock()
		defer dp.mu.Unlock()
		if dp.cap == nil {
			dp.cap = &capabilityCache{}
		}
		return dp.cap.cap
	}

	// 查询在锁外做：TTL 过期后的首个触发者承担查询耗时，其余派发请求不再在锁上排队
	// （结果覆盖写，并发窗口内多查一次可接受）。
	stats, err := repo.ListExpertCapabilities(ctx, db)

	dp.mu.Lock()
	defer dp.mu.Unlock()
	if dp.cap == nil {
		dp.cap = &capabilityCache{}
	}
	dp.cap.queried = true
	dp.cap.at = time.Now()
	if err != nil {
		dp.c.logf("能力画像查询失败（沿用旧快照/表序）: %v", err)
		return dp.cap.cap
	}
	m := make(map[string]expertCapability, len(stats))
	for _, c := range stats {
		m[c.Slug] = expertCapability{Runs: int(c.Runs), SuccessRate: c.SuccessRate}
	}
	dp.cap.cap = m
	return m
}

// failoverCandidates 改派候选（有序）：sameDomain=true 限同 route_group；false=跨域
// 全表。均排除 tried、仅 kind=llm 且启用中，按能力画像（成功率降序，无画像退化为
// 优先级+slug 表序）排序。
func (dp *dispatcher) failoverCandidates(from string, tried map[string]bool, sameDomain bool) []string {
	def, ok := dp.c.d().Reg.Get(from)
	if !ok || def.Kind != agents.KindLLM {
		return nil
	}
	tbl := dp.c.d().Reg.Routing()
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
		if d, ok := dp.c.d().Reg.Get(e.Slug); !ok || d.Kind != agents.KindLLM {
			continue
		}
		if !dp.c.d().Plug.Enabled(e.Slug) {
			continue
		}
		cands = append(cands, cand{e.Slug, e.RoutePriority})
	}
	if len(cands) == 0 {
		return nil
	}
	caps := dp.capabilities(context.Background(), dp.c.d().DB)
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
func (dp *dispatcher) stickyFailover(c stepCall, slug string, stepID uint64, runErr error) (*protocol.Report, error) {
	sameDomain, crossDomain := dp.resolveDispatchPolicy(slug)
	tried := map[string]bool{slug: true}
	sameCands := dp.failoverCandidates(slug, tried, true)
	sid, cid := c.sess.SessionID, c.sess.CaseID
	// classErr 始终是**首次失败**的原始错误，与改派次数无关。
	//
	// 为什么另留一个变量而不是就地用 runErr：改派失败会用 %w 把「已同域改派 X 仍失败」
	// 这类说明拼进错误消息（runErr = fmt.Errorf("%w（已同域改派 %s 仍失败）", ...)），
	// 于是第二次判定读到的文本里混进了改派噪声——而本函数的文本兜底是按关键词判定的，
	// 噪声里若恰好含「权限」「拒绝」等词，就会把一次瞬态误判成 fatal（跨域兜底被错误
	// 抑制）；反之噪声含「连接」也会把 fatal 误判成 transient（多烧一次跨域改派 =
	// 额外 LLM 调用与配额）。判定面只应看**失败本身**，不该看编排过程。
	// 改派说明只进事件与最终错误消息（给人看），不进判定面。
	classErr := runErr
	if len(sameCands) > 0 || (crossDomain && dispatchErrorClass(classErr) == "transient") {
		_, _ = repo.SetStepError(c.wctx, c.db, stepID, runErr.Error())
		_, _ = repo.TransitionStep(c.wctx, c.db, stepID, stepRunning, stepFailed)
		dp.c.Publisher().StepFinished(sid, cid, stepID, slug, stepFailed)
	}
	for i := 0; i < sameDomain && i < len(sameCands); i++ {
		sib := sameCands[i]
		tried[sib] = true
		dp.c.Publisher().Pub(sid, cid, &stepID, eventbus.EventReportViolation, "warn",
			map[string]any{"error": runErr.Error(), "fallback": "同域改派 → " + sib})
		_, rep2, err2 := dp.c.flow().runAgentStep(c.ctx, c.sess, c.parent, c.seq, c.caller, sib, c.stepType, c.instruction, c.depth, c.artifacts)
		if err2 == nil {
			return rep2, nil
		}
		runErr = fmt.Errorf("%w（已同域改派 %s 仍失败）", runErr, sib)
	}
	if crossDomain && dispatchErrorClass(classErr) == "transient" {
		if cands := dp.failoverCandidates(slug, tried, false); len(cands) > 0 {
			sib := cands[0]
			dp.c.Publisher().Pub(sid, cid, nil, eventbus.EventReportViolation, "warn",
				map[string]any{"error": runErr.Error(), "fallback": "瞬态跨域兜底 → " + sib})
			_, rep2, err2 := dp.c.flow().runAgentStep(c.ctx, c.sess, c.parent, c.seq, c.caller, sib, c.stepType, c.instruction, c.depth, c.artifacts)
			if err2 == nil {
				return rep2, nil
			}
			runErr = fmt.Errorf("%w（已跨域兜底 %s 仍失败）", runErr, sib)
		}
	}
	return nil, runErr
}
