// 批597 boot 对账（spec 2026-11-17-plugin-console-refactor-design §4）：SeedCore 演进为
// 「fill + refresh-on-mismatch + diagnose-only」三合一。此前 boot 只 fill 缺行、不刷新
// version/fingerprint——rsync/seed 升级改了 experts/ 文件却不动登记行 ⇒ 插件页显旧版
// （批274 挂账的漂移根因）。「文件管定义、DB 管状态」：目录是定义源，refresh 方向恒
// row←dir；手工 DB 改动本就该被目录纠正。诊断码封闭词表（DiagCodes）一期 5 码、
// 批598E 增 config_incomplete 共 6 码，与 IDL 注释互指，词表锁测试
// （reconcile_test.go TestDiagCodesLockedVocabulary）钉住。
package plugin

import (
	"context"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 诊断码（封闭词表，批598E 起 6 码；常量顺序即 DiagCodes 词表顺序，勿乱）。
const (
	// DiagRegisterMissing 目录有包、登记无行——fill 消解。
	DiagRegisterMissing = "register_missing"
	// DiagFingerprintDrift 行指纹≠目录指纹——refresh 消解（观测+已处置）。
	DiagFingerprintDrift = "fingerprint_drift"
	// DiagSourceMismatch 行 Source≠快照声明来源——refresh 翻转（观测+已处置）。
	DiagSourceMismatch = "source_mismatch"
	// DiagDirMissing 登记在而目录不在——分两种（批666）：退役 core 行（内嵌 seed 已
	// 不分发该包）由 boot/reload 对账清行；在册 core 行（瞬时漂移）/market 行（人工通道
	// =Uninstall）保留告警，需人工。
	DiagDirMissing = "dir_missing"
	// DiagPackManifestMissing 目录在但 pack.yaml 缺失——不 refresh 不删，需人工。
	DiagPackManifestMissing = "pack_manifest_missing"
	// DiagConfigIncomplete 包声明 user_config 且 required 键缺失（批598E）——
	// 管理页补配置即消（SetUserConfig），无平台处置动作。informational=观测面。
	DiagConfigIncomplete = "config_missing" // 批602 改名消同形：IDL 字段名 config_incomplete（布尔旗标，不同概念）与诊断码取值同拼写会让内核 word_tables 门禁把 hz 生成件的 json tag 判成手抄
)

// bq_severity 单一符号表（批603 红利：升 severity 封闭词表进内核 word_tables 门禁——
// 告警服务（alert）与诊断面（plugin）共享 warning/critical 取值，但各属一张表
// （告警档 vs 诊断档，最长前缀族归属分家）；字面量手抄改走符号引用，谓词判定同源）。
const (
	BqSeverityWarning       = "warning"
	BqSeverityCritical      = "critical"
	BqSeverityInformational = "informational"
)

// AllBqSeverities 导出枚举出口（内核 word_tables 登记要求：「这张表有哪些取值」只有
// 一个对外答案）。读同一张 BqSeverities。
func AllBqSeverities() []string { return BqSeverities }

// IsKnownBqSeverity 判定谓词（与枚举出口同读一张表——消费方判「字符串是不是合法
// 严重级」一律走这里，不再自抄词表）。
func IsKnownBqSeverity(sev string) bool {
	for _, s := range BqSeverities {
		if s == sev {
			return true
		}
	}
	return false
}

// BqSeverities severity 单一符号表（扁平表形状，取值派生=常量名；批603 登记进
// 内核 word_tables 门禁，包内分两张消费面表）。
var BqSeverities = []string{
	BqSeverityWarning,
	BqSeverityCritical,
	BqSeverityInformational,
}

// 诊断严重级别名（批603：诊断面取词自 bq_severity 单一符号表——重导出保持既有
// 引用点不改；新增代码用 BqSeverityXxx）。
const (
	DiagSeverityInformational = BqSeverityInformational
	DiagSeverityWarning       = BqSeverityWarning
)

// DiagCodes 诊断码封闭词表（顺序固定；词表锁测试逐字钉住，IDL 注释与此互指）。
var DiagCodes = []string{
	DiagRegisterMissing,
	DiagFingerprintDrift,
	DiagSourceMismatch,
	DiagDirMissing,
	DiagPackManifestMissing,
	DiagConfigIncomplete,
}

// AllDiagCodes 导出枚举出口（批602：内核 v0.44+ word_tables 登记门禁要求——
// 「这张表有哪些值」只有一个对外答案，缺了它下游只能手抄）。读同一张 DiagCodes。
func AllDiagCodes() []string { return DiagCodes }

// IsKnownDiagCode 判定谓词（批602：与枚举出口同读一张表——判定面另抄清单会让
// 判定与词表分叉）。消费方判「字符串是不是合法诊断码」一律走这里，不再自抄词表。
func IsKnownDiagCode(code string) bool {
	for _, c := range DiagCodes {
		if c == code {
			return true
		}
	}
	return false
}

// PluginDiagnostic 插件诊断（管理视图 per-plugin 携带；json 形态即前端契约面）。
type PluginDiagnostic struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Detail   string `json:"detail"`
}

