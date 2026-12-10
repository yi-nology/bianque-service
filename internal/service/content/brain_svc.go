// 诊断大脑横向参照面 service（批次二百二十三，P2 参照系）：基线桶读写校验 +
// 会话直方图查询编排。解剖语义（事件→脑区映射）单源在前端 utils/brain.ts，
// 这里只做存储形状校验与聚合查询——分布的「意思」不进后端。
package content

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	einoschema "github.com/cloudwego/eino/schema"
	"github.com/oekit/pkg/cache"
	ekiterrors "github.com/oekit/pkg/errors"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// BrainSvc 诊断大脑参照面（nil DB 场景只在直构测试出现，方法返回原始错误）。
type BrainSvc struct {
	db    *gorm.DB
	nlLLM *llm.ModelRouter // AI 叙述（SetLLM 组合根注入；nil=端点明示未装配）
}

func NewBrainSvc(db *gorm.DB) *BrainSvc { return &BrainSvc{db: db} }

// distMaxLen 分布数组长度上限（现役 9 区；留余量防前端口径漂移打爆列）。
const distMaxLen = 64

// BaselineSample 单条基线样本（出参形态与 IDL BrainBaselineSample 对齐）。
type BaselineSample struct {
	SessionID string    `json:"session_id"`
	Dist      []int64   `json:"dist"`
	UpdatedAt time.Time `json:"updated_at"`
}

// GetBaselines 桶内样本升序（≤20）。dist 列解析失败的样本跳过不炸桶（脏行不挡面）。
func (s *BrainSvc) GetBaselines(ctx context.Context, target string) ([]BaselineSample, error) {
	rows, err := repo.ListBrainBaselines(ctx, s.db, target)
	if err != nil {
		return nil, err
	}
	out := make([]BaselineSample, 0, len(rows))
	for _, r := range rows {
		var dist []int64
		if err := json.Unmarshal([]byte(r.Dist), &dist); err != nil {
			continue
		}
		out = append(out, BaselineSample{SessionID: r.SessionID, Dist: dist, UpdatedAt: r.UpdatedAt})
	}
	return out, nil
}

// SaveBaseline 校验并 upsert 分布快照（dist 长度 1~64、值非负、target/session_id 非空）。
// 返回桶内当前样本数。
func (s *BrainSvc) SaveBaseline(ctx context.Context, target, sessionID string, dist []int64) (int64, error) {
	target = strings.TrimSpace(target)
	sessionID = strings.TrimSpace(sessionID)
	if target == "" || sessionID == "" {
		return 0, ekiterrors.NewBadRequestError("target 与 session_id 均必填")
	}
	if len(dist) == 0 || len(dist) > distMaxLen {
		return 0, ekiterrors.NewBadRequestError(fmt.Sprintf("dist 长度须在 1~%d", distMaxLen))
	}
	for _, v := range dist {
		if v < 0 {
			return 0, ekiterrors.NewBadRequestError("dist 计数须非负")
		}
	}
	return repo.UpsertBrainBaseline(ctx, s.db, target, sessionID, dist)
}

// SessionHistogram 单会话事件类型直方图（session_id 空=全局聚合口径）。
type SessionHistogram struct {
	SessionID string           `json:"session_id"`
	Counts    map[string]int64 `json:"counts"`
}

// CompareSessions 逐会话事件类型计数。ids 已由 handler 去重截断；零事件会话=
// 空 counts 行（与请求等长，前端按位对齐不报错）。
func (s *BrainSvc) CompareSessions(ctx context.Context, ids []string) ([]SessionHistogram, error) {
	hist, err := repo.EventHistogramForSessions(ctx, s.db, ids)
	if err != nil {
		return nil, err
	}
	out := make([]SessionHistogram, 0, len(ids))
	for _, id := range ids {
		counts := make(map[string]int64)
		for _, r := range hist[id] {
			counts[r.Type] = r.Count
		}
		out = append(out, SessionHistogram{SessionID: id, Counts: counts})
	}
	return out, nil
}

