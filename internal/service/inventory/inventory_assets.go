// inventory_assets.go — 专家/领域包创建（落盘 + 热生效）。
//
// 与 CreateSkill 的**刻意差异**：reload 失败时**回滚**（删掉刚写的产物）。
// 理由：专家/包的加载失败是**整包级**的（LoadExperts 对解析错误硬失败）⇒ 一个写坏的
// agent.yaml 会让整包装载失败 ⇒ **平台起不来**，不是"这条专家不准"。
// CreateSkill 的"已写入但重载失败（下次 reload 生效）"对技能成立（失败只影响该技能
// 自身），对专家/包不成立——半残资产留在盘上，下次 reload 照样失败，平台持续不可用。
// ⇒ 这里把平台放回可用态：删掉本次新建物 + 明确报错（不留半成品）。
package inventory

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
)

// 资产创建事件（harness eventbus 未提供 expert/pack 创建事件；仓内独立常量，
// 审计按类型过滤用）。
const (
	eventExpertCreated = "expert_created"
	eventExpertUpdated = "expert_updated"
	eventExpertDeleted = "expert_deleted"
	eventPackCreated   = "pack_created"
)

// expertDirRe 专家目录名规范（kebab-case）：专家落在包下一级子目录，目录名与
// agent.yaml 里的全局 slug 解耦（加载期按目录读文件、slug 是文件内声明）。
var expertDirRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

// expertLayerRe 专家层合法值（与 agents.AgentDef 的 layer 语义一致）。
var expertLayerRe = regexp.MustCompile(`^(primary|flow|expert|support|governance)$`)

// expertKindRe 专家类型合法值。
var expertKindRe = regexp.MustCompile(`^(engine|llm|stub)$`)

// validateExpertYAML 专家内容校验单源（CreateExpert / SetExpertContent 共用）：
// 解析到加载器同源结构体并校验必填项/枚举/路由分组。promptFileName 非空时要求
// prompt_file 与之相等（创建=prompt.md；编辑=原值不可变，防改写指向共享 prompt）。
func validateExpertYAML(expertsDir, agentYAML, prompt, promptFileName string) (agents.AgentDef, error) {
	// 内容同源校验：yaml.Unmarshal 到 agents 包的结构体（加载器同一套类型）——
	// 校验器与加载器不同源 ⇒ 草稿能过校验、落盘却装载失败。
	var def agents.AgentDef
	if err := yaml.Unmarshal([]byte(agentYAML), &def); err != nil {
		return agents.AgentDef{}, ekiterrors.NewBadRequestError("agent.yaml 解析失败: " + err.Error())
	}
	var route agents.RouteEntry
	if err := yaml.Unmarshal([]byte(agentYAML), &route); err != nil {
		return agents.AgentDef{}, ekiterrors.NewBadRequestError("agent.yaml 路由段解析失败: " + err.Error())
	}
	if strings.TrimSpace(def.Slug) == "" {
		return agents.AgentDef{}, ekiterrors.NewBadRequestError("agent.yaml 缺少 slug")
	}
	if strings.HasPrefix(def.Slug, "workflow/") {
		return agents.AgentDef{}, ekiterrors.NewBadRequestError("agent.yaml 的 slug 不得占用 workflow/ 保留命名空间: " + def.Slug)
	}
	if strings.TrimSpace(def.Name) == "" {
		return agents.AgentDef{}, ekiterrors.NewBadRequestError("agent.yaml 缺少 name")
	}
	if !expertLayerRe.MatchString(def.Layer) {
		return agents.AgentDef{}, ekiterrors.NewBadRequestError("agent.yaml 的 layer 非法（primary|flow|expert|support|governance）: " + def.Layer)
	}
	if !expertKindRe.MatchString(def.Kind) {
		return agents.AgentDef{}, ekiterrors.NewBadRequestError("agent.yaml 的 kind 非法（engine|llm|stub）: " + def.Kind)
	}
	if def.Kind == "llm" {
		if strings.TrimSpace(def.PromptFile) == "" {
			return agents.AgentDef{}, ekiterrors.NewBadRequestError("kind=llm 必须声明 prompt_file")
		}
		// prompt_file 指向的文件必须真的落盘——加载期 resolveAsset 找不到就整包装载失败。
		// 创建只写 prompt.md；编辑只写回原提示词文件（二者都不允许改指向）。
		if promptFileName != "" && def.PromptFile != promptFileName {
			return agents.AgentDef{}, ekiterrors.NewBadRequestError("prompt_file 只支持 " + promptFileName + "（本次只落盘这一个提示文件）: " + def.PromptFile)
		}
	}
	if strings.TrimSpace(prompt) == "" {
		return agents.AgentDef{}, ekiterrors.NewBadRequestError("专家提示正文为空")
	}
	if strings.TrimSpace(route.RoutePriority) == "" {
		return agents.AgentDef{}, ekiterrors.NewBadRequestError("agent.yaml 缺少 route_priority（专家无路由入口则派发不到）")
	}
	// route_group 必须在平台合法分组清单内（加载期同一份清单）——非法值会让**整包**
	// 加载失败 ⇒ 平台起不来。落盘前拦下并说清合法值（加载期才发现时，报错会退化成
	// 「重载失败」，用户看不到真因——这正是实测踩到的形态）。
	if groups := agents.RouteGroups(expertsDir); len(groups) > 0 {
		if route.RouteGroup != "-" && !slices.Contains(groups, route.RouteGroup) {
			return agents.AgentDef{}, ekiterrors.NewBadRequestError(fmt.Sprintf(
				"agent.yaml 的 route_group 非法 %q（合法值：%s）", route.RouteGroup, strings.Join(groups, "、")))
		}
	}
	return def, nil
}

