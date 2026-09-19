// Package parsers 承载 security-assistant 的命令输出解析器（_parsers.py 的
// Go 逐行移植，批次一）：全部为纯函数（string 进、结构化出），无 IO 无副作用。
//
// 移植真相源：security-assistant/_parsers.py:18-341（journal/loglines/ss/ip/
// df/lsblk/mount/systemctl×3/uname/kv/free/uptime/ps）。固定键的输出用有序
// struct（JSON 键序 = Python dict 构造序，供 Task 21 直接经 result.Marshal
// 序列化）；动态键的输出（lsblk / systemctl status / kv_pairs / ps）用本包
// KV 有序映射（键序 = 行内出现序，重复键原位覆盖，对齐 Python dict 语义）。
//
// 既知正则语义差异（按 Task 13 先例保持正则原文、不归一化）：Python3 re 的
// \w/\d/\s 默认 Unicode 类而 RE2 的 Perl 类仅 ASCII——解析器输入为本机命令
// 输出（ASCII 为主），且本包是解析层非安全门，差异不钉；_LSBLK_KV_RE 的 \w
// ASCII 限意味着 `MAJ:MIN="8:0"` 的键取到 `MIN`（\w 不含冒号），与 Python
// 实跑一致。Python `$` 可匹配尾随换行前：本包输入为按行切分（splitLines）
// 后的行、无尾随 \n，不可达。splitlines 的 \v/\f/\u2028 等罕见切行边界不钉
// （与 securityx.splitLines 同款 \n 语义）。
package parsers

import (
	"strconv"
	"strings"
	"unicode"
)

// ---- 共享工具 ----

// RawEntry 解析失败行回退形态 {"raw": ...}（_parse_mount 与 _parse_log_lines
// 共用）。
type RawEntry struct {
	Raw string `json:"raw"`
}

// splitLines str.splitlines 子集（\n 切分；空串 → 0 行；尾随 \n 不产生空末行
// ——与 securityx.splitLines 同款语义）。
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	if strings.HasSuffix(s, "\n") {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// pySplitN str.split(None, maxsplit) 等价：按 Unicode 空白切分、最多 maxsplit
// 刀（至多 maxsplit+1 段）；尾段保留内部/尾部空白、仅去左侧空白；maxsplit<0
// 视为不限（Python 负数语义）。既知差异：Python split(None) 另把 \x1c-\x1f
// 视为空白而 Go unicode.IsSpace 不含（命令输出不可达，不钉）。
func pySplitN(s string, maxsplit int) []string {
	out := []string{}
	rest := s
	for {
		rest = strings.TrimLeftFunc(rest, unicode.IsSpace)
		if rest == "" {
			return out
		}
		if len(out) == maxsplit {
			return append(out, rest)
		}
		i := strings.IndexFunc(rest, unicode.IsSpace)
		if i < 0 {
			return append(out, rest)
		}
		out = append(out, rest[:i])
		rest = rest[i:]
	}
}

// groupInt 正则 \d+ 捕获组转 int：语法错误不可达（\d+ 保证纯数字）；溢出为
// strconv.ErrRange 时 Atoi 已返回饱和值（Python int 无界，量级差异对
// recv_q/send_q/users 的真实量级不可达，不钉；饱和方向同 validate.go pyInt
// 先例）。
func groupInt(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
