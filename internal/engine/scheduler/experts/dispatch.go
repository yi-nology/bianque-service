// 专家调度面（专家调度设计 2026-09-24 阶段一/三）：调度策略解析（条目→表级→conf→代码
// 四级回落）、改派错误分类（瞬态重试/权限类不重试的主流共识）、能力画像排序（bq_case_step
// 聚合，成功率优先——同级冲突时让历史表现说话）。
package experts

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	toolgatepolicy "github.com/oagentkit/toolgate/policy"
	"github.com/oekit/pkg/cache"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
	"github.com/yi-nology/goagent-kernel/toolfail"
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

// 改派错误分类三档（批次三百九十三）：档名收敛成常量，别再散落字面量。
//
//	transient 瞬态：可跨域兜底改派（超时/连接类）。
//	fatal     终态类：换专家也是白跑（权限/凭证/审批/治理类）——直接终态。
//	other     不确定：仅同域重试，不跨域。
const (
	dispatchTransient = "transient"
	dispatchFatal     = "fatal"
	dispatchOther     = "other"
)

// dispatchErrorClass 改派错误分类：transient=瞬态（超时/连接类）可跨域兜底；
// fatal=权限/凭证/审批/治理类，换专家也是白跑（直接终态）；other=不确定，仅同域重试。
//
// # 判定面：上游单源合成（toolfail 链 → MCP 协议层）+ 文本兜底
//
// 第一级改用上游 toolgate/policy.Disposition：它是「宿主自报类型 → MCP 协议层事实」
// 两级合成的**唯一**实现（toolfail 链 + mcpkit/mcp 的 JSON-RPC 哨兵与网络层分类）。
// 本仓此前自己拼映射，且**只有链级、没有协议层**——而本仓**零生产点**发 toolfail
// 类型（无 toolfail.New / ClassifyAs / 哨兵），故链级在生产里几乎从不命中：
// 生产判定实际全靠文本兜底。协议层（mcpkit）是 MCP 错误的**产地**，它给的那份类型
// 才是生产里唯一拿得到的类型。
//
// # 两轴映射：上游的「原样重试」≠ 本仓的「换专家」
//
// 上游 toolfail 回答的是「**同一次**调用要不要原样重发」，本仓回答的是「**换一个
// 专家**再试有没有意义」——不是同一根轴，故逐档映射而非照搬：
//
//	上游处置类          本仓档      换专家有没有意义
//	transient         transient   有：基础设施抖动，换专家/换 server 可能通
//	rate_limited      transient   有：限流在服务端侧，换专家（换 provider）可能绕开
//	self_reported     transient   有：生产者自报可重试
//	permanent         other       有：「能力不支持这类请求」= 换**能力**（专家）可能支持
//	authentication    fatal       无：同一套凭证，换专家不刷新凭证
//	permission_denied fatal       无：同一套权限面，需人工放开
//	not_found         other       有：换专家可能指向别的目标/用别的工具
//	invalid_argument  other       有：换专家的参数构造不同，可能就对了
//	unknown           →文本兜底   不可分类 = 保守（不乐观）
//
// 关键分歧：上游把 not_found / invalid_argument 判「不可重试」，本仓的「重试」却是
// **换专家**——换专家正是「换构造参数的人 / 换目标对象」⇒ 不终态，只是不跨域。
// 反过来 authentication / permission_denied 判终态：同域兄弟与跨域专家共享同一套
// 凭证与权限面，换谁都是白跑（专家调度设计 2026-09-24 §67「权限类错误不重试，
// 直接终态」）。
//
// # 类型优先：已知类型不再落文本
//
// 文本只在链与协议层都判不出类型（Unknown）时才兜底。此前链级判出 Permanent 也落
// 文本，等于「类型说了 A、文案说 B 时听文案」——与「判定面先读链」的纪律相反。
func dispatchErrorClass(err error) string {
	if err == nil {
		return dispatchOther
	}
	// 第一级：上游单源（toolfail 链 → MCP 协议层），全程零文本匹配。
	switch toolgatepolicy.Disposition(err) {
	case toolfail.ClassTransient, toolfail.ClassRateLimited, toolfail.ClassSelfReported:
		return dispatchTransient
	case toolfail.ClassAuthentication, toolfail.ClassPermissionDenied:
		return dispatchFatal
	case toolfail.ClassPermanent, toolfail.ClassNotFound, toolfail.ClassInvalidArgument:
		// 「换专家有没有意义」这一问在这三档上都是**有**：
		// permanent=「能力不支持这类请求」⇒ 换**能力**（别的专家）可能支持；
		// not_found / invalid_argument=目标或参数本就不该由这个专家来定 ⇒ 换专家可能
		// 构造出正确的目标与参数。⇒ 归 other（同域重试一次，不跨域）。
		return dispatchOther
	}
	// ClassUnknown：链与协议层都判不出类型——生产里的绝大多数（本仓零 toolfail 生产点，
	// 协议层只覆盖 JSON-RPC 哨兵与网络层）⇒ 落文本兜底。
	//
	// 第二级：文本兜底（与批次三百四十六前的实现逐字一致）。
	l := strings.ToLower(err.Error())
	for _, m := range []string{"timeout", "deadline", "context canceled", "connection", "connect", "refused", "unavailable", "temporarily"} {
		if strings.Contains(l, m) {
			return dispatchTransient
		}
	}
	if dispatchTransientStatus.MatchString(l) {
		return dispatchTransient
	}
	for _, m := range []string{"权限", "未授权", "unauthorized", "forbidden", "审批", "黑名单", "拒绝", "checksum", "身份校验"} {
		if strings.Contains(l, m) {
			return dispatchFatal
		}
	}
	if dispatchFatalStatus.MatchString(l) {
		return dispatchFatal
	}
	return dispatchOther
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
// 全表。均排除 tried、仅 kind=llm 且启用中，按能力画像（成功率降序，无画像退化为
// 优先级+slug 表序）排序。
func (dp *Dispatcher) FailoverCandidates(from string, tried map[string]bool, sameDomain bool) []string {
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
		if d, ok := dp.c.Deps().Reg.Get(e.Slug); !ok || d.Kind != agents.KindLLM {
			continue
		}
		if !dp.c.Deps().Plug.Enabled(e.Slug) {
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
	sameCands := dp.FailoverCandidates(slug, tried, true)
	sid, cid := c.Sess.SessionID, c.Sess.CaseID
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
	class := dispatchErrorClass(classErr)
	if len(sameCands) > 0 || (crossDomain && class == dispatchTransient) {
		_, _ = repo.SetStepError(c.Wctx, c.DB, stepID, runErr.Error())
		_, _ = repo.TransitionStep(c.Wctx, c.DB, stepID, contract.StepRunning, contract.StepFailed)
		dp.c.Publisher().StepFinished(sid, cid, stepID, slug, contract.StepFailed)
	}
	// 终态类（权限/凭证/审批/治理）：换专家也是白跑——同域兄弟与跨域专家共享同一套
	// 凭证与权限面，换谁都是白跑（专家调度设计 2026-09-24 §67「权限类错误不重试，
	// 直接终态」；6a2c287b 提交信息同款承诺「权限/审批/身份类不换家直接终态」）。
	//
	// 此前同域改派循环**不判类别**：fatal 与 other 的实际行为完全相同（都只同域改派、
	// 都不跨域），那句「直接终态」自落地起从未落地——每次权限类失败都白烧一次同域
	// 兄弟的完整 LLM 调用（含工具调用与副作用面）。
	if class == dispatchFatal {
		return nil, runErr
	}
	for i := 0; i < sameDomain && i < len(sameCands); i++ {
		sib := sameCands[i]
		tried[sib] = true
		dp.c.Publisher().Pub(sid, cid, &stepID, eventbus.EventReportViolation, "warn",
			map[string]any{"error": runErr.Error(), "fallback": "同域改派 → " + sib})
		_, rep2, err2 := dp.c.Flow().RunAgentStep(c.Ctx, c.Sess, c.Parent, c.Seq, c.Caller, sib, c.StepType, c.Instruction, c.Depth, c.Artifacts)
		if err2 == nil {
			return rep2, nil
		}
		runErr = fmt.Errorf("%w（已同域改派 %s 仍失败）", runErr, sib)
	}
	if crossDomain && class == dispatchTransient {
		if cands := dp.FailoverCandidates(slug, tried, false); len(cands) > 0 {
			sib := cands[0]
			dp.c.Publisher().Pub(sid, cid, nil, eventbus.EventReportViolation, "warn",
				map[string]any{"error": runErr.Error(), "fallback": "瞬态跨域兜底 → " + sib})
			_, rep2, err2 := dp.c.Flow().RunAgentStep(c.Ctx, c.Sess, c.Parent, c.Seq, c.Caller, sib, c.StepType, c.Instruction, c.Depth, c.Artifacts)
			if err2 == nil {
				return rep2, nil
			}
			runErr = fmt.Errorf("%w（已跨域兜底 %s 仍失败）", runErr, sib)
		}
	}
	return nil, runErr
}