// GlobalHistogram 全局事件类型计数（总览「科室脑区」聚合卡，时间窗下限）。
func (s *BrainSvc) GlobalHistogram(ctx context.Context, since time.Time) (map[string]int64, error) {
	rows, err := repo.EventHistogramSince(ctx, s.db, since)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int64, len(rows))
	for _, r := range rows {
		counts[r.Type] = r.Count
	}
	return counts, nil
}

// ── 病灶链 AI 叙述（批次二百二十四，用户拍板翻案「LLM 写病灶叙述」）：确定性链提取
// 在服务端重实现（小函数，非前端单源镜像——叙述是文案生成不是契约），LLM 只做话术
// 润色不做事实发明；终态会话缓存，运行中不缓存（链还在长）。

// NarrativeModelSlug 病灶叙述模型路由 slug（组合根注入 llm.ModelRouter；nil=端点明示未装配）。
const NarrativeModelSlug = "platform/brain-narrative"

// SetLLM 注入 LLM 路由（组合根；nil=AI 叙述端点报未装配，其余参照面不受影响）。
func (s *BrainSvc) SetLLM(r *llm.ModelRouter) { s.nlLLM = r }

// brainRegionShort 解剖位短名映射（对齐 web/src/utils/brain.ts REGION_DEFS 的「·」前段；
// 两端各自维护，漂移面=新增事件类型的归属，前端盲区徽标会自检显形）。
var brainRegionShort = map[string]string{
	"thalamus": "丘脑", "amygdala": "杏仁核", "prefrontal": "前额叶", "basal": "基底节",
	"orbitofrontal": "眶额叶", "prospective": "前瞻区", "hippocampus": "海马",
	"cerebellum": "小脑", "language": "语言区",
}

// brainRegionOf 事件类型→解剖位短名（与前端映射同口径；未收录=空，跳过不进链）。
var brainRegionOf = map[string]string{
	"tool_result": "cerebellum", "tool_call": "cerebellum", "remediation_executed": "cerebellum",
	"execution_dryrun": "cerebellum", "execution_degraded": "cerebellum",
	"execution_result": "cerebellum", "execution_error": "cerebellum",
	"tool_pairing_leak": "cerebellum", "mcp_pool_error": "cerebellum",
	"credential_used": "cerebellum", "artifact_registered": "cerebellum",
	"nowait_blocked": "cerebellum",
	"intent_routed":  "thalamus", "user_input": "thalamus", "clarify_asked": "thalamus",
	"queue_abandoned": "thalamus", "queue_removed": "thalamus",
	"alert_received": "amygdala", "dispatch_denied": "amygdala", "session_cancel_requested": "amygdala",
	"step_started": "prefrontal", "session_created": "prefrontal", "session_finished": "prefrontal",
	"todo_updated": "prefrontal", "chain_triggered": "prefrontal", "chain_node": "prefrontal",
	"chain_condition": "prefrontal", "chain_parallel": "prefrontal",
	"approval_requested": "basal", "approval_decided": "basal", "approval_expired": "basal",
	"chain_gate_requested": "basal", "operation_audited": "basal", "chain_execute_blocked": "basal",
	"verdict_judged": "orbitofrontal", "report_validated": "orbitofrontal",
	"report_violation": "orbitofrontal", "report_superseded": "orbitofrontal",
	"goal_set": "prospective", "goal_verified": "prospective", "goal_completed": "prospective",
	"memory_recalled": "hippocampus", "context_composition": "hippocampus", "history_compacted": "hippocampus",
	"reasoning": "language", "text": "language", "reasoning_delta": "language", "text_delta": "language",
	"report_delta": "language", "step_finished": "language", "llm_usage": "language", "notify_skipped": "language",
}

// brainChainWarnTypes warn 级高信号链节（对齐前端 CHAIN_WARN_TYPES，二百二十七）：
// 有损/拦截/降级按类型收录不问 level——失败链常只剩终止一节的缺口 Go 侧同病同修。
var brainChainWarnTypes = map[string]bool{
	"report_violation": true, "execution_degraded": true, "chain_execute_blocked": true, "notify_skipped": true,
	"nowait_blocked": true, // 方案 §5.4：平台在工具层拦了一次阻塞等待——被拦即降级，必进链
}

