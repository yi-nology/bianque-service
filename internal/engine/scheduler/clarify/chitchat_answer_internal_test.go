package clarify

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
)

// 寒暄客套判定件单测（批次二百六十一）：三族命中/诉求尾缀排除/长度上限/非客套放过
// （宁可放过不可错杀纪律同 metaQuestionFace）。
func TestChitchatFamilyHits(t *testing.T) {
	cases := map[string]string{
		"你好啊":       "greet",
		"您好":        "greet",
		"hello":     "greet",
		"早上好":       "greet",
		"在吗":        "greet",
		"谢谢":        "thanks",
		"非常感谢":      "thanks",
		"辛苦了":       "thanks",
		"thanks":    "thanks",
		"再见":        "bye",
		"拜拜":        "bye",
		"晚安":        "bye",
		"我先撤了":      "bye",
		"讲个笑话":      "banter",
		"给我讲个程序员笑话": "banter",
		"来个段子":      "banter",
		"说个冷笑话放松下":  "banter",
		"检查本机内存":    "",
		"配置 nginx":  "",
		"负载飙高怎么办":   "",
		"报告像笑话一样离谱": "", // 无讲述动词不命中（非首锚定的错杀防线）
	}
	for input, want := range cases {
		if got := chitchatFamily(input); got != want {
			t.Errorf("chitchatFamily(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestChitchatDecisionExclusions(t *testing.T) {
	s := New(fakeCore{deps: &contract.Deps{}})
	// 诉求尾缀：带运维诉求的复合句不是寒暄（整句按既有路由走）。
	for _, input := range []string{"你好，顺便检查内存", "谢谢，继续巡检", "再见前帮我看看日志", "你好,想问下pod重启原因", "讲个笑话，顺便看下负载"} {
		if d := s.ChitchatDecision(input); d.Target != "" {
			t.Errorf("复合句不应短路: %q → %+v", input, d)
		}
	}
	// 玩笑族命中：直答非空且带切回正题引导（批次二百六十二：笑话请求不落概念守卫冷拒）。
	db := s.ChitchatDecision("工作干完了，给我讲个程序员笑话放松一下")
	if db.Target != contract.TargetSelf || db.Chitchat == nil || db.Chitchat.Answer == "" {
		t.Fatalf("玩笑请求应出直答卡: %+v", db)
	}
	if !strings.Contains(db.Chitchat.Answer, "放松完毕") {
		t.Fatalf("玩笑直答应带切回正题引导: %q", db.Chitchat.Answer)
	}
	// 长度上限：长句即使带问候头且无诉求尾缀也交正常路由。
	if d := s.ChitchatDecision("你好，想跟你聊聊关于团队协作文档整理方面的一些想法可以吗"); d.Target != "" {
		t.Errorf("超长句不应短路: %+v", d)
	}
	// 命中形态：决策落 self + 直答卡非空 + 留痕 winner 恰一。
	d := s.ChitchatDecision("你好啊")
	if d.Target != contract.TargetSelf || d.Chitchat == nil || d.Chitchat.Answer == "" {
		t.Fatalf("问候应出直答卡: %+v", d)
	}
	if d.Chitchat.Question != "你好啊" {
		t.Fatalf("卡面应带触发原话: %+v", d.Chitchat)
	}
	winners := 0
	for _, n := range d.Trace {
		if n.Winner {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("决策树 winner 恰一契约: %d", winners)
	}
	// 三族话术分流：感谢族不出自我介绍。
	if d := s.ChitchatDecision("谢谢"); d.Chitchat == nil || d.Chitchat.Answer == chitchatReplies["greet"] {
		t.Fatalf("感谢族应用致谢话术: %+v", d.Chitchat)
	}
}
