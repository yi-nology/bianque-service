package scheduler

// 会话请求压力计（批次二百八十七，对标 deepseek-harness token-meter 的「usage 锚定+
// 启发式」双基线）：dsh 以最近一次成功调用的 provider 真值 usage 为锚、当前表面按同
// 一路由重定价出带符号 delta；扁鹊取其骨架的保守形——
//
//   - 锚定基线（baseline=usage）：会话最新 llm_usage 事件的 prompt_tokens（provider
//     真值）证明「上一次请求至少这么大」，是压力的实证下限；
//   - 启发式基线（baseline=estimated）：当前装配段总字符 × 2/3（EstTokensCJK 的
//     CJK 主导比率倒推——中文会话近似精确、ASCII 段偏保守），估当前形态；
//   - 读数取两者较大：锚定捕捉「表面缩小但真实请求仍大」（工具 schema/系统段不在
//     segs 计量内），启发式捕捉「本轮表面已超上次真值」（锚尚未刷新）。
//
// 消费面两处：①context_composition 事件带压力读数（构成条前端数据源，批二百九十一
// 透出）；②窗口高水位（pressureHighWater）双动作——context_pressure 告警事件显形 +
// 压缩面折叠闸（compact.go：usage 锚定证明上一请求已顶到窗口，即使摘要+近轮结论未过
//  CompactThresholdTokens 也预折一轮，给下一轮历史槽瘦身）。
//
// 窗口口径（批三百零二按模型分档，决策档 2026-10-11-usage-anchored-pressure 拆除
// 条件落地）：**路由实窗口**（会话选模档案 context_tokens / 自带端点凭证
// context_window，经 resolveModelChain 第三返回值到测量点）> conf
// scheduler.context_window_tokens（0=缺省 DefaultContextWindowTokens；负=压力面整体
// 关闭：构成条不带压力字段、高水位闸不触发——存量行为）> 缺省 128k。窗口来源随
// 读数走 window_source 字段（route|conf），前端明细行可辨真值锚定面。

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/agent-harness/eventbus"
)

// 压力面子结构（god object 分解 · 第 5 簇：pressure 6 方法）。
//
// 簇外依赖实测全集 = 2：d() 装配 + pub() 事件出口（其余 requestPressure/usageAnchor/
// lastRouteWindow/pressureHot 全是簇内边）。比 target 簇还小，故与 target 同用内嵌
// 接口形态——方法体逐字不动即可整体迁出。
//
// measurePressure / pubContextPressure 两个方法在 flowCore 接口里被编排面反向消费
// （steps_llm.go 的 context_composition 留痕），故它们在宿主上各留一个**接口实现壳**
// ——这不是转发冗余，是依赖方向的必要端点：flowCore 是包内小写接口，实现方只能是
// Scheduler，子结构不能替宿主满足它。
type pressureCore interface {
	d() *Deps
	publisher() *publisher
}

type pressureMonitor struct{ pressureCore }

func newPressureMonitor(c pressureCore) *pressureMonitor { return &pressureMonitor{pressureCore: c} }

// pressure 惰性访问器：零值 Scheduler 也可用（sync.Once 零值即就绪）。
func (s *Scheduler) pressure() *pressureMonitor {
	s.pmOnce.Do(func() { s.pm = newPressureMonitor(s) })
	return s.pm
}

// ── 宿主对外面：flowCore 接口实现（编排面反向消费，见上方注释）────────────

const (
	// DefaultContextWindowTokens 缺省上下文窗口（provider 无关保守值，主流推理模型
	// 128K 档；conf scheduler.context_window_tokens 覆盖）。
	DefaultContextWindowTokens = 128000
	// pressureHighWater 窗口占比高水位：达到即发 context_pressure 告警事件，并作为
	// 压缩面折叠闸的触发条件之一（材料量须过 pressureFoldFloor 防空折烧 LLM）。
	pressureHighWater = 0.85
	// pressureFoldFloor 高水位折叠的材料下限（估算 token）：摘要+近轮结论合计低于
	// 此值没有可折的东西——不触发（防「窗口热但压缩面空」的空转 LLM 调用）。
	pressureFoldFloor = 200
)

// PressureSnapshot 一次请求压力读数（context_composition 载荷与折叠闸共用）。
type PressureSnapshot struct {
	// Tokens 请求压力估算（锚定真值与当前启发式取大）。
	Tokens int
	// Window 窗口口径（≤0=压力面关闭，其余字段无意义）。
	Window int
	// Pct Tokens/Window（0~1+；Window 关闭时恒 0）。
	Pct float64
	// Baseline 主导基线：usage=锚定真值主导 / estimated=启发式主导。
	Baseline string
	// Source 窗口来源（批三百零二）：route=路由实窗口 / conf=平台回落值。
	Source string
}

// resolveWindow 窗口口径优先级单源（批三百零二）：路由实窗口>conf 回落>缺省 128k；
// conf<0=压力面整体关由调用方先判（路由窗口不翻案——管理员关面即关面）。
func resolveWindow(route, conf int) (window int, source string) {
	if route > 0 {
		return route, "route"
	}
	if conf > 0 {
		return conf, "conf"
	}
	return DefaultContextWindowTokens, "conf"
}