// brainHopLabel 病灶话术（对齐前端 CHAIN_LABELS）。
var brainHopLabel = map[string]string{
	"execution_error": "受审执行失败", "tool_result": "工具报错", "mcp_pool_error": "MCP 池故障",
	"tool_pairing_leak": "工具配对泄漏", "dispatch_denied": "派发被拒", "report_violation": "报告质量门拦截",
	"report_superseded": "报告被取代", "chain_execute_blocked": "执行被拦降级",
	"step_finished": "环节收口失败", "session_finished": "会话终止",
	"nowait_blocked": "工具层拒绝阻塞等待",
}

// BrainChainHop 叙述链节（时间/解剖位/话术/细节摘要）。
type BrainChainHop struct {
	Time   string `json:"time"`
	Region string `json:"region"`
	Label  string `json:"label"`
	Detail string `json:"detail"`
}

// brainChainWindowStart 末轮锚点（对齐前端 chainWindowStart，二百二十七纪律）：链只看
// 最后一个轮次（user_input/session_created 之后）——跨轮串线会把第一轮的工具报错和末轮
// 的失败连成因果假线，AI 叙述与前端红线必须同口径（前端 227 批已修、服务端曾漏）。
func brainChainWindowStart(events []model.Event) int {
	for i, event := range slices.Backward(events) {
		if event.Type == "user_input" || event.Type == "session_created" {
			return i
		}
	}
	return 0
}

// brainChainHops 从事件行提取病灶链（level=error ∪ step_finished failed ∪ 失败收尾），
// 时序保序、封顶 40 节；末轮窗内扫描（brainChainWindowStart，与前端 failureChain 同口径）。
// 纯函数无 IO。
func brainChainHops(events []model.Event) []BrainChainHop {
	hops := make([]BrainChainHop, 0, 8)
	for i := brainChainWindowStart(events); i < len(events); i++ {
		ev := events[i]
		isAnomaly := ev.Level == "error" || brainChainWarnTypes[ev.Type]
		var detail string
		var p map[string]any
		_ = json.Unmarshal(ev.Payload, &p)
		if ev.Type == "step_finished" {
			if st, ok := p["status"].(string); ok && st == "failed" {
				isAnomaly = true
				if ag, _ := p["agent"].(string); ag != "" {
					detail = ag
				}
			}
		}
		if ev.Type == "session_finished" {
			if e, ok := p["error"].(string); ok && e != "" {
				detail = truncateRunes(e, 80)
				isAnomaly = true // 失败收尾是链终点（info 级但成链）
			} else {
				continue // 正常收尾不进链
			}
		}
		if !isAnomaly {
			continue
		}
		region := brainRegionOf[ev.Type]
		if region == "" {
			continue
		}
		if detail == "" {
			switch ev.Type {
			case "tool_result", "tool_call", "execution_error":
				if t, _ := p["tool"].(string); t != "" {
					detail = t
				} else if c, _ := p["cmd"].(string); c != "" {
					detail = truncateRunes(c, 80)
				}
			case "dispatch_denied":
				if r, _ := p["reason"].(string); r != "" {
					detail = truncateRunes(r, 80)
				}
			}
		}
		label := brainHopLabel[ev.Type]
		if label == "" {
			label = ev.Type
		}
		hops = append(hops, BrainChainHop{
			Time: ev.CreatedAt.Format("15:04:05"), Region: brainRegionShort[region],
			Label: label, Detail: detail,
		})
		if len(hops) >= 40 {
			break
		}
	}
	return hops
}

// brainNarrativeCache 终态会话叙述缓存（进程内；重启即失，重生成成本一次 LLM 调用可接受）。
// TTL=0 ⇒ 永不过期，且不引入后台清扫 goroutine（与原 sync.Map 无常驻协程一致）。
var brainNarrativeCache = cache.NewSingleFlightCache(cache.NewLocalCache[string](cache.LocalConfig[string]{
	NullTTL: -1, // 本缓存只存终态叙述、无「查不到」语义；显式禁用空值缓存，杜绝「查不到」被误当缓存事实
}))

