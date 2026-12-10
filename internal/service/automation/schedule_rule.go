// ScheduleRule 权威调度规则(批608,对标 ZCode Automations 的 scheduleRule):五段 cron
// 表达不了的形态(每 61 分钟/每 29 个月/每 2 天)由本类型承载;cronExpr 退化为「兼容展示」
// ——展示优先 scheduleRule,调度只认 scheduleRule,旧记录缺 scheduleRule 才回退解析 cron。
//
// 锚点语义(ZCode automation-edit-status「分钟间隔的锚点语义」同款):「每 N 分钟/小时」
// 从锚点时刻(anchor_at=创建或最近一次修改排期的时刻)起算,不按墙钟 cron 刻度提前触发;
// interval>1 的日/周/月/年单位同样锚点步进(k≥1:锚点所在周期的下一周期起)。interval==1
// 的日/周/月/年走本地日历墙钟(与既有 cron 语义同域)。
//
// 校验纪律(ZCode create-limit 同款):非法规则**整体拒绝**——不静默取整、不填默认值、
// 不返回 null,否则会持久化一个永远没有 next_run_at 的活动任务。
package automation

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"
)

// 调度单位词表。
const (
	UnitMinute  = "minute"
	UnitHourly  = "hourly"
	UnitDaily   = "daily"
	UnitWeekly  = "weekly"
	UnitMonthly = "monthly"
	UnitYearly  = "yearly"
)

// scheduleSearchBound NextAfter 候选搜索步数上限:月度 interval≤1200 ⇒ 4096 个月 ≈ 341 年,
// 覆盖全部合法规则;无解(如「每 200 个月的 2 月 30 日」)在限内报错而非零值静默。
const scheduleSearchBound = 4096

// ScheduleRule 权威调度事实(JSON 落 model.Automation.ScheduleRule text 列)。
type ScheduleRule struct {
	Unit        string `json:"unit"`                   // minute|hourly|daily|weekly|monthly|yearly
	Interval    int    `json:"interval"`               // 步进;monthly ≤1200,其余 ≤200
	Hour        int    `json:"hour"`                   // 0..23(日/周/月/年单位)
	Minute      int    `json:"minute"`                 // 0..59(日/周/月/年单位)
	AnchorAt    int64  `json:"anchor_at,omitempty"`    // Unix 秒;minute/hourly 必填,interval>1 各单位必填
	Weekdays    []int  `json:"weekdays,omitempty"`     // 0=周日..6=周六(weekly)
	MonthDays   []int  `json:"month_days,omitempty"`   // 1..31(monthly/yearly)
	Months      []int  `json:"months,omitempty"`       // 1..12(yearly)
	MonthlyMode string `json:"monthly_mode,omitempty"` // 空|date(v1 只支持 date)
}

// ParseScheduleRule 解析+校验(JSON 字符串→规则);任何非法整体拒绝。
func ParseScheduleRule(s string) (*ScheduleRule, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, ekiterrors.NewBadRequestError("schedule_rule 不能为空")
	}
	var r ScheduleRule
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		return nil, ekiterrors.NewBadRequestError("schedule_rule JSON 非法: " + err.Error())
	}
	if err := r.Validate(); err != nil {
		return nil, err
	}
	return &r, nil
}

func (r *ScheduleRule) bad(format string, args ...any) error {
	return ekiterrors.NewBadRequestError("schedule_rule 非法: " + fmt.Sprintf(format, args...))
}

