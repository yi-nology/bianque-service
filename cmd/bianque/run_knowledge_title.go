// titleRecallKB 标题召回兜底（2026-12-13 召回评测驱动）：
//
// 背景：rag.Local 的 chunk Content 只含正文字段，标题行仅进
// Metadata["heading"]，不参与 TF-IDF 打分（rag v0.13.x local.go
// indexMarkdownFile）。用知识库自身 H1 当查询做探针，302 篇采样里
// 源文档命中仅 20.9%、标题块命中 1.3%——标题/正文词面不一致时，
// 「标题里写得很清楚」的文档恰恰检索不到。本包装在最终 KB 最外层
// （作用域包装之后）：基础检索返回后，用标题/小标题词面匹配补回
// 1–2 条真实正文片段，并腾出等量基础尾部槽位（补回必然进入 topK）。
//
// 作用域：本包装在最外层，补回结果不经过 teamScope/packScope，故
// 构造注入 allow(ctx, rel)——由组合根复用同两条作用域判据（团队目录
// + 用户禁包），补回文档先过闸再入结果。filter 非空（调用方点名文件/
// 标题）时不做兜底，保持精确检索语义。
//
// 门禁：标题覆盖度按 IDF 加权（通用二元组「什么/怎么」权重低），长查询
// ≥0.6、短查询 ≥0.8 才补；候选按覆盖度排序，最多补 min(2, topK/2) 条。
// 索引惰性构建（首次检索），TTL 10 分钟或 MarkDirty 后重建；构建失败
// 不阻断检索（fail-open，返回基础结果）。
package main

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/cloudwego/eino/components/tool"
	rag "github.com/oagentkit/rag"

	"git.enjoye.top/enjoydream/bianque/internal/kbgroup"
	"github.com/oekit/pkg/pagination"
)

const (
	titleIndexTTL   = 10 * time.Minute
	titleIndexLimit = 2 // 单次检索最多补回条数
	titleMaxRead    = 512 * 1024
	titleSnippetCap = 1200 // 补回正文片段上限（rune）
)

// titleHeading 文档内一个标题及其行号（行号用于取该节正文）。
type titleHeading struct {
	text  string
	level int
	line  int
}

// titleDoc 标题索引里的一篇文档。
type titleDoc struct {
	rel      string
	title    string
	group    string // 案例组键（无 H1/非案例为空；构建期算好，检索循环零 IO）
	titleTok map[string]bool
	headings []titleHeading
	headTok  map[string]bool
}

// titleIndex 一次构建的不可变快照（atomic.Pointer 读，构建互斥）。
type titleIndex struct {
	docs    []titleDoc
	posting map[string][]int
	idf     map[string]float64
	builtAt time.Time
}

// titleRecallKB 标题召回兜底包装。
type titleRecallKB struct {
	inner rag.KnowledgeService
	dir   string
	allow func(ctx context.Context, rel string) bool // nil=不启用作用域判据（测试/无团队部署）
	ptr   atomic.Pointer[titleIndex]
	mu    sync.Mutex
}

func newTitleRecallKB(inner rag.KnowledgeService, dir string, allow func(ctx context.Context, rel string) bool) *titleRecallKB {
	return &titleRecallKB{inner: inner, dir: dir, allow: allow}
}

// MarkDirty 标记索引过期（飞轮重扫/增量索引后调用；下次检索惰性重建）。
func (w *titleRecallKB) MarkDirty() { w.ptr.Store(nil) }

func (w *titleRecallKB) Retrieve(ctx context.Context, query string, topK int, filter rag.Filter) ([]rag.Chunk, error) {
	topK = pagination.Policy{DefaultPageSize: 5, MaxPageSize: -1}.NormalizeLimit(topK)
	chunks, err := w.inner.Retrieve(ctx, query, topK, filter)
	if err != nil {
		return chunks, err
	}
	// 点名过滤（file/heading）保持精确语义，不做补回。
	if len(filter) > 0 {
		return chunks, nil
	}
	ti := w.index()
	if ti == nil || len(ti.docs) == 0 {
		return chunks, nil
	}
	rescued := w.rescue(ctx, query, topK, chunks, ti)
	if len(rescued) == 0 {
		return chunks, nil
	}
	// 为补回结果腾位：只裁掉与补回条数等量的基础尾部，保证补回一定进入 topK
	//（基础结果已满时直接 append 会被截断吞掉，等于白算）。
	keep := topK - len(rescued)
	if keep < 0 {
		keep = 0
	}
	if len(chunks) > keep {
		chunks = chunks[:keep]
	}
	out := make([]rag.Chunk, 0, len(chunks)+len(rescued))
	out = append(out, chunks...)
	out = append(out, rescued...)
	return out, nil
}

