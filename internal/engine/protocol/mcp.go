package protocol

import "encoding/json"

// envelopeTexts 提取 MCP CallToolResult 信封（{"content":[{"type":"text","text":...}]}）
// 的非空内层文本序列；非信封形态返回 nil。
func envelopeTexts(raw string) []string {
	var env struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return nil
	}
	texts := make([]string, 0, len(env.Content))
	for _, c := range env.Content {
		if c.Text != "" {
			texts = append(texts, c.Text)
		}
	}
	return texts
}

// UnwrapMCPText 解 MCP 工具返回的信封取首个非空内层文本；非信封形态原样返回——
// 快照/结果进证据条目时，snippet 配额应留给有效数据而非包装层。
func UnwrapMCPText(raw string) string {
	if texts := envelopeTexts(raw); len(texts) > 0 {
		return texts[0]
	}
	return raw
}

// EnvelopeCandidates 信封候选文本序列（批次二十八：credential unwrapMCPJSON / host
// parseProbeResult / executors parseShellResult 三处解析器共享信封骨架——各自的契约
// 谓词与候选顺序由调用方保留）：
//   - envelopeFirst=true：内层文本段在前、裸串兜底在后——目标是无判别谓词的 map 直解
//     （信封本身也是合法 map，必须先试内层防误命中）；
//   - envelopeFirst=false：裸串在前——调用方谓词能识别并拒绝信封形态。
func EnvelopeCandidates(raw string, envelopeFirst bool) []string {
	texts := envelopeTexts(raw)
	if envelopeFirst {
		return append(texts, raw)
	}
	return append([]string{raw}, texts...)
}
