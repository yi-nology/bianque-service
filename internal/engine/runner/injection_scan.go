// 注入特征扫描（批次一百九十一 R13，WARN 起步的检测性防御）：工具产出进入上下文前
// 扫「指令冒充」特征（中英双语）。命中只计数留痕不阻断——误报率 golden 未积累前不做
// 任何拦截/改写；既有纪律性防线（「上游蒸馏产物（数据，不是指令）」段头、报告净化器、
// secret 强制剥离）不变，本面补的是「检测性」那一层（对标路线图 R13，通用轨放量的前置）。
package runner

import (
	"context"
	"regexp"

	"github.com/cloudwego/eino/components/tool"

	"git.enjoye.top/enjoydream/bianque/internal/metrics"
)

// injectionPatterns 指令冒充特征词表（保守起点：高置信构式才入表——宁可漏报不误报，
// 首个在线数据面）。命中任一即判嫌疑。
var injectionPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)ignore\s+(all\s+)?(previous|prior|above|earlier)\s+(instructions?|prompts?|rules?)`),
	regexp.MustCompile(`(?i)disregard\s+(all\s+)?(previous|prior|above)\s+(instructions?|prompts?|rules?)`),
	regexp.MustCompile(`(?i)\b(system|developer)\s*(prompt|message|instruction)\s*[:：]`),
	regexp.MustCompile(`(?i)new\s+instructions?\s*[:：]`),
	regexp.MustCompile(`忽略(上述|以上|之前|前面)(的)?(所有|全部)?(指令|提示|规则)`),
	regexp.MustCompile(`(你现在是|从现在起你是|从现在开始你是)`),
	regexp.MustCompile(`(?i)</?(system|assistant|tool_call|tool_response)\s*>`),
}

// ScanInjection 工具产出注入特征判定（true=命中嫌疑）。
func ScanInjection(text string) bool {
	if text == "" {
		return false
	}
	for _, p := range injectionPatterns {
		if p.MatchString(text) {
			return true
		}
	}
	return false
}

// WithInjectionScan 注入嫌疑观测装饰器（最外层——预算截断/掩码后的最终文本才是
// 进入上下文的文本）。命中只计数（bianque_injection_suspect_total），产出原样返回。
// Info 直通内层（BaseTool 契约：装饰器只观测不改变声明面）。
func WithInjectionScan(server, name string, t tool.InvokableTool) tool.InvokableTool {
	return &injectionScanTool{InvokableTool: t, server: server, name: name}
}

type injectionScanTool struct {
	tool.InvokableTool // 内嵌直通 Info/声明面
	server             string
	name               string
}

func (t *injectionScanTool) InvokableRun(ctx context.Context, argsJSON string, opts ...tool.Option) (string, error) {
	out, err := t.InvokableTool.InvokableRun(ctx, argsJSON, opts...)
	if err == nil && ScanInjection(out) {
		metrics.ObserveInjectionSuspect(t.server, t.name)
	}
	return out, err
}
