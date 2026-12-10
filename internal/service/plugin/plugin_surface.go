// 插件工具授权面（供应链透明面，批次四百四十三）。
//
// ⭐ 为什么需要这个面：包被安装时，**装上去的不只是代码，还是一批工具授权**——
// 每个专家的 `tools.allow` 决定它能调哪些 MCP server 的哪些工具；而 `allow: []`
// 在 registry 契约里是「**该 server 全量授予**」。⇒ 单个专家的授权面看不出
// 「这个包整体放开了什么」——per-expert 的最小权限 lint（common/lint.go）看的是
// **单个专家**，包级聚合面此前**没有**。
//
// ⇒ 本面给出**包级聚合**（服务器清单 + 授权条目数 + 破坏性工具），三个去处：
//  1. 插件管理视图（管理员一眼看到「这个包带进了什么」）；
//  2. 安装/升级审计留痕（事后可查「装它那一刻放开了什么」）；
//  3. 未来做「破坏性授权需显式确认」的闸门时，判定面已就位（不必再重算一遍）。
//
// ⚠️ **判定单源**：破坏性工具清单取 `common.DestructiveTools`（与 tools 侧
// serverkit.ReadOnly() 注解同源，对账测试 TestDestructiveToolsMatchManifest 钉住），
// 不在本包自造一份。
package plugin

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
)

// ToolSurface 包的工具授权面（包级聚合）。
type ToolSurface struct {
	// Servers 涉及的 MCP server（去重、升序）。
	Servers []string `json:"servers"`
	// Grants 授权条目数（专家 × server）。
	Grants int `json:"grants"`
	// Tools 具体授权的工具（`server/tool` 形态；`server/*` = 该 server 全量授予）。
	Tools []string `json:"tools"`
	// Destructive 授权面里的**破坏性**工具（`server/tool`；`server/*` = 全量授予且
	// 该 server 含变更面工具——**不可枚举**（allow 为空 = 全量）⇒ 按最坏记）。
	Destructive []string `json:"destructive"`
}

// Empty 无授权面（包未装/快照未就绪/无工具授权）。
func (t *ToolSurface) Empty() bool {
	return t == nil || (t.Grants == 0 && len(t.Tools) == 0)
}

// Summary 一行摘要（审计留痕用；保持短且可读）。
func (t *ToolSurface) Summary() string {
	if t == nil {
		return ""
	}
	return fmt.Sprintf("%d 个 server / %d 条授权 / %d 个变更面工具", len(t.Servers), t.Grants, len(t.Destructive))
}

// ToolSurface 包的工具授权面（从**当前快照**汇总；包未装/快照未就绪 ⇒ 错误）。
//
// ⚠️ 口径：按 `PackMeta.Experts` 取该包的专家清单（与库存面 per-pack 专家映射
// **同一来源**）——不另立口径（`Registry.PackOf` 由装载器写入，单测构造不出，且与
// PackMeta.Experts 是同一趟遍历的两个产物 ⇒ 取其一即可）。
func (s *PluginSvc) ToolSurface(ctx context.Context, name string) (*ToolSurface, error) {
	_ = ctx
	snap := s.store.Load()
	if snap == nil || snap.Reg == nil {
		return nil, ekiterrors.New("包快照未就绪（无法汇总工具授权面）")
	}
	var experts []string
	for _, m := range snap.Metas {
		if m.Name == name {
			experts = m.Experts
			break
		}
	}
	var grants []agents.PackToolGrant
	for _, slug := range experts {
		def, ok := snap.Reg.Get(slug)
		if !ok {
			continue
		}
		if len(def.Tools) == 0 {
			continue
		}
		grants = append(grants, agents.PackToolGrant{Expert: slug, Tools: def.Tools})
	}
	return aggregateToolSurface(grants), nil
}

// aggregateToolSurface 把「专家 × 工具授权」聚合成包级授权面（**两个入口共用**：
// 已装包走快照、暂存包走目录扫描 ⇒ 口径单源）。
//
// ⚠️ `allow` 空 = 该 server **全量授予**（registry 契约）⇒ 工具不可枚举 ⇒ 记
// `server/*`；若该 server 含变更面工具 ⇒ **按最坏**记入变更面（不假装能列全）。
func aggregateToolSurface(grants []agents.PackToolGrant) *ToolSurface {
	out := &ToolSurface{}
	servers := map[string]bool{}
	tools := map[string]bool{}
	destr := map[string]bool{}
	for _, gr := range grants {
		for _, g := range gr.Tools {
			out.Grants++
			servers[g.Server] = true
			if len(g.Allow) == 0 {
				tools[g.Server+"/*"] = true
				if len(common.DestructiveTools[g.Server]) > 0 {
					destr[g.Server+"/*"] = true
				}
				continue
			}
			for _, t := range g.Allow {
				full := g.Server + "/" + t
				tools[full] = true
				if common.DestructiveTools[g.Server][t] {
					destr[full] = true
				}
			}
		}
	}
	out.Servers = sortedKeys(servers)
	out.Tools = sortedKeys(tools)
	out.Destructive = sortedKeys(destr)
	return out
}

// stagedToolSurface **暂存包**的工具授权面（装之前；批次四百四十三）。
//
// 口径与已装包**同一聚合函数**（aggregateToolSurface）⇒ 两个入口不漂移。
// 解析失败 ⇒ 返回 nil（**不拦安装**）：本面是**加强面**，解析不了时不该把安装流堵死
// （真装上去后 reload 的校验矩阵仍会按包的实际内容把关）。
func (s *PluginSvc) stagedToolSurface(packDir string) *ToolSurface {
	grants, err := agents.PackToolGrants(os.DirFS(packDir), ".")
	if err != nil {
		return nil
	}
	return aggregateToolSurface(grants)
}

// sortedKeys 升序取键（视图与审计的稳定输出；map 迭代序随机 ⇒ 必须排）。
func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// surfaceSummaryOf 工具授权面的一行摘要（审计 Detail 用；取不到就空串——审计不该
// 因汇总失败而失败）。
func (s *PluginSvc) surfaceSummaryOf(name string) string {
	surface, err := s.ToolSurface(context.Background(), name)
	if err != nil {
		return ""
	}
	if surface.Empty() {
		return ""
	}
	return strings.TrimSpace(surface.Summary())
}
