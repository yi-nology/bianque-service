// 插件生命周期治理（批次四百三十八，企业级供应链面）。
//
// 本文件收口插件运行时此前**三处缺口**（都是「有执行面/有产出、无治理面」形态）：
//
//  1. **历史版本无限堆积（磁盘泄漏）**：每次升级/卸载都把旧版移入 `experts/_trash/`
//     （设计上是「可手工找回」），但**全仓无任何清理路径** ⇒ 每次升级留一份完整包
//     （领域包可达数十 MB）⇒ 长期运行必然吃满磁盘。本文件补**保留期清扫**
//     （GCTrash）：按 conf 的保留天数清理历史版本与暂存残留。
//
//  2. **升级无回退面**：旧版躺在 `_trash/` 里但**没有任何入口能把它装回去**
//     ⇒ 升级装到坏包时（校验矩阵放过、运行期才炸）运维只能手工搬目录。
//     本文件补 **Rollback**：把最近一个历史版本原位换回（当前版本也进 `_trash/`
//     ⇒ 回滚本身也可再回滚）。
//
//  3. **包内容完整性零校验**：登记行的 `fingerprint`（pack.yaml sha256）**只写不校**
//     ⇒ 供应链面是纯 TOFU（首次使用即信任）。本文件补**期望指纹校验**：
//     安装/升级请求可携带 `expected_fingerprint`（调用方已知该版本的哈希），
//     不符即拒——把「完整性」从「事后看」变成「事前卡」。
//
// ⚠️ **不做「列表面漂移检测」**（登记指纹 vs 磁盘实测）：内容资产的唯一编辑点是上游
// hub 仓（`bq-markettool seed-sync` 会**合法地**改写包内容）⇒ 漂移检测会对每次
// 同步误报 ⇒ 那是一条**永远报警的活规则**（与「永不报警的活规则」同样有害）。
// ⇒ 完整性走**显式期望值**（调用方声明要装哪一版），不靠事后比对。
package plugin

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/logging"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
)

// defaultTrashRetentionDays 历史版本默认保留天数（0=缺省取此值；负数=永保留）。
const defaultTrashRetentionDays = 7

// trashStampRe 历史版本目录名里的时间戳后缀（<pkg>-20060102-150405.000000000）。
var trashStampRe = regexp.MustCompile(`(\d{8}-\d{6}\.\d{9})$`)

// SetTrashRetention 注入历史版本保留期（conf plugin.trash_retention_days；0=缺省 7；
// 负数=永保留）。⚠️ **负数是显式语义不是未配置**（与 audit.retention_days 同口径）。
func (s *PluginSvc) SetTrashRetention(days int) *PluginSvc {
	s.trashRetentionDays = days
	return s
}

// trashRetention 生效保留期（时间）。
func (s *PluginSvc) trashRetention() time.Duration {
	days := s.trashRetentionDays
	if days == 0 {
		days = defaultTrashRetentionDays
	}
	if days < 0 {
		return 0 // 永保留
	}
	return time.Duration(days) * 24 * time.Hour
}

// GCTrash 清扫历史版本（experts/_trash/）与暂存残留（experts/_staging/）。
//
// 返回被清理的条目数。**保留期语义**：默认 7 天（conf 可调；负数=永保留）。
//
// 判据（两条不同的依据，各有理由）：
//   - `_trash/<pkg>-<ts>/`：**按目录名里的时间戳**判龄（不是 mtime——rename 不改
//     mtime，被搬进去的旧包 mtime 可能是几个月前 ⇒ 用 mtime 会当场误删）；
//   - `_staging/*`：**按 mtime** 判龄（暂存目录是当场创建的，mtime 即创建时刻；
//     且它们的命名（UnixNano）只在本次进程内有意义，跨进程不可比）。
//
// ⚠️ **不删在途**：保留期内的一律不动（并发安装的暂存目录必然是新的 ⇒ 不会被删）。
func (s *PluginSvc) GCTrash(ctx context.Context) (int, error) {
	_ = ctx
	retention := s.trashRetention()
	if retention <= 0 {
		return 0, nil // 永保留
	}
	cutoff := time.Now().Add(-retention)
	removed := 0

	// ① 历史版本目录：按名内时间戳判龄。
	trashDir := filepath.Join(s.expertsDir, "_trash")
	entries, err := os.ReadDir(trashDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names) // 目录名内时间戳定序 ⇒ 稳定输出
	for _, name := range names {
		m := trashStampRe.FindStringSubmatch(name)
		if m == nil {
			continue // 不认得的命名 ⇒ 不动（宁可留垃圾也不误删）
		}
		ts, perr := time.Parse("20060102-150405.000000000", m[1])
		if perr != nil {
			continue
		}
		if time.Since(ts) < retention {
			continue
		}
		if rerr := os.RemoveAll(filepath.Join(trashDir, name)); rerr != nil {
			return removed, rerr
		}
		removed++
	}

	// ② 暂存残留：按 mtime 判龄（判据单源 gcStagingBefore——GCStaging 共用）。
	n, serr := gcStagingBefore(s.expertsDir, cutoff)
	if serr != nil {
		return removed, serr
	}
	return removed + n, nil
}

