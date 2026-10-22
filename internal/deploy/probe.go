package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	hertzhealth "github.com/oekit/hertz/health"
	"github.com/oekit/pkg/stringx"
)

// ProbeTarget 一次探活的目标。
type ProbeTarget struct {
	// Name 检查项名（进报告，便于定位）。
	Name string
	// URL 目标地址。
	URL string
	// Critical 该项失败是否判定整体不通过。
	//
	// /health 深检与 /readyz 就绪是 critical；
	// /metrics 是 informational（该端点可能未启用，
	// 但它失败通常意味着可观测性出口没接上——故仍报，只是不阻断）。
	Critical bool
}

// ProbeResult 单项探活结果。
type ProbeResult struct {
	// Name 检查项名。
	Name string
	// URL 目标地址。
	URL string
	// OK 是否通过。
	//
	// 语义：**未声明降级**才算通过。降级项 OK=false（否则报告会拿 ✅ 盖住
	// 「degraded」字样——那是一句自相矛盾的输出）。
	OK bool
	// Degraded 是否为降级项。
	//
	// 降级 = HTTP 2xx 但**响应体自称 degraded**：服务可用，软依赖不可用。
	// 这是生产者的第三种状态（不是 ok 也不是 error），消费方必须认。
	Degraded bool
	// Critical 是否为阻断项。
	Critical bool
	// Status HTTP 状态码（0=未拿到响应）。
	Status int
	// Latency 耗时。
	Latency time.Duration
	// Detail 详情（失败原因或响应摘要）。
	Detail string
}

// Report 探活报告。
type Report struct {
	// Results 逐项结果。
	Results []ProbeResult
	// OK 整体是否通过（所有 critical 项通过）。
	OK bool
}

// Failed 列出失败的 critical 项。
//
// 降级项**不在此列**：降级不是「失败」，它是「可用但不完整」，
// 单独由 Degraded 列出（两者混列会让运维分不清「彻底不通」与「部分不通」）。
func (r *Report) Failed() []ProbeResult {
	out := make([]ProbeResult, 0)
	for _, res := range r.Results {
		if !res.OK && !res.Degraded && res.Critical {
			out = append(out, res)
		}
	}
	return out
}

// Degraded 列出降级项（HTTP 2xx 但响应体自称 degraded）。
func (r *Report) Degraded() []ProbeResult {
	out := make([]ProbeResult, 0)
	for _, res := range r.Results {
		if res.Degraded {
			out = append(out, res)
		}
	}
	return out
}

// Warned 列出失败的非阻断项。
func (r *Report) Warned() []ProbeResult {
	out := make([]ProbeResult, 0)
	for _, res := range r.Results {
		if !res.OK && !res.Critical {
			out = append(out, res)
		}
	}
	return out
}

