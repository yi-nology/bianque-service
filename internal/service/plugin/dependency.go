// 依赖闭包与环检测（批598 B，spec 2026-11-18-plugin-market-phase2-design §3）。
//
// 现状与定位：depends_on 此前只做**存在性检查**（missingDependencies，批次四百四十二
// ——技能在不在技能库/MCP 配没配）。本文件在其后追加**第二层**：装/升期闭包解析——
// 从 staged 包声明的 depends_on.skills 出发，「技能 → 哪个包 provides 该技能」→ 该包
// 自身的 depends_on → …… 传递展开；缺提供者（技能无人提供）/ 依赖环（A 需 B 提供的
// 技能、B 需 A 提供的技能）⇒ 结构性不可装，装前拒绝并列出全链路。
//
// # 为什么判定面是「包在位」磁盘目录而不是快照 Metas
//
// 禁用包（bq_plugin.disabled）在 reload 是**整包跳过加载** ⇒ 不出现在快照 Metas 里。
// 装配期依赖的语义是「包在位」（禁用是运行时启停，装上之后管理员随时可启用）⇒
// 唯一同时覆盖「启用+禁用+未登记」三态的在位面是 experts/ 磁盘目录本身：
// 读每个包目录的 pack.yaml（provides/depends_on）；漂移行（登记在、目录无）天然排除
// ——「在位」判据不被幽灵行污染。快照 Metas 是磁盘目录的**子集**（加载成功的那些），
// 语义上被磁盘面覆盖，不再单独并集（spec §3「判定面=快照 Metas」按「包在位」语义
// 落到磁盘面——那是能让「禁用算满足」成立的唯一形态）。
//
// # allow_missing_deps 与闭包层的关系（批598 定案）
//
// 闭包层**尊重** allow_missing_deps：true=跳过闭包拒绝，但 Install/Upgrade 的审计
// Detail 留痕被跳过的链路（skipped_dependency_closure）。理由：allow_missing_deps 的
// 既有语义是「环境前提缺失知情强装」，闭包缺失（提供包不在位/环）同属结构性前提缺失
// ——强装上去运行时必断，但操作者**知情**且审计**留痕**，与第一层强装同一条通道。
// 若闭包层不豁免，同一个标志在两层语义分裂（第一层能强装、第二层不能），运维拿到的
// 是自相矛盾的合同。两层同走一个开关、跳过必留痕——语义不漂移。
//
// # 边界
//
//   - 技能按**名字**匹配（SkillRef.Version 不参与——版本契约由 reload 的
//     ValidateSkillRanges 全量校验把关，闭包层只回答「谁提供」）。
//   - 多提供者取**字典序首个**（确定性）；包自身 provides 的技能=自满足（不递归）。
//   - 环检测=灰集 DFS（路径上再次出现同一提供包）；菱形依赖（两条路到同一包）不是环。
//   - 诊断词表不扩（闭包失败是安装错误面，不是运行时诊断面——与指纹校验同形态）。
//   - **「禁用算满足」是本层语义**：第一层（run.go 注入的 depCheck）按快照技能库
//     （运行时可见性）判技能存在性——禁用提供包的技能不在库里，会先被第一层拒。
//     两层语义边界：第一层答「装上去此刻能不能跑」，本层答「结构上缺不缺包」。
//     禁用前提的实装路径=先启用提供包再装（或 allow_missing_deps 知情强装）。
package plugin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"gopkg.in/yaml.v3"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// DependencyEdge 依赖闭包的一条边（「技能→提供包」映射面）。
//
// missing 边：Skill=被依赖的技能名，RequiredBy=需要它的包（staged 或链上提供包），
// ProviderPack 空（无人提供——ProviderPack 字段保留给「已知候选提供者」语境，
// 当前判定面下 missing 恒空）。
type DependencyEdge struct {
	Skill        string `json:"skill"`
	ProviderPack string `json:"provider_pack,omitempty"`
	RequiredBy   string `json:"required_by,omitempty"`
}

// DependencyError 依赖闭包解析失败（缺提供者 / 依赖环）。
//
// Edges / CyclePath 供测试断言；Error() 是人读文案（列全链路——只说「有冲突」等于
// 让用户自己猜，与 ChainImpactError 同纪律：拒绝必须说清怎么解）。
type DependencyError struct {
	Pack string // 发起解析的 staged 包名
	// Edges 缺失前提边（技能无人提供）。
	Edges []DependencyEdge
	// CyclePath 依赖环链路（首元素重复收尾，形如 [packA, packB, packA]）。
	CyclePath []string
}