const brainNarrativePrompt = `你是运维诊断平台的复盘助手。下面是一次 AI 诊断会话中发生异常的事件链（按时间序）：把链节串成 2~3 句中文白话归因叙述，讲清「哪里先出的事、怎么传导、最后怎么收场」。只使用链节里给出的事实，不要推测、不要编造、不要建议，不要 markdown 格式，直接输出叙述正文。

事件链：
%s`

// brainProcessPrompt 过程解读提示词（空链会话，易用性轮）：与病灶链提示同纪律——
// 只用摘要事实、不推测不编造、白话正文。回答的是「这次会话干了什么」而非「哪里坏了」。
const brainProcessPrompt = `你是运维诊断平台的复盘助手。下面是一次 AI 诊断会话的过程摘要（用户输入、各环节动作与结果、会话收尾）。把它讲成 2~3 句中文白话：这次会话要解决什么、大致分几步做了什么、最后结果如何。只使用摘要里给出的事实，不要推测、不要编造、不要建议，不要 markdown 格式，直接输出叙述正文。

过程摘要：
%s`

// brainProcessDigest 过程摘要提取（纯函数，空链会话的 LLM 输入）：输入行 + 逐环节行
// （agent/工具×N/思考×N/收尾状态）+ 终态行。环节按事件首次出现序（与前端 stepSegments
// 同语义）；环节行封顶 16、输入行收全部轮（展示 ≤3 行+共 N 轮——多轮注入会话只取首输入
// 会丢掉「后来又问了什么」）防长会话撑爆 prompt。只用窗内事实，与病灶链同纪律。
func brainProcessDigest(events []model.Event) []string {
	type stepAgg struct {
		agent  string
		tools  int
		thinks int
		status string
	}
	var order []uint64
	agg := map[uint64]*stepAgg{}
	get := func(id uint64) *stepAgg {
		if a, ok := agg[id]; ok {
			return a
		}
		a := &stepAgg{}
		agg[id] = a
		order = append(order, id)
		return a
	}
	var inputs []string // 每轮输入（展示封顶 3 行）
	inputTotal := 0     // 全部轮计数（多于 3 行时折叠注记）
	var outcome string
	for i := range events {
		ev := events[i]
		var p map[string]any
		_ = json.Unmarshal(ev.Payload, &p)
		switch ev.Type {
		case "user_input":
			text, _ := p["text"].(string)
			if text == "" {
				text, _ = p["preview"].(string)
			}
			if text != "" {
				inputTotal++
				if len(inputs) < 3 {
					inputs = append(inputs, truncateRunes(text, 80))
				}
			}
		case "session_finished":
			if e, _ := p["error"].(string); e != "" {
				outcome = "失败：" + truncateRunes(e, 80)
			} else if st, _ := p["status"].(string); st != "" {
				outcome = st
			}
		}
		if ev.StepID == nil {
			continue
		}
		a := get(*ev.StepID)
		switch ev.Type {
		case "step_started":
			if ag, _ := p["agent"].(string); ag != "" {
				a.agent = ag
			}
		case "tool_call":
			a.tools++
		case "reasoning":
			a.thinks++
		case "step_finished":
			if st, _ := p["status"].(string); st != "" {
				a.status = st
			}
			if ag, _ := p["agent"].(string); ag != "" && a.agent == "" {
				a.agent = ag
			}
		}
	}
	lines := make([]string, 0, len(order)+len(inputs)+2)
	switch {
	case inputTotal == 1:
		lines = append(lines, "输入："+inputs[0])
	case inputTotal > 1:
		for i, t := range inputs {
			lines = append(lines, fmt.Sprintf("输入%d：%s", i+1, t))
		}
		if inputTotal > len(inputs) {
			lines = append(lines, fmt.Sprintf("（共 %d 轮输入，后续略）", inputTotal))
		}
	}
	const stepCap = 16
	shown := min(len(order), stepCap)
	for n := 0; n < shown; n++ {
		a := agg[order[n]]
		parts := []string{fmt.Sprintf("环节%d", n+1)}
		if a.agent != "" {
			parts = append(parts, a.agent)
		}
		if a.tools > 0 {
			parts = append(parts, fmt.Sprintf("工具×%d", a.tools))
		}
		if a.thinks > 0 {
			parts = append(parts, fmt.Sprintf("思考×%d", a.thinks))
		}
		if a.status != "" {
			parts = append(parts, a.status)
		}
		lines = append(lines, strings.Join(parts, " "))
	}
	if shown < len(order) {
		lines = append(lines, fmt.Sprintf("（其余 %d 环节省略）", len(order)-shown))
	}
	if outcome != "" {
		lines = append(lines, "收尾："+outcome)
	}
	return lines
}

