// Package mention -- @ 引用标记的宿主检索渲染面（M1b-2，service issue #17）：
// 实现 contract.MentionResolver（skill/knowledge/file/requirement/run/chain/
// automation/host/cluster 九类型，与前端 @ 候选分组一一对应），并提供整输入的
// 解析→检索→组装（RenderBlock，单 ref 失败降级占位不阻断编排）。
//
// 隔离/作用域纪律：
//   - file：按 file_id 取行后校验 SessionID 匹配（Bind 落的绑定是作用域事实源），
//     不匹配=不存在语义（不泄露他会话附件存在性）；文本读盘 capped，二进制占位。
//   - skill：平台库全文（Library.Get；技能面已有平台级读闸，注入不额外收窄）。
//   - knowledge：rag Retrieve（topK=2；KB nil=占位降级）。
//   - requirement：按编号取需求，仅当与当前会话同创建者或同团队时渲染摘要，
//     否则占位「未找到或不可见」（不泄露他团队需求存在性）。
//   - run：按 session_id 取目标会话，仅当与当前会话同创建者/同团队（或即本会话）
//     时渲染标题/状态/终报摘要，否则占位。
//   - chain/automation：全局（TeamID 空）/同创建者/同团队会话可见，否则占位。
//   - host/cluster：无 DB 面，仅标注「当前会话目标」或「引用目标，非当前会话诊断目标」。
//
// 全程只读 + fail-open：任何检索失败=占位文案，永不阻断编排。
package mention

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	rag "github.com/oagentkit/rag"
	akskill "github.com/oagentkit/skillkit/skill"
	"github.com/oagentkit/textx/textutil"
	"github.com/oekit/gormx/tenant"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// MentionRef 一个已解析的引用标记（Type 闭集见 MentionTypes）。
type MentionRef struct {
	Type string // skill | knowledge | file | requirement | run | chain | automation | host | cluster
	Name string // 标记名段（非空；前后空白已裁）
}

// MentionTypes 标记类型词表（闭集）。新增类型=扩表+Resolve 适配+本注释同步。
// 专家不在词表：@专家=运行中钉扎快捷面（既有语义），不走消息标记（spec 0.3.5A）。
var MentionTypes = map[string]bool{
	"skill":       true,
	"knowledge":   true,
	"file":        true,
	"requirement": true,
	"run":         true,
	"chain":       true,
	"automation":  true,
	"host":        true,
	"cluster":     true,
}

// mentionRe [@type:name] 形态：type 限词表成员（解析即校验）；name 段禁定界符
// [ ] 与换行。
var mentionRe = regexp.MustCompile(`\[@(skill|knowledge|file|requirement|run|chain|automation|host|cluster):([^\[\]\r\n]+)\]`)

// ParseMentions 解析输入中的全部引用标记（出现序；去重由 RenderBlock 负责）。
// fail-open：未知 type/空名段不产出，原文透传——标记是只读增强面。
func ParseMentions(input string) []MentionRef {
	if !strings.Contains(input, "[@") {
		return nil
	}
	ms := mentionRe.FindAllStringSubmatch(input, -1)
	if len(ms) == 0 {
		return nil
	}
	out := make([]MentionRef, 0, len(ms))
	for _, m := range ms {
		name := strings.TrimSpace(m[2])
		if name == "" {
			continue
		}
		out = append(out, MentionRef{Type: m[1], Name: name})
	}
	return out
}

// InjectMaxBytes 单附件注入文本上限（与附件面 ConsumeForRound 同量级缺省）。
const InjectMaxBytes = 48 * 1024

// KnowledgeTopK 知识检索每次注入的片段数。
const KnowledgeTopK = 2

// Svc 宿主 MentionResolver 实现（组合根装配：各检索面可 nil=类型降级占位）。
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
func (s *Svc) Resolve(ctx context.Context, sessionID string, ref MentionRef) (string, error) {
	switch ref.Type {
	case "skill":
		return s.resolveSkill(ref.Name), nil
	case "knowledge":
		return s.resolveKnowledge(ctx, ref.Name), nil
	case "file":
		return s.resolveFile(ctx, sessionID, ref.Name)
	case "requirement":
		return s.resolveRequirement(ctx, sessionID, ref.Name), nil
	case "run":
		return s.resolveRun(ctx, sessionID, ref.Name), nil
	case "chain":
		return s.resolveChain(ctx, sessionID, ref.Name), nil
	case "automation":
		return s.resolveAutomation(ctx, sessionID, ref.Name), nil
	case "host":
		return s.resolveTarget(ctx, sessionID, ref.Name, false), nil
	case "cluster":
		return s.resolveTarget(ctx, sessionID, ref.Name, true), nil
	default:
		return "", nil
	}
}