// requestPressure 会话当前请求压力：nowChars=当前装配段总字符数（rune 口径；0=只按
// 锚定基线，折叠闸路径用法——折叠时点无装配语境）。DB 读失败降级纯启发式（观测面
// fail-open，不阻断编排）。
func (m *pressureMonitor) requestPressure(ctx context.Context, db *gorm.DB, sessionID string, nowChars, routeWindow int) PressureSnapshot {
	if m.d().ContextWindowTokens < 0 {
		return PressureSnapshot{} // 压力面整体关闭（平台负值口径，路由窗口不翻案）
	}
	window, source := resolveWindow(routeWindow, m.d().ContextWindowTokens)
	tokens := nowChars * 2 / 3 // 启发式：CJK 主导比率（EstTokensCJK 同族口径）
	baseline := "estimated"
	if anchor := m.usageAnchor(ctx, db, sessionID); anchor > tokens {
		tokens = anchor
		baseline = "usage"
	}
	return PressureSnapshot{
		Tokens: tokens, Window: window,
		Pct: float64(tokens) / float64(window), Baseline: baseline, Source: source,
	}
}

// usageAnchor 锚定基线：会话最新 llm_usage 事件的 prompt_tokens（provider 真值）。
// 无事件/解析失败返回 0（回落纯启发式）。
func (m *pressureMonitor) usageAnchor(ctx context.Context, db *gorm.DB, sessionID string) int {
	evs, err := repo.ListEventsByType(ctx, db, sessionID, eventbus.EventLLMUsage, 1)
	if err != nil || len(evs) == 0 {
		return 0
	}
	var p struct {
		PromptTokens int `json:"prompt_tokens"`
	}
	if json.Unmarshal(evs[0].Payload, &p) != nil {
		return 0
	}
	return p.PromptTokens
}

// pressureHot 高水位判定（折叠闸入口）：锚定读数 ≥ pressureHighWater。折叠时点无
// 装配语境（nowChars=0），判定只信 usage 真值锚——启发式无输入不参与，防「字符估算
// 把冷会话判热」的误折。窗口取最近装配点的 route 实窗口（context_composition 同源，
// 批三百零二）；无装配记录/来源为 conf=回落平台值。
func (m *pressureMonitor) pressureHot(ctx context.Context, db *gorm.DB, sessionID string) bool {
	p := m.requestPressure(ctx, db, sessionID, 0, m.lastRouteWindow(ctx, db, sessionID))
	return p.Window > 0 && p.Pct >= pressureHighWater
}

// lastRouteWindow 最近一次装配点的路由实窗口（window_source=route 才认；conf 来源
// 不冒充实窗口——回落交给 resolveWindow 走平台口径）。无事件/解析失败返回 0。
func (m *pressureMonitor) lastRouteWindow(ctx context.Context, db *gorm.DB, sessionID string) int {
	evs, err := repo.ListEventsByType(ctx, db, sessionID, eventbus.EventContextComposition, 1)
	if err != nil || len(evs) == 0 {
		return 0
	}
	var p struct {
		Window       int    `json:"window_tokens"`
		WindowSource string `json:"window_source"`
	}
	if json.Unmarshal(evs[0].Payload, &p) != nil || p.WindowSource != "route" {
		return 0
	}
	return p.Window
}

// pubContextPressure 高水位告警事件（context_pressure，warn 级）：构成条/时间线显形
// 「上下文已顶到窗口 X%」——压力是事实不是错误，告警级留痕不阻断。每 LLM 环节装配
// 测量一次，热会话多环节会多条（每条都是该环节的真实读数，不去重——去重需要会话级
// 状态位，观测价值不抵复杂度）。
func (m *pressureMonitor) pubContextPressure(sessionID, caseID string, stepID *uint64, agent string, p PressureSnapshot) {
	m.publisher().pub(sessionID, caseID, stepID, eventbus.EventContextPressure, "warn", map[string]any{
		"agent": agent, "pressure_tokens": p.Tokens, "window_tokens": p.Window,
		"window_pct": round2(p.Pct), "baseline": p.Baseline,
		"hint": strings.TrimSpace("请求压力已达上下文窗口高水位（≥85%）：优先缩小采集范围/分页取数；跨轮材料将预折叠"),
	})
}

// round2 保留两位小数（事件载荷可读性；不做四舍五入以外的格式化）。
func round2(f float64) float64 { return float64(int(f*100+0.5)) / 100 }

// measurePressure 装配点压力测量（steps_llm OnContext 调用）：segs=段名→字符数
// （context_composition 同源），返回读数；压力面关闭时返回零值快照。查询用短超时
// 独立 ctx（观测面测量不挂编排 ctx——编排取消不应让测量路径 panic/阻塞收尾）。
func (m *pressureMonitor) measurePressure(db *gorm.DB, sessionID string, segs map[string]int, routeWindow int) PressureSnapshot {
	if m.d().ContextWindowTokens < 0 {
		return PressureSnapshot{}
	}
	chars := 0
	for _, n := range segs {
		chars += n
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return m.requestPressure(ctx, db, sessionID, chars, routeWindow)
}