// ReconcileResult boot 对账摘要。
type ReconcileResult struct {
	// Filled 本次补登记的包（登记缺行→建行）。
	Filled []string
	// Refreshed 本次刷新的包（指纹漂移/TOFU 指纹补齐/仅来源翻转）。
	Refreshed []string
	// Diagnostics 本次全部诊断（informational=已自愈，warning=需人工）。
	Diagnostics []PluginDiagnostic
	// Pruned 本次清行的退役 core 包（批666：登记在而目录不在、且当前二进制
	// 内嵌 seed 已不再随包分发——行无刷新可能，boot/reload 对账清除（boot 路径经 SeedCore 摘要审计））。
	Pruned []string
}

// seedShipsPack 当前二进制内嵌 seed 是否随包分发 name（pack.yaml 在位即分发）。
// 批666 清行判据的参照面：seed 是「平台仍持有该包」的权威——退役（seed 已删，如
// obs-insight）与瞬时漂移（seed 仍在）靠它区分。
func seedShipsPack(seedFS fs.FS, name string) bool {
	if seedFS == nil {
		return false // 无参照（理论防御：直构未注 seedFS 时从严不清行）
	}
	_, err := fs.Stat(seedFS, name+"/pack.yaml")
	return err == nil
}

// Reconcile 登记行 × experts/ 实盘对账：
//
//   - fill：快照有、登记无行 → 按快照声明建行，目录 pack.yaml 指纹一并落库
//     （SeedCore 旧语义逐字保留）+ register_missing(informational)；
//   - refresh-on-mismatch：行指纹≠目录指纹 → 行向目录看齐
//     （Source/Origin/Version/APIVersion/Fingerprint/UpdatedAt；Disabled/InstalledAt
//     由 UpsertPlugin conflict 列天然保留）+ fingerprint_drift(informational)，
//     来源随声明翻转时再加 source_mismatch(informational)；
//   - TOFU 旧行：行指纹为空 → 只补齐指纹不判漂移（无诊断）；
//   - diagnose-only：登记在而目录不在 → 分两种（批666 修正「reload 会清行」注释
//     与实现不符的旧记述——全仓 DeletePlugin 唯一调用点曾是 Uninstall）：
//     ① core 行且**当前二进制内嵌 seed 已不再随包分发**（退役包，如批661 的
//     obs-insight）→ 行无刷新可能，清行（Pruned + plugin.reconcile 审计）；
//     ② core 行仍在 seed（瞬时漂移，重启由 init 落盘自愈）或 market 行
//     （人工通道=Uninstall）→ dir_missing(warning) 不删行。
//     目录在而 pack.yaml 缺 → pack_manifest_missing(warning) 不 refresh 不删。
//
// 幂等：无漂移时零写零诊断（审计零噪声由 SeedCore 薄壳保证——Filled/Refreshed
// 非空才发 plugin.reconcile）。per-pack informational 诊断存 lastReconcile 供 List
// 装配（warning 类在 List 现算，状态比 lastReconcile 新）。
func (s *PluginSvc) Reconcile(ctx context.Context) (ReconcileResult, error) {
	snap := s.store.Load()
	if snap == nil {
		return ReconcileResult{}, nil
	}
	res := ReconcileResult{}
	perPack := map[string][]PluginDiagnostic{}
	// note 记 informational（观测+已处置）：进结果、进 per-pack 记录（List 装配用）。
	note := func(pack, code, detail string) {
		d := PluginDiagnostic{Code: code, Severity: DiagSeverityInformational, Detail: detail}
		res.Diagnostics = append(res.Diagnostics, d)
		perPack[pack] = append(perPack[pack], d)
	}
	// warnOnly 记 warning（观测+需人工）：只进结果；List 侧从磁盘现状现算。
	warnOnly := func(pack, code, detail string) {
		res.Diagnostics = append(res.Diagnostics, PluginDiagnostic{Code: code, Severity: DiagSeverityWarning, Detail: detail})
	}
	now := time.Now()
	for _, m := range snap.Metas {
		row, err := repo.GetPlugin(ctx, s.db, m.Name)
		if err != nil {
			return ReconcileResult{}, err
		}
		dirFP, fpErr := fileFingerprint(filepath.Join(s.expertsDir, m.Name, "pack.yaml"))
		if row == nil {
			// fill：目录指纹读得到就一并落库（读不到=空，行照建——旧 SeedCore 语义）。
			fp := ""
			if fpErr == nil {
				fp = dirFP
			}
			if err := repo.UpsertPlugin(ctx, s.db, &model.Plugin{
				Name: m.Name, Source: m.Source, Origin: m.Origin, Version: m.Version,
				APIVersion: m.APIVersion, Fingerprint: fp, InstalledAt: now, UpdatedAt: now,
			}); err != nil {
				return ReconcileResult{}, err
			}
			res.Filled = append(res.Filled, m.Name)
			note(m.Name, DiagRegisterMissing, "登记缺行，boot 对账已按快照补登记")
			continue
		}
		if fpErr != nil {
			warnOnly(m.Name, DiagPackManifestMissing, "包目录在位而 pack.yaml 读取失败（不 refresh 不删行）")
			continue
		}
		if row.Fingerprint == "" {
			// TOFU 旧行：补齐指纹不判漂移（无诊断）。
			p := *row
			p.Fingerprint = dirFP
			p.UpdatedAt = now
			if err := repo.UpsertPlugin(ctx, s.db, &p); err != nil {
				return ReconcileResult{}, err
			}
			res.Refreshed = append(res.Refreshed, m.Name)
			continue
		}
		if row.Fingerprint != dirFP {
			// refresh：行向目录看齐（Disabled/InstalledAt 不在 conflict 更新列，天然保留）。
			p := *row
			p.Source = m.Source
			p.Origin = m.Origin
			p.Version = m.Version
			p.APIVersion = m.APIVersion
			p.Fingerprint = dirFP
			p.UpdatedAt = now
			if err := repo.UpsertPlugin(ctx, s.db, &p); err != nil {
				return ReconcileResult{}, err
			}
			res.Refreshed = append(res.Refreshed, m.Name)
			note(m.Name, DiagFingerprintDrift, "登记指纹≠目录指纹（rsync/seed 换内容），已刷新到目录值")
			if row.Source != m.Source {
				note(m.Name, DiagSourceMismatch, "登记来源 "+row.Source+" ≠ 目录声明 "+m.Source+"，已随 refresh 翻转")
			}
			continue
		}
		if row.Source != m.Source {
			// 指纹相同、仅来源漂移：翻转来源（Origin 随声明对齐）。
			p := *row
			p.Source = m.Source
			p.Origin = m.Origin
			p.UpdatedAt = now
			if err := repo.UpsertPlugin(ctx, s.db, &p); err != nil {
				return ReconcileResult{}, err
			}
			res.Refreshed = append(res.Refreshed, m.Name)
			note(m.Name, DiagSourceMismatch, "登记来源 "+row.Source+" ≠ 目录声明 "+m.Source+"，已翻转")
		}
	}
	// diagnose-only：DB 行不在快照 = 登记在而目录不在——分退役清行/保留告警两种（批666）。
	rows, err := repo.ListPlugins(ctx, s.db)
	if err != nil {
		return ReconcileResult{}, err
	}
	inSnap := make(map[string]struct{}, len(snap.Metas))
	for _, m := range snap.Metas {
		inSnap[m.Name] = struct{}{}
	}
	for _, r := range rows {
		if _, ok := inSnap[r.Name]; ok {
			continue
		}
		// 退役 core 行：core 来源 + 内嵌 seed 已无此包（平台不再随包分发）⇒ 清行。
		// 仍在 seed 的 core 行 = 瞬时漂移（重启 init 会重新落盘），保留告警不删。
		if r.Source == agents.PackSourceCore && !seedShipsPack(s.seedFS, r.Name) {
			if err := repo.DeletePlugin(ctx, s.db, r.Name); err != nil {
				return ReconcileResult{}, err
			}
			res.Pruned = append(res.Pruned, r.Name)
			log.Printf("[plugin] boot 对账：退役 core 包 %s 登记行已清除（内嵌 seed 不再分发该包）", r.Name)
			continue
		}
		warnOnly(r.Name, DiagDirMissing, "登记在而 experts/ 无此包目录（core 在册 seed 的=瞬时漂移重启自愈；market 走 Uninstall）")
	}
	// 整表换新：上次对账的 informational 记录不残留（漂移已被更晚的对账消解就不再报）。
	s.reconcileMu.Lock()
	s.lastReconcile = perPack
	s.reconcileMu.Unlock()
	if len(res.Filled)+len(res.Refreshed)+len(res.Pruned) > 0 {
		log.Printf("[plugin] boot 对账：fill=%d refresh=%d prune=%d diag=%d", len(res.Filled), len(res.Refreshed), len(res.Pruned), len(res.Diagnostics))
	}
	return res, nil
}