// Validate 单位/步进/时间域/字段适用面整体校验;月日跨月合法性(如 31 日)不在此拦——
// 由 NextAfter 的无解报错兜住(存在任一可解月份即合法)。
func (r *ScheduleRule) Validate() error {
	intervalMax := 200
	if r.Unit == UnitMonthly {
		intervalMax = 1200 // ZCode 边界:月度规则最多间隔 1200 个月
	}
	if r.Interval < 1 || r.Interval > intervalMax {
		return r.bad("interval 须为 1..%d(收到 %d)", intervalMax, r.Interval)
	}
	if r.Hour < 0 || r.Hour > 23 {
		return r.bad("hour 须为 0..23(收到 %d)", r.Hour)
	}
	if r.Minute < 0 || r.Minute > 59 {
		return r.bad("minute 须为 0..59(收到 %d)", r.Minute)
	}
	if r.MonthlyMode != "" && r.MonthlyMode != "date" {
		return r.bad("monthly_mode 仅支持 date(v1,收到 %q)", r.MonthlyMode)
	}
	switch r.Unit {
	case UnitMinute, UnitHourly:
		// 锚点步进单位:时刻字段无意义,带了即拒(静默忽略会把「配了但没生效」变成常态)。
		if r.Hour != 0 || r.Minute != 0 {
			return r.bad("%s 单位按锚点步进,不适用 hour/minute", r.Unit)
		}
		if len(r.Weekdays)+len(r.MonthDays)+len(r.Months) > 0 {
			return r.bad("%s 单位不适用 weekdays/month_days/months", r.Unit)
		}
		if r.AnchorAt <= 0 {
			return r.bad("%s 单位必填 anchor_at(锚点起算)", r.Unit)
		}
	case UnitDaily:
		if len(r.Weekdays)+len(r.MonthDays)+len(r.Months) > 0 || r.MonthlyMode != "" {
			return r.bad("daily 单位不适用 weekdays/month_days/months/monthly_mode")
		}
	case UnitWeekly:
		if len(r.Weekdays) == 0 {
			return r.bad("weekly 单位必填 weekdays(0=周日..6=周六)")
		}
		for _, d := range r.Weekdays {
			if d < 0 || d > 6 {
				return r.bad("weekdays 须为 0..6(收到 %d)", d)
			}
		}
		if len(r.MonthDays)+len(r.Months) > 0 || r.MonthlyMode != "" {
			return r.bad("weekly 单位不适用 month_days/months/monthly_mode")
		}
	case UnitMonthly:
		if len(r.MonthDays) == 0 {
			return r.bad("monthly 单位必填 month_days(1..31)")
		}
		for _, d := range r.MonthDays {
			if d < 1 || d > 31 {
				return r.bad("month_days 须为 1..31(收到 %d)", d)
			}
		}
		if len(r.Months) > 0 {
			return r.bad("monthly 单位不适用 months(month_days 已必填;限定月份用 yearly)")
		}
	case UnitYearly:
		if len(r.Months) == 0 {
			return r.bad("yearly 单位必填 months(1..12)")
		}
		for _, m := range r.Months {
			if m < 1 || m > 12 {
				return r.bad("months 须为 1..12(收到 %d)", m)
			}
		}
		if len(r.MonthDays) == 0 {
			return r.bad("yearly 单位必填 month_days(1..31)")
		}
		for _, d := range r.MonthDays {
			if d < 1 || d > 31 {
				return r.bad("month_days 须为 1..31(收到 %d)", d)
			}
		}
		if len(r.Weekdays) > 0 || r.MonthlyMode != "" {
			return r.bad("yearly 单位不适用 weekdays/monthly_mode")
		}
	default:
		return r.bad("unit 须为 minute|hourly|daily|weekly|monthly|yearly(收到 %q)", r.Unit)
	}
	// interval>1 一律锚点步进(日/周/月/年同款);interval==1 的日历单位忽略锚点。
	if r.Interval > 1 && r.AnchorAt <= 0 {
		return r.bad("interval>1 必填 anchor_at(锚点步进起算)")
	}
	return nil
}

// candidateOn 指定日期上的触发时刻;月日不存在(2 月 30 等)返回 ok=false(time.Date 会
// 把越界日期规范化到下月,不能靠它——必须显式判 Day() 一致)。
func (r *ScheduleRule) candidateOn(year int, month int, day int) (time.Time, bool) {
	c := time.Date(year, time.Month(month), day, r.Hour, r.Minute, 0, 0, time.Local)
	if c.Day() != day || int(c.Month()) != month {
		return time.Time{}, false
	}
	return c, true
}

