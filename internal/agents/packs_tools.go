// packs_tools.go 包级工具授权面的**解析面**（批次四百四十三：供应链透明的「装之前」半边）。
//
// 为什么不经全量装载：装载要跑完整校验矩阵（跨包路由冲突 / 引用闭包锁 / 平台链必需
// 成员），而**单包在暂存态未必能独立通过**（它可能依赖别的包的技能）⇒ 拿不到「装之前」
// 的面；而安装闸要的正是装之前的面。
// ⇒ 本文件只做一件事：**从包目录里读出每个专家声明了哪些工具授权**。
//
// ⚠️ 布局知识与 loadPack **同源**（同一包布局：<pack>/<subdir>/agent.yaml；非专家目录
// 的跳过名单也在此逐条对齐）——不复刻第二份遍历规则。
package agents

import (
	"io/fs"
	"path"

	ekiterrors "github.com/oekit/pkg/errors"

	"gopkg.in/yaml.v3"
)

// PackToolGrant 一个专家的工具授权（slug + 声明的授权条目）。
type PackToolGrant struct {
	// Expert 专家 slug（agent.yaml 的 slug 字段；缺省=目录名）。
	Expert string
	// Tools 工具授权条目（原样：server + allow + min_version）。
	Tools []ToolGrant
}

// PackToolGrants 读包的**工具授权面**（只解析 agent.yaml 的 tools 段）。
//
// 语义：
//   - 只扫 `<pack>/<subdir>/agent.yaml`（与 loadPack 同一布局；非专家目录按同一名单跳过）；
//   - **缺 agent.yaml 的子目录跳过**（不报错）——本函数是**辅助面**（不是装载面），
//     装载期的「专家目录必须有 agent.yaml」判定仍归 loadPack；
//   - agent.yaml **解析失败即报错**（内容坏了就该说，不静默放过）。
func PackToolGrants(fsys fs.FS, pack string) ([]PackToolGrant, error) {
	subDirs, err := fs.ReadDir(fsys, pack)
	if err != nil {
		return nil, ekiterrors.Wrapf(err, "读包目录 %s", pack)
	}
	var out []PackToolGrant
	for _, d := range subDirs {
		if !d.IsDir() {
			continue
		}
		switch d.Name() {
		case "skills", "mcp", "credentials", "changes":
			continue // 非专家目录（名单与 loadPack 同源）
		}
		baseDir := path.Join(pack, d.Name())
		raw, err := fs.ReadFile(fsys, path.Join(baseDir, "agent.yaml"))
		if err != nil {
			continue // 非专家目录（无 agent.yaml）⇒ 跳过（判定面在 loadPack）
		}
		def := &AgentDef{}
		if err := yaml.Unmarshal(raw, def); err != nil {
			return nil, ekiterrors.Wrapf(err, "%s/agent.yaml 解析", baseDir)
		}
		if len(def.Tools) == 0 {
			continue
		}
		expert := def.Slug
		if expert == "" {
			expert = d.Name()
		}
		out = append(out, PackToolGrant{Expert: expert, Tools: def.Tools})
	}
	return out, nil
}