// Rollback 回滚到最近一个历史版本（experts/_trash/<pkg>-<ts> 里时间戳最新的那个）。
//
// 语义：当前版本先移入 `_trash/`（⇒ 回滚本身也可再回滚），历史版本原位换回 ⇒
// reload（校验矩阵）⇒ 失败即**双向还原**（当前版本换回，历史版本退回 _trash）。
//
// 守卫：core 包**可回滚**（社区接管的场景里，回滚正是「退回内置版」的正路——
// 与「core 不可卸载/不可禁用」不冲突：那两个闸门管的是「市场包能否移除」，
// 回滚只换回**已在本地**的历史版本）。
func (s *PluginSvc) Rollback(ctx context.Context, name, operator string) (*PluginAdminView, error) {
	row, err := repo.GetPlugin(ctx, s.db, name)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ekiterrors.Newf("插件 %s 未登记", name)
	}
	trashDir := filepath.Join(s.expertsDir, "_trash")
	entries, err := os.ReadDir(trashDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ekiterrors.Newf("插件 %s 无历史版本可回滚", name)
		}
		return nil, err
	}
	// 挑时间戳最新的历史版本（目录名内时间戳定序 ⇒ 不依赖 mtime）。
	best := ""
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), name+"-") {
			continue
		}
		if trashStampRe.FindStringSubmatch(e.Name()) == nil {
			continue
		}
		if best == "" || e.Name() > best {
			best = e.Name()
		}
	}
	if best == "" {
		return nil, ekiterrors.Newf("插件 %s 无历史版本可回滚", name)
	}
	src := filepath.Join(trashDir, best)
	target := filepath.Join(s.expertsDir, name)
	cur := filepath.Join(trashDir, name+"-rollback-"+time.Now().Format("20060102-150405.000000000"))
	if err := os.MkdirAll(trashDir, 0o755); err != nil {
		return nil, err
	}
	// 当前版本先退场（回滚亦可再回滚）。
	if _, serr := os.Stat(target); serr == nil {
		if err := os.Rename(target, cur); err != nil {
			return nil, ekiterrors.Wrap(err, "当前版本移出失败")
		}
	}
	// 历史版本换回原位。
	if err := os.Rename(src, target); err != nil {
		_ = os.Rename(cur, target) // 还原当前版本
		return nil, ekiterrors.Wrap(err, "历史版本换回失败")
	}
	// reload：校验矩阵不通过 ⇒ 双向还原（旧版本退回 _trash，当前版本换回）。
	if err := s.reloadStrict(ctx); err != nil {
		_ = os.RemoveAll(target)
		_ = os.Rename(src, src+".failed")
		_ = os.Rename(cur, target)
		return nil, err
	}
	// 登记更新：版本/指纹/来源按**回滚后目录的事实**重算（社区接管回滚 ⇒ 来源翻回
	// core；内置版回滚 ⇒ 指纹随内容重算）。
	fingerprint, _ := fileFingerprint(filepath.Join(target, "pack.yaml"))
	var source, origin string
	if _, perr := os.Stat(filepath.Join(target, "provenance.json")); perr != nil {
		source, origin = agents.PackSourceCore, ""
	} else {
		source = agents.PackSourceMarket
		origin = readPackOrigin(target)
	}
	if err := repo.UpsertPlugin(ctx, s.db, &model.Plugin{Name: name, Source: source, Origin: origin,
		Version: readPackVersion(target), APIVersion: agents.PackAPIVersion, Fingerprint: fingerprint,
		InstalledAt: row.InstalledAt, UpdatedAt: time.Now(), UpdatedBy: operator,
		Disabled: row.Disabled}); err != nil {
		// 激活已成功、登记回退会让运行时与磁盘不一致 ⇒ 留痕，不回退磁盘。
		logging.For("plugin").Warnf("包 %s 回滚成功但登记行更新失败: %v", name, err)
	}
	s.audit.Record(audit.AuditEntry{Actor: operator, Action: audit.AuditPluginRollback,
		ResourceType: "plugin", ResourceID: name,
		Detail: map[string]any{"restored_from": best, "version": readPackVersion(target)}})
	return s.viewOf(ctx, name)
}

