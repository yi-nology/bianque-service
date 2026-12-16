// inventory_expert_edit.go — 角色定义读写（LoopForge「角色定义」对齐）：
// 新建之后的角色可继续查看/编辑 agent.yaml 与提示词（写回原文件 + reload 热生效；
// 失败自动回滚）。平台治理平铺定义（_shared/*.yaml）、基座锁定与非 LLM 角色不可编辑。
package inventory

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// ExpertContent 角色定义只读视图（agent.yaml + 提示词 + 可编辑性）。
type ExpertContent struct {
	Slug           string
	Name           string
	Pack           string
	Dir            string
	Content        string
	Prompt         string
	Editable       bool
	EditableReason string
}

// expertSnapshotDef 读取专家定义（快照未就绪/不存在返回 404 类错误）。
func (s *InventorySvc) expertSnapshotDef(slug string) (*agents.Snapshot, *agents.AgentDef, error) {
	snap := s.store.Load()
	if snap == nil || snap.Reg == nil {
		return nil, nil, ekiterrors.New("引擎快照未就绪")
	}
	def, ok := snap.Reg.Get(slug)
	if !ok {
		return nil, nil, ekiterrors.NewNotFoundError("专家不存在: " + slug)
	}
	return snap, def, nil
}

// expertContentPaths 定位角色目录与两个可写文件；不可编辑时返回 reason（非空）。
//
// 安全边界：只接受落盘为目录内 agent.yaml 的角色（包内 "pack/dir" 或平台级
// "_shared/<dir>"）；平台治理平铺定义（baseDir="_shared" 且无 agent.yaml）一律拒；
// prompt_file 必须为角色目录内相对路径（拒 _shared/ 前缀与 .. 逃逸）。
func (s *InventorySvc) expertContentPaths(def *agents.AgentDef) (baseAbs, agentAbs, promptAbs, reason string) {
	base := strings.TrimSpace(def.BaseDir())
	if base == "" || base == "_shared" || strings.HasPrefix(base, "/") || strings.Contains(base, "\\") || strings.Contains(base, "..") {
		return "", "", "", "平台治理定义不支持在此编辑"
	}
	baseAbs = filepath.Join(s.expertsDir, filepath.FromSlash(base))
	agentAbs = filepath.Join(baseAbs, "agent.yaml")
	if _, err := os.Stat(agentAbs); err != nil {
		return "", "", "", "该角色未落盘为 agent.yaml（平台治理定义）"
	}
	if def.Kind != agents.KindLLM {
		return "", "", "", "仅 LLM 角色支持编辑定义与提示词"
	}
	if def.Locked() {
		return "", "", "", "基座锁定角色不可编辑"
	}
	pf := strings.TrimSpace(def.PromptFile)
	if pf == "" || strings.HasPrefix(pf, "_shared/") || strings.HasPrefix(pf, "/") || strings.Contains(pf, "\\") || strings.Contains(pf, "..") {
		return "", "", "", "提示词文件不在角色目录内，不支持在此编辑"
	}
	promptAbs = filepath.Join(baseAbs, filepath.FromSlash(pf))
	rel, err := filepath.Rel(baseAbs, promptAbs)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return "", "", "", "提示词文件不在角色目录内，不支持在此编辑"
	}
	if filepath.Clean(promptAbs) == filepath.Clean(agentAbs) {
		return "", "", "", "提示词文件不能与 agent.yaml 相同"
	}
	return baseAbs, agentAbs, promptAbs, ""
}

// ExpertContent 读取角色定义原文（编辑弹窗用）。
func (s *InventorySvc) ExpertContent(slug string) (ExpertContent, error) {
	snap, def, err := s.expertSnapshotDef(slug)
	if err != nil {
		return ExpertContent{}, err
	}
	out := ExpertContent{
		Slug: def.Slug,
		Name: def.Name,
		Pack: snap.Reg.PackOf(slug),
		Dir:  path.Base(strings.TrimSpace(def.BaseDir())),
	}
	baseAbs, agentAbs, promptAbs, reason := s.expertContentPaths(def)
	if reason != "" {
		out.Editable = false
		out.EditableReason = reason
		return out, nil
	}
	raw, err := os.ReadFile(agentAbs)
	if err != nil {
		return ExpertContent{}, ekiterrors.Wrapf(err, "读取 %s/agent.yaml 失败", baseAbs)
	}
	promptRaw, err := os.ReadFile(promptAbs)
	if err != nil {
		return ExpertContent{}, ekiterrors.Wrapf(err, "读取 %s 失败", def.PromptFile)
	}
	out.Content = string(raw)
	out.Prompt = string(promptRaw)
	out.Editable = true
	return out, nil
}

