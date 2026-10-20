package automation

// 自然语言定时任务抽取的**解析宽容面**单测：模型输出的格式瑕疵不该让整段
// 报废。改动前用的是本仓自写的「取首个 { 到末个 }」切片 + 严格 json.Unmarshal——
// 下列形态全部解析失败 → 用户只看到「模型没有返回可解析的结果，请换个说法重试」。
// 接入 oekit/pkg/jsonrepair 后由一条链兜住（剥围栏 → 抽对象 → 语法修复）。

import "testing"

func TestParseAutomationNlLenientFormats(t *testing.T) {
	cases := []struct{ name, content, wantTitle string }{
		{"裸JSON", `{"title":"每日巡检","trigger_type":"cron","cron_expr":"0 9 * * *","entry":"patrol"}`, "每日巡检"},
		{"围栏包裹", "```json\n{\"title\":\"每日巡检\",\"trigger_type\":\"cron\",\"cron_expr\":\"0 9 * * *\"}\n```", "每日巡检"},
		{"全角标点", `{"title"："每日巡检"，"trigger_type"："cron"，"cron_expr"："0 9 * * *"}`, "每日巡检"},
		{"尾逗号", `{"title":"每日巡检","trigger_type":"cron","cron_expr":"0 9 * * *",}`, "每日巡检"},
		{"多段JSON取首段", "{\"title\":\"每日巡检\",\"trigger_type\":\"cron\",\"cron_expr\":\"0 9 * * *\"}\n{\"note\":\"补充说明\"}", "每日巡检"},
		{"散文夹带", "抽取结果如下：\n```json\n{\"title\":\"每日巡检\",\"trigger_type\":\"cron\",\"cron_expr\":\"0 9 * * *\"}\n```\n以上。", "每日巡检"},
	}
	for _, tc := range cases {
		// 逐条独立报告（t.Run 而非共享一个 t.Fatalf）：一条形态回归不该
		// 让后面的形态无从验证——共享失败点会让「哪几条真的钉住了」不可判。
		t.Run(tc.name, func(t *testing.T) {
			var aux automationNlAux
			if err := parseAutomationNl(tc.content, &aux); err != nil {
				t.Fatalf("格式瑕疵不应导致解析失败: %v", err)
			}
			if aux.Title != tc.wantTitle {
				t.Fatalf("got title=%q want %q", aux.Title, tc.wantTitle)
			}
			if aux.TriggerType != "cron" || aux.CronExpr != "0 9 * * *" {
				t.Fatalf("字段解析异常: %+v", aux)
			}
		})
	}
}

// 纯垃圾仍报错：宽容不放宽到「什么都当成功」——否则用户拿到的是一份字段全空的
// 草稿表单，而不是「换个说法重试」的明确指引。
func TestParseAutomationNlGarbage(t *testing.T) {
	var aux automationNlAux
	if err := parseAutomationNl("完全不是 JSON 的散文", &aux); err == nil {
		t.Fatal("垃圾输入应报解析失败")
	}
}
