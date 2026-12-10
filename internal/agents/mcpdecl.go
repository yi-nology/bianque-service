// 包声明 MCP server（批次五十三，docs/PLUGIN_CONTAINER_SPEC.md §2.3，对齐 ZCode
// 「插件携带 mcpServers」）：`<pack>/mcp/<server>.yaml` 的可选 `definition` 段声明
// server 的启动定义（command/url/env/credentials…，字段与 conf.MCPServer 对齐）。
// 职责切分：包=定义事实源（随包版本化/升级不丢），conf=激活事实源（同名覆盖、
// 缺省不激活——装包≠开洞；激活须站点 conf 显式 enabled:true）。ToolManifest 的
// 工具面契约语义不变（agentkit LoadToolManifests 忽略未知键，同文件双读互不干扰）。
package agents

import (
	"io/fs"
	"maps"
	"path"
	"sort"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"gopkg.in/yaml.v3"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// MCPDecl 包声明的 MCP server（定义 + 溯源）。
type MCPDecl struct {
	Server  string // server 名（文件名去 .yaml；= conf mcp.servers 键）
	Pack    string // 声明方（"_shared" 或包名）
	Def     conf.MCPServer
	Enabled bool // 定义内 enabled 缺省 false（激活必须 conf 覆盖时为 true 才有意义）
	// WriteTools 写工具治理元数据：这些工具不得出现在 agent.yaml tools.allow，
	// 写操作只能走 changes kind=mcp_tool + 审批（P2）。
	WriteTools []string
}

// LoadMCPDecls 扫描 FS 中全部包级 MCP 声明：`_shared/mcp/` 基线 + 各包 `mcp/` 覆盖。
// 冲突规则与 LoadToolManifests 一致：包整条覆盖 _shared 基线；包间同名按字典序第一个
// 生效 + 警告。目录缺失=零声明（合法）。仅收录带 definition 段的文件（纯契约清单
// 不产生 server 声明）。
func LoadMCPDecls(fsys fs.FS) (map[string]MCPDecl, []string, error) {
	out := map[string]MCPDecl{}
	var warns []string
	adopt := func(dir, owner string, isShared bool) error {
		sub, err := fs.ReadDir(fsys, dir)
		if err != nil {
			return nil // 目录不存在=零声明，合法
		}
		for _, f := range sub {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".yaml") {
				continue
			}
			server := strings.TrimSuffix(f.Name(), ".yaml")
			raw, err := fs.ReadFile(fsys, path.Join(dir, f.Name()))
			if err != nil {
				return err
			}
			var doc struct {
				Definition *conf.MCPServer `yaml:"definition"`
				Enabled    *bool           `yaml:"enabled"`
				WriteTools []string        `yaml:"write_tools"`
			}
			if err := yaml.Unmarshal(raw, &doc); err != nil {
				return err
			}
			if doc.Definition == nil {
				continue // 纯契约清单：不产生 server 声明
			}
			// 定义合法性 fail-fast（批次五十三续，与 boot 期 MCPServer 装配同律——
			// 让坏定义死在 pack-lint/加载期而不是装包后的进程启动）：
			// command 与 url 二选一（都空/都配即错）；url 模式禁凭证引用
			//（凭证平面不覆盖 HTTP 传输，密钥走 headers $ENV）。
			d := doc.Definition
			switch {
			case len(d.Command) > 0 && d.URL != "":
				return ekiterrors.Newf("%s/%s: definition command 与 url 互斥（都配）", owner, f.Name())
			case len(d.Command) == 0 && d.URL == "":
				return ekiterrors.Newf("%s/%s: definition command 与 url 都未配置", owner, f.Name())
			case d.URL != "" && len(d.Credentials) > 0:
				return ekiterrors.Newf("%s/%s: definition url 传输不支持凭证引用（密钥走 headers $ENV）", owner, f.Name())
			}
			if _, dup := out[server]; dup {
				// 包间同名：字典序首个生效（与 LoadToolManifests 一致）；_shared 只补缺
				//（包覆盖基线）。_shared 撞包静默让位，包间冲突警告暴露给人裁决。
				if !isShared {
					warns = append(warns, "MCP 声明跨包重复: "+server+"（字典序首个生效）")
				}
				continue
			}
			enabled := false // 缺省不激活：装包≠开洞，站点 conf enabled:true 才生效
			if doc.Enabled != nil {
				enabled = *doc.Enabled
			}
			writeTools := make([]string, 0, len(doc.WriteTools))
			seenTools := map[string]bool{}
			for _, name := range doc.WriteTools {
				name = strings.TrimSpace(name)
				if name == "" || seenTools[name] {
					continue
				}
				seenTools[name] = true
				writeTools = append(writeTools, name)
			}
			out[server] = MCPDecl{Server: server, Pack: owner, Def: *doc.Definition, Enabled: enabled, WriteTools: writeTools}
		}
		return nil
	}
	// 字典序遍历包（首见生效），_shared 最后只补缺（包覆盖基线）。
	dirs, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, nil, err
	}
	var packs []string
	for _, d := range dirs {
		if d.IsDir() && !strings.HasPrefix(d.Name(), "_") {
			packs = append(packs, d.Name())
		}
	}
	sort.Strings(packs)
	for _, p := range packs {
		if err := adopt(path.Join(p, "mcp"), p, false); err != nil {
			return nil, nil, err
		}
	}
	if err := adopt(path.Join("_shared", "mcp"), "_shared", true); err != nil {
		return nil, nil, err
	}
	return out, warns, nil
}

