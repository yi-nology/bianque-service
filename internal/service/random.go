// random.go — 服务层随机串生成器单源（批次二十七归拢；ekit v0.34.0 起实现单源
// uidgen.RandomString/RandomHex——crypto/rand + 拒绝采样均匀，本文件只持字符集）。
package service

import ekituidgen "git.enjoye.top/enjoydream/ekit/pkg/uidgen"

// randHex n 位小写十六进制串（审批 ID 等）。
func randHex(n int) string {
	return ekituidgen.RandomString("0123456789abcdef", n)
}

// randToken 32 字节高熵十六进制串（审批一次性执行凭据明文）。
func randToken() string {
	return ekituidgen.RandomHex(32)
}

// randChars n 位小写字母数字串（automation/chain 模板 ID；无易混字符 i/l/o/0/1）。
func randChars(n int) string {
	return ekituidgen.RandomString("abcdefghjkmnpqrstuvwxyz23456789", n) // 31 字符
}