// Render 渲染报告（人读）。
func (r *Report) Render() string {
	var b strings.Builder
	for _, res := range r.Results {
		mark := "✅"
		switch {
		case res.Degraded:
			// 降级不是通过：标 ✅ 会让「status=degraded」这句自相矛盾。
			mark = "⚠️"
		case res.OK:
		case res.Critical:
			mark = "❌"
		default:
			mark = "⚠️"
		}
		b.WriteString(mark)
		b.WriteString(" ")
		b.WriteString(res.Name)
		b.WriteString("  ")
		b.WriteString(res.URL)
		fmt.Fprintf(&b, "  %d", res.Status)
		fmt.Fprintf(&b, "  %s", res.Latency.Round(time.Millisecond))
		if res.Detail != "" {
			b.WriteString("  ")
			b.WriteString(res.Detail)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// Probe 探活一组目标。
//
// # 逐项独立判定，不短路
//
// 第一项失败就返回会让报告只剩一行——而部署失败时最需要的信息恰恰是
// 「哪几项挂了」：db 不通与 mcp 工具面不通是两个完全不同的修法。
// 故逐项跑完再汇总。
//
// # 失败原因必须区分
//
// 「连不上」（传输层）与「连上了但不健康」（应用层）是两种故障：
// 前者查进程/端口/防火墙，后者查配置/依赖/鉴权。混成一句「探活失败」
// 等于把排查成本推给使用者。
func Probe(ctx context.Context, client *http.Client, targets []ProbeTarget) *Report {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	rep := &Report{OK: true}
	for _, t := range targets {
		res := probeOne(ctx, client, t)
		if !res.OK && res.Critical {
			rep.OK = false
		}
		rep.Results = append(rep.Results, res)
	}
	return rep
}

// probeOne 探单个目标。
func probeOne(ctx context.Context, client *http.Client, t ProbeTarget) ProbeResult {
	res := ProbeResult{Name: t.Name, URL: t.URL, Critical: t.Critical}
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.URL, nil)
	if err != nil {
		res.Detail = "构造请求失败: " + err.Error()
		return res
	}
	resp, err := client.Do(req)
	res.Latency = time.Since(start)
	if err != nil {
		// 传输层失败：区分「连不上」与「超时」，两者修法不同。
		if isTimeout(err) {
			res.Detail = "连接超时（服务未就绪或网络不通）"
		} else {
			res.Detail = "连接失败（服务未启动或端口不通）: " + err.Error()
		}
		return res
	}
	defer func() { _ = resp.Body.Close() }()
	res.Status = resp.StatusCode
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	res.Latency = time.Since(start)

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		res.Detail = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncate(string(body), 200))
		return res
	}
	res.OK = true
	// 判定面必须落在**响应体**上，不能只看 HTTP 码。
	//
	// 生产者（oekit/hertz health handler）有第三种状态：degraded 也回
	// HTTP 200（软依赖降级不摘流，见 health.go「仅降级（无硬失败）返回 200
	// 且 data.status = degraded」）。只看码 → 降级被判成通过 →
	// 部署验收报「服务健康、已就绪」，而工具面其实降级——**假绿**。
	if v, ok := parseHealth(body); ok {
		res.Detail = v.summary()
		if v.Status == statusDegraded {
			res.Degraded = true
			res.OK = false
		}
	} else if s := truncate(strings.TrimSpace(string(body)), 120); s != "" {
		// 非 JSON 正文（如 /metrics 的 Prometheus 文本）：原样摘要，不当错误。
		res.Detail = s
	}
	return res
}

// healthCheck 是 /health 深检的单项检查结果（信封 data.checks 数组的元素）。
//
// **直接用生产者的类型**（oekit/hertz health.CheckResult，类型别名）——
// 字段名以生产者为准：**详情在 error 字段**，不是 message（Envelope 的 message 是
// 顶层消息，与单项详情无关）。
//
// 为什么用别名而不是本地再声明一份：生产者的形状变了（加字段/改语义），
// 本地副本**不会跟着变**——探针就会按旧形状解析，字段错位/丢失是静默的。
// 别名让「判据面回到生产者」这件事在编译期就成立。
type healthCheck = hertzhealth.CheckResult

// statusDegraded 生产者的降级态取值。
//
// 取值以生产者为准（oekit/hertz health）：ok / degraded / error 三态，
// 其中 degraded 与 ok **同回 HTTP 200**（软依赖降级不摘流）。
const statusDegraded = "degraded"

// healthVerdict 健康响应的解析结果。
type healthVerdict struct {
	// Status 状态取值（ok / degraded / error / ready / not_ready）。
	Status string
	// Message 顶层消息（信封形态的 message）。
	Message string
	// Checks 逐项检查结果（信封形态的 data.checks 数组）。
	Checks []healthCheck
}