// diagnosticsFor 管理视图的单包诊断装配：warning 类从磁盘现状现算（比 lastReconcile
// 新）；informational 类取自最近一次 Reconcile 的 per-pack 记录（「发生过漂移且已自愈」
// 观测面）。干净 = nil（视图 omitempty 不下发）。
//
// 批598E 追加 config_incomplete（informational）：**现算**而非取 boot 记录——配置值
// 随时可经 SetUserConfig 改写，boot 对账快照会过时（补齐即消，语义=观测面而非平台
// 处置动作；其余 informational 的「已自愈」语义不适用，但词表归同一条封闭词表管理）。
func (s *PluginSvc) diagnosticsFor(ctx context.Context, row model.Plugin, metaOK bool) []PluginDiagnostic {
	_ = ctx // 预留：诊断面将来接外部判定（如市场源可达性）时的取消缝
	if !metaOK {
		return []PluginDiagnostic{{Code: DiagDirMissing, Severity: DiagSeverityWarning,
			Detail: "登记在而 experts/ 无此包目录"}}
	}
	if _, err := os.Stat(filepath.Join(s.expertsDir, row.Name, "pack.yaml")); err != nil {
		return []PluginDiagnostic{{Code: DiagPackManifestMissing, Severity: DiagSeverityWarning,
			Detail: "包目录在位而 pack.yaml 缺失"}}
	}
	s.reconcileMu.Lock()
	var out []PluginDiagnostic
	if ds := s.lastReconcile[row.Name]; len(ds) > 0 {
		out = make([]PluginDiagnostic, len(ds))
		copy(out, ds)
	}
	s.reconcileMu.Unlock()
	// required 键缺失观测（批598E）：判据单源 missingRequiredUserConfig（未装配/
	// 读面故障=判据不可得 ⇒ 不误报，见该函数注释）。
	if missing := s.missingRequiredUserConfig(row.Name); len(missing) > 0 {
		out = append(out, PluginDiagnostic{Code: DiagConfigIncomplete, Severity: DiagSeverityInformational,
			Detail: "用户配置必填项缺失: " + strings.Join(missing, "、") + "（在管理页补齐即消）"})
	}
	return out
}
