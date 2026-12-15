package runner

import (
	"strings"
	"testing"

	"github.com/yi-nology/goagent-kernel/protocol"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

func TestNormalizeLLMReportShapesEvidenceStrings(t *testing.T) {
	raw := `{"agent_name":"x","conclusion":"结论","confidence":"high","evidence":["ps -Ao → 空输出","lsof → 无 80 监听"]}`
	rep, err := protocol.ParseReport(normalizeLLMReportShapes(raw))
	if err != nil {
		t.Fatalf("evidence 字符串数组应被归一后可解析: %v", err)
	}
	if len(rep.Evidence) != 2 {
		t.Fatalf("evidence 条数=%d，期望 2", len(rep.Evidence))
	}
	if rep.Evidence[0].Tool != "evidence" || rep.Evidence[0].Snippet != "ps -Ao → 空输出" {
		t.Fatalf("evidence[0] 归一形态不符: %+v", rep.Evidence[0])
	}
}

func TestNormalizeLLMReportShapesDoubleJSONTakesLast(t *testing.T) {
	raw := `{"agent_name":"x","conclusion":"first","confidence":"high"}` + "\n\n" +
		`{"agent_name":"x","conclusion":"second","confidence":"high"}`
	rep, err := protocol.ParseReport(normalizeLLMReportShapes(raw))
	if err != nil {
		t.Fatalf("双对象拼接应归一为末个对象: %v", err)
	}
	if rep.Conclusion != "second" {
		t.Fatalf("应取最后一个报告对象（修订稿在后），得 conclusion=%q", rep.Conclusion)
	}
}

func TestNormalizeLLMReportShapesDecisionNone(t *testing.T) {
	raw := `{"agent_name":"x","conclusion":"结论","confidence":"medium","decision":"none"}`
	normalized := normalizeLLMReportShapes(raw)
	rep, err := protocol.ParseReport(normalized)
	if err != nil {
		t.Fatalf("decision=none 归一后可解析: %v", err)
	}
	if rep.Decision != "" {
		t.Fatalf("decision=none 应删字段（未声明），得 %q", rep.Decision)
	}
	if _, verr := rep.Validate(); verr != nil {
		t.Fatalf("decision=none 归一后应通过 Validate: %v", verr)
	}
	// 非 none 同义的词表外值不归一，仍交 Validate 拒收。
	free := `{"agent_name":"x","conclusion":"结论","confidence":"medium","decision":"先观察"}`
	rep2, err := protocol.ParseReport(normalizeLLMReportShapes(free))
	if err != nil {
		t.Fatalf("词表外 decision 应原样解析交 Validate: %v", err)
	}
	if _, verr := rep2.Validate(); verr == nil {
		t.Fatal("词表外 decision 自由文本应被 Validate 拒收")
	}
}

func TestNormalizeLLMReportShapesFencedWithStrings(t *testing.T) {
	raw := "```json\n" + `{"agent_name":"x","conclusion":"结论","confidence":"high","evidence":["a → 1"]}` + "\n```"
	rep, err := protocol.ParseReport(normalizeLLMReportShapes(raw))
	if err != nil {
		t.Fatalf("围栏+evidence 字符串应归一后可解析: %v", err)
	}
	if len(rep.Evidence) != 1 || rep.Evidence[0].Snippet != "a → 1" {
		t.Fatalf("围栏形态 evidence 不符: %+v", rep.Evidence)
	}
}

func TestNormalizeLLMReportShapesNoChangeReturnsOriginal(t *testing.T) {
	raw := `{"agent_name":"x","conclusion":"结论","confidence":"high","evidence":[{"tool":"ps","snippet":"pid 123 92%"}]}`
	if got := normalizeLLMReportShapes(raw); got != raw {
		t.Fatalf("合法单对象报告应原样返回（零漂移），得 %q", got)
	}
}

func TestNormalizeLLMReportShapesBraceInString(t *testing.T) {
	raw := `{"agent_name":"x","conclusion":"日志含 } 花括号","confidence":"high"}`
	if got := normalizeLLMReportShapes(raw); got != raw {
		t.Fatalf("字符串内花括号不应干扰切分，得 %q", got)
	}
	objs := scanTopLevelObjects(`prefix {"a":"x}y"} mid {"b":2} tail`)
	if len(objs) != 2 || objs[1] != `{"b":2}` {
		t.Fatalf("scanTopLevelObjects 切分错误: %v", objs)
	}
}

func TestParseAndValidateNormalizesAndStripsEngineFields(t *testing.T) {
	raw := `{"agent_name":"x","conclusion":"结论","confidence":"high","decision":"none"}` +
		`{"agent_name":"x","conclusion":"终稿","confidence":"high","evidence":["ps → 空"],` +
		`"profile":"answer","guidance":true}`
	r := &Runner{}
	rep, err := r.parseAndValidate(&agents.AgentDef{}, raw, nil)
	if err != nil {
		t.Fatalf("parseAndValidate 应容忍形态偏离: %v", err)
	}
	if rep.Conclusion != "终稿" {
		t.Fatalf("应取末个对象结论，得 %q", rep.Conclusion)
	}
	if rep.Profile != "" || rep.Guidance {
		t.Fatalf("模型输出里的引擎侧字段应被剥离: profile=%q guidance=%v", rep.Profile, rep.Guidance)
	}
	if len(rep.Evidence) != 1 || !strings.Contains(rep.Evidence[0].Snippet, "ps") {
		t.Fatalf("evidence 归一失败: %+v", rep.Evidence)
	}
}