// CreateExpert 新建专家：experts/<pack>/<dir>/agent.yaml + prompt.md → reload 热生效。
//
// 校验序列（先纯参数、再内容、最后文件系统）：格式校验全部先于任何 Join/Stat，
// 路径遍历（../、/、\）天然被拒。
func (s *InventorySvc) CreateExpert(pack, dir, agentYAML, prompt, operator string) (slug string, path string, err error) {
	if pack != "_shared" && !packNameRe.MatchString(pack) {
		return "", "", ekiterrors.NewBadRequestError(fmt.Sprintf("领域包名非法（%s 或 _shared）: %q", packNameRe.String(), pack))
	}
	if !expertDirRe.MatchString(dir) {
		return "", "", ekiterrors.NewBadRequestError(fmt.Sprintf("专家目录名非法（%s）: %q", expertDirRe.String(), dir))
	}
	def, err := validateExpertYAML(s.expertsDir, agentYAML, prompt, "prompt.md")
	if err != nil {
		return "", "", err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	// 归属包必须存在（有 pack.yaml）或为 _shared 共享目录。
	if pack == "_shared" {
		if _, err := os.Stat(filepath.Join(s.expertsDir, "_shared")); err != nil {
			return "", "", ekiterrors.NewNotFoundError("_shared 目录不存在")
		}
	} else {
		if _, err := os.Stat(filepath.Join(s.expertsDir, pack, "pack.yaml")); err != nil {
			return "", "", ekiterrors.NewNotFoundError(fmt.Sprintf("领域包 %q 不存在（缺 pack.yaml）", pack))
		}
	}
	dirAbs := filepath.Join(s.expertsDir, pack, dir)
	if _, err := os.Stat(dirAbs); err == nil {
		return "", "", ekiterrors.NewConflictError(fmt.Sprintf("目标目录已存在: %s", filepath.ToSlash(filepath.Join(pack, dir))))
	}
	if err := os.MkdirAll(dirAbs, 0o755); err != nil {
		return "", "", ekiterrors.Wrap(err, "建目录失败")
	}
	agentPath := filepath.Join(dirAbs, "agent.yaml")
	promptPath := filepath.Join(dirAbs, "prompt.md")
	if err := writeFileAtomic(agentPath, []byte(agentYAML)); err != nil {
		_ = os.RemoveAll(dirAbs)
		return "", "", ekiterrors.Wrap(err, "写盘失败（文件系统只读？）")
	}
	if err := writeFileAtomic(promptPath, []byte(prompt)); err != nil {
		_ = os.RemoveAll(dirAbs)
		return "", "", ekiterrors.Wrap(err, "写盘失败（文件系统只读？）")
	}
	if s.reload != nil {
		// lock-callback: safe 组合根装配为 `experts.Reload`（专家面独立锁）——不取
		// inventory.mu（与 CreateSkill 同款）。
		if err := s.reload(); err != nil {
			// 回滚：本次新建物删干净，让平台留在可用态（半残专家留在盘上 ⇒
			// 下次 reload 照样整包失败 ⇒ 平台持续不可用）。
			_ = os.RemoveAll(dirAbs)
			// ⚠️ 用 400 而不是 500：重载失败几乎总是**新资产不合加载校验**（用户可修），
			// 且加载器的裁决文本是唯一可诊断信息——拍平成 "internal server error"
			// 会把真因丢掉（实测踩过：route_group 非法 ⇒ 用户只看到 500）。
			return "", "", ekiterrors.NewBadRequestError(fmt.Sprintf(
				"专家已回滚（平台仍在用旧视图），但重载失败——多半是新资产不合加载校验：%v", err))
		}
	}
	s.emit(eventExpertCreated, "info", map[string]any{
		"name": def.Slug, "kind": "create", "pack": pack, "dir": dir, "operator": operator,
	})
	return def.Slug, filepath.ToSlash(filepath.Join(pack, dir, "agent.yaml")), nil
}

// CreatePack 新建领域包：experts/<name>/pack.yaml + CHANGELOG.md → reload 热生效。
//
// 新包的 provides 留空（专家与技能要单独创建后再登记）——provides 引用不存在的资产
// 会在加载期出问题，故这里只落包壳。
func (s *InventorySvc) CreatePack(name, content, operator string) (string, error) {
	if !packNameRe.MatchString(name) {
		return "", ekiterrors.NewBadRequestError(fmt.Sprintf("包名非法（%s）: %q", packNameRe.String(), name))
	}
	var manifest agents.PackManifest
	if err := yaml.Unmarshal([]byte(content), &manifest); err != nil {
		return "", ekiterrors.NewBadRequestError("pack.yaml 解析失败: " + err.Error())
	}
	if manifest.APIVersion != 1 {
		return "", ekiterrors.NewBadRequestError(fmt.Sprintf("pack.yaml 的 api_version 必须是 1（收到 %d）", manifest.APIVersion))
	}
	if strings.TrimSpace(manifest.Version) == "" {
		return "", ekiterrors.NewBadRequestError("pack.yaml 缺少 version")
	}
	if strings.TrimSpace(manifest.Description) == "" {
		return "", ekiterrors.NewBadRequestError("pack.yaml 缺少 description")
	}
	// 名字以路径参数为准（目录名=包名）；内容里的 name 不一致时按参数改写——
	// 目录名与 manifest.name 不一致会让名册展示与加载对不上号。
	manifest.Name = name
	// provides 留空：新包刚建出来还没有任何专家/技能，声明不存在的产出是自找麻烦。
	manifest.Provides = nil
	// changelog 字段指向包内相对路径；字段声明了 CHANGELOG.md 就必须真的有这个文件
	// （展示字段指向缺失文件＝页面读到空引用）。**必须在 marshal 之前定稿**——
	// 先写 pack.yaml 再补字段，落盘的 manifest 里的 changelog 是空的（顺序坑）。
	if manifest.Changelog == "" {
		manifest.Changelog = "CHANGELOG.md"
	}
	out, err := yaml.Marshal(manifest)
	if err != nil {
		return "", ekiterrors.Wrap(err, "pack.yaml 生成失败")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	dirAbs := filepath.Join(s.expertsDir, name)
	if _, err := os.Stat(dirAbs); err == nil {
		return "", ekiterrors.NewConflictError(fmt.Sprintf("目标目录已存在: %s", filepath.ToSlash(name)))
	}
	if err := os.MkdirAll(dirAbs, 0o755); err != nil {
		return "", ekiterrors.Wrap(err, "建目录失败")
	}
	manifestPath := filepath.Join(dirAbs, "pack.yaml")
	if err := writeFileAtomic(manifestPath, out); err != nil {
		_ = os.RemoveAll(dirAbs)
		return "", ekiterrors.Wrap(err, "写盘失败（文件系统只读？）")
	}
	// changelog 字段已在 marshal 前定稿（此处只落它指向的那个文件）。
	if err := writeFileAtomic(filepath.Join(dirAbs, filepath.FromSlash(manifest.Changelog)),
		[]byte(packChangelogFirst(name, manifest.Version))); err != nil {
		_ = os.RemoveAll(dirAbs)
		return "", ekiterrors.Wrap(err, "写盘失败（文件系统只读？）")
	}
	if s.reload != nil {
		// lock-callback: safe 组合根装配为 `experts.Reload`（专家面独立锁）——不取
		// inventory.mu；批次五十三撤销共享互斥后两服务锁互不相干。
		if err := s.reload(); err != nil {
			_ = os.RemoveAll(dirAbs)
			return "", ekiterrors.NewBadRequestError(fmt.Sprintf(
				"包已回滚（平台仍在用旧视图），但重载失败——多半是新资产不合加载校验：%v", err))
		}
	}
	s.emit(eventPackCreated, "info", map[string]any{
		"name": name, "kind": "create", "version": manifest.Version, "operator": operator,
	})
	return filepath.ToSlash(filepath.Join(name, "pack.yaml")), nil
}

// packChangelogFirst 包首版变更日志（manifest.changelog 指向的文件必须有内容）。
func packChangelogFirst(name, version string) string {
	return fmt.Sprintf("# %s 变更日志\n\n## %s\n\n- 初始版本（平台创建）。\n", name, version)
}
