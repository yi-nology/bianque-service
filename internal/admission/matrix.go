// Package admission 入口准入矩阵的判定核（批次五百一十三）。
//
// 为什么需要它：入口判定此前散在五个服务里（IM / 工单取单 / 告警 / 自动化 /
// webhook），每个入口自己判白名单、自己判有没有点名。跨入口没有一张统一的表，
// 于是也就没有「默认值」可言——而默认值恰恰是授权语义最容易漂的一处：新入口照抄
// 最近改过的那个入口，默认档就悄悄变了。
//
// 本包只做**判定**：纯函数、零 I/O、零状态、不读配置不读库。接线（把五个入口的裸
// 判定换成 Decide）是后续批次，本批先把判据做成可执行事实。
//
// 矩阵（三格 + 一格特例）：
//
//	在白名单  显式点名   处置      缺省
//	  是        是      explicit  explicit（强制，不可配置关闭）
//	  是        否      inferred  inferred（仅当该作用域接收全部消息）
//	  否        是      explicit  ignore（可配 inferred/ignore）
//	  否        否      ignore    ignore（可配 inferred/ignore）
//
// 两条硬规则（不随配置改变）：
//
//	机器人永不构成 explicit —— 自回环、通知 bot、CI 回执都会「点名」，
//	若它们能构成显式授权，任何能往群里发消息的人都能借 bot 提权；
//	机器人也不能 stop（撤销权只属于人，故不在本包表达，由调用方保证）。
//
//	无发送者的来源（CI 结果 / 告警 webhook / 定时任务）只有点名的格子可用——
//	「未点名」格子的语义是「这个人平时有权」，而没有发送者时那个「人」不存在。
package admission

// Scope 接收作用域（一个 IM 群、一个 Jira 项目、一类告警源……）。
// 取值是开放的（配置驱动），常量只是常见几类的自解释写法。
type Scope string

const (
	ScopeIMGroup       Scope = "im_group"
	ScopeJiraProject   Scope = "jira_project"
	ScopeAlertSource   Scope = "alert_source"
	ScopeWebhookSource Scope = "webhook_source"
	ScopeAutomation    Scope = "automation"
)

// Disposition 处置档。三值，没有第四种。
type Disposition string

const (
	// DispositionExplicit 显式授权：人明确要求了这件事。
	DispositionExplicit Disposition = "explicit"
	// DispositionInferred 推断授权：在白名单且未点名，按「他平时有权」推断。
	DispositionInferred Disposition = "inferred"
	// DispositionIgnore 不接单。
	DispositionIgnore Disposition = "ignore"
)

// Cell 命中的准入表格子（落台账用：复盘时要能按格子分桶，而不是只看最终处置）。
type Cell string

const (
	CellListedAddressed     Cell = "listed_addressed"
	CellListedUnaddressed   Cell = "listed_unaddressed"
	CellUnlistedAddressed   Cell = "unlisted_addressed"
	CellUnlistedUnaddressed Cell = "unlisted_unaddressed"
)

// Reason 处置原因码。**枚举而不是文案**——文案会改，原因码不会；消费方按码分桶，
// 不解析文本（本仓「错误文本判定」族的教训在授权面同样成立）。
type Reason string

const (
	ReasonAddressedExplicit   Reason = "addressed_explicit"
	ReasonListedInferred      Reason = "listed_inferred"
	ReasonScopeDirectOnly     Reason = "unaddressed_scope_direct_only"
	ReasonUnlistedAddressed   Reason = "unlisted_addressed"
	ReasonUnlistedUnaddressed Reason = "unlisted_unaddressed"
	ReasonBotNeverAccepts     Reason = "bot_never_accepts"
	ReasonNoSenderAddressOnly Reason = "no_sender_requires_address"
	ReasonInvalidConfig       Reason = "invalid_config_fail_closed"
)

// Input 一次入站判定的事实面（全部由调用方从既有数据填充，本包不猜）。
type Input struct {
	Scope Scope
	// Actor 触发者标识；空 = 无发送者（CI 结果 / 告警 webhook / 定时任务）。
	Actor string
	// Addressed 是否显式点名（@bot / 指派给 bot / 明确指定专家）。
	Addressed bool
	// Allowlisted 该 Actor 是否在本作用域白名单。
	Allowlisted bool
	// IsBot 触发者本身是机器人（含平台自回环与通知通道）。
	IsBot bool
	// ScopeTakesAllMessages 该作用域是否接收全部消息。false 时「未点名」格子不可用：
	// 一个只收指派的来源（如 Jira 只收指派给 bot 的工单）不该产生 inferred 授权。
	ScopeTakesAllMessages bool
}

// Config 每格的可配档位。零值 = 本包缺省（与 dsh 原型的缺省一致）。
// 只允许在这三格里偏离缺省；列白名单 + 点名恒为 explicit，不可配。
type Config struct {
	ListedUnaddressed   Disposition
	UnlistedAddressed   Disposition
	UnlistedUnaddressed Disposition
}

