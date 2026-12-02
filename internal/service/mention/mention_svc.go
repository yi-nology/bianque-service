// Package mention -- @ 引用标记的宿主检索渲染面（M1b-2，service issue #17）：
// 实现 contract.MentionResolver（skill/knowledge/file 三类型），并提供整输入的
// 解析→检索→组装（RenderBlock，单 ref 失败降级占位不阻断编排）。
//
// 隔离/作用域纪律：
//   - file：按 file_id 取行后校验 SessionID 匹配（Bind 落的绑定是作用域事实源），
//     不匹配=不存在语义（不泄露他会话附件存在性）；文本读盘 capped，二进制占位。
//   - skill：平台库全文（Library.Get；技能面已有平台级读闸，注入不额外收窄）。
//   - knowledge：rag Retrieve（topK=2；KB nil=占位降级）。
//
// 全程只读 + fail-open：任何检索失败=占位文案，永不阻断编排。
package mention

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	rag "github.com/oagentkit/rag"
	akskill "github.com/oagentkit/skillkit/skill"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// InjectMaxBytes 单附件注入文本上限（与附件面 ConsumeForRound 同量级缺省）。
const InjectMaxBytes = 48 * 1024

// KnowledgeTopK 知识检索每次注入的片段数。
const KnowledgeTopK = 2

// Svc 宿主 MentionResolver 实现（组合根装配：三检索面各自可 nil=nil 类型降级占位）。
type Svc struct {
	db            *gorm.DB
	skills        *akskill.Library
	kb            rag.KnowledgeService
	attachmentDir string
}

// New 构造；attachmentDir=附件盘上根目录（attSvc 配置同源注入，防两处配置漂移）。
func New(db *gorm.DB, skills *akskill.Library, kb rag.KnowledgeService, attachmentDir string) *Svc {
	return &Svc{db: db, skills: skills, kb: kb, attachmentDir: attachmentDir}
}

// Resolve 单引用渲染（contract.MentionResolver）。
func (s *Svc) Resolve(ctx context.Context, sessionID string, ref contract.MentionRef) (string, error) {
	switch ref.Type {
	case "skill":
		return s.resolveSkill(ref.Name), nil
	case "knowledge":
		return s.resolveKnowledge(ctx, ref.Name), nil
	case "file":
		return s.resolveFile(ctx, sessionID, ref.Name)
	default:
		return "", nil
	}
}

// RenderBlock 整输入解析+渲染：无标记=空串（调用方跳过拼接）；单 ref 失败=占位行；
// 同类同名重复标记去重（首现渲染）。
func (s *Svc) RenderBlock(ctx context.Context, sessionID, input string) string {
	refs := contract.ParseMentions(input)
	if len(refs) == 0 {
		return ""
	}
	seen := map[contract.MentionRef]bool{}
	var b strings.Builder
	n := 0
	for _, ref := range refs {
		if seen[ref] {
			continue
		}
		seen[ref] = true
		text, err := s.Resolve(ctx, sessionID, ref)
		if err != nil {
			text = fmt.Sprintf("（%s %s 内容获取失败：%v）", ref.Type, ref.Name, err)
		}
		if text == "" {
			continue
		}
		if n == 0 {
			b.WriteString("【用户引用资源】")
		}
		b.WriteString("\n─ ")
		b.WriteString(text)
		n++
	}
	if n == 0 {
		return ""
	}
	return b.String()
}

// resolveSkill 平台技能全文（Library.Get 含 frontmatter；nil 库=占位）。
func (s *Svc) resolveSkill(name string) string {
	if s.skills == nil {
		return fmt.Sprintf("（技能 %s：技能库未装配，内容不可用）", name)
	}
	full, ok := s.skills.Get(name)
	if !ok {
		return fmt.Sprintf("（技能 %s：未在平台技能库中找到）", name)
	}
	return fmt.Sprintf("技能 %s 全文：\n%s", name, full)
}

// resolveKnowledge 知识检索 topK 片段拼接（nil KB=占位；检索失败/零命中=占位）。
func (s *Svc) resolveKnowledge(ctx context.Context, query string) string {
	if s.kb == nil {
		return fmt.Sprintf("（知识 %s：知识检索面未装配）", query)
	}
	chunks, err := s.kb.Retrieve(ctx, query, KnowledgeTopK, rag.Filter{})
	if err != nil || len(chunks) == 0 {
		return fmt.Sprintf("（知识 %s：未检索到相关内容）", query)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "知识检索「%s」片段：", query)
	for i, c := range chunks {
		fmt.Fprintf(&b, "\n[%d] %s", i+1, strings.TrimSpace(c.Content))
	}
	return b.String()
}

// resolveFile 会话附件文本（SessionID 匹配才放行；文本 capped 读盘，二进制占位）。
func (s *Svc) resolveFile(ctx context.Context, sessionID, fileID string) (string, error) {
	row, err := repo.GetAttachment(ctx, s.db, fileID)
	if err != nil {
		return "", err
	}
	if row.SessionID == "" || row.SessionID != sessionID {
		return "", fmt.Errorf("attachment not bound to this session")
	}
	if row.Kind != "text" {
		return fmt.Sprintf("附件 %s（%s）：二进制内容不内联", row.Filename, row.MimeType), nil
	}
	f, err := os.Open(filepath.Join(s.attachmentDir, row.Path))
	if err != nil {
		return fmt.Sprintf("附件 %s：内容读取失败", row.Filename), nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, InjectMaxBytes+1))
	if err != nil {
		return fmt.Sprintf("附件 %s：内容读取失败", row.Filename), nil
	}
	body := string(data)
	if len(data) > InjectMaxBytes {
		body = string(data[:InjectMaxBytes]) + "\n…（已截断，完整文件可通过平台下载）"
	}
	return fmt.Sprintf("附件 %s 全文：\n%s", row.Filename, body), nil
}
