// random.go — 服务层随机串生成器单源（批次二十七归拢：原 randHex/randToken 散在
// approval_svc.go、randChars 散在 session_svc.go，实现逐字节不变）。
package service

import (
	"crypto/rand"
	"encoding/hex"
)

// randHex n 位小写十六进制串（审批 ID 等；取模 alphabet，非密码学均匀——仅作标识符）。
func randHex(n int) string {
	const alphabet = "0123456789abcdef"
	b := make([]byte, n)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

// randToken 32 字节高熵十六进制串（审批一次性执行凭据明文）。
func randToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// randChars n 位小写字母数字串（automation/chain 模板 ID；无易混字符 i/l/o/0/1）。
func randChars(n int) string {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789" // 31 字符（非 2 的幂）：拒绝采样消模偏差
	b := make([]byte, 0, n+8)
	buf := make([]byte, n+8)
	for len(b) < n {
		if _, err := rand.Read(buf); err != nil {
			continue // crypto/rand 读取失败极罕见；重试
		}
		for _, c := range buf {
			if int(c) < 248 { // 248 = 8*31：丢弃会造成偏差的高位取值
				b = append(b, alphabet[int(c)%31])
				if len(b) == n {
					break
				}
			}
		}
	}
	return string(b)
}