// SetExpertContent 保存角色定义与提示词：校验 → 写盘（原子）→ reload 热生效；
// 写盘或 reload 失败时回滚为原内容（平台留在旧视图可用态）。
func (s *InventorySvc) SetExpertContent(slug, agentYAML, prompt, operator string) (string, error) {
	snap, def, err := s.expertSnapshotDef(slug)
	if err != nil {
		return "", err
	}
	_, agentAbs, promptAbs, reason := s.expertContentPaths(def)
	if reason != "" {
		return "", ekiterrors.NewBadRequestError(reason)
	}
	newDef, err := validateExpertYAML(s.expertsDir, agentYAML, prompt, def.PromptFile)
	if err != nil {
		return "", err
	}
	if newDef.Slug != slug {
		return "", ekiterrors.NewBadRequestError(fmt.Sprintf("slug 不可修改（原 %s，收到 %s）", slug, newDef.Slug))
	}
	if newDef.Kind != agents.KindLLM {
		return "", ekiterrors.NewBadRequestError("kind 不可修改（仅支持编辑 LLM 角色）")
	}
	if newDef.Layer != def.Layer {
		return "", ekiterrors.NewBadRequestError(fmt.Sprintf("layer 不可修改（原 %s，收到 %s）", def.Layer, newDef.Layer))
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	oldAgent, err := os.ReadFile(agentAbs)
	if err != nil {
		return "", ekiterrors.Wrapf(err, "读取原 agent.yaml 失败")
	}
	oldPrompt, err := os.ReadFile(promptAbs)
	if err != nil {
		return "", ekiterrors.Wrapf(err, "读取原提示词失败")
	}
	restore := func() {
		_ = writeFileAtomic(agentAbs, oldAgent)
		_ = writeFileAtomic(promptAbs, oldPrompt)
	}
	if err := writeFileAtomic(agentAbs, []byte(agentYAML)); err != nil {
		return "", ekiterrors.Wrap(err, "写盘失败（文件系统只读？）")
	}
	if err := writeFileAtomic(promptAbs, []byte(prompt)); err != nil {
		restore()
		return "", ekiterrors.Wrap(err, "写盘失败（文件系统只读？）")
	}
	if s.reload != nil {
		// lock-callback：组合根装配为 experts.Reload（专家面独立锁）——不取 inventory.mu。
		if err := s.reload(); err != nil {
			restore()
			if rerr := s.reload(); rerr != nil {
				return "", ekiterrors.NewBadRequestError(fmt.Sprintf(
					"角色已回滚，但重载仍失败（平台可能仍在旧视图）：%v", rerr))
			}
			// 与 CreateExpert 同口径用 400：加载器裁决文本是唯一可诊断信息。
			return "", ekiterrors.NewBadRequestError(fmt.Sprintf(
				"角色已回滚（平台仍在用旧视图），重载失败——多半是新定义不合加载校验：%v", err))
		}
	}
	s.emit(eventExpertUpdated, "info", map[string]any{
		"name": slug, "kind": "update", "pack": snap.Reg.PackOf(slug), "operator": operator,
	})
	return path.Join(strings.TrimSpace(def.BaseDir()), "agent.yaml"), nil
}

// DeleteExpert 删除平台级自定义角色（pack=_shared 的 _shared/<dir> 目录）：
// 目录移入 experts/_trash/（可手工找回）→ reload 热生效；reload 失败移回并返回 400。
// 等领域包角色与平台治理平铺定义（无 agent.yaml 目录）不可删除，避免误删核心包资产。
func (s *InventorySvc) DeleteExpert(slug, operator string) (string, error) {
	snap, def, err := s.expertSnapshotDef(slug)
	if err != nil {
		return "", err
	}
	base := strings.TrimSpace(def.BaseDir())
	if snap.Reg.PackOf(slug) != "_shared" || !strings.HasPrefix(base, "_shared/") ||
		strings.Contains(base, "..") || strings.Contains(base, "\\") {
		return "", ekiterrors.NewBadRequestError("仅平台级自定义角色（_shared/<dir>）支持删除；领域包与平台治理角色不可删除")
	}
	if def.Locked() {
		return "", ekiterrors.NewBadRequestError("基座锁定角色不可删除")
	}
	dirAbs := filepath.Join(s.expertsDir, filepath.FromSlash(base))
	if _, err := os.Stat(filepath.Join(dirAbs, "agent.yaml")); err != nil {
		return "", ekiterrors.NewBadRequestError("该角色不是接口创建的目录角色，不支持删除")
	}
	trashRoot := filepath.Join(s.expertsDir, "_trash")
	trashName := fmt.Sprintf("expert-%s-%d", path.Base(base), time.Now().Unix())
	trashAbs := filepath.Join(trashRoot, trashName)

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(trashRoot, 0o755); err != nil {
		return "", ekiterrors.Wrap(err, "建回收目录失败")
	}
	if err := os.Rename(dirAbs, trashAbs); err != nil {
		return "", ekiterrors.Wrap(err, "移入回收目录失败")
	}
	if s.reload != nil {
		if err := s.reload(); err != nil {
			_ = os.Rename(trashAbs, dirAbs)
			if rerr := s.reload(); rerr != nil {
				return "", ekiterrors.NewBadRequestError(fmt.Sprintf(
					"删除已回滚，但重载仍失败（平台可能仍在旧视图）：%v", rerr))
			}
			return "", ekiterrors.NewBadRequestError(fmt.Sprintf(
				"删除已回滚（平台仍在用旧视图），重载失败：%v", err))
		}
	}
	s.emit(eventExpertDeleted, "info", map[string]any{
		"name": slug, "kind": "delete", "pack": "_shared", "dir": path.Base(base), "operator": operator,
	})
	return path.Join("_trash", trashName), nil
}
