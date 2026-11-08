// Package promptsurface 是「模型可见文本面」门禁（prompt-surface-check）的可导入实现。
//
// # 为什么需要它
//
// 本仓的提示词是**内容资产**：单源在上游 bianque-hub，经 seed-sync 落到
// internal/agents/seed/。改提示词的人通常在本仓之外工作、也不会跑本仓测试
// ⇒ 提示词膨胀、未完成标记、未渲染模板只能靠门禁在同步入口拦下。
//
// 已有的两道防线都不管这件事：
//   - pack-lint 的 checkPromptAssets 只判**资产可达**（prompt_file/includes 存在、
//     不逃逸），不判这段文本有多长、里面写了什么；
//   - internal/agents/chain_template_test.go 只判**链模板 yaml** 里的 {{var}}
//     拼写是否被 chainRender 认识，而 prompt.md 根本不参与渲染——同一个 {{x}}
//     写进 prompt 就是字面量进模型上下文。
//
// # 五条判据
//
//  1. budget：每个模型的可见文本不得超过基线 + 容差。用 ratchet 而不是全局阈值，
//     理由同 pkgcov：全局阈值会让「A 涨了 20%」抵消「B 塌了 20%」。
//  2. marker：不得含未完成标记（TODO/FIXME/TBD/WIP/XXX/待补充/待定/待填）。
//     它们会原样进模型，模型读到的就是「这里还没写完」，而报告读起来完全正常。
//  3. template：不得含 {{ —— prompt 面没有渲染器，{{x}} 只会作为字面量占上下文。
//  4. dup-include：prompt_includes 不得重复同一文件（同段文本注入两次 = 静默
//     双倍成本），也不得把主文件再列进 includes。
//  5. 基线面：扫到 0 个 llm agent ⇒ 红（扫描失效不能变绿）；基线有而注册表无 ⇒ 红
//     （幽灵条目会把 budget 一起带成空转）；注册表有而基线无 ⇒ 红（新 agent 必须
//     显式登记基线；缺省不是放行，而是 32 KiB 绝对上限）。
//
// # 刻意不判的（勿重复评估）
//
//   - **「占位」不在禁用标记里**：seed 里有 6 处正当用法（「token 一律占位引用」）。
//     把它当未完成标记是假红，而假红会逼下一个人加豁免——豁免一多门禁就没有了。
//   - **措辞/文风**：静态门禁判不了文本质量，硬判只会退化成风格审查。
//   - **运行时 experts/ 与 seed 的漂移**：那是 pack-lint sharedDrift 的判据面，
//     这里只度量「内容本身」；两处都判会对同一事实产生两套口径。
package promptsurface

// 判据名（违规 Rule 字段的取值；也是门禁输出里可 grep 的稳定词）。
const (
	// RuleBudget 超出基线容差（或未登记基线的绝对上限）。
	RuleBudget = "budget"
	// RuleMarker 含未完成标记。
	RuleMarker = "marker"
	// RuleTemplate 含未渲染的模板括号。
	RuleTemplate = "template"
	// RuleDupInclude prompt_includes 重复或把主文件又列进 includes。
	RuleDupInclude = "dup-include"
	// RuleEmptyScan 一个 llm agent 都没扫到（扫描失效不能表现为通过）。
	RuleEmptyScan = "empty-scan"
	// RuleBaselineMissing 注册表里有、基线里没有（新 agent 未登记）。
	RuleBaselineMissing = "baseline-missing"
	// RuleBaselineGhost 基线里有、注册表里没有（条目已失效）。
	RuleBaselineGhost = "baseline-ghost"
	// RuleBaselineSchema 基线文件本身不可解析。
	RuleBaselineSchema = "baseline-schema"
)

// 保留键：灵魂段与环境事实对每个会话都注入，同样受预算管辖，但它们不挂在某个
// agent 上。@ 前缀保证与 slug 命名空间不相交（slug 形如 specialists/disk，
// 不可能以 @ 开头）。
const (
	KeySoul     = "@soul"
	KeyEnvNotes = "@env-notes"
)

// 容差与上限（**策略在这里，数据在基线文件里**）。
const (
	// TolRatio 基线容差（相对）。提示词是散文，一次正常增补常在一两百字节，
	// 零容差会让每次措辞优化都红——那是逼人改基线而不是改提示词。
	TolRatio = 0.05
	// TolFloor 基线容差（绝对下限）。小文件（几百字节）按 5% 算出来的容差只有
	// 十几字节，改一个词就红，故取 256 字节（约一小段）作地板。
	TolFloor = 256
	// NewAgentCeiling 未登记基线的单元所能达到的绝对上限。设上限而不是无条件
	// 放行：新 agent 要更大，请在基线里显式写一个值——那是人的决定，不是默认。
	NewAgentCeiling = 32 * 1024
)
