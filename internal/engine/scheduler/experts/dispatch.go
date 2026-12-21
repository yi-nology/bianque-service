// 专家调度面（专家调度设计 2026-09-24 阶段一/三）：调度策略解析（条目→表级→conf→代码
// 四级回落）、改派错误分类（瞬态重试/权限类不重试的主流共识）、能力画像排序（bq_case_step
// 聚合，成功率优先——同级冲突时让历史表现说话）。
package experts

import (
	"context"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/oekit/pkg/cache"
	kdispatch "github.com/yi-nology/goagent-kernel/dispatch"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// 派发面子结构（god object 分解 · 第 9 簇：dispatch 8 方法 / 两文件 + 2 处自有状态）。
//
// dispatch.go + dispatch_route.go 合为一簇：能力画像（capabilities）与派发策略
// （resolveDispatchPolicy / FailoverCandidates / StickyFailover / toolingDispatch）、
// 路由落点（classifyFor / updatePinned / isChainAnchor）共用同一份装配视图，
// 拆开会把簇内边变成簇外边。
//
// **状态一并下沉**：capMu/cap（能力画像缓存）此前挂在 Scheduler 上，但全部读写者都只
// 服务本簇——留在宿主等于把簇的私有缓存与它的锁暴露给其余方法。
//
// FailoverCandidates / StickyFailover 被 flowCore 反向消费、isChainAnchor 被
// generalistCore 反向消费，宿主保留三个接口实现壳（依赖方向的必要端点）。
type Core interface {
	contract.PublisherAware
	// Flow 编排引擎面（粘性改派要重入跑环节——窄接口破环，编排簇与本簇互不 import）。
	Flow() contract.Flow
}

// 代码级最终缺省：同域改派一次（存量行为）、不跨域。条目/表级/conf 均未声明时生效。
const (
	defaultSameDomainFailover = 1
	capabilityCacheTTL        = 30 * time.Second
	// capabilityCacheKey 画像快照缓存键（单槽缓存，键固定）。
	capabilityCacheKey = "expert-capabilities"
)

type Dispatcher struct {
	c Core

	// cap 能力画像快照缓存（pkg/cache 收编）：30s TTL 单槽缓存，
	// SingleFlightCache 装饰器把过期瞬间的并发派发合并为一次回源查询
	// （收编前并发窗口内每个派发各查一次库）。
	cap *cache.SingleFlightCache[map[string]expertCapability]
	// capLastGood 最近一次**成功**查询得到的画像快照。
	// 回源失败时沿用它（DB 故障期不再产出错误画像，排序退化为表序）。
	capLastGood atomic.Pointer[map[string]expertCapability]
}

func New(c Core) *Dispatcher {
	dp := &Dispatcher{c: c}
	dp.cap = cache.NewSingleFlightCache(cache.NewLocalCache[map[string]expertCapability](
		cache.LocalConfig[map[string]expertCapability]{
			TTL:               capabilityCacheTTL,
			MaxSize:           1,
			NoBackgroundSweep: true,
		},
	))
	return dp
}

// dispatch 惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。
// resolveDispatchPolicy 解析专家调度策略：条目 dispatch > conf 覆盖 > 表级 dispatch_defaults
// > 代码缺省。conf（Deps.FailoverSameDomain/CrossDomain）作为运维全局旋钮置顶——仅覆盖
// 未在条目显式声明的字段。
func (dp *Dispatcher) resolveDispatchPolicy(slug string) (sameDomain int, crossDomain bool) {
	def := agents.DispatchPolicy{}
	if tbl := dp.c.Deps().Reg.Routing(); tbl != nil {
		if tbl.DispatchDefaults != nil {
			def = tbl.DispatchDefaults.Effective(def)
		}
		if e, ok := tbl.BySlug(slug); ok && e.Dispatch != nil {
			def = e.Dispatch.Effective(def)
		}
	}
	if dp.c.Deps().FailoverSameDomain != nil && def.SameDomainFailover == nil {
		v := *dp.c.Deps().FailoverSameDomain
		def.SameDomainFailover = &v
	}
	if dp.c.Deps().FailoverCrossDomain != nil && def.CrossDomain == nil {
		v := *dp.c.Deps().FailoverCrossDomain
		def.CrossDomain = &v
	}
	return def.Resolved()
}

// ── 宿主对外面：flowCore / generalistCore 反向消费 ────────────────────────

// dispatchErrorClass 改派错误分类（薄壳）：判定单源已下沉
// goagent-kernel/dispatch.Classify（kernel#169，批次五百六十九收编）。
//
// 上游实现即本仓原实现的下沉（两级判定：toolgate/policy.Disposition 链与协议层
// 单源 → 文本兜底；状态码带 \b 词边界；「判定面只读首次失败原始错误」纪律入契约）。
// 本包保留本函数只为调用点与回归用例稳定——**本仓用例继续钉上游口径**
// （TestDispatchErrorClass 系列；上游漂了这里会红）。
func dispatchErrorClass(err error) string {
	return string(kdispatch.Classify(err))
}

// expertCapability 专家能力画像（阶段三）：bq_case_step 聚合的成功率，调度排序用。
type expertCapability struct {
	Runs        int
	SuccessRate float64
}

// capabilities 能力画像快照（TTL 缓存；查询失败沿用旧快照，无快照时排序退化为表序）。
//
// 回源失败时返回最近一次成功快照（没有则返回空画像）并由上游按 TTL 回填——
// 失败后一个 TTL 内不再打库，与收编前的「queried 标记 + 顺延 TTL」语义一致。
func (dp *Dispatcher) capabilities(ctx context.Context, db *gorm.DB) map[string]expertCapability {
	if db == nil { // 直构 Scheduler（tests）无 DB：无画像，排序退化表序
		return nil
	}

	v, err := dp.cap.GetOrLoadWithSource(ctx, capabilityCacheKey, func(ctx context.Context, _ string) (*map[string]expertCapability, error) {
		stats, err := repo.ListExpertCapabilities(ctx, db)
		if err != nil {
			dp.c.Logf("能力画像查询失败（沿用旧快照/表序）: %v", err)
			if last := dp.capLastGood.Load(); last != nil {
				return last, nil
			}
			empty := map[string]expertCapability{}
			return &empty, nil
		}
		m := make(map[string]expertCapability, len(stats))
		for _, c := range stats {
			m[c.Slug] = expertCapability{Runs: int(c.Runs), SuccessRate: c.SuccessRate}
		}
		dp.capLastGood.Store(&m)
		return &m, nil
	})
	if err != nil || v == nil {
		return nil
	}
	return *v
}

// FailoverCandidates 改派候选（有序）：sameDomain=true 限同 route_group；false=跨域
// 全表。均排除 tried、仅 kind=llm 且启用中，且**工具面须覆盖失败专家**（toolCoverage：
// 同 route_group 不等于同工具面——tooling 组里 zentao-mini / kylin-insight-gateway /
// ask-ops 工具面互不相干，改派到无对应工具的专家只会白烧一轮并产出「无该工具」报告），
// 按能力画像（成功率降序，无画像退化为优先级+slug 表序）排序。
func (dp *Dispatcher) FailoverCandidates(ctx context.Context, from string, tried map[string]bool, sameDomain bool) []string {
	def, ok := dp.c.Deps().Reg.Get(from)
	if !ok || def.Kind != agents.KindLLM {
		return nil
	}
	tbl := dp.c.Deps().Reg.Routing()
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
		d, ok := dp.c.Deps().Reg.Get(e.Slug)
		if !ok || d.Kind != agents.KindLLM || !toolCoverage(def, d) {
			continue
		}
		if !contract.ExpertEnabled(ctx, dp.c.Deps(), e.Slug) {
			continue
		}
		cands = append(cands, cand{e.Slug, e.RoutePriority})
	}
	if len(cands) == 0 {
		return nil
	}
	caps := dp.capabilities(context.Background(), dp.c.Deps().DB)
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

// toolCoverage 改派候选工具面覆盖判定：失败专家声明的每个非内置（platform）MCP
// 授予都必须被候选的授予覆盖——同 server 且候选 allow 覆盖 from 的 allow（候选
// allow 空=该 server 全部工具；from allow 空=需要该 server 全部工具，候选也必须
// allow 空）。失败专家未声明任何非内置 MCP 授予（纯推理/纯平台工具）时恒兼容。
// 2026-12-21 43 实弹：zentao-pm-analyst 步骤失败后同 route_group=tooling 改派到
// platform/terminal-assistant（ask-ops 工具面），白烧一轮产出「本会话无 get_bugs」。
func toolCoverage(from, cand *agents.AgentDef) bool {
	type grant struct {
		all   bool
		tools map[string]bool
	}
	candGrants := map[string]*grant{}
	for _, g := range cand.Tools {
		if g.Server == "" || g.Server == agents.BuiltinServerName {
			continue
		}
		gs := candGrants[g.Server]
		if gs == nil {
			gs = &grant{tools: map[string]bool{}}
			candGrants[g.Server] = gs
		}
		if len(g.Allow) == 0 {
			gs.all = true
			continue
		}
		for _, t := range g.Allow {
			gs.tools[t] = true
		}
	}
	for _, g := range from.Tools {
		if g.Server == "" || g.Server == agents.BuiltinServerName {
			continue
		}
		gs := candGrants[g.Server]
		if gs == nil {
			return false
		}
		if gs.all {
			continue
		}
		if len(g.Allow) == 0 {
			return false // from 需要该 server 全量工具，候选只授了子集
		}
		for _, need := range g.Allow {
			if !gs.tools[need] {
				return false
			}
		}
	}
	return true
}

// StickyFailover 粘性失败改派（专家调度设计 2026-09-24 泛化，自 steps.go 拆出）：策略
// 数据化——条目 dispatch > 表级 dispatch_defaults > conf 旋钮 > 代码缺省（同域一次/
// 不跨域，=存量 a 方案行为）。候选按能力画像（成功率降序，无画像退化表序）排序；错误
// 分类对齐主流共识：瞬态（超时/连接类）同域耗尽后允许跨域兜底一次，权限/审批类换专家
// 也是白跑——**直接终态，不进任何改派**（批次三百九十三落地；此前只挡了跨域，同域
// 仍白跑一次）。每个候选自立环节显形；引擎（kind=engine）与链顶不经此路径。
// 返回 (rep, err)：rep 非 nil=改派成功；rep nil=未改派或全部仍失败，err 为累计错误
// （无路径=原样返回），调用方据此走降级占位。
func (dp *Dispatcher) StickyFailover(c contract.StepCall, slug string, stepID uint64, runErr error) (*protocol.Report, error) {
	sameDomain, crossDomain := dp.resolveDispatchPolicy(slug)
	tried := map[string]bool{slug: true}
	sameCands := dp.FailoverCandidates(c.Wctx, slug, tried, true)
	sid, cid := c.Sess.SessionID, c.Sess.CaseID
	// 首次失败的环节状态落库（展示面，不是「能不能再派」的判据——kernel 契约同款分工）。
	// 判定面只读**首次失败的原始错误**：改派说明 %w 只进事件与最终消息（kernel 纪律①，
	// 本仓原实现即该纪律的出处，收编后由上游契约测试继续钉）。
	if len(sameCands) > 0 || (crossDomain && kdispatch.Classify(runErr) == kdispatch.ClassTransient) {
		_, _ = repo.SetStepError(c.Wctx, c.DB, stepID, runErr.Error())
		_, _ = repo.TransitionStep(c.Wctx, c.DB, stepID, contract.StepRunning, contract.StepFailed)
		dp.c.Publisher().StepFinished(sid, cid, stepID, slug, contract.StepFailed)
	}
	// 改派环骨架已下沉 goagent-kernel/dispatch.StickyFailover（kernel#169，批次五百六十九
	// 收编）：同域 N 次 → 瞬态跨域兜底一次 → fatal 直接终态；判定/候选枚举/执行三层
	// 全为接缝（本包注入能力画像排序与 RunAgentStep）。本仓原实现即该下沉的参照。
	var rep *protocol.Report
	res := kdispatch.StickyFailover(c.Ctx, kdispatch.Request{
		Slug:        slug,
		FirstErr:    runErr,
		SameDomain:  sameDomain,
		CrossDomain: crossDomain,
		// 候选枚举带轮次 ctx（批次六百二十六：用户作用域）；kernel 接缝签名无 ctx ⇒ 闭包捕获。
		FailoverCandidates: func(from string, tried map[string]bool, sameDomain bool) []string {
			return dp.FailoverCandidates(c.Wctx, from, tried, sameDomain)
		},
		Attempt: func(_ context.Context, cand string) error {
			_, r2, err2 := dp.c.Flow().RunAgentStep(c.Ctx, c.Sess, c.Parent, c.Seq, c.Caller, cand, c.StepType, c.Instruction, c.Depth, c.Artifacts)
			if err2 == nil {
				rep = r2
			}
			return err2
		},
		OnEvent: func(ev kdispatch.Event) {
			label := "同域改派 → "
			if ev.Kind == kdispatch.EventCrossDomain {
				label = "瞬态跨域兜底 → "
			}
			dp.c.Publisher().Pub(sid, cid, &stepID, eventbus.EventReportViolation, "warn",
				map[string]any{"error": ev.Err.Error(), "fallback": label + ev.To})
		},
	})
	if res.Err == nil && rep != nil {
		return rep, nil
	}
	return nil, res.Err
}
