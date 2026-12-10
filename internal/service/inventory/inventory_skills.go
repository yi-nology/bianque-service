// 技能资产面（自 inventory_svc.go 拆出）：技能名册/详情/写回（mode 切换/正文/描述）、
// 新建技能（frontmatter 校验与原子落盘）、名称正则。
package inventory

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	akskill "github.com/oagentkit/skillkit/skill"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/service/content"
	"git.enjoye.top/enjoydream/bianque/internal/skills"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// SkillRow 技能名册行（含解耦 MVP 血缘字段 + 完整版 provides）。
type SkillRow struct {
	Name        string
	Description string
	Mode        string
	Source      string // 来源（领域包名或 _shared）
	UsedBy      []string
	Path        string // SKILL.md 相对路径（内部写回用）
	Version     string
	Maturity    string
	RequiresMCP []skills.MCPDep
	Deprecated  *skills.Deprecated
	Provides    []string // 能力标签（Phase A：仅登记/展示）
}

// Skills 技能名册：库元数据 + 被引用专家反查（读 content.Lineage 单源；覆盖感知）。
func (s *InventorySvc) Skills(ctx context.Context) ([]SkillRow, error) {
	snap := s.store.Load()
	if snap == nil || snap.Skills == nil {
		return nil, ekiterrors.New("引擎快照未就绪")
	}
	usedBy := map[string][]string{}
	if lin := s.lineageView(); lin != nil {
		for n, e := range lin.Skills {
			usedBy[n] = e.UsedBy
		}
	}
	var out []SkillRow
	for _, name := range snap.Skills.Names() {
		meta := snap.Skills.Describe(name)
		refs := usedBy[name]
		sort.Strings(refs)
		out = append(out, SkillRow{
			Name: name, Description: meta.Description, Mode: meta.Mode,
			Source: meta.Source, UsedBy: refs, Path: meta.Path,
			Version: meta.Version, Maturity: meta.Maturity,
			RequiresMCP: meta.RequiresMCP, Deprecated: meta.Deprecated,
			Provides: meta.Provides,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// content.LineageFocus 血缘焦点查询（邻接子图；未知焦点 404 业务错误）。
func (s *InventorySvc) LineageFocus(focus string, depth int) (*content.LineageFocus, error) {
	lin := s.lineageView()
	if lin == nil {
		return nil, ekiterrors.New("引擎快照未就绪")
	}
	res, ok := lin.Focus(focus, depth)
	if !ok {
		return nil, ekiterrors.NewNotFoundError(fmt.Sprintf("未知血缘焦点: %s（专家 slug / 技能名 / MCP server 名）", focus))
	}
	return res, nil
}

// SkillParts 技能拆解：元数据 + 可编辑正文（frontmatter 之外的 body；frontmatter 由
// mode 切换管理，编辑器不触碰）。
func (s *InventorySvc) SkillParts(name string) (skills.SkillMeta, string, error) {
	snap := s.store.Load()
	if snap == nil || snap.Skills == nil {
		return skills.SkillMeta{}, "", ekiterrors.New("引擎快照未就绪")
	}
	body, ok := snap.Skills.Body(name)
	if !ok {
		// 404 语义（实弹审计）：名字打错是用户错误，普通 error 会兜底成 500 + 告警日志。
		return skills.SkillMeta{}, "", ekiterrors.NewNotFoundError("技能 \"" + name + "\" 不存在")
	}
	return snap.Skills.Describe(name), body, nil
}

// writeSkill 技能资产写回公共骨架（SetSkillContent/SetSkillMode 共用，批次二十七收敛）：
// 快照就绪检查 → 定位包内文件 → 持锁（与另一写回面互斥：同文件并发写最后写赢不可接受）
// → 读原文件 → rewrite 改写 → 原子落盘 → 自动 reload 热生效。reloadErrLabel 区分两路
// 的报错文案（「已写入」/「mode 已写入」）。
func (s *InventorySvc) writeSkill(name, reloadErrLabel string, rewrite func(raw string) (string, error)) error {
	snap := s.store.Load()
	if snap == nil || snap.Skills == nil {
		return ekiterrors.New("引擎快照未就绪")
	}
	meta := snap.Skills.Describe(name)
	if meta.Path == "" {
		return ekiterrors.Newf("技能 %q 无路径（非包资产？）", name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	abs := filepath.Join(s.expertsDir, filepath.FromSlash(meta.Path))
	raw, err := os.ReadFile(abs)
	if err != nil {
		return ekiterrors.Wrapf(err, "读取 %s 失败", meta.Path)
	}
	out, err := rewrite(string(raw))
	if err != nil {
		return ekiterrors.Wrapf(err, "%s", meta.Path)
	}
	if err := writeFileAtomic(abs, []byte(out)); err != nil {
		return ekiterrors.Wrap(err, "写回失败（文件系统只读？）")
	}
	if s.reload != nil {
		// lock-callback: safe 组合根装配为 `experts.Reload`（专家面独立锁）——不取
		// inventory.mu；批次五十三撤销共享互斥后两服务锁互不相干。
		if err := s.reload(); err != nil {
			return ekiterrors.Wrapf(err, "%s已写入但重载失败（下次 reload 生效）", reloadErrLabel)
		}
	}
	return nil
}

// SetSkillContent 保存技能正文：读原文件保留 frontmatter 块，替换其后正文 → 写回 → 自动
// reload 热生效。正文改动即时反映（库随快照重建）。
func (s *InventorySvc) SetSkillContent(name, body, operator string) error {
	if err := s.writeSkill(name, "", func(raw string) (string, error) {
		return skills.RewriteBody(raw, body)
	}); err != nil {
		return err
	}
	s.emit(eventbus.EventSkillUpdated, "info", map[string]any{
		"name": name, "kind": "content", "bytes": len(body), "operator": operator,
	})
	return nil
}

// SetSkillMode 切换注入模式（static|on_demand）：写回 SKILL.md frontmatter → 自动 reload。
// 只读文件系统/写失败明确报错（定义层变更，不做 DB 覆盖）。
func (s *InventorySvc) SetSkillMode(ctx context.Context, name, mode, operator string) error {
	if mode != skills.ModeStatic && mode != skills.ModeOnDemand {
		return ekiterrors.Newf("mode 非法 %q（static|on_demand）", mode)
	}
	if err := s.writeSkill(name, "mode ", func(raw string) (string, error) {
		return skills.RewriteMode(raw, mode)
	}); err != nil {
		return err
	}
	s.emit(eventbus.EventSkillUpdated, "info", map[string]any{
		"name": name, "kind": "mode", "mode": mode, "operator": operator,
	})
	return nil
}

// mode/正文写回已下沉 skills.RewriteMode / skills.RewriteBody（yaml 结构化，保留嵌套字段）。

// skillNameRe 技能名规范 slug（新建技能时硬校验；存量资产不回溯）。
var skillNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,63}$`)

// packNameRe 领域包名规范（CreateSkill 入参硬校验）：与 skillNameRe 同字符集，先于任何
// filepath.Join 做纯字符串校验——../、/、\ 等路径片段天然被拒，封堵 experts 目录外写盘。
var packNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

// CreateSkill 新建技能文件：experts/<pack>/skills/<name>/SKILL.md → 自动 reload 热生效。
// pack 为既有领域包（含 pack.yaml）或 _shared；重名/目录冲突显式 409（快照与磁盘双检）。
// description 非空时重写 frontmatter 的 description 行（前端抽屉「描述」框生效）；
// 为空则 content 原样落盘（content 需过 ParseRichFrontmatter 预检）。
func (s *InventorySvc) CreateSkill(pack, name, description, content, operator string) (string, error) {
	if !skillNameRe.MatchString(name) {
		return "", ekiterrors.NewBadRequestError("技能名需匹配 ^[a-z][a-z0-9-]{1,63}$: " + name)
	}
	// pack 格式校验（^[a-z][a-z0-9-]{0,63}$ 或字面量 _shared）：与 slug 校验同为纯参数校验、
	// 先后无语义差异，置于 name 之后仅为保持原校验序列；仍先于一切 Join/Stat，路径遍历不可达。
	if pack != "_shared" && !packNameRe.MatchString(pack) {
		return "", ekiterrors.NewBadRequestError(fmt.Sprintf("领域包名非法（^[a-z][a-z0-9-]{0,63}$ 或 _shared）: %q", pack))
	}
	meta, _, err := akskill.ParseRichFrontmatter(name, content)
	if err != nil {
		return "", ekiterrors.NewBadRequestError("SKILL.md 格式非法: " + err.Error())
	}
	if err := meta.Validate(); err != nil { // 无 frontmatter/枚举非法在此拦下（400）
		return "", ekiterrors.NewBadRequestError("SKILL.md frontmatter 校验失败: " + err.Error())
	}
	if strings.TrimSpace(description) != "" { // description 参数生效：空=沿用 content 自带 frontmatter 值
		rewritten, rerr := RewriteFrontmatterDescription(content, description)
		if rerr != nil {
			return "", ekiterrors.NewBadRequestError("SKILL.md frontmatter 形态非法: " + rerr.Error())
		}
		// 新值原样写入可能产出 YAML 非法行（如半角 ": "），而单个坏技能文件会让整个技能库
		// 加载失败（LoadFromFS 对解析错误硬失败、服务重启即不可用）——写盘前以同款解析器复检。
		if _, _, rerr = akskill.ParseRichFrontmatter(name, rewritten); rerr != nil {
			return "", ekiterrors.NewBadRequestError("description 写入后 frontmatter 非法: " + rerr.Error())
		}
		content = rewritten
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch pack {
	case "_shared":
		if _, err := os.Stat(filepath.Join(s.expertsDir, "_shared")); err != nil {
			return "", ekiterrors.NewNotFoundError("_shared 目录不存在")
		}
	default:
		if _, err := os.Stat(filepath.Join(s.expertsDir, pack, "pack.yaml")); err != nil {
			return "", ekiterrors.NewNotFoundError(fmt.Sprintf("领域包 %q 不存在（缺 pack.yaml）", pack))
		}
	}
	if snap := s.store.Load(); snap != nil && snap.Skills != nil {
		if _, ok := snap.Skills.Body(name); ok {
			return "", ekiterrors.NewConflictError(fmt.Sprintf("技能 %q 已存在", name))
		}
	}
	dir := filepath.Join(s.expertsDir, pack, "skills", name)
	if _, err := os.Stat(dir); err == nil {
		return "", ekiterrors.NewConflictError(fmt.Sprintf("目标目录已存在: %s", filepath.ToSlash(pack)+"/skills/"+name))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", ekiterrors.Wrap(err, "建目录失败")
	}
	if err := writeFileAtomic(filepath.Join(dir, "SKILL.md"), []byte(content)); err != nil {
		return "", ekiterrors.Wrap(err, "写盘失败（文件系统只读？）")
	}
	if s.reload != nil {
		// lock-callback: safe 组合根装配为 `experts.Reload`（专家面独立锁）——不取
		// inventory.mu；批次五十三撤销共享互斥后两服务锁互不相干。
		if err := s.reload(); err != nil {
			return "", ekiterrors.Wrap(err, "已写入但重载失败（下次 reload 生效）")
		}
	}
	s.emit(eventbus.EventSkillUpdated, "info", map[string]any{
		"name": name, "kind": "create", "pack": pack, "operator": operator,
	})
	return filepath.ToSlash(filepath.Join(pack, "skills", name, "SKILL.md")), nil
}

// rewriteFrontmatterDescription 重写 frontmatter 的 description 行（CreateSkill description 参数生效）：
// 定位首个 --- 与次个 --- 之间的 frontmatter 块，description: 行整行替换为 description: <新值>
// （新值含冒号/中文原样写入）；块内无 description 行则在 name: 行后插入。正文（闭栏 --- 之后）
// 原样保留。frontmatter 形态非法（无开栏/未闭合/无 name 与 description 行可落点）返回错误。
func RewriteFrontmatterDescription(content, description string) (string, error) {
	lines := strings.Split(content, "\n")
	start := -1 // 首个 --- 开栏
	for i, ln := range lines {
		if strings.TrimSpace(ln) == "---" {
			start = i
			break
		}
	}
	if start < 0 {
		return "", ekiterrors.New("frontmatter 缺失（无 --- 开栏）")
	}
	end := -1 // 次个 --- 闭栏
	for i := start + 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return "", ekiterrors.New("frontmatter 未闭合（缺 --- 闭栏）")
	}
	descIdx, nameIdx := -1, -1
	for i := start + 1; i < end; i++ {
		switch {
		case strings.HasPrefix(lines[i], "description:") && descIdx < 0:
			descIdx = i
		case strings.HasPrefix(lines[i], "name:") && nameIdx < 0:
			nameIdx = i
		}
	}
	// 描述是单行字段，换行折叠防 frontmatter 键注入：值含 \r\n、\n、\r 时原样写入会
	// 伪造出额外键行（如 "mode: static"）——统一折叠为单个空格、连续空白压成一个；
	// 写盘前仍有 ParseRichFrontmatter 复检兜底，这里闭合语义意外。
	description = strings.Join(strings.Fields(description), " ")
	newLine := "description: " + description
	switch {
	case descIdx >= 0:
		lines[descIdx] = newLine
	case nameIdx >= 0: // 块内无 description 行：紧跟 name: 行插入
		lines = append(lines, "")
		copy(lines[nameIdx+2:], lines[nameIdx+1:])
		lines[nameIdx+1] = newLine
	default:
		return "", ekiterrors.New("frontmatter 缺 name/description 行，无法写入 description")
	}
	return strings.Join(lines, "\n"), nil
}
