// schedule_rule 纯函数表驱动用例(批608 Task 1):锚点语义(ZCode automation-edit-status
// 同款——「每 N 分钟」从锚点时刻起算,不按墙钟刻度)、兼容 cron 生成、校验整体拒绝。
package automation

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func mustRule(t *testing.T, s string) *ScheduleRule {
	t.Helper()
	r, err := ParseScheduleRule(s)
	if err != nil {
		t.Fatalf("ParseScheduleRule(%q) 报错: %v", s, err)
	}
	return r
}

func TestScheduleRuleMinuteAnchor(t *testing.T) {
	// ZCode 语义:11:46 创建「每 10 分钟」→ 首拍 11:56 → 12:06、12:16(锚点推进不漂移)。
	r := mustRule(t, `{"unit":"minute","interval":10,"anchor_at":1731996360}`)
	from := time.Unix(1731996360, 0)
	n1, err := r.NextAfter(from)
	if err != nil {
		t.Fatalf("NextAfter: %v", err)
	}
	if want := from.Add(10 * time.Minute); !n1.Equal(want) {
		t.Fatalf("首拍 = %v,期望 %v(锚点+interval)", n1, want)
	}
	n2, _ := r.NextAfter(n1)
	if want := from.Add(20 * time.Minute); !n2.Equal(want) {
		t.Fatalf("第二拍 = %v,期望 %v(锚点步进不漂移)", n2, want)
	}
	// from 在两步进点之间:取下一个严格大于 from 的步进点(错拍向前锚定)。
	mid := from.Add(13 * time.Minute)
	nm, _ := r.NextAfter(mid)
	if want := from.Add(20 * time.Minute); !nm.Equal(want) {
		t.Fatalf("中间点下一拍 = %v,期望 %v", nm, want)
	}
}

func TestScheduleRuleMinuteInterval61(t *testing.T) {
	// 每 61 分钟——五段 cron 表达不了的形态,scheduleRule 存在的全部理由(ZCode carrier)。
	r := mustRule(t, `{"unit":"minute","interval":61,"anchor_at":1000000000}`)
	from := time.Unix(1000000000, 0)
	n1, _ := r.NextAfter(from)
	if want := from.Add(61 * time.Minute); !n1.Equal(want) {
		t.Fatalf("每61分钟首拍 = %v,期望 %v", n1, want)
	}
	if got := r.CompatCron(); got != "" {
		t.Fatalf("minute 的兼容 cron 不可表达(锚点相位任意),应为空,得到 %q", got)
	}
	// hourly 同为锚点步进:每 3 小时。
	rh := mustRule(t, `{"unit":"hourly","interval":3,"anchor_at":1000000000}`)
	nh, _ := rh.NextAfter(from)
	if want := from.Add(3 * time.Hour); !nh.Equal(want) {
		t.Fatalf("每3小时首拍 = %v,期望 %v", nh, want)
	}
}

