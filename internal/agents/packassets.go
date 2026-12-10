// 包资产：knowledge/ 与 render/ 的通用契约（docs/PACK_GUIDE.md 新增 §4.4/§4.5）。
//
// 设计边界：包只声明内容，平台负责消费——
//   - knowledge/manifest.yaml + 文档 frontmatter：安装时物化进全局知识库；
//   - render/charts.yaml：工具结果 → Report.ChartSpec 的确定性映射；
//   - mcp/*.yaml 的 write_tools：写工具治理元数据（不得授予 LLM）。
//
// 本文件只做“读取 + 校验 + 结构化”，不碰文件系统写入、不依赖 service/engine。
package agents

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/pathx"

	"github.com/oekit/pkg/encoding"
	"gopkg.in/yaml.v3"
)

// PackKnowledgeDoc 包内知识文档元数据（正文由同步服务从包目录读取）。
type PackKnowledgeDoc struct {
	Path  string   `json:"path"`  // 相对 knowledge/ 根（slash 形态）
	Title string   `json:"title"` // frontmatter title
	Tags  []string `json:"tags,omitempty"`
	Layer string   `json:"layer"` // upstream|bianque
	Scope string   `json:"scope"` // global（本期唯一合法值）
	Hash  string   `json:"hash"`  // 正文 sha256（升级对账用）
}

// RenderItem 图表条目（pie/bar）。
type RenderItem struct {
	Label string `yaml:"label" json:"label"`
	Value string `yaml:"value" json:"value"`
}

// RenderEvent 时间线事件（timeline）。
type RenderEvent struct {
	Time   string `yaml:"time" json:"time,omitempty"`
	Label  string `yaml:"label" json:"label"`
	Desc   string `yaml:"desc" json:"desc,omitempty"`
	Status string `yaml:"status" json:"status,omitempty"`
}

// RenderNode 拓扑节点（topo）。
type RenderNode struct {
	ID     string `yaml:"id" json:"id"`
	Label  string `yaml:"label" json:"label"`
	Status string `yaml:"status" json:"status,omitempty"`
	Group  string `yaml:"group" json:"group,omitempty"`
}

// RenderEdge 拓扑边（topo）。
type RenderEdge struct {
	From   string `yaml:"from" json:"from"`
	To     string `yaml:"to" json:"to"`
	Label  string `yaml:"label" json:"label,omitempty"`
	Status string `yaml:"status" json:"status,omitempty"`
}

// RenderChart 单条规则的目标图表定义；路径支持受限 JSONPath（见 validRenderPath）。
type RenderChart struct {
	Type        string        `yaml:"type" json:"type"`
	Title       string        `yaml:"title" json:"title"`
	Unit        string        `yaml:"unit" json:"unit,omitempty"`
	Series      string        `yaml:"series" json:"series,omitempty"`
	SeriesLabel string        `yaml:"seriesLabel" json:"series_label,omitempty"`
	PointFormat string        `yaml:"pointFormat" json:"point_format,omitempty"`
	BarValue    string        `yaml:"barValue" json:"bar_value,omitempty"`
	Items       []RenderItem  `yaml:"items" json:"items,omitempty"`
	Events      []RenderEvent `yaml:"events" json:"events,omitempty"`
	Nodes       []RenderNode  `yaml:"nodes" json:"nodes,omitempty"`
	Edges       []RenderEdge  `yaml:"edges" json:"edges,omitempty"`
}

// PackRenderRule 一条工具结果 → 图表的映射规则。
type PackRenderRule struct {
	ID      string      `json:"id"`
	Tool    string      `json:"tool"`
	Foreach string      `json:"foreach,omitempty"`
	Chart   RenderChart `json:"chart"`
}

// knowledgeManifest knowledge/manifest.yaml 契约。
type knowledgeManifest struct {
	APIVersion int    `yaml:"api_version"`
	Pack       string `yaml:"pack"`
	Docs       []struct {
		Path  string `yaml:"path"`
		Layer string `yaml:"layer"`
	} `yaml:"docs"`
}

type knowledgeFrontmatter struct {
	Title string   `yaml:"title"`
	Tags  []string `yaml:"tags"`
	Layer string   `yaml:"layer"`
	Scope string   `yaml:"scope"`
}