// parseHealth 解析健康响应，返回 (判据, 是否是健康类 JSON)。
//
// # 形态由生产者定，不由本仓定
//
// 生产者（oekit/hertz health handler）有三种响应：
//
//   - /health（深检）：ekit 统一信封
//     {"code":0,"data":{"status":"degraded","checks":[{"name":"db","status":"ok"}]},"message":"service degraded"}
//     —— status 与 checks 都在 **data 下**，checks 是**数组**（不是 map），
//     单项详情在 **error** 字段；
//   - /readyz、/healthz（就绪/存活）：裸形态 {"status":"ready"}。
//
// # 只认一种形态的失效形态是静默的
//
// 认错了不报错、不空——只是把另一形态的关键信息整段丢掉：只认裸形态时
// /health 的 status 与逐项 checks 全丢，报告只剩一句顶层 message
// （"service degraded"），**看不出是哪一项坏了**；只认信封时 /readyz 的
// status 同样丢掉。故两种都要认。
func parseHealth(body []byte) (healthVerdict, bool) {
	if len(body) == 0 {
		return healthVerdict{}, false
	}
	var payload struct {
		// 信封形态（/health）：status 与 checks 都在 data 下。
		Data *struct {
			Status string        `json:"status"`
			Checks []healthCheck `json:"checks"`
		} `json:"data"`
		// 裸形态（/readyz、/healthz）：status 在顶层。
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return healthVerdict{}, false
	}
	v := healthVerdict{Status: payload.Status, Message: payload.Message}
	if payload.Data != nil {
		v.Status = payload.Data.Status
		v.Checks = payload.Data.Checks
	}
	return v, true
}

// summary 把判据渲染成人读摘要（人读层，与判据面分开）。
func (v healthVerdict) summary() string {
	parts := make([]string, 0, 4)
	if v.Status != "" {
		parts = append(parts, "status="+v.Status)
	}
	// 顶层 message 只在**没别的可报**时才值得占一行："success" 是健康常态，
	// 不是信息；"service degraded" 已被 status= 与逐项详情覆盖。
	if v.Message != "" && v.Message != "success" && len(parts) == 0 {
		parts = append(parts, v.Message)
	}
	// 逐项列失败项：健康检查全绿时不必展开，展开反而淹没重点。
	for _, c := range v.Checks {
		if c.Status == "" || c.Status == "ok" || c.Status == "pass" || c.Status == "up" {
			continue
		}
		detail := c.Error
		if detail == "" {
			// hertz v0.8.0 起 CheckResult.Status 由 string 改为 health.Status（BREAKING：
			// 赋给 string 变量需显式转换）——探针文案面要的是文本，故显式转回 string。
			detail = string(c.Status)
		}
		parts = append(parts, c.Name+": "+detail)
	}
	return strings.Join(parts, "; ")
}

// healthSummary 从健康响应里摘出要点（人读摘要）。
func healthSummary(body []byte) string {
	v, ok := parseHealth(body)
	if !ok {
		return truncate(strings.TrimSpace(string(body)), 120)
	}
	return v.summary()
}

// isTimeout 判超时。
func isTimeout(err error) bool {
	type timeoutErr interface{ Timeout() bool }
	if te, ok := err.(timeoutErr); ok && te.Timeout() {
		return true
	}
	return strings.Contains(err.Error(), "timeout") ||
		strings.Contains(err.Error(), "deadline exceeded")
}

// truncate 截断（字节预算 + 省略号）。
//
// # 实现交给上游（批次三百八十九）
//
// 字节预算截断的**口径单源**是 `oekit/pkg/stringx.TruncBytes`（rune 对齐：预算
// 落点切进多字节字符时回退到 RuneStart 边界）。
//
// 本仓原先是**裸字节切片** `s[:n]` ⇒ 预算落进多字节字符中间时产出**非法 UTF-8**
// 尾字节，而本函数的输出会直接进 HTTP `Detail` 字段（探活响应体回显）——
// 非法 UTF-8 在 JSON 响应里会被替换成 U+FFFD，于是「诊断详情」里出现乱码，
// 而乱码看起来像是**远端返回的内容有问题**，排查方向会完全跑偏。
// 上游语义与本仓一致（截断到 n 字节、需截断才加省略号），差别只在 rune 对齐。
//
// 负预算：原先 `s[:n]` **panic**，上游按「全部截断」处理（空串，不 panic）。
func truncate(s string, n int) string {
	out, truncated := stringx.TruncBytes(s, n)
	if truncated {
		return out + "…"
	}
	return out
}