func TestScheduleRuleDailyWeeklyMonthlyYearly(t *testing.T) {
	base := time.Date(2026, 11, 19, 8, 0, 0, 0, time.Local) // 周四 08:00
	// 锚点用本地日历时刻现场算(TZ 无关);interval>1 的单位要求 anchor_at(Validate 钉死)。
	anchorDaily2 := time.Date(2026, 11, 19, 9, 5, 0, 0, time.Local).Unix()
	anchorMonthly29 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local).Unix()
	cases := []struct {
		name string
		json string
		from time.Time
		want time.Time
		cron string
	}{
		{"每天09:00", `{"unit":"daily","interval":1,"hour":9,"minute":0}`, base,
			time.Date(2026, 11, 19, 9, 0, 0, 0, time.Local), "0 9 * * *"},
		{"每2天09:05", fmt.Sprintf(`{"unit":"daily","interval":2,"hour":9,"minute":5,"anchor_at":%d}`, anchorDaily2), base,
			time.Date(2026, 11, 21, 9, 5, 0, 0, time.Local), ""}, // 锚点周内首拍=锚点+1 步(k≥1)
		{"每周一五09:30", `{"unit":"weekly","interval":1,"hour":9,"minute":30,"weekdays":[1,5]}`, base,
			time.Date(2026, 11, 20, 9, 30, 0, 0, time.Local), "30 9 * * 1,5"}, // 周四起算下一个周五
		{"每月1/15日09:00", `{"unit":"monthly","interval":1,"hour":9,"minute":0,"month_days":[1,15]}`, base,
			time.Date(2026, 12, 1, 9, 0, 0, 0, time.Local), "0 9 1,15 * *"},
		{"每29个月1/15/16日09:00", fmt.Sprintf(`{"unit":"monthly","interval":29,"hour":9,"minute":0,"month_days":[1,15,16],"anchor_at":%d}`, anchorMonthly29), base,
			time.Date(2029, 4, 1, 9, 0, 0, 0, time.Local), "0 9 1,15,16 * *"}, // 2026-11+29 个月=2029-04;兼容 cron 固定 month=*,不编码 interval
		{"每年3月1日00:00", `{"unit":"yearly","interval":1,"hour":0,"minute":0,"months":[3],"month_days":[1]}`, base,
			time.Date(2027, 3, 1, 0, 0, 0, 0, time.Local), "0 0 1 3 *"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := mustRule(t, c.json)
			got, err := r.NextAfter(c.from)
			if err != nil {
				t.Fatalf("NextAfter: %v", err)
			}
			if !got.Equal(c.want) {
				t.Fatalf("NextAfter = %v,期望 %v", got, c.want)
			}
			if got := r.CompatCron(); got != c.cron {
				t.Fatalf("CompatCron = %q,期望 %q", got, c.cron)
			}
		})
	}
}

func TestScheduleRuleMonthlySkipsImpossibleDates(t *testing.T) {
	// 月 31 日在 2 月不存在:跳过(4/6/9/11 月同样有小月,存在任一可解月份即合法)。
	r := mustRule(t, `{"unit":"monthly","interval":1,"hour":9,"minute":0,"month_days":[31]}`)
	from := time.Date(2026, 11, 19, 8, 0, 0, 0, time.Local)
	got, err := r.NextAfter(from)
	if err != nil {
		t.Fatalf("NextAfter: %v", err)
	}
	if want := time.Date(2026, 12, 31, 9, 0, 0, 0, time.Local); !got.Equal(want) {
		t.Fatalf("月31日下一拍 = %v,期望 %v", got, want)
	}
}