// 三格的缺省档位（**单源**：Decide 的兜底与 Effective 的折算都读这里）。
//
// ⚠️ 这三条常量存在的理由不是「少写字面量」，而是让「未配置」与「显式写成缺省」
// 在**策略指纹面**上等价（internal/policyver 哈希的是 Effective 的结果）：
// 两处各写一份字面量时，配置整形（{} 与显式三格）会换一个授权版本号，
// 而授权面根本没变——方案 §9「policy_version 抖动」红线的最小形态。
const (
	DefaultListedUnaddressed   = DispositionInferred
	DefaultUnlistedAddressed   = DispositionIgnore
	DefaultUnlistedUnaddressed = DispositionIgnore
)

// Effective 返回**实际生效**的档位（空 = 缺省的折算结果）。
//
// 用途：策略指纹/观测面要一个与「写没写」无关的规范形。判定仍走 Decide
// （它对非法值 fail-closed）；本函数**不做校验**——非法值原样保留，因为
// 「这一版配置是写坏的」本身也是策略事实，不该在指纹里被抹平成缺省。
func Effective(cfg Config) Config {
	if cfg.ListedUnaddressed == "" {
		cfg.ListedUnaddressed = DefaultListedUnaddressed
	}
	if cfg.UnlistedAddressed == "" {
		cfg.UnlistedAddressed = DefaultUnlistedAddressed
	}
	if cfg.UnlistedUnaddressed == "" {
		cfg.UnlistedUnaddressed = DefaultUnlistedUnaddressed
	}
	return cfg
}

// Decision 判定结果。
type Decision struct {
	Disposition Disposition
	Reason      Reason
	Cell        Cell
}

// Decide 判定一次入站。顺序即优先级，逐条理由在下面。
func Decide(in Input, cfg Config) Decision {
	cell := cellOf(in.Allowlisted, in.Addressed)

	// ① 机器人：不论点名与否、是否在白名单，一律不接。
	//    这条不随配置改变——它是矩阵的安全底线，不是策略档位。
	if in.IsBot {
		return Decision{DispositionIgnore, ReasonBotNeverAccepts, cell}
	}

	// ② 无发送者：只有点名的格子可用。
	if in.Actor == "" && !in.Addressed {
		return Decision{DispositionIgnore, ReasonNoSenderAddressOnly, cell}
	}

	// ③ 白名单 + 点名：最强的一格，恒 explicit。
	if in.Allowlisted && in.Addressed {
		return Decision{DispositionExplicit, ReasonAddressedExplicit, cell}
	}

	// ④ 白名单 + 未点名：只有「接收全部消息」的作用域才允许推断。
	if in.Allowlisted && !in.Addressed {
		if !in.ScopeTakesAllMessages {
			return Decision{DispositionIgnore, ReasonScopeDirectOnly, cell}
		}
		d, ok := validate(cfg.ListedUnaddressed, DefaultListedUnaddressed)
		if !ok {
			return Decision{DispositionIgnore, ReasonInvalidConfig, cell}
		}
		return Decision{d, ReasonListedInferred, cell}
	}

	// ⑤ 不在白名单 + 点名：缺省 ignore（可放开到 inferred/explicit，由作用域自己决定）。
	if in.Addressed {
		d, ok := validate(cfg.UnlistedAddressed, DefaultUnlistedAddressed)
		if !ok {
			return Decision{DispositionIgnore, ReasonInvalidConfig, cell}
		}
		return Decision{d, ReasonUnlistedAddressed, cell}
	}

	// ⑥ 不在白名单 + 未点名：缺省 ignore。
	d, ok := validate(cfg.UnlistedUnaddressed, DefaultUnlistedUnaddressed)
	if !ok {
		return Decision{DispositionIgnore, ReasonInvalidConfig, cell}
	}
	return Decision{d, ReasonUnlistedUnaddressed, cell}
}

func cellOf(listed, addressed bool) Cell {
	switch {
	case listed && addressed:
		return CellListedAddressed
	case listed:
		return CellListedUnaddressed
	case addressed:
		return CellUnlistedAddressed
	default:
		return CellUnlistedUnaddressed
	}
}

// validate 可配格：空 = 缺省；非法值**一律不放行**，由调用方转 fail-closed 并留原因码。
//
// 为什么非法值不能回落缺省：缺省里有两格是**放行档**（listed_unaddressed=inferred）。
// 一个写错的档位若静默变成 inferred，就是「配置写错 ⇒ 授权变宽」的 fail-open，
// 而写错配置恰恰是最常见的人为故障。故非法一律 ignore + invalid_config_fail_closed，
// 让它在台账里显形，而不是安静地多接一单。
func validate(v, def Disposition) (Disposition, bool) {
	if v == "" {
		return def, true
	}
	if !validDisposition(v) {
		return "", false
	}
	return v, true
}

func validDisposition(d Disposition) bool {
	switch d {
	case DispositionExplicit, DispositionInferred, DispositionIgnore:
		return true
	}
	return false
}