// RenderBlock 整输入解析+渲染：无标记=空串（调用方跳过拼接）；单 ref 失败=占位行；
// 同类同名重复标记去重（首现渲染）。
func (s *Svc) RenderBlock(ctx context.Context, sessionID, input string) string {
	refs := ParseMentions(input)
	if len(refs) == 0 {
		return ""
	}
	seen := map[MentionRef]bool{}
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
		return "", ekiterrors.New("attachment not bound to this session")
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
		cut, _ := textutil.TruncBytes(body, InjectMaxBytes)
		body = cut + "\n…（已截断，完整文件可通过平台下载）"
	}
	return fmt.Sprintf("附件 %s 全文：\n%s", row.Filename, body), nil
}

// currentSessionForMention 取当前会话（仅用于 requirement/run 可见性判定）；
// tenant:iso 跨表判定按 Creator/TeamID 显式收口（读面 WithoutScope 后用规则过滤，
// 不泄露他团队资源存在性）；会话缺失时不放行。
func (s *Svc) currentSessionForMention(ctx context.Context, sessionID string) *model.Session {
	if s.db == nil || sessionID == "" {
		return nil
	}
	sess, err := repo.GetSession(tenant.WithoutScope(ctx), s.db, sessionID)
	if err != nil {
		return nil
	}
	return sess
}

// canSeeRequirement 需求可见性：同创建者或同团队（与需求域 ShapeOwnerOrTeam 同口径）。
func canSeeRequirement(cur *model.Session, req *model.Requirement) bool {
	if cur == nil || req == nil {
		return false
	}
	if cur.Creator != "" && req.Creator != "" && cur.Creator == req.Creator {
		return true
	}
	return cur.TeamID != "" && req.TeamID == cur.TeamID
}

// canSeeRun 运行可见性：本会话 / 同创建者 / 同团队。
func canSeeRun(cur, target *model.Session) bool {
	if cur == nil || target == nil {
		return false
	}
	if target.SessionID == cur.SessionID {
		return true
	}
	if cur.Creator != "" && target.Creator != "" && cur.Creator == target.Creator {
		return true
	}
	return cur.TeamID != "" && target.TeamID == cur.TeamID
}

// resolveRequirement 需求引用摘要（LoopForge @需求 对齐）：编号 → 标题/状态/优先级/
// 负责人/绑定工作流/关联会话；不可见一律占位（不泄露存在性）。
func (s *Svc) resolveRequirement(ctx context.Context, sessionID, name string) string {
	if s.db == nil {
		return fmt.Sprintf("（需求 %s：需求面未装配）", name)
	}
	raw := strings.TrimPrefix(strings.TrimSpace(name), "#")
	id, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return fmt.Sprintf("（需求 %s：编号无效）", raw)
	}
	cur := s.currentSessionForMention(ctx, sessionID)
	req, err := repo.GetRequirement(tenant.WithoutScope(ctx), s.db, id)
	if err != nil || !canSeeRequirement(cur, req) {
		return fmt.Sprintf("（需求 %s：未找到或不可见）", raw)
	}
	parts := []string{
		fmt.Sprintf("需求 #%d「%s」", req.ID, req.Title),
		"状态 " + req.Status,
		"优先级 " + req.Priority,
	}
	if req.Owner != "" {
		parts = append(parts, "负责人 "+req.Owner)
	}
	if req.ChainSlug != "" {
		parts = append(parts, "绑定工作流 "+req.ChainSlug)
	}
	if ids, err := repo.LinkedSessionIDs(ctx, s.db, fmt.Sprintf("%d", req.ID)); err == nil && len(ids) > 0 {
		parts = append(parts, fmt.Sprintf("关联会话 %d 个（最近 %s）", len(ids), ids[0]))
	}
	return strings.Join(parts, " · ")
}

// resolveRun 运行引用摘要（LoopForge @运行 对齐）：标题/状态/目标/终报摘要（≤600 rune）；
// 不可见一律占位（不泄露他会话内容）。
func (s *Svc) resolveRun(ctx context.Context, sessionID, name string) string {
	if s.db == nil {
		return fmt.Sprintf("（运行 %s：会话面未装配）", name)
	}
	cur := s.currentSessionForMention(ctx, sessionID)
	target, err := repo.GetSession(tenant.WithoutScope(ctx), s.db, name)
	if err != nil || !canSeeRun(cur, target) {
		return fmt.Sprintf("（运行 %s：未找到或不可见）", name)
	}
	title := target.Title
	if title == "" {
		title = target.CaseID
	}
	parts := []string{
		fmt.Sprintf("运行 %s「%s」", target.SessionID, title),
		"状态 " + target.Status,
	}
	if target.Host != "" {
		parts = append(parts, "主机 "+target.Host)
	}
	if target.Cluster != "" {
		parts = append(parts, "集群 "+target.Cluster)
	}
	if report := strings.TrimSpace(target.FinalReport); report != "" {
		excerpt, truncated := textutil.TruncRunes(report, 600)
		if truncated {
			excerpt += "…"
		}
		parts = append(parts, "终报摘要：\n"+excerpt)
	}
	return strings.Join(parts, " · ")
}