type renderManifest struct {
	APIVersion int `yaml:"api_version"`
	Rules      []struct {
		ID    string `yaml:"id"`
		Match struct {
			Tool string `yaml:"tool"`
		} `yaml:"match"`
		Foreach string      `yaml:"foreach"`
		Chart   RenderChart `yaml:"chart"`
	} `yaml:"rules"`
}

// loadPackKnowledge 读取并校验 <pack>/knowledge/；目录缺失=零文档（合法）。
func loadPackKnowledge(fsys fs.FS, pack string) ([]PackKnowledgeDoc, error) {
	root := path.Join(pack, "knowledge")
	if _, err := fs.Stat(fsys, root); err != nil {
		if isNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	raw, err := fs.ReadFile(fsys, path.Join(root, "manifest.yaml"))
	if err != nil {
		return nil, ekiterrors.Wrapf(err, "%s/knowledge/manifest.yaml", pack)
	}
	var manifest knowledgeManifest
	if err := yaml.Unmarshal(raw, &manifest); err != nil {
		return nil, ekiterrors.Wrapf(err, "%s/knowledge/manifest.yaml 解析", pack)
	}
	if manifest.APIVersion != PackAPIVersion {
		return nil, ekiterrors.Newf("%s/knowledge/manifest.yaml api_version=%d 与平台契约 %d 不兼容", pack, manifest.APIVersion, PackAPIVersion)
	}
	if manifest.Pack != "" && manifest.Pack != pack {
		return nil, ekiterrors.Newf("%s/knowledge/manifest.yaml pack=%q 与目录名 %q 不一致", pack, manifest.Pack, pack)
	}
	seen := map[string]bool{}
	out := make([]PackKnowledgeDoc, 0, len(manifest.Docs))
	for _, entry := range manifest.Docs {
		rel := strings.TrimSpace(entry.Path)
		if rel == "" {
			return nil, ekiterrors.Newf("%s/knowledge/manifest.yaml 存在空 path", pack)
		}
		if err := validateRelativePath(rel); err != nil {
			return nil, ekiterrors.Wrapf(err, "%s/knowledge/%s", pack, rel)
		}
		if seen[rel] {
			return nil, ekiterrors.Newf("%s/knowledge 文档重复: %s", pack, rel)
		}
		seen[rel] = true
		content, err := fs.ReadFile(fsys, path.Join(root, rel))
		if err != nil {
			return nil, ekiterrors.Wrapf(err, "%s/knowledge/%s 读取", pack, rel)
		}
		fm, err := parseKnowledgeFrontmatter(pack, rel, content)
		if err != nil {
			return nil, err
		}
		layer := strings.TrimSpace(fm.Layer)
		if layer == "" {
			layer = strings.TrimSpace(entry.Layer)
		}
		if layer == "" {
			return nil, ekiterrors.Newf("%s/knowledge/%s: frontmatter 缺 layer（或 manifest docs.layer）", pack, rel)
		}
		scope := strings.TrimSpace(fm.Scope)
		if scope == "" {
			scope = "global"
		}
		if scope != "global" {
			return nil, ekiterrors.Newf("%s/knowledge/%s: scope=%q 非法（本期仅支持 global）", pack, rel, scope)
		}
		if strings.TrimSpace(fm.Title) == "" {
			return nil, ekiterrors.Newf("%s/knowledge/%s: frontmatter 缺 title", pack, rel)
		}
		out = append(out, PackKnowledgeDoc{
			Path:  rel,
			Title: strings.TrimSpace(fm.Title),
			Tags:  fm.Tags,
			Layer: layer,
			Scope: scope,
			Hash:  encoding.Sha256Hex(content),
		})
	}
	return out, nil
}

// loadPackRenderRules 读取并校验 <pack>/render/charts.yaml；目录缺失=零规则（合法）。
func loadPackRenderRules(fsys fs.FS, pack string) ([]PackRenderRule, error) {
	root := path.Join(pack, "render")
	if _, err := fs.Stat(fsys, root); err != nil {
		if isNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	raw, err := fs.ReadFile(fsys, path.Join(root, "charts.yaml"))
	if err != nil {
		return nil, ekiterrors.Wrapf(err, "%s/render/charts.yaml", pack)
	}
	var manifest renderManifest
	if err := yaml.Unmarshal(raw, &manifest); err != nil {
		return nil, ekiterrors.Wrapf(err, "%s/render/charts.yaml 解析", pack)
	}
	if manifest.APIVersion != PackAPIVersion {
		return nil, ekiterrors.Newf("%s/render/charts.yaml api_version=%d 与平台契约 %d 不兼容", pack, manifest.APIVersion, PackAPIVersion)
	}
	seen := map[string]bool{}
	out := make([]PackRenderRule, 0, len(manifest.Rules))
	for _, item := range manifest.Rules {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			return nil, ekiterrors.Newf("%s/render/charts.yaml 存在空规则 id", pack)
		}
		if seen[id] {
			return nil, ekiterrors.Newf("%s/render/charts.yaml 规则 id 重复: %s", pack, id)
		}
		seen[id] = true
		tool := strings.TrimSpace(item.Match.Tool)
		if tool == "" {
			return nil, ekiterrors.Newf("%s/render/charts.yaml 规则 %s 缺 match.tool", pack, id)
		}
		if err := validateRenderChart(pack, id, item.Foreach, item.Chart); err != nil {
			return nil, err
		}
		out = append(out, PackRenderRule{
			ID:      id,
			Tool:    tool,
			Foreach: strings.TrimSpace(item.Foreach),
			Chart:   item.Chart,
		})
	}
	return out, nil
}

var renderPathRe = regexp.MustCompile(`^\$(\.[A-Za-z_][A-Za-z0-9_]*|\[\d+\]|\[\*\])*$`)

func validRenderPath(value string) bool {
	return renderPathRe.MatchString(strings.TrimSpace(value))
}

func validateRenderPath(pack, id, field, value string, required bool) error {
	value = strings.TrimSpace(value)
	if value == "" {
		if required {
			return ekiterrors.Newf("%s/render/charts.yaml 规则 %s: %s 不能为空", pack, id, field)
		}
		return nil
	}
	if strings.HasPrefix(value, "$") && !validRenderPath(value) {
		return ekiterrors.Newf("%s/render/charts.yaml 规则 %s: %s 路径非法 %q", pack, id, field, value)
	}
	return nil
}

func validateRenderChart(pack, id, foreach string, chart RenderChart) error {
	if err := validateRenderPath(pack, id, "foreach", foreach, false); err != nil {
		return err
	}
	switch chart.Type {
	case "bar", "line", "pie", "timeline", "topo":
	default:
		return ekiterrors.Newf("%s/render/charts.yaml 规则 %s: type=%q 非法（bar|line|pie|timeline|topo）", pack, id, chart.Type)
	}
	if err := validateRenderPath(pack, id, "title", chart.Title, true); err != nil {
		return err
	}
	if err := validateRenderPath(pack, id, "unit", chart.Unit, false); err != nil {
		return err
	}
	if err := validateRenderPath(pack, id, "series", chart.Series, false); err != nil {
		return err
	}
	if err := validateRenderPath(pack, id, "seriesLabel", chart.SeriesLabel, false); err != nil {
		return err
	}
	switch chart.PointFormat {
	case "", "raw", "unix_ms", "unix_s":
	default:
		return ekiterrors.Newf("%s/render/charts.yaml 规则 %s: pointFormat=%q 非法", pack, id, chart.PointFormat)
	}
	switch chart.BarValue {
	case "", "last", "avg", "max", "min":
	default:
		return ekiterrors.Newf("%s/render/charts.yaml 规则 %s: barValue=%q 非法", pack, id, chart.BarValue)
	}
	for i, item := range chart.Items {
		if err := validateRenderPath(pack, id, fmt.Sprintf("items[%d].label", i), item.Label, true); err != nil {
			return err
		}
		if err := validateRenderPath(pack, id, fmt.Sprintf("items[%d].value", i), item.Value, true); err != nil {
			return err
		}
	}
	for i, event := range chart.Events {
		for field, value := range map[string]string{
			"time": event.Time, "label": event.Label, "desc": event.Desc, "status": event.Status,
		} {
			if err := validateRenderPath(pack, id, fmt.Sprintf("events[%d].%s", i, field), value, field == "label"); err != nil {
				return err
			}
		}
	}
	for i, node := range chart.Nodes {
		if err := validateRenderPath(pack, id, fmt.Sprintf("nodes[%d].id", i), node.ID, true); err != nil {
			return err
		}
		if err := validateRenderPath(pack, id, fmt.Sprintf("nodes[%d].label", i), node.Label, true); err != nil {
			return err
		}
		for field, value := range map[string]string{"status": node.Status, "group": node.Group} {
			if err := validateRenderPath(pack, id, fmt.Sprintf("nodes[%d].%s", i, field), value, false); err != nil {
				return err
			}
		}
	}
	for i, edge := range chart.Edges {
		if err := validateRenderPath(pack, id, fmt.Sprintf("edges[%d].from", i), edge.From, true); err != nil {
			return err
		}
		if err := validateRenderPath(pack, id, fmt.Sprintf("edges[%d].to", i), edge.To, true); err != nil {
			return err
		}
		for field, value := range map[string]string{"label": edge.Label, "status": edge.Status} {
			if err := validateRenderPath(pack, id, fmt.Sprintf("edges[%d].%s", i, field), value, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func parseKnowledgeFrontmatter(pack, rel string, content []byte) (knowledgeFrontmatter, error) {
	var fm knowledgeFrontmatter
	text := strings.ReplaceAll(string(content), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return fm, ekiterrors.Newf("%s/knowledge/%s: 缺少 frontmatter（--- 开头）", pack, rel)
	}
	rest := text[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return fm, ekiterrors.Newf("%s/knowledge/%s: frontmatter 未闭合", pack, rel)
	}
	if err := yaml.Unmarshal([]byte(rest[:end]), &fm); err != nil {
		return fm, ekiterrors.Wrapf(err, "%s/knowledge/%s frontmatter 解析", pack, rel)
	}
	return fm, nil
}

func validateRelativePath(rel string) error {
	// 归一口径单源 = pathx.SanitizeRelStrict；clean==rel 额外约束「无冗余段」。
	if clean, ok := pathx.SanitizeRelStrict(rel); !ok || clean != rel {
		return ekiterrors.New("路径必须是不含 . / .. 的相对 slash 路径")
	}
	return nil
}

func isNotExist(err error) bool {
	return errors.Is(err, fs.ErrNotExist)
}

// loadAssets 读取全部已装载包的 knowledge/render 资产，并回填 PackMeta 计数。
func (l *packLoader) loadAssets(fsys fs.FS) (map[string][]PackKnowledgeDoc, map[string][]PackRenderRule, error) {
	knowledge := map[string][]PackKnowledgeDoc{}
	rules := map[string][]PackRenderRule{}
	for i := range l.metas {
		meta := &l.metas[i]
		docs, err := loadPackKnowledge(fsys, meta.Dir)
		if err != nil {
			return nil, nil, err
		}
		if len(docs) > 0 {
			knowledge[meta.Name] = docs
			meta.KnowledgeDocs = len(docs)
		}
		packRules, err := loadPackRenderRules(fsys, meta.Dir)
		if err != nil {
			return nil, nil, err
		}
		if len(packRules) > 0 {
			rules[meta.Name] = packRules
			meta.RenderRules = len(packRules)
		}
	}
	return knowledge, rules, nil
}

// applyWriteTools 汇总包声明写工具：server → tools，并回填 PackMeta 治理展示字段。
func applyWriteTools(metas []PackMeta, decls map[string]MCPDecl) map[string][]string {
	out := map[string][]string{}
	for server, decl := range decls {
		if len(decl.WriteTools) == 0 {
			continue
		}
		out[server] = decl.WriteTools
		for i := range metas {
			if metas[i].Name != decl.Pack {
				continue
			}
			for _, tool := range decl.WriteTools {
				if !slices.Contains(metas[i].WriteTools, tool) {
					metas[i].WriteTools = append(metas[i].WriteTools, tool)
				}
			}
		}
	}
	return out
}

// validateWriteToolGrants 写工具不得授予 LLM：写操作只能走 changes 编目 + 审批。
func validateWriteToolGrants(defs []*AgentDef, decls map[string]MCPDecl) error {
	for _, def := range defs {
		for _, grant := range def.Tools {
			decl, ok := decls[grant.Server]
			if !ok {
				continue
			}
			for _, tool := range grant.Allow {
				if slices.Contains(decl.WriteTools, tool) {
					return ekiterrors.Newf("%s: 写工具 %s/%s 不得授予 LLM（写操作走 changes 编目+审批）", def.Slug, grant.Server, tool)
				}
			}
		}
	}
	return nil
}

// indexRenderRules 把 pack → rules 拍平成 tool → rules（runner 按工具名查）。
func indexRenderRules(byPack map[string][]PackRenderRule) map[string][]PackRenderRule {
	out := map[string][]PackRenderRule{}
	for _, rules := range byPack {
		for _, rule := range rules {
			out[rule.Tool] = append(out[rule.Tool], rule)
		}
	}
	return out
}
