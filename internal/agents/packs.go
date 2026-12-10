// 领域包加载器（平台化：专家=外置内容包，spec §2/§3）。
// 目录契约：experts 根下 _shared/（全局配置+平台级 def+共享 prompt 段）+ 各领域包目录
// （pack.yaml + disambiguation.yaml + N 个专家子目录 agent.yaml[+prompt.md+ui.yaml]）。
// 校验铁律：api_version 门、路径逃逸拦截、workflow/ 保留命名空间、跨包冲突分层判定
// （同层失败/跨层警告）、消歧 keyword 跨包唯一、引用闭包锁、注册即授权（主调度器 allow 边）。
// 文件分工：契约类型/平台 slug 单源=packs_types.go；装载主流程与分段=packs_load.go；
// 本文件收 _shared 可选外置资产装载（硬规则/归一词表/灵魂段/环境速查）与路由词判重单源。
package agents

import (
	"errors"
	"io/fs"
	"path"
	"regexp"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"gopkg.in/yaml.v3"

	"github.com/oagentkit/agent/clarify"
)

// loadOpts LoadExperts 装载选项（variadic 保持既有调用点零改动）。
type loadOpts struct {
	disabledPacks map[string]bool // 包级禁用（批次五十三市场运行时）：整包跳过加载
	graphBudget   GraphBudget     // 图模型校验预算（批次四百二十；零值=缺省常量）
}

// WithGraphBudget 图模型校验预算（批次四百二十）：包链装载期的图级校验与控制台
// 模板保存期、引擎执行期**共用同一份**预算（conf chain.max_graph_nodes/
// max_graph_depth）。零值=用 agents 包缺省常量。
func WithGraphBudget(b GraphBudget) LoadOption {
	return func(o *loadOpts) { o.graphBudget = b }
}

// LoadOption 装载选项函数。
type LoadOption func(*loadOpts)

// WithDisabledPacks 包级禁用集（bq_plugin.disabled）：跳过的包整体不进组件流
// （专家/技能/链/契约清单/MCP 声明一并消失——技能库与清单按包前缀过滤不了，
// 故这里的语义是「禁用包的资产不参与校验与注入」；跨包引用被禁包 = 引用失败，
// 由既有校验暴露，属治理预期）。
func WithDisabledPacks(names map[string]bool) LoadOption {
	return func(o *loadOpts) { o.disabledPacks = names }
}

// kwFirst 关键词首登记录（跨包冲突分层判定用）。
type kwFirst struct{ prio, pack string }

// registerRouteKeyword 路由词/症状的跨包冲突分层判定单源（spec §2.2）：首见登记；
// 同层重复→真歧义校验失败，跨层→警告高优先级胜出。kwOwner 跨条目累积；dgs 追加
// 诊断。两处语义变体刻意不走此函数：_shared 只查同层失败不写 owner（兜底目录不参与
// 竞争）、WithExtraEntries 按既有条目列表扫描（非 kwOwner 累积面）。
func registerRouteKeyword(kwOwner map[string]kwFirst, kw, pack, prio string, dgs *diagSink) error {
	first, hit := kwOwner[kw]
	if !hit {
		kwOwner[kw] = kwFirst{prio: prio, pack: pack}
		return nil
	}
	if first.pack == pack {
		return nil
	}
	if first.prio == prio {
		return ekiterrors.Newf("关键词/症状 %q 在 %s 与 %s 同优先级 %s 重复（真歧义，校验失败）", kw, first.pack, pack, prio)
	}
	dgs.warn(DiagRouteKeywordCrossLayer, pack, "关键词/症状 %q 跨层重复（%s@%s 与 %s@%s），高优先级胜出", kw, first.pack, first.prio, pack, prio)
	return nil
}

// readSharedOptional 读 _shared 下可选文本资产：缺失返回空串（各面落内置基座/零值），
// 读失败（权限等）即报错——半份配置不允许静默降级。
func readSharedOptional(fsys fs.FS, rel string) (string, error) {
	raw, err := fs.ReadFile(fsys, rel)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return "", ekiterrors.Wrapf(err, "读取 %s", rel)
	}
	return string(raw), nil
}

// loadHardRules 读取 _shared/hard_rules.yaml（治理硬规则外置面）。文件缺失返回 nil
// （RoutingTable.EffectiveHardRules 落到内置基座）；存在但解析失败即报错（fail-fast，
// 拒绝半份处置意图词表静默上线）。
func loadHardRules(fsys fs.FS) ([]HardRule, error) {
	raw, err := readSharedOptional(fsys, path.Join("_shared", "hard_rules.yaml"))
	if err != nil {
		return nil, err
	}
	var doc struct {
		HardRules []HardRule `yaml:"hard_rules"`
	}
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		return nil, ekiterrors.Wrap(err, "_shared/hard_rules.yaml 解析")
	}
	return doc.HardRules, nil
}

// loadTermMap 读取 _shared/term_map.yaml（输入标准化词表外置面）。加载内核已沉淀
// agentkit/clarify（v0.9.7：缺文件=零词表零行为；存在但解析失败即报错，fail-fast
// 拒绝半份归一词表静默上线），此处只固化路径约定。
func loadTermMap(fsys fs.FS) ([]TermEntry, error) {
	return clarify.LoadVocab(fsys, path.Join("_shared", "term_map.yaml"))
}

// loadSoulOverride 读取 _shared/prompts/soul.md（平台灵魂段外置覆盖面）。文件缺失返回
// 空串（Registry.Soul 落到内置基座 DefaultSoul）；存在则为整段覆盖——剥离 HTML 注释后
// 空白同样视为未覆盖（模板态不产生注入）。
func loadSoulOverride(fsys fs.FS) (string, error) {
	raw, err := readSharedOptional(fsys, path.Join("_shared", "prompts", "soul.md"))
	if err != nil {
		return "", err
	}
	return stripHTMLComments(raw), nil
}

// loadEnvNotes 读取 _shared/env-notes.md（环境事实速查：部署侧静态备注，防把已知固化
// 现象误判为故障）。文件缺失或剥离注释后为空=未配置（运行时不注入）；读失败即报错。
func loadEnvNotes(fsys fs.FS) (string, error) {
	raw, err := readSharedOptional(fsys, path.Join("_shared", "env-notes.md"))
	if err != nil {
		return "", err
	}
	return stripHTMLComments(raw), nil
}

// htmlCommentRe HTML 注释块（含跨行）：模板说明与用户注释不进提示词。
var htmlCommentRe = regexp.MustCompile(`(?s)<!--.*?-->`)

// stripHTMLComments 剥离 HTML 注释块并去首尾空白。
func stripHTMLComments(s string) string {
	return strings.TrimSpace(htmlCommentRe.ReplaceAllString(s, ""))
}