// NextAfter 权威下次触发时刻:严格大于 from 的下一个候选。锚点步进单位取
// anchor+k×步进(k≥1);interval==1 的日历单位扫墙钟。无解报错(调用方拒绝持久化)。
func (r *ScheduleRule) NextAfter(from time.Time) (time.Time, error) {
	switch r.Unit {
	case UnitMinute:
		return r.nextAnchoredDuration(from, time.Duration(r.Interval)*time.Minute)
	case UnitHourly:
		return r.nextAnchoredDuration(from, time.Duration(r.Interval)*time.Hour)
	}
	anchor := time.Unix(r.AnchorAt, 0).In(time.Local)
	switch r.Unit {
	case UnitDaily:
		if r.Interval > 1 {
			for k := 1; k <= scheduleSearchBound; k++ {
				d := anchor.AddDate(0, 0, k*r.Interval)
				if c, ok := r.candidateOn(d.Year(), int(d.Month()), d.Day()); ok && c.After(from) {
					return c, nil
				}
			}
			break
		}
		for k := 0; k <= scheduleSearchBound; k++ {
			d := from.In(time.Local).AddDate(0, 0, k)
			if c, ok := r.candidateOn(d.Year(), int(d.Month()), d.Day()); ok && c.After(from) {
				return c, nil
			}
		}
	case UnitWeekly:
		if r.Interval > 1 {
			for k := 1; k <= scheduleSearchBound; k++ {
				w := anchor.AddDate(0, 0, 7*k*r.Interval)
				if c, ok := r.nextInWeek(w, from); ok {
					return c, nil
				}
			}
			break
		}
		for k := 0; k <= scheduleSearchBound*7; k++ {
			d := from.In(time.Local).AddDate(0, 0, k)
			for _, wd := range r.Weekdays {
				if int(d.Weekday()) != wd {
					continue
				}
				if c, ok := r.candidateOn(d.Year(), int(d.Month()), d.Day()); ok && c.After(from) {
					return c, nil
				}
			}
		}
	case UnitMonthly:
		for k := 1; k <= scheduleSearchBound; k++ {
			var m time.Time
			if r.Interval > 1 {
				m = anchor.AddDate(0, k*r.Interval, 0)
			} else {
				m = from.In(time.Local).AddDate(0, k-1, 0)
			}
			for _, d := range r.sortedMonthDays() {
				if c, ok := r.candidateOn(m.Year(), int(m.Month()), d); ok && c.After(from) {
					return c, nil
				}
			}
		}
	case UnitYearly:
		for k := 1; k <= scheduleSearchBound; k++ {
			var y int
			if r.Interval > 1 {
				y = anchor.Year() + k*r.Interval
			} else {
				y = from.In(time.Local).Year() + k - 1
			}
			for _, mo := range r.sortedMonths() {
				for _, d := range r.sortedMonthDays() {
					if c, ok := r.candidateOn(y, mo, d); ok && c.After(from) {
						return c, nil
					}
				}
			}
		}
	}
	return time.Time{}, ekiterrors.Newf("schedule_rule 在 %d 步内无未来触发点(如仅 2 月 30 日类恒不存在时刻),拒绝持久化", scheduleSearchBound)
}

// nextAnchoredDuration 锚点等差步进(minute/hourly):k=floor((from-anchor)/step)+1(下取整
// +1 保证严格大于 from;k≥1:锚点本身不算首拍)。
func (r *ScheduleRule) nextAnchoredDuration(from time.Time, step time.Duration) (time.Time, error) {
	anchor := time.Unix(r.AnchorAt, 0)
	k := int64(from.Sub(anchor)/step) + 1
	if k < 1 {
		k = 1
	}
	return anchor.Add(time.Duration(k) * step), nil
}