func (e *DependencyError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "包 %s 的依赖闭包无法满足：", e.Pack)
	if len(e.Edges) > 0 {
		b.WriteString("缺提供者：")
		for i, edge := range e.Edges {
			if i > 0 {
				b.WriteString("；")
			}
			fmt.Fprintf(&b, "技能 %s（%s 依赖）无任何在位包提供", edge.Skill, edge.RequiredBy)
		}
	}
	if len(e.CyclePath) > 0 {
		if len(e.Edges) > 0 {
			b.WriteString("；")
		}
		fmt.Fprintf(&b, "依赖环 %s（互相依赖的包无法先后安装，须先解除环）",
			strings.Join(e.CyclePath, "→"))
	}
	b.WriteString("。请先安装/解除对应前提包（确认要强制安装请带 allow_missing_deps，将留痕跳过的链路）。")
	return b.String()
}

// Lines 人读链路行（审计 Detail 的 skipped_dependency_closure 用——每行一条独立事实）。
func (e *DependencyError) Lines() []string {
	var out []string
	for _, edge := range e.Edges {
		out = append(out, fmt.Sprintf("技能 %s（%s 依赖）无提供包", edge.Skill, edge.RequiredBy))
	}
	if len(e.CyclePath) > 0 {
		out = append(out, "依赖环 "+strings.Join(e.CyclePath, "→"))
	}
	return out
}

// packHead pack.yaml 的闭包判定头字段（名字/依赖/产出；api_version 由版本门禁消费）。
type packHead struct {
	Name       string
	APIVersion int
	DependsOn  *agents.PackDepends
	Provides   *agents.PackProvides
}

// readPackHead 读包目录 pack.yaml 的头字段。
// 读取/解析失败=错误（调用方按各自语义兜底：闭包面跳过该包、版本门禁硬拒）。
func readPackHead(packDir string) (*packHead, error) {
	raw, err := os.ReadFile(filepath.Join(packDir, "pack.yaml"))
	if err != nil {
		return nil, ekiterrors.Wrap(err, "读取 pack.yaml")
	}
	var mf struct {
		Name       string               `yaml:"name"`
		APIVersion int                  `yaml:"api_version"`
		DependsOn  *agents.PackDepends  `yaml:"depends_on"`
		Provides   *agents.PackProvides `yaml:"provides"`
	}
	if err := yaml.Unmarshal(raw, &mf); err != nil {
		return nil, ekiterrors.Wrap(err, "pack.yaml 解析")
	}
	return &packHead{Name: mf.Name, APIVersion: mf.APIVersion,
		DependsOn: mf.DependsOn, Provides: mf.Provides}, nil
}

// ResolveClosure 从 staged 包目录的 depends_on.skills 出发解析依赖闭包。
//
// 返回：
//   - closure：闭包内确认在位的提供包名（排序；不含 staged 自身）；
//   - missing：缺提供者边；
//   - cycle：依赖环链路（[packA, packB, packA] 形态）；
//   - notes：确定性解析注记（多提供者取舍 / 禁用提供包），供审计与测试断言；
//   - err：missing/cycle 非空时为 *DependencyError。
//
// 解析面缺席（目录不可读等）⇒ 尽力而为放行（nil 集合）——闭包是加强面，真装上去后
// reload 的全量校验矩阵仍按实际内容把关。
func (s *PluginSvc) ResolveClosure(ctx context.Context, packDir string) (closure []string,
	missing []DependencyEdge, cycle []string, notes []string, err error) {
	root, rerr := readPackHead(packDir)
	if rerr != nil || root == nil || root.DependsOn == nil || len(root.DependsOn.Skills) == 0 {
		return nil, nil, nil, nil, nil // 无声明依赖 / 头不可读 ⇒ 无闭包可解（加强面不拦路）
	}
	rootName := root.Name
	if rootName == "" {
		rootName = filepath.Base(packDir)
	}
	w := &closureWalker{
		cat:       s.closureCatalog(rootName, root),
		disabled:  s.disabledPackNames(ctx),
		staged:    rootName,
		closure:   map[string]bool{},
		onPathSet: map[string]bool{},
		done:      map[string]bool{},
	}
	w.walk(rootName, root)
	for name := range w.closure {
		closure = append(closure, name)
	}
	sort.Strings(closure)
	if len(w.missing) > 0 || len(w.cycle) > 0 {
		return closure, w.missing, w.cycle, w.notes,
			&DependencyError{Pack: rootName, Edges: w.missing, CyclePath: w.cycle}
	}
	return closure, nil, nil, w.notes, nil
}

