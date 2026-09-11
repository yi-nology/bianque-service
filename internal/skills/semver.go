// 技能/依赖版本区间求解（完整版规划 Phase A）：区间语法与 Masterminds/semver 一致
// （">=1.0.0 <2.0.0" 空格=AND，逗号亦同），实现在 skills 包——agents 包不依赖本包
// （构建耦合铁律），区间校验由 service 层持库调用（与弃用窗口检查同分层）。
package skills

import (
	"fmt"
	"strings"

	"github.com/Masterminds/semver/v3"
)

// VersionInRange 版本是否满足区间表达式。expr 空=任意（恒真）。
// 区间或版本本身非法时返回错误（调用方按「失败」语义处理），错误信息带期望/实际。
func VersionInRange(version, expr string) (bool, error) {
	if strings.TrimSpace(expr) == "" {
		return true, nil
	}
	c, err := semver.NewConstraint(expr)
	if err != nil {
		return false, fmt.Errorf("版本区间非法 %q: %w", expr, err)
	}
	v, err := semver.NewVersion(version)
	if err != nil {
		return false, fmt.Errorf("版本 %q 非法（SemVer）: %w", version, err)
	}
	return c.Check(v), nil
}
