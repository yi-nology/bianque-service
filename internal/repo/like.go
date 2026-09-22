// like.go LIKE 前缀过滤的通配符转义（2026-09-22 安全批）：用户可控前缀含 %/_ 时可
// 构造任意匹配模式（枚举/全表扫描放大），转义后按字面量匹配。
package repo

import "strings"

// escapeLike 转义 LIKE 通配符（%/_/\），SQL 端须配 ESCAPE '\\' 声明。
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
