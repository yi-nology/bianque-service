// 加载产物容器（批次五十三，对标 ZCode PluginLoadOutcome）：一次领域包发现 =
// 一份纯数据组件流 + 结构化诊断。service/engine 只消费 LoadOutcome，不感知逐包
// 解析过程；磁盘→组件的单向装配（含技能库与契约清单）全部收口在 LoadExperts。
package agents

import (
	"fmt"

	"github.com/oagentkit/skillkit/pack"

	"git.enjoye.top/enjoydream/bianque/internal/skills"
)

// 诊断码（loader 级；service 层校验告警统一落 DiagContractWarning）。
// error 级问题不走 Diagnostic——LoadExperts 以 error fail-fast 返回（治理铁律），
// 这里只承载不阻断加载的警告。
const (
	DiagRouteKeywordCrossLayer  = "route_keyword_cross_layer"  // 路由词/症状跨层重复，高优先级胜出
	DiagSkillRefOptionalDropped = "skill_ref_optional_dropped" // optional 技能缺失，从有效集剔除
	DiagVerdictJudgeGrant       = "verdict_judge_grant"        // 包链顶自动授予合议派发边
	DiagClosureAutoLock         = "closure_auto_lock"          // 平台治理节点自动锁定
	DiagContractWarning         = "contract_warning"           // service 层契约校验告警（对账/版本区间/依赖）
	DiagChainSkillUnattached    = "chain_skill_unattached"     // 链钉技能未挂步骤专家技能集（治理对齐提示，不阻断）
)

// Diagnostic 结构化诊断（对齐 ZCode 诊断码协议：单条可定位、可渲染、可过滤）。
type Diagnostic struct {
	Code     string `json:"code"`
	Severity string `json:"severity"` // 当前恒 warning（error 走 fail-fast 返回值）
	Pack     string `json:"pack,omitempty"`
	Message  string `json:"message"`
}

// LoadOutcome 领域包一次发现的全部产物（组件流；运行时唯一消费契约）。
type LoadOutcome struct {
	Reg       *Registry
	Table     *RoutingTable
	Metas     []PackMeta
	Chains    map[string]*ChainDef
	Skills    *skills.Library               // 技能库（随包热替换；引用校验与注入同源）
	Manifests map[string]*pack.ToolManifest // MCP 工具面契约清单（对账用）
	MCPDecls  map[string]MCPDecl            // 包声明 MCP server（定义面；conf 覆盖激活，批次五十三）
	// Knowledge 包内知识文档元数据（pack → docs）；安装时由 service 物化进全局 KB。
	Knowledge map[string][]PackKnowledgeDoc
	// RenderRules 包内图表映射规则（pack → rules）；runner 按工具名消费。
	RenderRules map[string][]PackRenderRule
	// WriteTools 包声明写工具（server → tools）；只作治理元数据，不授予 LLM。
	WriteTools map[string][]string
	Diag       []Diagnostic // 结构化诊断（警告级；保序）
}

// Warn 以诊断码追加一条警告（装配期与 service 层校验共用出口）。
func (o *LoadOutcome) Warn(code, packName, format string, args ...any) {
	o.Diag = append(o.Diag, Diagnostic{Code: code, Severity: "warning", Pack: packName,
		Message: fmt.Sprintf(format, args...)})
}

// Warnings 线缆兼容渲染："code: message" 前缀保序——消息主体不变，
// 存量按子串断言的消费方（e2e/前端）不受前缀影响。
func (o *LoadOutcome) Warnings() []string {
	out := make([]string, 0, len(o.Diag))
	for _, d := range o.Diag {
		out = append(out, d.Code+": "+d.Message)
	}
	return out
}

// diagSink 装配期诊断累积器（packs.go 内部；收口时并入 LoadOutcome.Diag）。
type diagSink struct{ items []Diagnostic }

func (d *diagSink) warn(code, packName, format string, args ...any) {
	d.items = append(d.items, Diagnostic{Code: code, Severity: "warning", Pack: packName,
		Message: fmt.Sprintf(format, args...)})
}