// nextInWeek 周起点 w 所在周内的下一候选(锚点步进 weekly 用;周内按 weekdays 升序)。
func (r *ScheduleRule) nextInWeek(w, from time.Time) (time.Time, bool) {
	for _, wd := range r.sortedWeekdays() {
		offset := (wd - int(w.Weekday()) + 7) % 7
		d := w.AddDate(0, 0, offset)
		if c, ok := r.candidateOn(d.Year(), int(d.Month()), d.Day()); ok && c.After(from) {
			return c, true
		}
	}
	return time.Time{}, false
}

func (r *ScheduleRule) sortedWeekdays() []int  { return sortedCopy(r.Weekdays) }
func (r *ScheduleRule) sortedMonthDays() []int { return sortedCopy(r.MonthDays) }
func (r *ScheduleRule) sortedMonths() []int    { return sortedCopy(r.Months) }

func sortedCopy(in []int) []int {
	out := append([]int(nil), in...)
	sort.Ints(out)
	return out
}

// CompatCron 兼容展示 cron——只是展示/旧读面兜底,**调度不认它**(scheduleRule 权威)。
// 形态规则(ZCode 同款):monthly 无论 interval 都产「月=*」候选 cron(五字段月域装不下
// 任意 N,*/N 会非法;不编码 interval);daily/weekly/yearly 仅 interval==1 可忠实表达;
// minute/hourly 锚点相位任意,表达必失真——一律空串(展示侧优先 HumanSummary)。
func (r *ScheduleRule) CompatCron() string {
	join := func(nums []int) string {
		parts := make([]string, len(nums))
		for i, n := range nums {
			parts[i] = strconv.Itoa(n)
		}
		return strings.Join(parts, ",")
	}
	hm := fmt.Sprintf("%d %d", r.Minute, r.Hour)
	switch r.Unit {
	case UnitDaily:
		if r.Interval != 1 {
			return ""
		}
		return hm + " * * *"
	case UnitWeekly:
		if r.Interval != 1 {
			return ""
		}
		return hm + " * * " + join(r.sortedWeekdays())
	case UnitMonthly:
		return hm + " " + join(r.sortedMonthDays()) + " * *" // interval 不编码(月=*)
	case UnitYearly:
		if r.Interval != 1 {
			return ""
		}
		return hm + " " + join(r.sortedMonthDays()) + " " + join(r.sortedMonths()) + " *"
	default:
		return "" // minute/hourly:锚点相位任意,五段 cron 表达必失真
	}
}

var weekdayNames = []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

// HumanSummary 中文调度摘要(列表卡/编辑页明示;scheduleRule 非空时的首选展示)。
func (r *ScheduleRule) HumanSummary() string {
	hm := fmt.Sprintf("%02d:%02d", r.Hour, r.Minute)
	every := func(one, noun string) string {
		if r.Interval == 1 {
			return one
		}
		return fmt.Sprintf("每 %d %s", r.Interval, noun)
	}
	name := func(nums []int, names []string) string {
		parts := make([]string, len(nums))
		for i, n := range nums {
			if names != nil {
				parts[i] = names[n]
			} else {
				parts[i] = strconv.Itoa(n)
			}
		}
		return strings.Join(parts, ",")
	}
	switch r.Unit {
	case UnitMinute:
		return fmt.Sprintf("每 %d 分钟", r.Interval)
	case UnitHourly:
		return fmt.Sprintf("每 %d 小时", r.Interval)
	case UnitDaily:
		return every("每天", "天") + " " + hm
	case UnitWeekly:
		return every("每周", "周") + " " + name(r.sortedWeekdays(), weekdayNames) + " " + hm
	case UnitMonthly:
		return every("每月", "个月") + "的 " + name(r.sortedMonthDays(), nil) + " 日 " + hm
	case UnitYearly:
		return every("每年", "年") + " " + name(r.sortedMonths(), nil) + " 月 " + name(r.sortedMonthDays(), nil) + " 日 " + hm
	default:
		return ""
	}
}
