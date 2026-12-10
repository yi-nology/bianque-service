package promptsurface

import (
	"io/fs"
	"path"
	"sort"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// Entry 一个模型可见文本单元的度量结果。
type Entry struct {
	Key        string   // agent slug，或保留键 @soul / @env-notes
	Pack       string   // 所属领域包（保留键为空）
	Bytes      int      // 模型可见字节数（UTF-8 字节，非字符数——上下文成本按 token 算，字节是它的稳定上界）
	Text       string   // 装配后的原文（marker / template 两条判据直接扫它）
	PromptFile string   // 主文件声明（相对包目录或 _shared/ 根相对）
	Includes   []string // 原样保留的 prompt_includes 声明（dup-include 用它判重，不能用装配后的文本反推）
}

// Files 声明面文件表（主文件 + includes），排障用。
func (e Entry) Files() []string {
	out := make([]string, 0, len(e.Includes)+1)
	if e.PromptFile != "" {
		out = append(out, e.PromptFile)
	}
	return append(out, e.Includes...)
}

// Surface 一次度量结果（按 Key 升序，保留键在前）。
type Surface struct {
	Entries []Entry
}

// Agents 返回真实 agent 条目（排除保留段）。
func (s *Surface) Agents() []Entry {
	out := make([]Entry, 0, len(s.Entries))
	for _, e := range s.Entries {
		if !strings.HasPrefix(e.Key, "@") {
			out = append(out, e)
		}
	}
	return out
}

// Measure 从领域包文件系统度量模型可见文本面。
//
// 装配口径**不自己实现**：走 agents.LoadExperts + Registry.Prompt，与运行时
// Runner.assemble 用的是同一份代码。自写一份解析（读 agent.yaml 拼 prompt_file）
// 就是第二个事实源，两边语义一漂，门禁测的就不是线上真正进模型的文本。
func Measure(fsys fs.FS) (*Surface, error) {
	out, err := agents.LoadExperts(fsys, agents.DefaultMaxDepth)
	if err != nil {
		return nil, ekiterrors.Wrap(err, "加载领域包")
	}
	reg := out.Reg
	s := &Surface{}
	for _, slug := range reg.Slugs() {
		def, ok := reg.Get(slug)
		if !ok || def.Kind != agents.KindLLM {
			continue // kind=engine/stub 不经 LLM，没有模型可见文本
		}
		text, err := reg.Prompt(slug)
		if err != nil {
			return nil, ekiterrors.Wrapf(err, "装配 %s 的 prompt", slug)
		}
		s.Entries = append(s.Entries, Entry{
			Key:        slug,
			Pack:       reg.PackOf(slug),
			Bytes:      len(text),
			Text:       text,
			PromptFile: def.PromptFile,
			Includes:   append([]string(nil), def.PromptIncludes...),
		})
	}
	// 保留段：灵魂段与环境事实对每个会话都注入（Runner.assemble），因此它们和
	// agent prompt 花的是同一份上下文预算。EnvNotes 未配置时为空串，仍然登记——
	// 「今天为空」不是隐藏它的理由，否则它涨起来时没有任何基线可比。
	reserved := []struct{ key, text string }{
		{KeySoul, reg.Soul()},
		{KeyEnvNotes, reg.EnvNotes()},
	}
	for _, r := range reserved {
		s.Entries = append(s.Entries, Entry{Key: r.key, Bytes: len(r.text), Text: r.text})
	}
	sort.Slice(s.Entries, func(i, j int) bool { return s.Entries[i].Key < s.Entries[j].Key })
	return s, nil
}

// TotalBytes 全面合计（摘要行用）。
func (s *Surface) TotalBytes() int {
	n := 0
	for _, e := range s.Entries {
		n += e.Bytes
	}
	return n
}

// normalizeInclude 归一 includes 声明以便判重：同一文件写成
// "prompt.md" / "./prompt.md" / "a/../prompt.md" 是同一个资产。
func normalizeInclude(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	return path.Clean(p)
}
