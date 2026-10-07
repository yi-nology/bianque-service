package scheduler

// 引导话术形态档（批次二百一十七追加一）：guidanceReport 是消歧/链不可用/P5 自答
// 共用构造器——单点设 answer 档，全调用位同批生效；此处钉构造与渲染形态。

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/protocol"
)

func TestGuidanceReportAnswerProfile(t *testing.T) {
	r := guidanceReport("检测对象：无（概念类问题）",
		"概念/操作方法类问题：未接入公开资料检索，请描述具体主机问题",
		"P5 自答：引导话术")
	if r.Profile != protocol.ProfileAnswer {
		t.Fatalf("引导话术应落 answer 档: %q", r.Profile)
	}
	out := protocol.Render(r)
	if !strings.Contains(out, "**结论**：概念/操作方法类问题") {
		t.Fatalf("结论应直出: %q", out)
	}
	if !strings.Contains(out, "**置信度**：medium") || !strings.Contains(out, "**小结**：P5 自答：引导话术") {
		t.Fatalf("尾注应齐（置信度/小结）: %q", out)
	}
	// 引导话术的 symptom 是元数据占位（检测对象/接入对象），直答大纲不显形。
	if strings.Contains(out, "**现象**") || strings.Contains(out, "未决项与置信度") {
		t.Fatalf("answer 档不应渲染诊断段: %q", out)
	}
}
