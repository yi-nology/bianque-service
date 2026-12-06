// Package knowledge —— **知识平面治理面**（批次四百四十九 A1/A2/A3）。
//
// # 这个面解决什么
//
// 知识库在 bianque 里不是「人上传 → 人查询」的静态库，而是**会自己生长**的活体：
// 会话成功后飞轮把处理报告归档成案例（knowledge/cases/），同输入反复诊断会攒出
// 一整组重复案例。此前这些知识资产**只有生产、没有观测与治理面**：
//
//   - 不知道**哪篇真在被引用**（语料该往哪长靠猜）；
//   - 不知道**用户在问什么而库里没有**（零命中是语料缺口的直接证据）；
//   - 重复案例只靠一次性运维脚本（bq-kbclean --dedupe）压缩，控制台看不见；
//   - 飞轮案例糙（带会话脚手架），转手册只能手工复制粘贴。
//
// ⇒ 本包把**消费行为**（agent 的 search_knowledge 调用留痕）变成**治理信号**：
// 检索观测（谁在被用/谁没命中）→ 知识组治理台（重复在哪、怎么收）→
// 案例提升（原料转成品）。
//
// # 口径纪律（三条，都是实弹踩出来的）
//
//  1. **组键单源**：知识组键一律经 internal/kbgroup 取（本包不持第二份键逻辑）——
//     飞轮饱和闸（写入侧）与组治理台（治理侧）判定漂移会放行/漏删。
//  2. **事件面只认 search_knowledge**：聚合只取 payload.tool=search_knowledge 的
//     事件；别的工具（web_search 等）不混入检索统计。
//  3. **配对域含 step**：call_id 是**环节内**短 ID（t1..，跨 step 会重复），
//     配对键必须是 (session, step, call_id)——只按 call_id 配会把 A 环节的结果
//     算到 B 环节的 query 上，零命中榜直接失真。
package knowledge