// rescue 选候选并读真实正文片段。返回条数 ≤ min(titleIndexLimit, topK/2)。
func (w *titleRecallKB) rescue(ctx context.Context, query string, topK int, base []rag.Chunk, ti *titleIndex) []rag.Chunk {
	qt := tokenSet(query)
	if len(qt) == 0 {
		return nil
	}
	limit := titleIndexLimit
	if half := topK / 2; half < limit {
		limit = half
	}
	if limit <= 0 {
		return nil
	}
	seenFile := map[string]bool{}
	seenGroup := map[string]bool{}
	for _, c := range base {
		rel := c.Metadata["file"]
		seenFile[rel] = true
		seenGroup[w.groupKey(rel)] = true
	}
	type cand struct {
		i     int
		cov   float64
		score float64
	}
	totalW := 0.0
	for ut := range qt {
		weight := ti.idf[ut]
		if weight == 0 {
			weight = 1
		}
		totalW += weight
	}
	if totalW == 0 {
		return nil
	}
	var cands []cand
	seen := map[int]bool{}
	for t := range qt {
		for _, i := range ti.posting[t] {
			if seen[i] {
				continue
			}
			seen[i] = true
			doc := &ti.docs[i]
			if seenFile[doc.rel] {
				continue
			}
			group := docGroup(doc)
			if seenGroup[group] {
				continue
			}
			score := 0.0
			for ut := range qt {
				if !doc.titleTok[ut] && !doc.headTok[ut] {
					continue
				}
				weight := ti.idf[ut]
				if weight == 0 {
					weight = 1
				}
				if doc.titleTok[ut] {
					weight *= 2 // 标题命中权重高于小标题
				}
				score += weight
			}
			cands = append(cands, cand{i: i, cov: score / totalW, score: score})
		}
	}
	sort.Slice(cands, func(a, b int) bool {
		if cands[a].cov != cands[b].cov {
			return cands[a].cov > cands[b].cov
		}
		if cands[a].score != cands[b].score {
			return cands[a].score > cands[b].score
		}
		return ti.docs[cands[a].i].rel < ti.docs[cands[b].i].rel
	})
	minCov := 0.6
	if len(qt) <= 3 {
		minCov = 0.8
	}
	out := make([]rag.Chunk, 0, limit)
	for _, c := range cands {
		if len(out) >= limit {
			break
		}
		if c.cov < minCov {
			continue
		}
		doc := &ti.docs[c.i]
		if w.allow != nil && !w.allow(ctx, doc.rel) {
			continue
		}
		body, heading := w.sectionOf(doc, qt, ti.idf)
		if body == "" {
			continue
		}
		score := c.cov
		if score > 1 {
			score = 1 // 标题命中权重 ×2 会让 cov 超过 1；对外分值仍按 0–1 收敛
		}
		out = append(out, rag.Chunk{
			ID:       "title-recall:" + doc.rel,
			Content:  body,
			Score:    score,
			Metadata: map[string]string{"file": doc.rel, "heading": heading},
		})
		seenGroup[docGroup(doc)] = true
	}
	return out
}

// docGroup 组键（空=无 H1，退化为文件路径——文档间不去重）。
func docGroup(d *titleDoc) string {
	if d.group != "" {
		return d.group
	}
	return d.rel
}

// sectionOf 取与查询最匹配的标题节正文；无小标题匹配时取文档首段。
func (w *titleRecallKB) sectionOf(doc *titleDoc, qt map[string]bool, idf map[string]float64) (string, string) {
	data, err := readCapped(filepath.Join(w.dir, filepath.FromSlash(doc.rel)), titleMaxRead)
	if err != nil {
		return "", ""
	}
	lines := strings.Split(data, "\n")
	best, bestScore := -1, 0.0
	for i, h := range doc.headings {
		s := 0.0
		for t := range tokenSet(h.text) {
			if !qt[t] {
				continue
			}
			weight := idf[t]
			if weight == 0 {
				weight = 1
			}
			s += weight
		}
		if s > bestScore {
			best, bestScore = i, s
		}
	}
	if best >= 0 && bestScore > 0 {
		h := doc.headings[best]
		end := len(lines)
		for _, next := range doc.headings[best+1:] {
			if next.level <= h.level {
				end = next.line
				break
			}
		}
		if body := joinBody(lines, h.line+1, end); body != "" {
			return body, h.text
		}
	}
	// 无小标题匹配：取 H1 之后首段。
	start := 0
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "# ") {
			start = i + 1
			break
		}
	}
	if body := joinBody(lines, start, len(lines)); body != "" {
		return body, doc.title
	}
	return "", ""
}

// joinBody 跳过标题/空行收集正文，cap titleSnippetCap rune。
func joinBody(lines []string, start, end int) string {
	if start < 0 {
		start = 0
	}
	if end > len(lines) {
		end = len(lines)
	}
	var b strings.Builder
	for _, line := range lines[start:end] {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		b.WriteString(t)
		b.WriteString("\n")
		if utf8.RuneCountInString(b.String()) >= titleSnippetCap {
			break
		}
	}
	s := strings.TrimSpace(b.String())
	if runes := []rune(s); len(runes) > titleSnippetCap {
		s = string(runes[:titleSnippetCap])
	}
	return s
}

func (w *titleRecallKB) groupKey(rel string) string {
	if rel == "" {
		return ""
	}
	if k := kbgroup.KeyFromDoc(filepath.Join(w.dir, filepath.FromSlash(rel))); k != "" {
		return k
	}
	return rel
}