// canSeeChain 工作流可见性：全局链（TeamID 空）全员可用；团队链仅同创建者/同团队。
func canSeeChain(cur *model.Session, tpl *model.ChainTemplate) bool {
	if cur == nil || tpl == nil {
		return false
	}
	if tpl.TeamID == "" {
		return true
	}
	if cur.Creator != "" && tpl.CreatedBy != "" && cur.Creator == tpl.CreatedBy {
		return true
	}
	return cur.TeamID != "" && tpl.TeamID == cur.TeamID
}

// canSeeAutomation 定时任务可见性：全局规则（TeamID 空）全员可用；团队规则仅同创建者/同团队。
func canSeeAutomation(cur *model.Session, a *model.Automation) bool {
	if cur == nil || a == nil {
		return false
	}
	if a.TeamID == "" {
		return true
	}
	if cur.Creator != "" && a.CreatedBy != "" && cur.Creator == a.CreatedBy {
		return true
	}
	return cur.TeamID != "" && a.TeamID == cur.TeamID
}

// resolveChain 工作流引用（LoopForge @LOOP 对齐）：slug/id → 名称/状态/说明；不可见占位。
func (s *Svc) resolveChain(ctx context.Context, sessionID, name string) string {
	if s.db == nil {
		return fmt.Sprintf("（工作流 %s：编排面未装配）", name)
	}
	cur := s.currentSessionForMention(ctx, sessionID)
	tpl, err := repo.GetChainTemplateBySlug(tenant.WithoutScope(ctx), s.db, name)
	if err != nil {
		tpl, err = repo.GetChainTemplate(tenant.WithoutScope(ctx), s.db, name)
	}
	if err != nil || !canSeeChain(cur, tpl) {
		return fmt.Sprintf("（工作流 %s：未找到或不可见）", name)
	}
	state := "停用"
	if tpl.Enabled {
		state = "启用"
	}
	parts := []string{
		fmt.Sprintf("工作流「%s」（%s）", tpl.Name, tpl.Slug),
		"状态 " + state,
	}
	if desc := strings.TrimSpace(tpl.Description); desc != "" {
		cut, _ := textutil.TruncRunes(desc, 300)
		parts = append(parts, "说明 "+cut)
	}
	return strings.Join(parts, " · ")
}

// resolveAutomation 定时任务引用（LoopForge @ 定时任务对齐）：id → 标题/调度/入口/目标/
// 状态/到点输入（≤200 rune）；不可见占位。
func (s *Svc) resolveAutomation(ctx context.Context, sessionID, name string) string {
	if s.db == nil {
		return fmt.Sprintf("（定时任务 %s：自动化面未装配）", name)
	}
	cur := s.currentSessionForMention(ctx, sessionID)
	a, err := repo.GetAutomation(tenant.WithoutScope(ctx), s.db, name)
	if err != nil || !canSeeAutomation(cur, a) {
		return fmt.Sprintf("（定时任务 %s：未找到或不可见）", name)
	}
	parts := []string{fmt.Sprintf("定时任务「%s」（%s）", a.Title, a.ID)}
	if a.TriggerType == "cron" && a.CronExpr != "" {
		parts = append(parts, "调度 "+a.CronExpr)
	} else if a.RunAt != nil {
		parts = append(parts, "调度 一次性 "+a.RunAt.Format("2006-01-02 15:04"))
	}
	if a.Entry != "" {
		parts = append(parts, "入口 "+a.Entry)
	}
	if a.Host != "" {
		parts = append(parts, "主机 "+a.Host)
	} else if a.Cluster != "" {
		parts = append(parts, "集群 "+a.Cluster)
	}
	if a.Status != "" {
		parts = append(parts, "状态 "+a.Status)
	}
	if input := strings.TrimSpace(a.Input); input != "" {
		cut, _ := textutil.TruncRunes(input, 200)
		parts = append(parts, "到点输入："+cut)
	}
	return strings.Join(parts, " · ")
}

// resolveTarget 主机/集群引用：无 DB 面，仅标注当前会话目标 vs 外部引用（帮模型消歧）.
func (s *Svc) resolveTarget(ctx context.Context, sessionID, name string, cluster bool) string {
	cur := s.currentSessionForMention(ctx, sessionID)
	if cluster {
		if cur != nil && cur.Cluster != "" && cur.Cluster == name {
			return fmt.Sprintf("集群 %s（当前会话目标集群）", name)
		}
		return fmt.Sprintf("集群 %s（引用目标，非当前会话诊断目标）", name)
	}
	if cur != nil && cur.Host != "" && cur.Host == name {
		return fmt.Sprintf("主机 %s（当前会话目标主机）", name)
	}
	return fmt.Sprintf("主机 %s（引用目标，非当前会话诊断目标）", name)
}
