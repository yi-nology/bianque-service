// shell 词法族（自 terminalx.go 拆出）：引用/切分（shlex 语义，POSIX 单双引号与反斜杠
// 转义），供命令白名单校验前的 argv 还原。
package terminalx

import (
	"errors"
	"regexp"
	"strings"
)

var shlexUnsafe = regexp.MustCompile(`[^\w@%+=:,./-]`)

// shellQuote shlex.quote 等价：空串 → ”；无特殊字符原样；否则单引号包裹，
// 内嵌单引号按 '"'"' 拼接。
func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if !shlexUnsafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// ---- shlex.split 移植（system_manager network params 分词）----

// isShlexSpace shlex.whitespace = ' \t\r\n'。
func isShlexSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\r' || r == '\n'
}

// shlexSplit CPython shlex.split(s)（posix=True、whitespace_split=True、
// commenters=”）的逐行移植：read_token 状态机（' '/'a'/引号/转义）+
// 迭代终止（未引用的空 token → None）。期望值由 CPython 实测取证
// 。
func shlexSplit(s string) ([]string, error) {
	runes := []rune(s)
	var tokens []string
	pos := 0
	for {
		tok, quoted, err := readShlexToken(runes, &pos)
		if err != nil {
			return nil, err
		}
		if tok == "" && !quoted { // Python: result == '' and not quoted → None（迭代结束）
			return tokens, nil
		}
		tokens = append(tokens, tok)
	}
}

// readShlexToken CPython shlex.shlex.read_token 的 posix+whitespace_split
// 分支移植，产出单个 token。quoted 报告本 token 是否经过引号状态
// （空串但 quoted 仍是合法 token，如 'a "" b' 的中间 ”）。
// 错误与 CPython 同文："No closing quotation" / "No escaped character"。
func readShlexToken(runes []rune, pos *int) (string, bool, error) {
	quoted := false
	escapedstate := ' '
	state := ' '
	var token strings.Builder
	for {
		var next rune
		eof := *pos >= len(runes)
		if !eof {
			next = runes[*pos]
			*pos++
		}
		switch state {
		case '\\': // 转义状态：引号内仅引号/反斜杠可转义，其余保留反斜杠
			if eof {
				return "", false, errors.New("No escaped character") //nolint:staticcheck // 逐字对拍 CPython shlex 原文，大小写即契约
			}
			if (escapedstate == '\'' || escapedstate == '"') && next != '\\' && next != escapedstate {
				token.WriteRune('\\')
			}
			token.WriteRune(next)
			state = escapedstate
		case ' ': // 空白状态
			if eof {
				return "", false, nil // Python state=None → 下轮 None 终止
			}
			switch {
			case isShlexSpace(next):
				if token.Len() > 0 || quoted {
					return token.String(), quoted, nil
				}
			case next == '\\':
				escapedstate = 'a'
				state = '\\'
			case next == '\'' || next == '"':
				state = next
			default: // wordchars 与 whitespace_split 分支效果一致：一切非空白入词
				token.WriteRune(next)
				state = 'a'
			}
		case '\'', '"': // 引号状态（posix：引号本身不进 token）
			quoted = true
			if eof {
				return "", false, errors.New("No closing quotation") //nolint:staticcheck // 同上
			}
			switch {
			case next == state:
				state = 'a'
			case state == '"' && next == '\\': // escapedquotes='"'：仅双引号内转义
				escapedstate = state
				state = '\\'
			default:
				token.WriteRune(next)
			}
		case 'a': // 词状态
			if eof {
				return token.String(), quoted, nil
			}
			switch {
			case isShlexSpace(next):
				state = ' '
				if token.Len() > 0 || quoted {
					return token.String(), quoted, nil
				}
			case next == '\'' || next == '"':
				state = next
			case next == '\\':
				escapedstate = 'a'
				state = '\\'
			default:
				token.WriteRune(next)
			}
		default: // state == 0（None）：上次已终止，防御分支
			return "", false, nil
		}
	}
}

// ---- handler 公用 ----

// optString 可选 string 参数：(值, 是否显式传入且非 null)。JSON null 视同未传
// 。非 string 类型 Python 侧由 FastMCP 入参校验拒绝，
// 本侧回退零值（记录在案的边界差异）。