// closureCatalog 闭包判定面：experts/ 磁盘在位包（启用+禁用+未登记一律算在位）∪
// staged 包自身（同名覆盖磁盘旧版——升级场景按新版本的头解析）。磁盘读不到的目录跳过
// （在位判据不被坏目录污染）。
func (s *PluginSvc) closureCatalog(stagedName string, staged *packHead) map[string]*packHead {
	cat := map[string]*packHead{stagedName: staged}
	entries, err := os.ReadDir(s.expertsDir)
	if err != nil {
		return cat
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), "_") {
			continue // 下划线面（_trash/_staging/_shared）不是包
		}
		if e.Name() == stagedName {
			continue // staged 同名覆盖（升级：按新版本解析）
		}
		h, herr := readPackHead(filepath.Join(s.expertsDir, e.Name()))
		if herr != nil {
			continue
		}
		name := h.Name
		if name == "" {
			name = e.Name() // pack.yaml 未声明 name ⇒ 与 stagePack 的缺省同名（目录名）
		}
		cat[name] = h
	}
	return cat
}

// disabledPackNames 包级禁用集（bq_plugin.Disabled=true）——闭包 notes 注明
// 「提供包处于禁用态」用；读失败=空集（注记尽力而为，不拦路）。
func (s *PluginSvc) disabledPackNames(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	rows, err := repo.ListPlugins(ctx, s.db)
	if err != nil {
		return out
	}
	for _, r := range rows {
		if r.Disabled {
			out[r.Name] = true
		}
	}
	return out
}

// closureWalker 闭包 DFS：包 →（依赖技能）→ 提供包 → ……。
// 灰集（onPath）判环、黑集（done）挡菱形重入。
type closureWalker struct {
	cat      map[string]*packHead
	disabled map[string]bool
	staged   string

	closure map[string]bool
	missing []DependencyEdge
	cycle   []string
	notes   []string

	onPath    []string
	onPathSet map[string]bool
	done      map[string]bool
}

func (w *closureWalker) walk(pack string, head *packHead) {
	if w.done[pack] {
		return // 已完全展开（菱形重入——不是环）
	}
	if w.onPathSet[pack] {
		if w.cycle == nil { // 只记首环（链路已足够定位）
			for i, p := range w.onPath {
				if p == pack {
					w.cycle = append(append([]string{}, w.onPath[i:]...), pack)
					break
				}
			}
		}
		return
	}
	w.onPath = append(w.onPath, pack)
	w.onPathSet[pack] = true
	defer func() {
		w.onPath = w.onPath[:len(w.onPath)-1]
		delete(w.onPathSet, pack)
		w.done[pack] = true
	}()

	selfProvides := map[string]bool{}
	if head != nil && head.Provides != nil {
		for _, sk := range head.Provides.Skills {
			selfProvides[sk] = true
		}
	}
	if head != nil && head.DependsOn != nil {
		for _, ref := range head.DependsOn.Skills {
			if ref.Name == "" {
				continue
			}
			if selfProvides[ref.Name] {
				continue // 自满足：声明既是产出又是前提=自洽（staged 与已装包同语义）
			}
			providers := w.providersOf(ref.Name)
			if len(providers) == 0 {
				w.missing = append(w.missing, DependencyEdge{Skill: ref.Name, RequiredBy: pack})
				continue
			}
			if len(providers) > 1 {
				w.notes = append(w.notes, fmt.Sprintf("技能 %s 多包提供（%s），取字典序首个 %s",
					ref.Name, strings.Join(providers, "、"), providers[0]))
			}
			p := providers[0]
			if w.disabled[p] {
				w.notes = append(w.notes, fmt.Sprintf("技能 %s 由已禁用包 %s 提供（装配期在位即满足；运行时启用该包后技能生效）",
					ref.Name, p))
			}
			w.walk(p, w.cat[p])
		}
	}
	if pack != w.staged {
		w.closure[pack] = true
	}
}

// providersOf 技能 → 在位提供包列表（字典序——多提供者取首个的确定性判据）。
// 含 staged 自身：链上提供包依赖 staged 提供的技能 ⇒ 单包装不了（装 A 时 B 不在、
// 装 B 时 A 不在），正是要检的环——不跳过 staged 才能报「环」而不是误报「缺提供者」。
func (w *closureWalker) providersOf(skill string) []string {
	var out []string
	for name, h := range w.cat {
		if h == nil || h.Provides == nil {
			continue
		}
		for _, sk := range h.Provides.Skills {
			if sk == skill {
				out = append(out, name)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

// dependencyErrorOf 从错误链取 *DependencyError（安装接线面用）。
func dependencyErrorOf(err error) *DependencyError {
	var de *DependencyError
	if errors.As(err, &de) {
		return de
	}
	return nil
}