// index 惰性构建/过期重建；构建失败返回 nil（fail-open）。
func (w *titleRecallKB) index() *titleIndex {
	if ti := w.ptr.Load(); ti != nil && time.Since(ti.builtAt) < titleIndexTTL {
		return ti
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if ti := w.ptr.Load(); ti != nil && time.Since(ti.builtAt) < titleIndexTTL {
		return ti
	}
	ti := buildTitleIndex(w.dir)
	if ti != nil {
		w.ptr.Store(ti)
	}
	return ti
}

// buildTitleIndex 扫描 .md 文件，抽取标题/小标题与倒排；返回 nil=根目录不可读。
func buildTitleIndex(dir string) *titleIndex {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return nil
	}
	ti := &titleIndex{posting: map[string][]int{}}
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(strings.ToLower(p), ".md") {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		data, err := readCapped(p, titleMaxRead)
		if err != nil {
			return nil
		}
		doc := parseTitleDoc(rel, data)
		idx := len(ti.docs)
		ti.docs = append(ti.docs, doc)
		for t := range doc.titleTok {
			ti.posting[t] = append(ti.posting[t], idx)
		}
		for t := range doc.headTok {
			ti.posting[t] = append(ti.posting[t], idx)
		}
		return nil
	})
	if len(ti.docs) == 0 {
		return nil
	}
	ti.idf = make(map[string]float64, len(ti.posting))
	n := float64(len(ti.docs))
	for t, list := range ti.posting {
		ti.idf[t] = math.Log(1 + n/float64(len(list)))
	}
	ti.builtAt = time.Now()
	return ti
}

// parseTitleDoc 抽取 H1（缺省用文件名）与全部 #/##/### 小标题。
func parseTitleDoc(rel, data string) titleDoc {
	doc := titleDoc{rel: rel, titleTok: map[string]bool{}, headTok: map[string]bool{}}
	lines := strings.Split(data, "\n")
	seenTitle := false
	for i, line := range lines {
		t := strings.TrimSpace(line)
		level := headingLevel(t)
		if level == 0 {
			continue
		}
		text := strings.TrimSpace(t[level:])
		if level == 1 && !seenTitle {
			doc.title = text
			seenTitle = true
		}
		doc.headings = append(doc.headings, titleHeading{text: text, level: level, line: i})
	}
	if doc.title == "" {
		base := filepath.Base(rel)
		doc.title = strings.TrimSuffix(base, filepath.Ext(base))
	} else {
		// 组键与 kbgroup.KeyFromDoc 同源（H1→输入段→归一化）；无 H1 不参与组去重，
		// 与 groupDedup 的 KeyFromDoc 空键语义一致。
		doc.group = kbgroup.KeyFromTitle(kbgroup.InputFromTitleLine("# " + doc.title))
	}
	doc.titleTok = tokenSet(doc.title)
	for _, h := range doc.headings {
		for t := range tokenSet(h.text) {
			doc.headTok[t] = true
		}
	}
	return doc
}

func headingLevel(line string) int {
	if !strings.HasPrefix(line, "#") {
		return 0
	}
	n := 0
	for n < len(line) && line[n] == '#' {
		n++
	}
	if n > 3 || n == len(line) || line[n] != ' ' {
		return 0
	}
	return n
}

func readCapped(path string, max int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, max))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// tokenSet 与 rag.Local 的 tokenize 同口径（v0.13.x local.go）：ASCII 词/数字
// 小写 + 非 ASCII 字母二元组（单字成词时补单字）。上游导出 tokenizer 后改调用，
// 本副本只服务标题匹配，不参与正文打分。
func tokenSet(s string) map[string]bool {
	out := map[string]bool{}
	var word []byte
	addWord := func() {
		if len(word) > 0 {
			out[string(word)] = true
		}
		word = word[:0]
	}
	for i, r := range s {
		switch {
		case (r < 128 && unicode.IsLetter(r)) || unicode.IsDigit(r):
			if r >= 'A' && r <= 'Z' {
				r += 'a' - 'A'
			}
			word = utf8.AppendRune(word, r)
		case r >= 128 && unicode.IsLetter(r):
			addWord()
			size := utf8.RuneLen(r)
			end := i + size
			if end < len(s) {
				if r2, size2 := utf8.DecodeRuneInString(s[end:]); r2 >= 128 && unicode.IsLetter(r2) {
					out[s[i:end+size2]] = true
				} else {
					out[s[i:end]] = true
				}
			} else {
				out[s[i:end]] = true
			}
		default:
			addWord()
		}
	}
	addWord()
	return out
}

// AsTool 重建工具面（同 teamScope/packScope 纪律：直透 inner.AsTool 会绕过补回语义）。
func (w *titleRecallKB) AsTool() tool.BaseTool {
	t, err := rag.NewSearchTool(w)
	if err != nil {
		panic(fmt.Sprintf("knowledge: 构建 titleRecall 检索工具失败: %v", err))
	}
	return t
}

var _ rag.KnowledgeService = (*titleRecallKB)(nil)