// Narrative AI 叙述：有链=病灶归因叙述；空链且终态=过程解读（「这次会话干了什么」，
// brainProcessPrompt）；空链非终态/摘要为空=空串；LLM 未装配=明示错误。终态结果缓存。
func (s *BrainSvc) Narrative(ctx context.Context, sessionID string) (string, error) {
	if cached, cerr := brainNarrativeCache.Get(ctx, sessionID); cerr == nil && cached != nil {
		// 续跑失效（二百二十七）：终态缓存在会话复活后是旧账——命中时核状态，非终态即弃
		if sess, err := repo.GetSession(ctx, s.db, sessionID); err == nil && sess != nil && !isTerminalSessionStatus(sess.Status) {
			_ = brainNarrativeCache.Del(ctx, sessionID)
		} else {
			return *cached, nil
		}
	}
	if s.nlLLM == nil {
		return "", ekiterrors.NewBadRequestError("AI 叙述未装配（LLM 路由缺失）")
	}
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return "", err
	}
	events, err := repo.ListEvents(ctx, s.db, sessionID, 0, 1000)
	if err != nil {
		return "", err
	}
	hops := brainChainHops(events)
	var systemText, userText string
	if len(hops) > 0 {
		lines := make([]string, 0, len(hops))
		for _, h := range hops {
			detail := ""
			if h.Detail != "" {
				detail = "（" + h.Detail + "）"
			}
			lines = append(lines, fmt.Sprintf("- %s %s·%s%s", h.Time, h.Region, h.Label, detail))
		}
		systemText = fmt.Sprintf(brainNarrativePrompt, strings.Join(lines, "\n"))
		userText = "请给出归因叙述。"
	} else {
		// 过程解读（空链会话）：非终态不出——半程摘要会随会话继续变，误导复盘
		//（前端按钮也只在终态露出，这里是服务端防线）。
		if sess == nil || !isTerminalSessionStatus(sess.Status) {
			return "", nil
		}
		digest := brainProcessDigest(events)
		if len(digest) == 0 {
			return "", nil
		}
		systemText = fmt.Sprintf(brainProcessPrompt, strings.Join(digest, "\n"))
		userText = "请给出过程叙述。"
	}
	mdl := s.nlLLM.For(NarrativeModelSlug)
	resp, err := mdl.Generate(ctx, []*einoschema.Message{
		{Role: einoschema.System, Content: systemText},
		{Role: einoschema.User, Content: userText},
	})
	if err != nil {
		return "", ekiterrors.Wrap(err, "AI 叙述生成失败（LLM 调用）")
	}
	out := strings.TrimSpace(resp.Content)
	if out == "" {
		return "", nil
	}
	if sess != nil && isTerminalSessionStatus(sess.Status) {
		_ = brainNarrativeCache.Set(ctx, sessionID, &out)
	}
	return out, nil
}

// NarrativeIsCached 叙述缓存命中观测（handler 响应 cached 字段；与 Narrative 的进程内
// 缓存对读——二百二十四实弹抓的漏字段：缓存工作但响应恒 false）。
func (s *BrainSvc) NarrativeIsCached(sessionID string) bool {
	cached, _ := brainNarrativeCache.Get(context.Background(), sessionID)
	return cached != nil
}

func isTerminalSessionStatus(st string) bool {
	switch st {
	case "succeeded", "failed", "cancelled", "timed_out":
		return true
	}
	return false
}
