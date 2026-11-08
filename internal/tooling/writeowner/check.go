package writeowner

// 事实与声明的比对：分开写，是因为「能不能看见写点」与「看见之后准不准写」是两条
// 独立的判据面——混在一个函数里，改判准口径时容易顺手改坏扫描口径（本仓「变异要
// 打在判据真正读取的量上」的反面：两个判据挤在一起，变异就分不清打中了哪个）。

import (
	"fmt"
	"sort"
	"strings"
)

// 判据码（报告与用例共用，避免两处各写一遍字符串）。
const (
	// RuleUnlisted 写了已登记的列，但包不在 writers 里。
	RuleUnlisted = "write-owner-unlisted"
	// RuleUnobserved 登记的列一次可识别的写都没有（死声明或盲区）。
	RuleUnobserved = "write-owner-unobserved"
)

// Violation 一处违规（带判据码）。
type Violation struct {
	Rule   string
	Column string
	Detail string
}

// Check 比对事实与声明。
func Check(scan *Scan, reg *Registry) []Violation {
	var out []Violation
	byColumn := make(map[string]Owner, len(reg.Owners))
	for _, o := range reg.Owners {
		byColumn[o.Column] = o
	}
	observed := map[string]bool{}
	for _, w := range scan.Writes {
		key := w.Table + "." + w.Column
		owner, ok := byColumn[key]
		if !ok {
			continue
		}
		observed[key] = true
		if allowedWriter(owner.Writers, w.Pkg) {
			continue
		}
		out = append(out, Violation{
			Rule:   RuleUnlisted,
			Column: key,
			Detail: fmt.Sprintf("%s 只准 %s 写，实际写者 %s（%s:%d %s）",
				key, strings.Join(owner.Writers, "/"), w.Pkg, w.File, w.Line, w.Form),
		})
	}
	// 登记了但一次都没观察到：死声明或盲区，两者都必须显形。
	for _, o := range reg.Owners {
		if observed[o.Column] {
			continue
		}
		out = append(out, Violation{
			Rule:   RuleUnobserved,
			Column: o.Column,
			Detail: fmt.Sprintf("%s 登记了但扫描一轮下来没有任何可识别的写——列名写错了？还是写点全落在 AST 看不见的形态里（裸 SQL / Updates 结构体 / Save）？", o.Column),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Rule != out[j].Rule {
			return out[i].Rule < out[j].Rule
		}
		return out[i].Column < out[j].Column
	})
	return out
}

// allowedWriter 包是否在允许集内（目录前缀语义：internal/repo 覆盖 internal/repo/xxx）。
func allowedWriter(writers []string, pkg string) bool {
	for _, w := range writers {
		if pkg == w || strings.HasPrefix(pkg, w+"/") {
			return true
		}
	}
	return false
}