// EffectiveMCPServers 有效 MCP 配置视图：conf（激活事实源）⊕ 包声明（定义事实源）。
// 同名 conf 覆盖包声明（站点决策优先）；包声明条目 Enabled 置 false（硬关缺省）并
// 带 FromPack 溯源——/health 与清单页可见、日志不噪音，激活后 FromPack 保留。
func EffectiveMCPServers(servers map[string]conf.MCPServer, decls map[string]MCPDecl) map[string]conf.MCPServer {
	out := make(map[string]conf.MCPServer, len(servers)+len(decls))
	maps.Copy(out, servers)
	for name, d := range decls {
		if _, exists := out[name]; exists {
			continue // conf 覆盖包声明
		}
		def := d.Def
		def.FromPack = d.Pack
		off := false
		def.Enabled = &off
		out[name] = def
	}
	return out
}

// ── 治理覆盖解析（批次一百八十七：激活位+凭证绑定 DB 覆盖层）──

// McpOverlay DB 覆盖层行投影（service 从 bq_mcp_toggle 映射；agents 不依赖 model——
// 平铺 struct 过依赖红线）。CredsOverride nil=不覆盖（跟随定义内 credentials）。
type McpOverlay struct {
	PackActivated bool
	CredsOverride []string
}

// ApplyMCPOverlay 治理覆盖：在 EffectiveMCPServers 产物上应用 DB 覆盖层。语义边界：
// ①仅 FromPack 条目受 PackActivated 影响（conf 原生条目激活归 conf，改 etc 重启的
// 刻意摩擦不破）；②激活后 FromPack 溯源保留（清单页/日志可辨来源）；③CredsOverride
// 非 nil 即整体替换定义内 credentials（绑定态单源=DB）；④未知 server 行无操作
// （包卸载后的残留行自然失活，不复活任何东西）。
func ApplyMCPOverlay(servers map[string]conf.MCPServer, overlay map[string]McpOverlay) map[string]conf.MCPServer {
	out := make(map[string]conf.MCPServer, len(servers))
	maps.Copy(out, servers)
	for name, o := range overlay {
		s, ok := out[name]
		if !ok {
			continue
		}
		if s.FromPack != "" {
			on := o.PackActivated
			s.Enabled = &on
		}
		if o.CredsOverride != nil {
			s.Credentials = append([]string(nil), o.CredsOverride...)
		}
		out[name] = s
	}
	return out
}

// StripUndeclaredRefs DB 覆盖引用软化（boot fail-fast 的 DB 侧豁免）：soft 集内
// server 的 credentials 引用类型未声明（包未装/类型下线）时剔除并返回明细——DB 行的
// 生命周期比 conf 宽，坏行不得阻断启动/热换面（温和降级， WARN 由调用方留痕）。
// 非 soft server 一概不动（conf 原生与包声明引用 fail-fast 语义不变）。
func StripUndeclaredRefs(servers map[string]conf.MCPServer, soft map[string]bool, hasType func(string) bool) []string {
	var stripped []string
	for name, s := range servers {
		if !soft[name] || len(s.Credentials) == 0 {
			continue
		}
		kept := make([]string, 0, len(s.Credentials))
		for _, ref := range s.Credentials {
			typ, _, _ := strings.Cut(ref, ":")
			if !hasType(typ) {
				stripped = append(stripped, name+": "+ref+"（类型未声明，覆盖引用已剔除）")
				continue
			}
			kept = append(kept, ref)
		}
		s.Credentials = kept
		servers[name] = s
	}
	return stripped
}
