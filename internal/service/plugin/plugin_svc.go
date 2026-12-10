// 插件市场运行时服务（批次五十三，docs/PLUGIN_CONTAINER_SPEC.md §2.4，对标 ZCode
// marketplace 安装流）：bundle 安装/升级/卸载/包级启停 + 市场索引浏览。
//
// 安装流（原子激活）：staging（experts/_staging/<name>-<ts>，与 experts 同 FS 保证
// rename 原子）→ 预检（pack.yaml 门/名字法度）→ rename 进 experts/ → reload（全量
// 校验矩阵复用；失败回滚 rename，旧视图全程服务）→ bq_plugin 登记。
// core 包不可卸载/禁用（治理铁律：平台链闭包锁依赖）；升级保留启停组合。
package plugin

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/pathx"

	"github.com/oekit/pkg/encoding"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/fsutil"
	"git.enjoye.top/enjoydream/bianque/internal/logging"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
)

// ErrCorePlugin core 包保护（不可卸载/禁用）。
var ErrCorePlugin = ekiterrors.New("core 包不可卸载或禁用（治理铁律）")

// pluginNameRe 包名法度（对齐 ZCode plugin name：小写字母数字开头，[a-z0-9._-]）。
var pluginNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,127}$`)

// PluginAdminView 插件管理行（DB 登记 × 快照装配态合并视图）。
type PluginAdminView struct {
	Name        string   `json:"name"`
	Source      string   `json:"source"`
	Origin      string   `json:"origin,omitempty"`
	Version     string   `json:"version,omitempty"`
	Description string   `json:"description,omitempty"`
	Disabled    bool     `json:"disabled"`
	Experts     []string `json:"experts,omitempty"`
	Fingerprint string   `json:"fingerprint,omitempty"`
	InstalledAt string   `json:"installed_at,omitempty"`
	DirPresent  bool     `json:"dir_present"` // experts/ 目录在位（登记与目录漂移可见）
	// DerivedFrom 专家级迷你包血缘（provenance.json derived_from；非空=子集安装产物）。
	DerivedFrom *PluginDerivedFrom `json:"derived_from,omitempty"`
	// DerivedStale 血缘漂移：源包当前在位版本 ≠ 派生时版本（源包升级后未重派生）。
	// 源包不在位无法判定，nil=未知不提示。
	DerivedStale *bool `json:"derived_stale,omitempty"`
	// ToolSurface 包级**工具授权面**（批次四百四十三，供应链透明面）：这个包整体
	// 放开了哪些 server/工具、其中多少是变更面（破坏性）工具。
	// nil=无工具授权（纯技能包）或快照未就绪（取不到不报错误）。
	ToolSurface *ToolSurface `json:"tool_surface,omitempty"`
	// KnowledgeSyncError 最近一次包知识同步失败原因（成功/未同步为空）。
	KnowledgeSyncError string `json:"knowledge_sync_error,omitempty"`
	// Diagnostics 包诊断（批597 封闭词表）：warning=需人工（磁盘现状现算），
	// informational=观测面（漂移已自愈取 boot 记录；config_incomplete 现算——配置值
	// 随时可被改写，boot 快照会过时）。干净=nil 不下发。
	Diagnostics []PluginDiagnostic `json:"diagnostics,omitempty"`
	// UserConfigSchema 包用户配置声明面（批598E；pack.yaml user_config 透出；
	// nil=包未声明）。真实值**不在此结构**——回显走 UserConfigValues 打码面。
	UserConfigSchema []agents.PackUserConfigOption `json:"user_config_schema,omitempty"`
	// UserConfigValues 当前实际值（sensitive→__redacted__ 打码；真实值不回显；
	// nil=未声明或未配置）。
	UserConfigValues map[string]any `json:"user_config_values,omitempty"`
	// ConfigIncomplete required 键缺失（诊断 config_incomplete 同一判据）。
	ConfigIncomplete bool `json:"config_incomplete"`
}

// PluginDerivedFrom 专家级迷你包的派生血缘（bq-markettool install --expert 写入
// provenance.json；spec 2026-10-05-per-expert-install §3）。
type PluginDerivedFrom struct {
	Pack    string `json:"pack"`
	Version string `json:"version"`
	Expert  string `json:"expert"`
}

// PluginSvc 插件市场运行时。
type PluginSvc struct {
	db         *gorm.DB
	store      *agents.SnapshotStore
	expertsDir string
	// seedFS 内嵌 seed 快照（批666）：判定「退役 core 包」的参照——当前二进制
	// 不再随包分发（seed 无 pack.yaml）的 core 行才是清行对象；仍在 seed 的 core 包
	// 目录缺失=瞬时漂移，重启由 init 落盘自愈，不删行。缺省 agents.SeedFS()。
	seedFS fs.FS

	reload func(ctx context.Context) error // main 注入（= experts.Reload；失败=校验矩阵拒绝）

	// audit 管理操作审计（批次二百六十六；SetAudit 注入，nil=no-op）。
	audit *audit.AuditSvc
	// trashRetentionDays 历史版本保留期（批次四百三十八；conf plugin.trash_retention_days；
	// 0=缺省 7，负数=永保留）。历史版本落在 experts/_trash/（可回滚找回），
	// 此前无任何清理路径 ⇒ 每次升级留一份完整包 ⇒ 磁盘泄漏。
	trashRetentionDays int
	// depCheck 包环境前提的判定面（批次四百四十二；SetDependencyChecker 注入）。
	// nil=不校验（直构单测 / 未装配判据面的部署）。判定面在**装配根**（run.go）
	// 注入——本服务不直接引技能库/MCP 配置（依赖方向：service 不上探装配面）。
	depCheck DependencyChecker
	// chainImpact 停用包的**引用影响**判定面（批次四百六十八；SetChainImpactChecker
	// 注入）。nil=不检查（直构单测 / 未装配判据面的部署）。
	//
	// 判定面在**装配根**（run.go）注入：本服务不直接依赖链服务（依赖方向：
	// service 子包之间不互相 import——插件面与链面是两套治理）。
	chainImpact ChainImpactChecker
	// knowledgeSync 包知识同步面（run.go 注入；nil=不启用）。安装/升级/启用=物化并
	// 索引，卸载/禁用=删除缓存并清理向量。失败只告警，不回滚包生命周期。
	knowledgeSync func(ctx context.Context, pack, packDir string, enabled bool) error
	// knowledgeErr 包知识同步失败原因（管理视图显形；进程内状态，重启后由启动重同步收敛）。
	knowledgeErrMu sync.Mutex
	knowledgeErr   map[string]string
	// lastReconcile boot 对账（Reconcile，reconcile.go）的 per-pack informational 诊断：
	// Reconcile 整表换新写、List 加锁读合并进视图。warning 类诊断不落这里（List 从
	// 磁盘现状现算，状态更新）。
	reconcileMu   sync.Mutex
	lastReconcile map[string][]PluginDiagnostic
	// hubURL/hubRef 市场来源（批598；SetMarketSource 注入，hubURL 空=缺省官方
	// hub——补缺省在 setter 内完成，消费面 MarketCatalog/MarketInstall 不再判空）。
	hubURL string
	hubRef string
	// userConfigDir 包用户配置落盘根（批598E；SetUserConfigDir 注入，run.go 装配传
	// <dataDir>/plugins——配置值落 data 侧不进包目录，理由见 userconfig.go 文件头）。
	// 空=未装配（读写面明确报错；诊断面判据不可得不误报）。
	userConfigDir string
}

// ChainImpactChecker 判定「停用某包会影响哪些已启用的链模板」。
//
// 入参 = 包名；返回 = 每个受影响链模板的**可读描述行**
// （形如 `workflow/custom/host-patrol（引用 imports/starter-analyst）`）。
// 空 = 无影响，可安全停用。判定面在装配根注入（run.go）。
//
// # 为什么用字符串行而不是结构体（依赖方向的取舍）
//
// 插件面与链面是两套治理域；判定面若返回链包的结构体，就得 plugin → chain 的
// 跨子包依赖（把两套治理绑在一起）。而插件面拿到描述行就够拼错误文案 ⇒
// 判定面用 `[]string`，**两侧零跨包依赖**（结构化需求在链侧自有类型上满足）。
//
// # 为什么需要它（2026-10-30 实弹，生产环境）
//
// 包级停用 = 加载期**整包跳过**（专家/技能/链/声明 server 一并消失）。
// 而链模板可以引用包里的专家 ⇒ 停用包 ⇒ 那些链的节点引用的专家**不再注册**
// ⇒ 运行期派发被 Guard 拒（reason=not_allowed）⇒ 链「跑不出专家」。
//
// 实弹形态：`chain-starter` 包被停用 ⇒ `imports/starter-analyst` 不注册
// ⇒ `workflow/custom/host-patrol` 的节点引用它 ⇒ 该链瘫。
//
// 此前**零告警**：包停用与链引用之间没有一致性校验 ⇒ 直到运行期才爆出来
// （且当时是「全体自定义链一起瘫」）。
type ChainImpactChecker func(ctx context.Context, packName string) []string

// SetChainImpactChecker 注入停用影响判定面（run.go 装配）。
func (s *PluginSvc) SetChainImpactChecker(fn ChainImpactChecker) { s.chainImpact = fn }

// DependencyChecker 包环境前提判定面（注入缝；批次四百四十二）。
//
// 入参 = 包声明的 depends_on；返回 = **未满足**的前提描述列表（空 = 全部满足）。
// 判定面在装配根注入（run.go：技能库 + 有效 MCP server 集），本服务只负责
// 「读出声明 → 问判定面 → 按结果放行或拒绝」。
type DependencyChecker func(deps *agents.PackDepends) []string

// SetDependencyChecker 注入环境前提判定面（run.go 装配）。
func (s *PluginSvc) SetDependencyChecker(fn DependencyChecker) { s.depCheck = fn }

// SetPackKnowledgeSync 注入包知识同步面（run.go 装配）。
func (s *PluginSvc) SetPackKnowledgeSync(fn func(ctx context.Context, pack, packDir string, enabled bool) error) {
	s.knowledgeSync = fn
}

// syncKnowledge 包知识同步（失败只告警：知识索引是派生面，不能把包安装/启停拖成
// 两阶段失败；调用方在 reload 后重试即可收敛）。
func (s *PluginSvc) syncKnowledge(ctx context.Context, pack, packDir string, enabled bool) {
	if s.knowledgeSync == nil {
		return
	}
	if err := s.knowledgeSync(ctx, pack, packDir, enabled); err != nil {
		logging.For("plugin").Warnf("包 %s 知识同步失败（不影响包安装/启停）：%v", pack, err)
		s.setKnowledgeError(pack, err.Error())
		return
	}
	s.setKnowledgeError(pack, "")
}

func (s *PluginSvc) setKnowledgeError(pack, msg string) {
	s.knowledgeErrMu.Lock()
	defer s.knowledgeErrMu.Unlock()
	if s.knowledgeErr == nil {
		s.knowledgeErr = map[string]string{}
	}
	if msg == "" {
		delete(s.knowledgeErr, pack)
		return
	}
	s.knowledgeErr[pack] = msg
}

func (s *PluginSvc) knowledgeError(pack string) string {
	s.knowledgeErrMu.Lock()
	defer s.knowledgeErrMu.Unlock()
	return s.knowledgeErr[pack]
}

// SyncAllKnowledge 启动时对已装且启用的、携带知识资产的包补同步（安装成功但当时
// KB 不可用/同步失败的重试路径；无知识资产的包跳过）。
func (s *PluginSvc) SyncAllKnowledge(ctx context.Context) {
	snap := s.store.Load()
	if snap == nil {
		return
	}
	for _, meta := range snap.Metas {
		if meta.KnowledgeDocs == 0 {
			continue
		}
		s.syncKnowledge(ctx, meta.Name, filepath.Join(s.expertsDir, meta.Name), true)
	}
}

// SetAudit 注入审计面（run.go 装配；包装卸/启停是专家能力面变更，必须长期留痕）。
func (s *PluginSvc) SetAudit(a *audit.AuditSvc) { s.audit = a }

// NewPluginSvc 构造。
func NewPluginSvc(db *gorm.DB, store *agents.SnapshotStore, expertsDir string) *PluginSvc {
	return &PluginSvc{db: db, store: store, expertsDir: expertsDir, seedFS: agents.SeedFS(),
		knowledgeErr: map[string]string{}, lastReconcile: map[string][]PluginDiagnostic{}}
}

// SetReload 注入热替换钩子（= experts.Reload）。
func (s *PluginSvc) SetReload(fn func(ctx context.Context) error) { s.reload = fn }

// SeedCore boot 播种（批597 起为 Reconcile 薄壳，装配点 run.go:1648 名字/签名零改动）：
// fill（快照有、登记无行 → 按快照声明来源登记，幂等）+ refresh-on-mismatch +
// diagnose-only，演进理由与漂移根因见 reconcile.go 头注。此前硬编码 core 的教训
// （2026-10-01 修）与「boot 不覆盖已有行」语义均由 Reconcile 判据承接。
// Filled/Refreshed/Pruned 全非空才发一条 plugin.reconcile 审计摘要（无漂移零噪声）。
func (s *PluginSvc) SeedCore(ctx context.Context) error {
	res, err := s.Reconcile(ctx)
	if err != nil {
		return err
	}
	if len(res.Filled) == 0 && len(res.Refreshed) == 0 && len(res.Pruned) == 0 {
		return nil
	}
	s.audit.Record(audit.AuditEntry{Actor: "system", Action: audit.AuditPluginReconcile,
		ResourceType: "plugin", ResourceID: "boot",
		Detail: map[string]any{"filled": res.Filled, "refreshed": res.Refreshed, "pruned": res.Pruned}})
	return nil
}

// List 插件管理视图：DB 登记 × 快照装配态（专家名单/目录在位）。
func (s *PluginSvc) List(ctx context.Context) ([]PluginAdminView, error) {
	rows, err := repo.ListPlugins(ctx, s.db)
	if err != nil {
		return nil, err
	}
	metas := map[string]agents.PackMeta{}
	if snap := s.store.Load(); snap != nil {
		for _, m := range snap.Metas {
			metas[m.Name] = m
		}
	}
	out := make([]PluginAdminView, 0, len(rows))
	for _, r := range rows {
		v := PluginAdminView{Name: r.Name, Source: r.Source, Origin: r.Origin, Version: r.Version,
			Description: metas[r.Name].Description, Disabled: r.Disabled,
			Fingerprint: r.Fingerprint, InstalledAt: r.InstalledAt.Format(time.RFC3339),
			DirPresent: true, KnowledgeSyncError: s.knowledgeError(r.Name)}
		metaOK := false
		if m, ok := metas[r.Name]; ok {
			metaOK = true
			v.Experts = m.Experts
			// 用户配置面（批598E）：schema 声明透出 + 实际值打码回显（sensitive 真实值
			// 不回显）+ required 缺失显形。声明缺席 ⇒ 三件全零值（不读盘）。
			if len(m.UserConfig) > 0 {
				v.UserConfigSchema = m.UserConfig
				if mv, merr := s.MaskedValues(ctx, r.Name); merr == nil {
					v.UserConfigValues = mv
				}
				v.ConfigIncomplete = len(s.missingRequiredUserConfig(r.Name)) > 0
			}
			// 工具授权面（批次四百四十三）：包级聚合（per-expert 的最小权限 lint
			// 看单个专家，包级聚合面此前没有）。取不到（快照未就绪）⇒ 留 nil 不报错。
			if surface, serr := s.ToolSurface(ctx, r.Name); serr == nil {
				v.ToolSurface = surface
			}
			// 血缘装配：迷你包 provenance.json 的 derived_from + 源包版本漂移判定
			// （源包=内置 core 时几乎恒在位，提示最有效；源包不在位=未知不提示）。
			if df := readDerivedFrom(filepath.Join(s.expertsDir, r.Name, "provenance.json")); df != nil {
				v.DerivedFrom = df
				if m2, ok2 := metas[df.Pack]; ok2 && m2.Version != "" && m2.Version != df.Version {
					stale := true
					v.DerivedStale = &stale
				}
			}
		} else {
			v.DirPresent = false // 登记在而目录不在：漂移。退役 core（内嵌 seed 已不分发）
			// 由 boot/reload 对账清行（批666 Pruned）；在册 core 重启自愈；market 走 Uninstall。
		}
		// 诊断装配（批597）：warning 现算、informational 取最近一次 boot 对账记录
		// （reconcile.go diagnosticsFor）。
		v.Diagnostics = s.diagnosticsFor(ctx, r, metaOK)
		out = append(out, v)
	}
	return out, nil
}

// Install 安装 bundle（目录或 zip——zip 内为单个包目录或直接是包内容）。
// 同名已存在即拒绝（升级走 Upgrade）；reload 校验失败自动回滚。
//
// expectedFingerprint：**供应链完整性期望值**（批次四百三十八）——非空则逐字比对
// 包内容 pack.yaml 的 sha256，不符即拒（首装无已知哈希时留空 = TOFU 语义不变）。
func (s *PluginSvc) Install(ctx context.Context, src, expectedFingerprint string, allowMissingDeps, allowDestructiveTools bool, operator string) (*PluginAdminView, error) {
	return s.installFrom(ctx, src, src, expectedFingerprint, allowMissingDeps, allowDestructiveTools, operator)
}

// installFrom 安装管线本体（Install 与 MarketInstall 共用；批598 拆出）。
// srcLabel 是**审计面的来源描述**——src 常是临时路径（zip 落盘/市场 staging，
// 装完即清），审计里记一个死路径回答不了「装它那一刻从哪来」；市场安装传
// hub 来源描述，其余调用方传 src 本身（行为与拆分前逐字一致）。
func (s *PluginSvc) installFrom(ctx context.Context, src, srcLabel, expectedFingerprint string, allowMissingDeps, allowDestructiveTools bool, operator string) (*PluginAdminView, error) {
	name, staged, err := s.stagePack(ctx, src)
	if err != nil {
		return nil, err
	}
	if err := verifyFingerprint(staged, expectedFingerprint); err != nil {
		_ = os.RemoveAll(staged)
		return nil, err
	}
	// 契约版本门禁（批598 C）：与 reload 严格相等门同判据提前拒。
	if err := verifyAPIVersion(name, staged); err != nil {
		_ = os.RemoveAll(staged)
		return nil, err
	}
	// 环境前提校验（批次四百四十二）：声明的依赖未满足 ⇒ 装上去也是「专家链断、工具
	// 不可用」，而用户要等到运行期才看得出来 ⇒ **装之前**拦，并说清缺什么。
	// allowMissingDeps=true ⇒ 强制装（审计留痕被跳过的前提）。
	if missing := s.missingDependencies(staged, allowMissingDeps); len(missing) > 0 {
		_ = os.RemoveAll(staged)
		return nil, ekiterrors.Newf("包 %s 的环境前提未满足：%s（确认要强制安装请带 allow_missing_deps）", name, strings.Join(missing, "；"))
	}
	// 依赖闭包+环检测（批598 B）：存在性检查之后的第二层——技能→提供包→传递闭包。
	// 判定面缺席（depCheck 未装配）⇒ 同款纪律放行（加强面不堵死安装流）。
	// allowMissingDeps=true ⇒ 跳过闭包拒绝但审计留痕被跳过的链路（语义定案见
	// dependency.go 头注：与第一层同走一个知情强装开关）。
	var skippedClosure []string
	if s.depCheck != nil {
		_, _, _, notes, cerr := s.ResolveClosure(ctx, staged)
		if cerr != nil {
			if !allowMissingDeps {
				_ = os.RemoveAll(staged)
				return nil, cerr
			}
			if de := dependencyErrorOf(cerr); de != nil {
				skippedClosure = de.Lines()
			}
		}
		if len(notes) > 0 {
			logging.For("plugin").Infof("包 %s 依赖闭包解析: %s", name, strings.Join(notes, "；"))
		}
	}
	// 供应链闸（批次四百四十三）：包**带入变更面（破坏性）工具授权** ⇒ 装之前拦，
	// 并说清带进来的是什么——「装包 = 放开一批工具」是必须知情同意的动作。
	if surface := s.stagedToolSurface(staged); surface != nil && len(surface.Destructive) > 0 && !allowDestructiveTools {
		_ = os.RemoveAll(staged)
		return nil, ekiterrors.Newf("包 %s 带入变更面（破坏性）工具授权：%s（确认要安装请带 allow_destructive_tools）",
			name, strings.Join(surface.Destructive, "、"))
	}
	target := filepath.Join(s.expertsDir, name)
	if _, err := os.Stat(target); err == nil {
		_ = os.RemoveAll(staged)
		return nil, ekiterrors.Newf("插件 %s 已存在（升级请用 upgrade）", name)
	}
	if err := os.Rename(staged, target); err != nil {
		_ = os.RemoveAll(staged)
		return nil, ekiterrors.Wrap(err, "激活失败")
	}
	if err := s.reloadStrict(ctx); err != nil {
		_ = os.RemoveAll(target) // 回滚：新包目录撤出（校验矩阵拒绝，旧视图持续服务）
		return nil, err
	}
	if _, err := s.register(ctx, name, agents.PackSourceMarket, target, operator); err != nil {
		return nil, err
	}
	installDetail := map[string]any{"source": srcLabel, "version": readPackVersion(target),
		// 工具授权面摘要（批次四百四十三）：事后可查「装它那一刻放开了什么」。
		"tool_surface": s.surfaceSummaryOf(name)}
	if skippedClosure != nil {
		// 闭包层被 allow_missing_deps 跳过 ⇒ 审计留痕被跳过的链路（批598 B 定案：
		// 知情强装的跳过不留痕=「不报警」且「不留痕」，与既有前提跳过留痕同款）。
		installDetail["skipped_dependency_closure"] = skippedClosure
	}
	s.audit.Record(audit.AuditEntry{Actor: operator, Action: audit.AuditPluginInstall,
		ResourceType: "plugin", ResourceID: name, Detail: installDetail})
	s.syncKnowledge(ctx, name, target, true)
	return s.viewOf(ctx, name)
}

// Upgrade 升级 market 包：旧目录移入 _trash（可手工找回）→ 新 bundle 激活 → reload
// （失败回滚旧目录）→ 登记更新（保留 Disabled/InstalledAt——升级不重置用户组合）。
//
// 社区接管（bianque-hub 上游化，2026-09-30）：目标为 core 包且新 bundle 自带
// provenance.json（市场来源标记）时，允许 core→market 原位接管——内置包被社区
// 上游版替换、登记翻为 market（此后可正常升级/卸载；卸载后 `--init-experts`
// 补缺即还原内置版）。无来源标记的匿名 bundle 仍不得动 core 包（铁律不破）。
func (s *PluginSvc) Upgrade(ctx context.Context, name, src, expectedFingerprint string, allowMissingDeps, allowDestructiveTools bool, operator string) (*PluginAdminView, error) {
	return s.upgradeFrom(ctx, name, src, src, expectedFingerprint, allowMissingDeps, allowDestructiveTools, operator)
}

// upgradeFrom 升级管线本体（Upgrade 与 MarketUpgrade 共用，批599 拆出；形态照
// installFrom）。srcLabel 是**审计面的来源描述**——src 常是临时路径（市场 staging，
// 装完即清），审计里记一个死路径回答不了「升它那一刻从哪来」；市场升级传 hub 来源
// 描述，其余调用方传 src 本身（行为与拆分前逐字一致）。
func (s *PluginSvc) upgradeFrom(ctx context.Context, name, src, srcLabel, expectedFingerprint string, allowMissingDeps, allowDestructiveTools bool, operator string) (*PluginAdminView, error) {
	row, err := repo.GetPlugin(ctx, s.db, name)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ekiterrors.Newf("插件 %s 未登记（安装请用 install）", name)
	}
	newName, staged, err := s.stagePack(ctx, src)
	if err != nil {
		return nil, err
	}
	if err := verifyFingerprint(staged, expectedFingerprint); err != nil {
		_ = os.RemoveAll(staged)
		return nil, err
	}
	// 契约版本门禁（批598 C）：与 reload 严格相等门同判据提前拒（升级同判据）。
	if err := verifyAPIVersion(name, staged); err != nil {
		_ = os.RemoveAll(staged)
		return nil, err
	}
	if missing := s.missingDependencies(staged, allowMissingDeps); len(missing) > 0 {
		_ = os.RemoveAll(staged)
		return nil, ekiterrors.Newf("包 %s 的环境前提未满足：%s（确认要强制升级请带 allow_missing_deps）", name, strings.Join(missing, "；"))
	}
	// 依赖闭包+环检测（批598 B）：同 Install——存在性检查之后的第二层；
	// allowMissingDeps=true ⇒ 跳过但审计留痕（语义定案见 dependency.go 头注）。
	var skippedClosure []string
	if s.depCheck != nil {
		_, _, _, notes, cerr := s.ResolveClosure(ctx, staged)
		if cerr != nil {
			if !allowMissingDeps {
				_ = os.RemoveAll(staged)
				return nil, cerr
			}
			if de := dependencyErrorOf(cerr); de != nil {
				skippedClosure = de.Lines()
			}
		}
		if len(notes) > 0 {
			logging.For("plugin").Infof("包 %s 依赖闭包解析: %s", name, strings.Join(notes, "；"))
		}
	}
	// 供应链闸（批次四百四十三）：同 Install——升级同样可能带入变更面工具授权。
	if surface := s.stagedToolSurface(staged); surface != nil && len(surface.Destructive) > 0 && !allowDestructiveTools {
		_ = os.RemoveAll(staged)
		return nil, ekiterrors.Newf("包 %s 带入变更面（破坏性）工具授权：%s（确认要升级请带 allow_destructive_tools）",
			name, strings.Join(surface.Destructive, "、"))
	}
	if newName != name {
		_ = os.RemoveAll(staged)
		return nil, ekiterrors.Newf("bundle 包名 %s 与目标 %s 不一致", newName, name)
	}
	takeover := false
	if row.Source != agents.PackSourceMarket {
		if _, perr := os.Stat(filepath.Join(staged, "provenance.json")); perr != nil {
			_ = os.RemoveAll(staged)
			return nil, ErrCorePlugin
		}
		takeover = true
	}
	target := filepath.Join(s.expertsDir, name)
	trash := filepath.Join(s.expertsDir, "_trash", name+"-"+time.Now().Format("20060102-150405.000000000"))
	if err := os.MkdirAll(filepath.Dir(trash), 0o755); err != nil {
		_ = os.RemoveAll(staged)
		return nil, err
	}
	if err := os.Rename(target, trash); err != nil {
		_ = os.RemoveAll(staged)
		return nil, ekiterrors.Wrap(err, "旧版移出失败")
	}
	if err := os.Rename(staged, target); err != nil {
		_ = os.Rename(trash, target) // 还原旧版再报错
		return nil, ekiterrors.Wrap(err, "激活失败")
	}
	if err := s.reloadStrict(ctx); err != nil {
		_ = os.RemoveAll(target)
		_ = os.Rename(trash, target) // 回滚：旧版还原（登记未动，口径一致）
		return nil, err
	}
	fingerprint, _ := fileFingerprint(filepath.Join(target, "pack.yaml"))
	source, origin := row.Source, row.Origin
	if takeover {
		source = agents.PackSourceMarket
		origin = readPackOrigin(target)
		logging.For("plugin").Infof("core→market 接管：%s 由带来源标记的社区 bundle 接管（origin=%s，旧内置版已移入 _trash）", name, origin)
	}
	if err := repo.UpsertPlugin(ctx, s.db, &model.Plugin{Name: name, Source: source, Origin: origin,
		Version: readPackVersion(target), APIVersion: row.APIVersion, Fingerprint: fingerprint,
		InstalledAt: row.InstalledAt, UpdatedAt: time.Now(), UpdatedBy: operator,
		Disabled: row.Disabled}); err != nil {
		// 激活已成功、无法回退（回退会让运行时与磁盘不一致）；登记行停留旧版——留痕，
		// 让「市场页版本没变」类报告有据可查。
		logging.For("plugin").Warnf("包 %s 激活成功但登记行更新失败（版本元数据停留旧值）: %v", name, err)
	}
	upgradeDetail := map[string]any{"source": srcLabel, "takeover": takeover, "version": readPackVersion(target),
		// 工具授权面摘要（批次四百四十三）。
		"tool_surface": s.surfaceSummaryOf(name)}
	if skippedClosure != nil {
		upgradeDetail["skipped_dependency_closure"] = skippedClosure
	}
	s.audit.Record(audit.AuditEntry{Actor: operator, Action: audit.AuditPluginUpgrade,
		ResourceType: "plugin", ResourceID: name, Detail: upgradeDetail})
	s.syncKnowledge(ctx, name, target, true)
	return s.viewOf(ctx, name)
}

// Uninstall 卸载 market 包：目录移入 _trash → reload → 删登记行（专家级 toggle 残留
// 由 reload 漂移清理照旧收口）。
func (s *PluginSvc) Uninstall(ctx context.Context, name, operator string) error {
	row, err := repo.GetPlugin(ctx, s.db, name)
	if err != nil {
		return err
	}
	if row == nil {
		return ekiterrors.Newf("插件 %s 未登记", name)
	}
	if row.Source != agents.PackSourceMarket {
		return ErrCorePlugin
	}
	target := filepath.Join(s.expertsDir, name)
	trash := filepath.Join(s.expertsDir, "_trash", name+"-"+time.Now().Format("20060102-150405.000000000"))
	if err := os.MkdirAll(filepath.Dir(trash), 0o755); err != nil {
		return err
	}
	if err := os.Rename(target, trash); err != nil {
		return ekiterrors.Wrap(err, "包目录移出失败")
	}
	if err := s.reloadStrict(ctx); err != nil {
		_ = os.Rename(trash, target) // 回滚
		return err
	}
	if err := repo.DeletePlugin(ctx, s.db, name); err != nil {
		return err
	}
	s.syncKnowledge(ctx, name, target, false)
	s.audit.Record(audit.AuditEntry{Actor: operator, Action: audit.AuditPluginUninstall,
		ResourceType: "plugin", ResourceID: name})
	return nil
}

// SetEnabled 包级启停：禁用=加载期整包跳过（专家/技能引用/链/声明 server 一并消失）。
// core 拒绝禁用（治理铁律）；reload 失败回滚状态。
//
// ⭐ 停用前**引用一致性检查**（批次四百六十八）：停用会让本包提供的专家**不再注册**
// ⇒ 引用了它们的已启用链模板会在运行期瘫（派发被 Guard 拒，reason=not_allowed）。
// ⇒ 停用前查出受影响链并**拒绝**，把「停用即瘫」从运行期事故前移到操作时点。
//
// 为什么是「拒绝」而不是「级联停用」：级联是破坏性的（管理员停个包 ⇒ 若干工作流
// 静默停用），且包恢复后链不会自动恢复（要人工逐条恢复）⇒ 不可预期。
// 拒绝则把顺序显式化：先停用/改写那些链，再停包——每一次状态变更都是人明确做的。
//
// 拒绝时**报出受影响链**（slug + 引用的专家）⇒ 管理员知道该先处理哪几条。
func (s *PluginSvc) SetEnabled(ctx context.Context, name string, enabled bool, operator string) error {
	row, err := repo.GetPlugin(ctx, s.db, name)
	if err != nil {
		return err
	}
	if row == nil {
		return ekiterrors.Newf("插件 %s 未登记", name)
	}
	if !enabled && row.Source == agents.PackSourceCore {
		return ErrCorePlugin
	}
	// 停用前的引用一致性检查（仅停用方向；启用无此问题）。
	if !enabled && s.chainImpact != nil {
		if impacts := s.chainImpact(ctx, name); len(impacts) > 0 {
			return &ChainImpactError{Pack: name, Impacts: impacts}
		}
	}
	if err := repo.SetPluginDisabled(ctx, s.db, name, !enabled, operator); err != nil {
		return err
	}
	if err := s.reloadStrict(ctx); err != nil {
		_ = repo.SetPluginDisabled(ctx, s.db, name, row.Disabled, operator) // 回滚状态
		return err
	}
	action := audit.AuditPluginEnable
	if !enabled {
		action = audit.AuditPluginDisable
	}
	s.syncKnowledge(ctx, name, filepath.Join(s.expertsDir, name), enabled)
	s.audit.Record(audit.AuditEntry{Actor: operator, Action: action,
		ResourceType: "plugin", ResourceID: name})
	return nil
}

// ChainImpactError 停用被拒：包仍被已启用的链模板引用。
//
// 错误文案**自带可执行的下一步**（先处理哪几条链）——只说「有冲突」等于让用户
// 自己猜（治理面：拒绝必须说清怎么解）。
type ChainImpactError struct {
	Pack string
	// Impacts 每个受影响链的可读描述行（判定面给的）。
	Impacts []string
}

func (e *ChainImpactError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "包 %s 仍被 %d 条已启用的工作流引用，停用会让它们的步骤跑不出专家：",
		e.Pack, len(e.Impacts))
	b.WriteString(strings.Join(e.Impacts, "；"))
	b.WriteString("。请先停用这些工作流或改掉它们的专家引用，再停用本包。")
	return b.String()
}

// ── 内部 ──

// stagePack 把 src（目录/zip）物化到 _staging 并返回（包名, staging 包目录）。
func (s *PluginSvc) stagePack(ctx context.Context, src string) (string, string, error) {
	_ = ctx
	info, err := os.Stat(src)
	if err != nil {
		return "", "", ekiterrors.Wrap(err, "读取 bundle")
	}
	stagingRoot := filepath.Join(s.expertsDir, "_staging")
	if err := os.MkdirAll(stagingRoot, 0o755); err != nil {
		return "", "", err
	}
	staged := filepath.Join(stagingRoot, fmt.Sprintf("bundle-%d", time.Now().UnixNano()))
	if info.IsDir() {
		// 目录 bundle：pack.yaml 在顶，或单层包目录嵌套（与 zip 语义一致）。
		if _, err := os.Stat(filepath.Join(src, "pack.yaml")); err != nil {
			found := ""
			if entries, rerr := os.ReadDir(src); rerr == nil {
				for _, e := range entries {
					if e.IsDir() {
						if _, perr := os.Stat(filepath.Join(src, e.Name(), "pack.yaml")); perr == nil {
							found = e.Name()
							break
						}
					}
				}
			}
			if found == "" {
				return "", "", ekiterrors.New("bundle 缺 pack.yaml（顶或单层包目录）")
			}
			src = filepath.Join(src, found)
		}
		if err := copyDir(src, staged); err != nil {
			_ = os.RemoveAll(staged)
			return "", "", err
		}
	} else {
		if err := unzipPack(src, staged); err != nil {
			_ = os.RemoveAll(staged)
			return "", "", err
		}
	}
	// zip 内可能是单层包目录（<root>/pack.yaml）或直接包内容（pack.yaml 在顶）。
	packDir := staged
	if _, err := os.Stat(filepath.Join(staged, "pack.yaml")); err != nil {
		entries, _ := os.ReadDir(staged)
		for _, e := range entries {
			if e.IsDir() {
				if _, err := os.Stat(filepath.Join(staged, e.Name(), "pack.yaml")); err == nil {
					packDir = filepath.Join(staged, e.Name())
					break
				}
			}
		}
		if packDir == staged {
			_ = os.RemoveAll(staged)
			return "", "", ekiterrors.New("bundle 内未找到 pack.yaml")
		}
		// 单层包目录提升（批次一百四十七，清一百四十挂账）：内层包目录提为 staged 本体
		// ——此前返回嵌套路径，install 管线 rename 内层后空 bundle-<ts> 父目录永久残留
		// _staging。顶层与包目录并存的杂散文件随提升丢弃（包本体=单层目录语义）。
		lift := staged + "-lift"
		if err := os.Rename(staged, lift); err != nil {
			_ = os.RemoveAll(staged)
			return "", "", ekiterrors.Wrap(err, "提升包目录")
		}
		inner := filepath.Join(lift, filepath.Base(packDir)) // packDir 随整体搬迁后在 lift 下
		if err := os.Rename(inner, staged); err != nil {
			_ = os.Rename(lift, staged) // 回滚还原，按错误收敛
			return "", "", ekiterrors.Wrap(err, "提升包目录")
		}
		_ = os.RemoveAll(lift)
		packDir = staged
	}
	name, err := s.readPackName(packDir)
	if err != nil {
		_ = os.RemoveAll(staged)
		return "", "", err
	}
	return name, packDir, nil
}

// readPackName 读 staged 包名（pack.yaml name，缺省目录名）并做法度校验。
// ⚠️ api_version 判定不在此处——批598 C 把契约版本门禁挪到 install 管线的显式预检
// verifyAPIVersion（stagePack 之后、指纹之后、依赖校验之前），报错带两个版本值。
func (s *PluginSvc) readPackName(packDir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(packDir, "pack.yaml"))
	if err != nil {
		return "", ekiterrors.Wrap(err, "读取 pack.yaml")
	}
	var mf struct {
		Name string `yaml:"name"`
	}
	if err := yaml.Unmarshal(raw, &mf); err != nil {
		return "", ekiterrors.Wrap(err, "pack.yaml 解析")
	}
	name := mf.Name
	if name == "" {
		name = filepath.Base(packDir)
	}
	if !pluginNameRe.MatchString(name) || name == "_trash" || name == "_staging" {
		return "", ekiterrors.Newf("包名非法: %q", name)
	}
	if existing, err := repo.GetPlugin(context.Background(), s.db, name); err == nil && existing != nil &&
		existing.Source == agents.PackSourceCore {
		// 社区接管例外（bianque-hub 上游化）：bundle 自带 provenance.json（市场来源
		// 标记）时放行同名——与 core 等位的社区版经 Upgrade 原位接管；Install 路径
		// 仍有「目录已存在」闸门兜底，不会出现遮蔽式双装。
		if _, perr := os.Stat(filepath.Join(packDir, "provenance.json")); perr != nil {
			return "", ekiterrors.Newf("包名 %s 与 core 包冲突（不可遮蔽平台包）", name)
		}
	}
	return name, nil
}

// register 安装成功后的登记（origin 取包 provenance.json；fingerprint=pack.yaml sha256）。
func (s *PluginSvc) register(ctx context.Context, name, source, packDir, operator string) (*model.Plugin, error) {
	origin := readPackOrigin(packDir)
	fingerprint, _ := fileFingerprint(filepath.Join(packDir, "pack.yaml"))
	now := time.Now()
	row := &model.Plugin{Name: name, Source: source, Origin: origin, Version: readPackVersion(packDir),
		APIVersion: agents.PackAPIVersion, Fingerprint: fingerprint,
		InstalledAt: now, UpdatedAt: now, UpdatedBy: operator}
	if err := repo.UpsertPlugin(ctx, s.db, row); err != nil {
		return nil, err
	}
	return row, nil
}

// reloadStrict reload 失败即错误（安装/启停语义；调用方负责回滚副作用）。
func (s *PluginSvc) reloadStrict(ctx context.Context) error {
	if s.reload == nil {
		return ekiterrors.New("reload 钩子未装配")
	}
	return s.reload(ctx)
}

// viewOf 按名取视图。
func (s *PluginSvc) viewOf(ctx context.Context, name string) (*PluginAdminView, error) {
	rows, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if rows[i].Name == name {
			return &rows[i], nil
		}
	}
	return nil, ekiterrors.Newf("插件 %s 视图缺失", name)
}

// readDerivedFrom provenance.json 的 derived_from 血缘。缺失/坏 JSON/字段不全 =
// nil（血缘是增强面，不拦路；整包安装的 provenance 无此键 = nil）。
func readDerivedFrom(path string) *PluginDerivedFrom {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var prov struct {
		DerivedFrom *PluginDerivedFrom `json:"derived_from"`
	}
	if json.Unmarshal(raw, &prov) != nil {
		return nil
	}
	if prov.DerivedFrom == nil || prov.DerivedFrom.Pack == "" || prov.DerivedFrom.Expert == "" {
		return nil
	}
	return prov.DerivedFrom
}

// copyDir 递归拷贝目录（无跳过表；单源=internal/fsutil.CopyDir，2026-10-03 收敛、
// 批598 下沉叶层——service 门面落点曾迫使 markettool 反向 import service，见
// internal/fsutil 包注释）。
func copyDir(src, dst string) error { return fsutil.CopyDir(src, dst, nil) }

// unzipPack 解压 zip 到 dst（含 zip-slip 拦截：条目名禁 .. 与绝对路径）。
func unzipPack(src, dst string) error {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return ekiterrors.Wrap(err, "打开 zip")
	}
	defer func() { _ = zr.Close() }()
	for _, f := range zr.File {
		name := f.Name
		// zip-slip 判定单源 = pathx.SanitizeRelStrict（反斜杠/盘符/显式 .. 全拒）。
		rel, ok := pathx.SanitizeRelStrict(name)
		if !ok {
			// 压缩器常带根目录条目（"./" / "."）；目标 dst 已存在，跳过即安全。
			if f.FileInfo().IsDir() && (name == "." || name == "./" || name == "") {
				continue
			}
			return ekiterrors.Newf("zip 条目路径非法: %s", name)
		}
		target := filepath.Join(dst, filepath.FromSlash(rel))
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// fileFingerprint 文件 sha256 hex。
func fileFingerprint(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return encoding.Sha256Hex(raw), nil
}

// readPackVersion 包目录 pack.yaml 的 version（尽力而为；解析失败=空）。
func readPackVersion(packDir string) string {
	raw, err := os.ReadFile(filepath.Join(packDir, "pack.yaml"))
	if err != nil {
		return ""
	}
	var mf struct {
		Version string `yaml:"version"`
	}
	_ = yaml.Unmarshal(raw, &mf)
	return mf.Version
}

// readPackOrigin 包目录 provenance.json 的来源域名（尽力而为）。
func readPackOrigin(packDir string) string {
	raw, err := os.ReadFile(filepath.Join(packDir, "provenance.json"))
	if err != nil {
		return ""
	}
	var prov struct {
		BaseURL string `json:"base_url"`
	}
	if json.Unmarshal(raw, &prov) != nil || prov.BaseURL == "" {
		return ""
	}
	if u, err := url.Parse(prov.BaseURL); err == nil && u.Host != "" {
		return u.Host
	}
	return ""
}