func TestScheduleRuleValidateRejects(t *testing.T) {
	anchor := time.Now().Unix()
	anchored := func(body string) string { return fmt.Sprintf(body, anchor) }
	cases := []string{
		``,                                 // 空串
		`{`,                                // 坏 JSON
		`{"unit":"weekly"}`,                // 缺 interval
		`{"unit":"minute","interval":0}`,   // interval 下界
		`{"unit":"minute","interval":201}`, // interval 上界(carrier 1-200)
		`{"unit":"daily","interval":1,"hour":24,"minute":0}`,
		`{"unit":"daily","interval":1,"hour":9,"minute":60}`,
		`{"unit":"weekly","interval":1,"hour":9,"minute":0}`,                                               // weekly 缺 weekdays
		`{"unit":"monthly","interval":1,"hour":9,"minute":0}`,                                              // monthly 缺 month_days
		`{"unit":"yearly","interval":1,"hour":0,"minute":0,"month_days":[1]}`,                              // yearly 缺 months
		`{"unit":"monthly","interval":1,"hour":9,"minute":0,"month_days":[1],"monthly_mode":"weekday"}`,    // v1 只支持 date
		`{"unit":"minute","interval":5,"weekdays":[1]}`,                                                    // 分钟单位不适用 weekdays
		`{"unit":"daily","interval":1,"hour":9,"minute":0,"weekdays":[7]}`,                                 // 周日=0..6
		`{"unit":"weekly","interval":1,"hour":9,"minute":0,"weekdays":[1],"month_days":[1]}`,               // weekly 不适用 month_days
		`{"unit":"monthly","interval":1,"hour":9,"minute":0,"month_days":[0]}`,                             // 月日下界
		`{"unit":"yearly","interval":1,"hour":9,"minute":0,"months":[13],"month_days":[1]}`,                // 月上界
		anchored(`{"unit":"monthly","interval":1201,"hour":9,"minute":0,"month_days":[1],"anchor_at":%d}`), // 月度 interval 上界 1200
		anchored(`{"unit":"daily","interval":3,"hour":9,"minute":0}`),                                      // interval>1 缺 anchor_at
		`{"unit":"fornightly","interval":1}`,
	}
	for _, s := range cases {
		if _, err := ParseScheduleRule(s); err == nil {
			t.Fatalf("ParseScheduleRule(%q) 应整体拒绝,却通过了", s)
		}
	}
	// 月度 interval 1200 上界仍可计算(合法边界不因搜索上限截断,ZCode 判据)。
	if _, err := ParseScheduleRule(anchored(`{"unit":"monthly","interval":1200,"hour":9,"minute":0,"month_days":[1],"anchor_at":%d}`)); err != nil {
		t.Fatalf("月度 interval=1200 边界应合法: %v", err)
	}
}

func TestScheduleRuleYearlyUnsolvable(t *testing.T) {
	// 2 月 30 恒不存在:校验面不拦(月日跨月合法性),计算面必须报错而非零值静默
	// (ZCode 纪律:不许持久化一个永远没有 next_run_at 的活动任务)。
	anchor := time.Date(2026, 11, 1, 0, 0, 0, 0, time.Local).Unix()
	s := fmt.Sprintf(`{"unit":"yearly","interval":200,"hour":9,"minute":0,"months":[2],"month_days":[30],"anchor_at":%d}`, anchor)
	r, err := ParseScheduleRule(s)
	if err != nil {
		t.Fatalf("months 限定 2 月+month_days 30 属合法声明(无解由计算面拦): %v", err)
	}
	if _, err := r.NextAfter(time.Now()); err == nil {
		t.Fatal("2 月 30 日恒不存在,NextAfter 应报错")
	}
}

func TestScheduleRuleHumanSummary(t *testing.T) {
	cases := []struct {
		json string
		want string
	}{
		{`{"unit":"minute","interval":10,"anchor_at":1}`, "每 10 分钟"},
		{`{"unit":"daily","interval":1,"hour":9,"minute":0}`, "每天 09:00"},
		{`{"unit":"weekly","interval":1,"hour":9,"minute":30,"weekdays":[1,5]}`, "每周 周一,周五 09:30"},
		{`{"unit":"monthly","interval":29,"hour":9,"minute":0,"month_days":[1,15,16],"anchor_at":1}`, "每 29 个月的 1,15,16 日 09:00"},
	}
	for _, c := range cases {
		r := mustRule(t, c.json)
		if got := r.HumanSummary(); got != c.want {
			t.Fatalf("HumanSummary(%s) = %q,期望 %q", c.json, got, c.want)
		}
	}
}

func TestScheduleRuleRoundTrip(t *testing.T) {
	// View 透出/回读往返:JSON 序列化稳定(存 text 列的载荷形态)。
	r := mustRule(t, `{"unit":"weekly","interval":1,"hour":9,"minute":30,"weekdays":[1,5]}`)
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	r2 := mustRule(t, string(b))
	if r2.Unit != r.Unit || r2.Interval != r.Interval || len(r2.Weekdays) != 2 {
		t.Fatalf("往返漂移: %s", b)
	}
	if !strings.Contains(r2.HumanSummary(), "周五") {
		t.Fatalf("往返后摘要异常: %q", r2.HumanSummary())
	}
}
