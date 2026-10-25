// Package kbgroup 知识组键提取与规范化（单源）。案例归档标题行 =「# 案例 <caseID>：<用户输入>」，
// 同输入多案例共享一个知识组（215 实测 4441 份归档仅 259 组、>94% 索引行是重复内容副本，
// 见 docs/RAG_ASSESSMENT_20261008.md）——飞轮饱和去重（写入侧）与 bq-kbclean --dedupe
// （存量压缩）共用同一键语义：两处判定漂移会让写入侧放行/清理侧漏删，键逻辑不得各持副本。
package kbgroup

import (
	"bufio"
	"os"
	"strings"
	"unicode"
)

// KeyFromTitle 归一化用户输入为组键：去全部空白 + 小写（「OOM 排查」≡「oom排查」；
// 中文输入主体无空格语义，空格差异多为录入噪声）。
func KeyFromTitle(title string) string {
	var b strings.Builder
	for _, r := range title {
		if unicode.IsSpace(r) {
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// TeamSlugOf 团队档路径判定（批次二百三十九）：teams/<slug>/… 前缀 → slug，其余
// （knowledge 根手册与 cases/ 全局归档）返回空。检索包装层（按会话团队过滤）、
// 飞轮归档落点与控制台文档清单共用——团队路径语义单源，漂移会让语料跨队泄漏。
func TeamSlugOf(rel string) string {
	rest, ok := strings.CutPrefix(rel, "teams/")
	if !ok {
		return ""
	}
	slug, _, ok := strings.Cut(rest, "/")
	if !ok || slug == "" {
		return ""
	}
	return slug
}

// KeyFromDoc 从案例文件标题行提取组键（首个非空行须为「# 」标题行；首个全角「：」
// 之后为用户输入段，无全角冒号退化尝试半角——旧格式文件整行成组）。非案例格式/
// 不可读返回 ""（调用方按无组处理，不参与饱和判定）。
func KeyFromDoc(path string) string {
	t := InputFromDoc(path)
	if t == "" {
		return ""
	}
	return KeyFromTitle(t)
}

// InputFromDoc 从案例文件标题行提取**用户输入段**（人读形态，未归一化）：
// 「# 案例 <caseID>：<用户输入>」⇒ 取冒号后的输入段。非案例格式/不可读返回 ""。
//
// 为什么与 KeyFromDoc 同处且共用解析规则：组键是输入段的**归一化**形态
// （去空白+小写），两者必须同源——若各持一份冒号解析规则，标题行格式一变
// （全角冒号 ↔ 半角）就会出现「键算得出、输入取不出」的分叉。
// 治理台展示的是**输入**（用户当时说了什么），不是归一化后的键。
func InputFromDoc(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "# ") {
			return ""
		}
		return InputFromTitleLine(line)
	}
	return ""
}

// InputFromTitleLine 从**标题行文本**提取用户输入段（纯函数，无 IO）。
//
// 为什么与 InputFromDoc 分开：调用方往往已经读过文件（如扫描语料时），
// 再让它按路径重开一次就是重复 IO（5994 案例 × 3 次打开 = 2.7s 实测）。
// ⇒ IO 面（InputFromDoc）与解析面（InputFromTitleLine）分开，解析规则**只有一份**
// （InputFromDoc 内部也调它——同源不分叉）。
//
// 入参须是「# 」开头的标题行；非标题行返回 ""（调用方按无输入处理）。
func InputFromTitleLine(titleLine string) string {
	line := strings.TrimSpace(titleLine)
	if !strings.HasPrefix(line, "# ") {
		return ""
	}
	t := strings.TrimPrefix(line, "# ")
	for _, sep := range []string{"：", ": "} {
		if i := strings.Index(t, sep); i >= 0 {
			t = t[i+len(sep):]
			break
		}
	}
	return strings.TrimSpace(t)
}