import (
	"context"
	"encoding/json"
	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// SearchToolName 检索工具名（事件面过滤用；与 internal/agents/registry.go 的
// 平台内置工具注册名同源）。
const SearchToolName = "search_knowledge"

// 窗口档位（缺省/上限；与总览面 resourcegraph 同款窗口语义）。
const (
	defaultWindowDays = 7
	maxWindowDays     = 30
)

// Insights 检索观测总览。
type Insights struct {
	// TotalCalls 窗口内检索调用数（search_knowledge 的 tool_call 声明数）。
	TotalCalls int64 `json:"total_calls"`
	// ZeroHitCalls 窗口内零命中调用数（配对结果为空串的调用数）。
	ZeroHitCalls int64 `json:"zero_hit_calls"`
	// DocHeat 文档热度榜（被引用的知识文档，按引用次数降序）。
	DocHeat []DocHeat `json:"doc_heat"`
	// ZeroHitQueries 零命中查询榜（用户在问而库里没有的，按次数降序）。
	ZeroHitQueries []ZeroHitQuery `json:"zero_hit_queries"`
	// Trend 检索趋势（按周聚合，时间升序）。
	Trend []TrendPoint `json:"trend"`
	// WindowDays 实际统计窗口天数。
	WindowDays int `json:"window_days"`
	// Unpaired 未能配到结果的调用数（声明无对应结果——工具异常/超时）。
	// 单独透出而非并入零命中：未配对≠零命中，混算会把「调用失败」说成「库里没有」。
	Unpaired int64 `json:"unpaired"`
}

// DocHeat 文档热度条目。
type DocHeat struct {
	// Doc 文档相对路径（knowledge 根下）。
	Doc string `json:"doc"`
	// Hits 被引用次数（一次检索结果里同一文档多次出现按次累加）。
	Hits int64 `json:"hits"`
	// LastAt 最近一次被引用时刻（RFC3339）。
	LastAt string `json:"last_at"`
}

// ZeroHitQuery 零命中查询条目。
type ZeroHitQuery struct {
	// Query 检索词原文（已过出口脱敏——落库时 publisher 已做 logredact/pii 脱敏）。
	Query string `json:"query"`
	// Count 命中该 query 的零命中次数。
	Count int64 `json:"count"`
	// LastAt 最近一次时刻（RFC3339）。
	LastAt string `json:"last_at"`
}

// TrendPoint 检索趋势点（一周）。
type TrendPoint struct {
	// Week 周起始日（RFC3339 日期）。
	Week string `json:"week"`
	// Calls 该周检索调用数。
	Calls int64 `json:"calls"`
	// ZeroHits 该周零命中数。
	ZeroHits int64 `json:"zero_hits"`
}

// 查询面参数。
type InsightsQuery struct {
	// Days 窗口天数（0=缺省 7；超上限按 30 截断）。
	Days int
	// Creator 非空=只统计该作者的会话（非 admin 视角；admin 传空看全量）。
	Creator string
}

// Insights 检索观测聚合（现算——量级 ~10^3 事件，不做汇总表；YAGNI 同设计稿）。
func InsightsOf(ctx context.Context, db *gorm.DB, q InsightsQuery) (*Insights, error) {
	days := q.Days
	if days <= 0 {
		days = defaultWindowDays
	}
	if days > maxWindowDays {
		days = maxWindowDays
	}
	since := time.Now().AddDate(0, 0, -days)
	evs, err := repo.NewStore(db).Knowledge.ListToolEventsSince(ctx, since, repo.KnowledgeSearchEventCap, q.Creator)
	if err != nil {
		return nil, err
	}
	return aggregateSearchEvents(evs, days), nil
}

// searchCall 一条检索调用（声明 + 可选配对结果）。
type searchCall struct {
	query    string
	hasQuery bool
	zeroHit  bool
	paired   bool
	at       time.Time
}

// evtKind 事件面归类（tool_call / tool_result）。
const (
	evtCall  = "call"
	evtResul = "result"
)

// toolEvent 一条工具事件的**规范化视图**（从 model.Event 抽出本面需要的字段）。
//
// 为什么不在本包直接吃 model.Event：事件面还有几十种类型与十几个字段，
// 直接吃会在聚合函数里散落 payload 解析分支——规范化层把「哪些事件、哪个
// 工具、配对键是什么」收敛到一处，聚合函数只面对本面语义。
type toolEvent struct {
	// Kind 事件类别（evtCall/evtResul）。
	Kind string
	// Tool 工具名（payload.tool）。
	Tool string
	// PairKey 配对键（session|step|call_id）——**含 step**：call_id 是环节内
	// 短 ID，跨 step 会重复。
	PairKey string
	// Args 检索声明参数（tool_call 的 payload.args，JSON 字符串）。
	Args string
	// Result 检索结果（tool_result 的 payload.result，JSON 字符串）。
	Result string
	// At 事件时刻。
	At time.Time
}

// normalizeToolEvents model.Event 序列 → 规范化工具事件序列（只留 search_knowledge）。
func normalizeToolEvents(evs []model.Event) []toolEvent {
	out := make([]toolEvent, 0, len(evs))
	for _, ev := range evs {
		var p struct {
			Tool   string `json:"tool"`
			CallID string `json:"call_id"`
			Args   string `json:"args"`
			Result string `json:"result"`
		}
		if err := json.Unmarshal(ev.Payload, &p); err != nil {
			continue // payload 非法：非本面事件/历史脏数据，跳过（不影响其他行）
		}
		// ⭐ 兼容带 server 命名空间的暴露名（mcpkit v0.9.0：事件面落的是
		// "knowledge-base.search_knowledge" 这类全名）——只认裸名会让检索
		// 统计**静默变空**（事件照收、那一条永远匹配不上）。
		if !mcpclient.ToolNameMatches(p.Tool, SearchToolName) {
			continue // 只认检索工具（web_search 等不混入检索统计）
		}
		step := "-"
		if ev.StepID != nil {
			step = strconv.FormatUint(*ev.StepID, 10)
		}
		kind := evtResul
		if ev.Type == "tool_call" {
			kind = evtCall
		} else if ev.Type != "tool_result" {
			continue
		}
		out = append(out, toolEvent{
			Kind:    kind,
			Tool:    p.Tool,
			PairKey: ev.SessionID + "|" + step + "|" + p.CallID,
			Args:    p.Args,
			Result:  p.Result,
			At:      ev.CreatedAt,
		})
	}
	return out
}

// aggregateSearchEvents 事件行 → 检索观测聚合（纯函数；口径判据全在这里）。
//
// # 配对域与配对规则
//
// 配对域 = (session_id, step_id, call_id)：call_id 是**环节内**短 ID
// （toolPairer 单环节一个，见 engine/scheduler/flow/helpers.go），跨 step 会重复；
// 且扇出子诊断/并行巡检是子协程并发跑 ⇒ 同一 session 下两个环节的 t1 会交错
// 落库 ⇒ 配对键**必须**含 step，否则结果会张冠李戴（零命中榜直接失真）。
//
// 配对规则：同键声明**排队**（不覆盖），结果取该键下**最早未配对**的声明
// （先声明先结果）。为什么不用 map 直存直取：那样同键的后声明会**覆盖**前声明，
// 于是配对退化成「谁最后声明谁配所有结果」——既丢声明又错配，且这种坏实现
// 在「声明结果紧邻成对」的用例里**碰巧正确**（判据抓不住，见反向验证记录）。
func aggregateSearchEvents(evs []model.Event, days int) *Insights {
	out := &Insights{WindowDays: days, DocHeat: []DocHeat{}, ZeroHitQueries: []ZeroHitQuery{}, Trend: []TrendPoint{}}

	// 声明按配对键排队（key → 声明队列，队首未配对）。
	decls := map[string][]*searchCall{}
	var allDecls []*searchCall
	docHits := map[string]int64{}
	docLast := map[string]time.Time{}
	zeroQ := map[string]int64{}
	zeroLast := map[string]time.Time{}
	weekCalls := map[string]int64{}
	weekZero := map[string]int64{}

	for _, ev := range normalizeToolEvents(evs) {
		switch ev.Kind {
		case evtCall:
			c := &searchCall{at: ev.At}
			if q, ok := parseSearchQuery(ev.Args); ok {
				c.query = q
				c.hasQuery = true
			}
			decls[ev.PairKey] = append(decls[ev.PairKey], c)
			allDecls = append(allDecls, c)
			out.TotalCalls++
			weekCalls[weekKey(ev.At)]++
		case evtResul:
			c := takePendingDecl(decls, ev.PairKey)
			if c == nil {
				// 结果先于声明到达（乱序）或声明缺失（跨窗口截断）——不可配对。
				out.Unpaired++
				continue
			}
			c.paired = true
			results := parseSearchResults(ev.Result)
			if results == "" {
				c.zeroHit = true
				out.ZeroHitCalls++
				weekZero[weekKey(ev.At)]++
				if c.hasQuery {
					zeroQ[c.query]++
					if t, ok := zeroLast[c.query]; !ok || ev.At.After(t) {
						zeroLast[c.query] = ev.At
					}
				}
				continue
			}
			for _, doc := range parseDocRefs(results) {
				docHits[doc]++
				if t, ok := docLast[doc]; !ok || ev.At.After(t) {
					docLast[doc] = ev.At
				}
			}
		}
	}

	// 声明未配到结果 = 工具异常/超时（不是零命中——语义不同，单列）。
	for _, c := range allDecls {
		if !c.paired {
			out.Unpaired++
		}
	}

	for doc, n := range docHits {
		out.DocHeat = append(out.DocHeat, DocHeat{Doc: doc, Hits: n, LastAt: fmtTime(docLast[doc])})
	}
	sort.Slice(out.DocHeat, func(i, j int) bool {
		if out.DocHeat[i].Hits != out.DocHeat[j].Hits {
			return out.DocHeat[i].Hits > out.DocHeat[j].Hits
		}
		return out.DocHeat[i].Doc < out.DocHeat[j].Doc
	})

	for q, n := range zeroQ {
		out.ZeroHitQueries = append(out.ZeroHitQueries, ZeroHitQuery{Query: q, Count: n, LastAt: fmtTime(zeroLast[q])})
	}
	sort.Slice(out.ZeroHitQueries, func(i, j int) bool {
		if out.ZeroHitQueries[i].Count != out.ZeroHitQueries[j].Count {
			return out.ZeroHitQueries[i].Count > out.ZeroHitQueries[j].Count
		}
		return out.ZeroHitQueries[i].Query < out.ZeroHitQueries[j].Query
	})

	for wk, n := range weekCalls {
		out.Trend = append(out.Trend, TrendPoint{Week: wk, Calls: n, ZeroHits: weekZero[wk]})
	}
	sort.Slice(out.Trend, func(i, j int) bool { return out.Trend[i].Week < out.Trend[j].Week })

	return out
}

// takePendingDecl 取配对键下最早未配对的声明（无则 nil）。
//
// 「最早未配对」而非「最后一个」：配对语义是先声明先结果；同键多条声明时按序
// 消费，避免后声明顶掉前声明（顶掉的坏实现见 aggregateSearchEvents 注释）。
func takePendingDecl(decls map[string][]*searchCall, key string) *searchCall {
	q := decls[key]
	for len(q) > 0 {
		c := q[0]
		q = q[1:]
		decls[key] = q
		if c != nil && !c.paired {
			return c
		}
	}
	return nil
}

// parseSearchQuery 从 tool_call 的 args 载荷取检索词。
//
// args 是**JSON 字符串**（eino 工具参数序列化形态）：{"query":"..."}——
// 不是裸 query。截断（CapToolArgs=500）可能把 JSON 截断成非法形态 ⇒ 解析失败
// 时返回 ok=false（该调用计入总量但不入零命中榜——宁缺勿错：把「参数读不出」
// 说成「库里没有」是错的）。
func parseSearchQuery(args string) (string, bool) {
	args = strings.TrimSpace(args)
	if args == "" {
		return "", false
	}
	var in struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "", false
	}
	q := strings.TrimSpace(in.Query)
	if q == "" {
		return "", false
	}
	return q, true
}

