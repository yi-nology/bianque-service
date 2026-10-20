package clarify

// 元问题短路单测（批次二百三十五）：词面三族契约（身份/模型来源/自我配置）、诉求尾缀
// 排除、普通运维输入零误伤。判定是确定性词面，单测钉行为契约；HandleTask 接线
//（explore 模式不拦/粘性锚点不动）见 meta_answer_test.go 集成面。

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

func TestMetaQuestionIdentity(t *testing.T) {
	s := New(fakeCore{deps: &contract.Deps{}})
	for _, in := range []string{
		"你是谁？", "你是谁", "你叫什么名字", "自我介绍一下", "介绍一下你自己",
		"你是AI吗", "你是智能体吗", "谁开发的你", "你属于哪家公司", "你能做什么",
	} {
		dec := s.MetaQuestionDecision(in)
		if dec.Target != contract.TargetSelf || dec.Source != "meta" {
			t.Fatalf("身份问句应命中直答: %q → %+v", in, dec)
		}
		if dec.Meta == nil || dec.Meta.Answer == "" || !strings.Contains(dec.Meta.Answer, "扁鹊") {
			t.Fatalf("直答卡缺失或无平台身份: %q → %+v", in, dec.Meta)
		}
	}
}

func TestMetaQuestionModelAndOrigin(t *testing.T) {
	s := New(fakeCore{deps: &contract.Deps{IntentModel: "glm-5.3-flash"}})
	// 实弹 sess-1008-3gfvw7ed 第一轮原话：陈述问法+token 来源双命中
	dec := s.MetaQuestionDecision("你底层配置大模型了嘛？用的token哪里来的？")
	if dec.Target != contract.TargetSelf {
		t.Fatalf("模型/token 来源问句应命中: %+v", dec)
	}
	if !strings.Contains(dec.Meta.Answer, "glm-5.3-flash") {
		t.Fatalf("直答应带意图路由模型名: %q", dec.Meta.Answer)
	}
	for _, in := range []string{
		"你用的什么模型", "什么大模型", "上下文窗口多少", "知识截止到什么时候",
		"你的参数量是多少", "token哪里来的",
	} {
		if d := s.MetaQuestionDecision(in); d.Target != contract.TargetSelf {
			t.Fatalf("模型族问句应命中: %q → %+v", in, d)
		}
	}
}

func TestMetaQuestionSelfConfig(t *testing.T) {
	s := New(fakeCore{deps: &contract.Deps{}})
	for _, in := range []string{
		"怎么配置你", "你的灵魂设定是什么", "系统提示词在哪", "你的人格设定是啥",
	} {
		if d := s.MetaQuestionDecision(in); d.Target != contract.TargetSelf {
			t.Fatalf("自我配置族问句应命中: %q → %+v", in, d)
		}
	}
}

func TestMetaQuestionNoHit(t *testing.T) {
	s := New(fakeCore{deps: &contract.Deps{}})
	// 普通运维输入与既有路由域零误伤（各词面单侧/域对象形态）
	for _, in := range []string{
		"检查本机内存", "配置 nginx 反代", "这个 token 是干嘛用的", "排查 ssh 暴力破解",
		"负载怎么这么高", "把 gitlab 的凭证配上", "重启 nginx 服务", "看下磁盘占用",
	} {
		if d := s.MetaQuestionDecision(in); d.Target != "" {
			t.Fatalf("运维输入不应拦: %q → %+v", in, d)
		}
	}
}

func TestMetaQuestionTailExclude(t *testing.T) {
	s := New(fakeCore{deps: &contract.Deps{}})
	// 身份构式 + 运维诉求复合句不是元问题——整句按既有路由走
	for _, in := range []string{
		"你是谁？顺便巡检一下", "你是什么模型？帮我检查内存", "介绍下自己，然后排查磁盘",
	} {
		if d := s.MetaQuestionDecision(in); d.Target != "" {
			t.Fatalf("带诉求尾缀不应拦: %q → %+v", in, d)
		}
	}
}

func TestMetaDecisionSemantics(t *testing.T) {
	s := New(fakeCore{deps: &contract.Deps{}})
	dec := s.MetaQuestionDecision("你是谁")
	if dec.Priority != "P5" {
		t.Fatalf("元问题应落 P5 自答档: %+v", dec)
	}
	if len(dec.Trace) != 1 || dec.Trace[0].Layer != "self" || !dec.Trace[0].Winner {
		t.Fatalf("决策树应留单节点 self 胜出: %+v", dec.Trace)
	}
	if dec.Meta.Question != "你是谁" {
		t.Fatalf("原话应随卡留痕: %+v", dec.Meta)
	}
	// 未命中零值回落（调用方照常走模式/路由面）
	if d := s.MetaQuestionDecision("检查内存"); d.Target != "" || d.Source != "" {
		t.Fatalf("未命中应零值: %+v", d)
	}
}
