// SQL 只读语句的写形态扫描（mysql/psql 共用）：首词白名单只钉住语句开头，
// 写操作仍可藏在语句体里——INTO OUTFILE 落盘、PG EXPLAIN ANALYZE 真执行 DML、
// 数据修改 CTE、FOR UPDATE 锁读、psql SELECT INTO 建表。本文件做引号/注释/
// 括号深度感知的词法扫描，把这些形态在受审期拦下（2026-10-02 安全批）。
package askops

import (
	"fmt"
	"strings"
)

// sqlTok SQL 词元：word（大写化）、depth（括号深度）、parenNext（词元后紧跟
// '('——函数调用形态判别，INSERT()/REPLACE() 豁免的关键依据）。
type sqlTok struct {
	word      string
	depth     int
	parenNext bool
}

// sqlTokens 词法切分：
//   - '...'/"..." 字符串字面量整段跳过（” 双写转义与 \' 反斜杠转义覆盖）；
//   - `...` 反引号标识符整段跳过（关键字列名不参与动词判定）；
//   - `--` 行注释与 /* */ 块注释跳过（注释里的写关键词不构成语句）；
//   - 空白与 ,;. 运算符均为词边界；( ) 记深度；紧贴 '(' 的词元标 parenNext。
func sqlTokens(sql string) []sqlTok {
	runes := []rune(sql)
	var toks []sqlTok
	var b strings.Builder
	depth := 0
	flush := func() {
		if b.Len() > 0 {
			toks = append(toks, sqlTok{word: strings.ToUpper(b.String()), depth: depth})
			b.Reset()
		}
	}
	isBoundary := func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', ',', ';', '.', '=', '<', '>', '!', '+', '-', '*', '/', '%', '|', '&', '~', '^':
			return true
		}
		return false
	}
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case r == '\'' || r == '"':
			i++
			for i < len(runes) {
				if runes[i] == '\\' && i+1 < len(runes) {
					i += 2
					continue
				}
				if runes[i] == r {
					if i+1 < len(runes) && runes[i+1] == r {
						i += 2
						continue
					}
					break
				}
				i++
			}
		case r == '`':
			i++
			for i < len(runes) && runes[i] != '`' {
				i++
			}
		case r == '-' && i+1 < len(runes) && runes[i+1] == '-':
			for i < len(runes) && runes[i] != '\n' {
				i++
			}
		case r == '/' && i+1 < len(runes) && runes[i+1] == '*':
			i += 2
			for i+1 < len(runes) && (runes[i] != '*' || runes[i+1] != '/') {
				i++
			}
			i++
		case r == '(':
			if b.Len() > 0 {
				flush()
				toks[len(toks)-1].parenNext = true // 函数调用紧贴形态
			}
			depth++
		case r == ')':
			flush()
			if depth > 0 {
				depth--
			}
		default:
			if isBoundary(r) {
				flush()
			} else {
				b.WriteRune(r)
			}
		}
	}
	flush()
	return toks
}

// sqlWriteVerbs 写动词（任意深度裸出现 = 数据修改主句/数据修改 CTE 子句/
// EXPLAIN 执行体；函数调用形 INSERT()/REPLACE() 经 parenNext 豁免）。
var sqlWriteVerbs = map[string]bool{
	"INSERT": true, "UPDATE": true, "DELETE": true, "REPLACE": true, "MERGE": true,
}

// sqlWriteScan 写形态总扫描（mysql/psql 共用，首词白名单之后调用）：
//   - INTO OUTFILE/DUMPFILE：MySQL 服务端落盘；INTO TABLE：PG SELECT INTO 建表
//     （任意深度；INTO @var 会话变量不拦）；
//   - FOR UPDATE / FOR SHARE / LOCK IN SHARE MODE：行锁读（任意深度）；
//   - 任意深度裸写动词：EXPLAIN ANALYZE 真执行 DML、WITH 数据修改 CTE（写
//     动词落在括号内 depth>=1，不能只扫 depth==0）等形态（纯只读语句体内这些
//     裸动词不可能合法出现；函数调用形经 parenNext 豁免）。
//
// 返回 "" 放行，非空为拒绝原因。
func sqlWriteScan(sql string) string {
	toks := sqlTokens(sql)
	for i := 0; i+1 < len(toks); i++ {
		if toks[i].word != "INTO" {
			continue
		}
		next := toks[i+1].word
		switch {
		case next == "OUTFILE" || next == "DUMPFILE":
			return fmt.Sprintf("INTO %s writes a server-side file (rejected)", next)
		case strings.HasPrefix(next, "@"):
			// mysql SELECT ... INTO @var 会话变量（只读语义）放行
		default:
			// PG SELECT INTO（[TABLE] new_table）：裸标识符即建表；TABLE/
			// TEMPORARY 关键字形态一并落此
			return fmt.Sprintf("SELECT INTO %s creates a table (rejected)", next)
		}
	}
	for i := 0; i+1 < len(toks); i++ {
		if toks[i].word == "FOR" && (toks[i+1].word == "UPDATE" || toks[i+1].word == "SHARE") {
			return fmt.Sprintf("FOR %s takes row locks (rejected)", toks[i+1].word)
		}
		if toks[i].word == "LOCK" && i+3 < len(toks) &&
			toks[i+1].word == "IN" && toks[i+2].word == "SHARE" && toks[i+3].word == "MODE" {
			return "LOCK IN SHARE MODE takes row locks (rejected)"
		}
	}
	for _, t := range toks {
		if sqlWriteVerbs[t.word] && !t.parenNext {
			return fmt.Sprintf("write verb %s rejected (data-modifying statement, CTE main clause, or EXPLAIN ANALYZE execution)", t.word)
		}
	}
	return ""
}