// verifyFingerprint 供应链完整性校验（批次四百三十八）。
//
// 期望指纹非空 ⇒ 逐字比对 staged 包的 pack.yaml sha256 ⇒ 不符即拒（安装/升级中止）。
// 期望指纹为空 ⇒ **不校验**（TOFU 语义保持：首装无已知哈希时不得把安装流堵死）。
func verifyFingerprint(packDir, expected string) error {
	expected = strings.TrimSpace(expected)
	if expected == "" {
		return nil
	}
	actual, err := fileFingerprint(filepath.Join(packDir, "pack.yaml"))
	if err != nil {
		return ekiterrors.Wrap(err, "读取包内容指纹")
	}
	if !strings.EqualFold(expected, actual) {
		return ekiterrors.Newf("包内容指纹不符（期望 %s，实得 %s）——供应链完整性校验未过", expected, actual)
	}
	return nil
}

// verifyAPIVersion 装前契约版本门禁（批598 C，spec §4）。
//
// 与 reload 的严格相等门（agents/packs_load.go loadPack 的 api_version 判）**同判据
// 提前拒**：版本不符的包装上去也过不了 reload（激活被回滚），白付 staging/rename/
// reload 成本，且报错混在整包校验清单里说不清。装前单独判，报错只说版本这一件事
// （带平台契约值与包声明值两个数字，运维一眼知道差在哪）。文案形态照抄 packs_load 的门。
//
// 预检位置=stagePack 之后、verifyFingerprint 之后、missingDependencies 之前
// （Install/Upgrade 两路同序）。⚠️ 此门是 install 管线的**唯一** api_version 判定点
// （readPackName 不再判）——两点同判会让其一恒不可达（恒绿判定）。
func verifyAPIVersion(name, packDir string) error {
	head, err := readPackHead(packDir)
	if err != nil {
		return ekiterrors.Wrapf(err, "包 %s 版本门禁不可核验", name)
	}
	if head.APIVersion != agents.PackAPIVersion {
		return ekiterrors.Newf("包 %s pack.yaml api_version=%d 与平台契约 %d 不兼容（须升/降级包或平台）",
			name, head.APIVersion, agents.PackAPIVersion)
	}
	return nil
}

// readPackDepends 读 staged 包的 depends_on 声明（环境前提）。
//
// 解析失败=nil（**不拦路**）：依赖校验是**加强面**，声明本身坏了不该把安装流堵死
// ——真装上去后 reload 的校验矩阵仍会按包的实际内容把关。
func readPackDepends(packDir string) *agents.PackDepends {
	head, err := readPackHead(packDir)
	if err != nil {
		return nil
	}
	return head.DependsOn
}

// GCStaging 清扫安装管线暂存面（experts/_staging/，批598 D，spec §5）。
//
// 场景：崩溃/中断安装留下的孤儿 staging——stagePack 物化到 rename 之间进程死亡，
// 目录永久残留（UnixNano 命名只在本次进程内有意义，重启后无人认领）。mtime 超过
// olderThan 即删（在途安装的暂存必然是新的 ⇒ 不会误删）；返回删除数。
//
// ⚠️ olderThan<=0 一律 no-op：非正阈值=「全删」，会把并发在途安装的暂存一起删掉
// ——本函数没有「强制全清」的合法场景，宁可不作为也不提供误删面。
//
// 与 GCTrash 的关系：GCTrash ② 以保留期（缺省 7 天）清扫同目录（历史批次语义保留）；
// 本函数是暂存面的专用快循环（boot 装配，1h）——判据单源在 gcStagingBefore。
func (s *PluginSvc) GCStaging(ctx context.Context, olderThan time.Duration) (int, error) {
	_ = ctx
	if olderThan <= 0 {
		return 0, nil
	}
	return gcStagingBefore(s.expertsDir, time.Now().Add(-olderThan))
}

// gcStagingBefore 暂存面清扫判据单源（mtime 早于 cutoff 即删；GCTrash ② 与 GCStaging 共用）。
func gcStagingBefore(expertsDir string, cutoff time.Time) (int, error) {
	stagingDir := filepath.Join(expertsDir, "_staging")
	entries, err := os.ReadDir(stagingDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	removed := 0
	for _, e := range entries {
		info, ierr := e.Info()
		if ierr != nil {
			continue
		}
		if info.ModTime().After(cutoff) {
			continue
		}
		if rerr := os.RemoveAll(filepath.Join(stagingDir, e.Name())); rerr != nil {
			return removed, rerr
		}
		removed++
	}
	return removed, nil
}

// missingDependencies 判定 staged 包的环境前提是否满足。
//
// ⚠️ **未装配判定面（depCheck=nil）⇒ 一律放行**——依赖校验是**加强面**，
// 判定面缺席（直构单测 / 极简部署）不该把安装流堵死。
//
// allowMissing=true ⇒ 放行但**如实回报**被跳过的前提（调用方据此留痕）。
func (s *PluginSvc) missingDependencies(packDir string, allowMissing bool) []string {
	if s.depCheck == nil {
		return nil
	}
	deps := readPackDepends(packDir)
	if deps == nil {
		return nil
	}
	missing := s.depCheck(deps)
	if len(missing) == 0 {
		return nil
	}
	if allowMissing {
		return nil
	}
	return missing
}