// parseSearchResults 从 tool_result 的 result 载荷取检索结果文本。
//
// result 是**JSON 字符串**：{"results":"【file > heading】content\n\n..."}
// （eino marshalString 对结构体走 JSON）。零命中时 results 为空串
// （rag.buildAsTool 空结果即空串，已核实）。
//
// 容错两级：①JSON 形态取 results 字段；②非 JSON（老事件/形态变更）时原样
// 返回文本——只要不含【】出处行，parseDocRefs 自然不产出引用（热度榜不虚增）。
func parseSearchResults(result string) string {
	result = strings.TrimSpace(result)
	if result == "" {
		return ""
	}
	var out struct {
		Results string `json:"results"`
	}
	if err := json.Unmarshal([]byte(result), &out); err == nil {
		return out.Results
	}
	return result
}

// parseDocRefs 从检索结果文本取被引用的文档路径（【file > heading】/【file】）。
//
// 锚定「【」+ 到「】」取首段（> 前为文件路径）——rag.buildAsTool 的两种包裹形态
// （有/无 heading）都命中。结果文本可能被 2000 字截断（CapToolResult）⇒
// 末行可能被截半 ⇒ 解析不到「】」的行不计入（宁缺勿错）。
//
// 两个坑（判据在案）：
//  1. **切片必须按字节偏移开括号长度**——「【」是 3 字节 UTF-8（e3 80 90），
//     写 line[1:end] 会切进字符中间（实弹产出 "\x80\x90cases/a.md"）。
//  2. 闭括号是 U+3011（e3 80 91），与开括号 U+3010（e3 80 90）是**不同码位**；
//     用同一个字面量找闭括号会命中起点索引 0 ⇒ 切片错位。
func parseDocRefs(results string) []string {
	if results == "" {
		return nil
	}
	const (
		openMark  = "【" // U+3010（e3 80 90）
		closeMark = "】" // U+3011（e3 80 91）
	)
	var out []string
	seen := map[string]bool{}
	for line := range strings.SplitSeq(results, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, openMark) {
			continue
		}
		end := strings.Index(line, closeMark)
		if end <= len(openMark) {
			continue
		}
		inner := line[len(openMark):end]
		// 「file > heading」取 file；无 heading 时 inner 即 file。
		if i := strings.Index(inner, " > "); i >= 0 {
			inner = inner[:i]
		}
		inner = strings.TrimSpace(inner)
		if inner == "" || seen[inner] {
			continue
		}
		seen[inner] = true
		out = append(out, inner)
	}
	return out
}

// weekKey 周起始日（周一为周首）。
func weekKey(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	wd := int(t.Weekday())
	if wd == 0 {
		wd = 7 // 周日归入上一周的周日（周一为首日）
	}
	start := t.AddDate(0, 0, -(wd - 1))
	return start.Format("2006-01-02")
}

// fmtTime RFC3339（零值=空串）。
func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}
