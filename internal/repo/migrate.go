// migrate 版本化迁移框架（批次二百六十九，企业级 P0）：bq_schema_migrations 版本
// 账本 + 编号迁移注册表 + up/down CLI（`bianque migrate status|up|down`）。
//
// 与 AutoMigrate 的分工（纪律）：AutoMigrate 恒为基线 v0（双方言同一来源、只增不删、
// 模型即 schema 单源——§6.0 不手写两份 DDL 的铁律不破）；本框架只承载 AutoMigrate
// 表达不了的 DDL/数据修订（退役列 DROP、数据回填、索引重建）。二者在 Migrate() 内
// 顺序执行：先 AutoMigrate 补齐模型面，再跑编号迁移。
//
// 多副本安全：PG 用会话级咨询锁（pg_advisory_lock）串行化并发首启；sqlite 天然
// 单写者（WAL+busy_timeout 已配）。每笔迁移单事务：Up+账本行同落，半途失败整体
// 回滚不留「跑了没记账」的悬空态。
//
// checksum=sha256(version|name)：注册表已应用条目被改名/换序即启动 ERROR（漂移
// 显形优于静默错跑）；Down 为 nil=不可逆，down 时报错明示而非静默跳过。
package repo

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oekit/gormx"
	"github.com/oekit/pkg/encoding"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// migrateLockKey PG 会话级咨询锁键（与审计链的 xact 锁键不同值，互不干扰）。
const migrateLockKey int64 = 20261011

// Migration 单笔版本化迁移。Up 必须幂等可重入（重试/并发窗口容错）；Down nil=
// 不可逆（回滚走备份还原，见 docs/UPGRADE_ROLLBACK_RUNBOOK.md 决策树）。
type Migration struct {
	Version int
	Name    string
	Up      func(ctx context.Context, db *gorm.DB) error
	Down    func(ctx context.Context, db *gorm.DB) error
}

// migrations 注册表（单源；Version 严格递增，init 自检钉死）。
// 0001 收编原 dropLegacyColumns（pending_input 退役列，2026-10-07 兼容清扫批）——
// 框架上线即有真实住户，且探测式 DROP 幂等，存量库（列已删）重跑无害。
var migrations = []Migration{
	{
		Version: 1,
		Name:    "drop_session_pending_input",
		Up:      dropPendingInputColumn,
		Down:    nil, // 列数据已废弃清空，不可逆（还原走备份）
	},
	{
		Version: 2,
		Name:    "backfill_memory_entities",
		Up:      backfillMemoryEntities,
		Down:    dropMemoryEntities, // 实体行是事实卡的投影，删掉即回到「无实体」态
	},
	{
		Version: 3,
		Name:    "resign_memory_atoms_with_team",
		Up:      resignMemoryAtoms,
		Down:    nil, // 签名是派生列，回滚不还原（重跑本迁移即可）
	},
	{
		Version: 4,
		Name:    "install_tenant_rls_policies",
		Up:      installTenantRLSPolicies,
		Down:    nil, // 策略可幂等重建（install），不提供回滚（回滚=停用 RLS，走 bianque rls disable）
	},
	{
		Version: 5,
		Name:    "add_team_to_memory_subject_page",
		Up:      addTeamToMemorySubjectPage,
		Down:    nil, // 主键收窄后多队页并存，回滚会丢队页（还原走备份）
	},
	{
		Version: 6,
		Name:    "unify_created_by_to_creator",
		Up:      unifyCreatedByToCreator,
		// 可逆 rename：回滚到旧二进制前先 bianque migrate down（旧二进制按
		// created_by 取列，不回退列名旧代码查询直接列缺失）。
		Down: splitCreatorToCreatedBy,
	},
	{
		Version: 7,
		Name:    "requirement_source_identity_index",
		Up:      createRequirementSourceIndex,
		// 幂等 CREATE UNIQUE INDEX IF NOT EXISTS，重跑无害；回滚=删索引
		//（幂等 DROP INDEX IF EXISTS）。
		Down: dropRequirementSourceIndex,
	},
}

func init() {
	for i := 1; i < len(migrations); i++ {
		if migrations[i].Version <= migrations[i-1].Version {
			panic(fmt.Sprintf("migrations 注册表 Version 必须严格递增: %d <= %d",
				migrations[i].Version, migrations[i-1].Version))
		}
	}
}

// MigrationChecksum 账本防漂移校验和（version|name 的 sha256）。
func MigrationChecksum(version int, name string) string {
	return encoding.Sha256(strconv.Itoa(version) + "|" + name)
}

// RunMigrations 执行全部未应用迁移（CLI `bianque migrate up` 直接入口——自带
// 咨询锁）。Migrate() 不经过本函数的自锁（它在外层已持锁覆盖 AutoMigrate+编号
// 迁移全程，见 open.go），用内部的 runMigrations 避免嵌套加锁。
func RunMigrations(ctx context.Context, db *gorm.DB) error {
	return withMigrateLock(ctx, db, runMigrations)
}

// runMigrations 锁内执行体（调用方必须已持有迁移咨询锁）。
// 已应用条目校验 checksum，漂移即错（不猜、不静默重跑）。
func runMigrations(ctx context.Context, db *gorm.DB) error {
	applied, err := appliedMigrations(ctx, db)
	if err != nil {
		return err
	}
	for _, m := range migrations {
		row, ok := applied[m.Version]
		if ok {
			want := MigrationChecksum(m.Version, m.Name)
			if row.Checksum != want {
				return ekiterrors.Newf("迁移 %d  checksum 漂移（账本 %s != 注册表 %s，name=%q）：注册表被改或账本被篡改，禁止启动",
					m.Version, row.Checksum, want, m.Name)
			}
			continue
		}
		if err := applyOne(ctx, db, m); err != nil {
			return ekiterrors.Wrapf(err, "迁移 %d(%s) 失败", m.Version, m.Name)
		}
	}
	return nil
}

// applyOne 单笔事务：Up+账本行同落。
func applyOne(ctx context.Context, db *gorm.DB, m Migration) error {
	return gormx.InTransactionContext(ctx, db, func(tx *gorm.DB) error {
		if err := m.Up(ctx, tx); err != nil {
			return err
		}
		return tx.Create(&model.SchemaMigration{
			Version: m.Version, Name: m.Name,
			Checksum:  MigrationChecksum(m.Version, m.Name),
			AppliedAt: time.Now(),
		}).Error
	})
}

// MigrateDown 回退最后一笔已应用迁移（Down nil=不可逆报错明示）。--to 语义由
// CLI 循环调用本函数实现（逐笔回退，每笔独立事务）。
func MigrateDown(ctx context.Context, db *gorm.DB) error {
	return withMigrateLock(ctx, db, func(ctx context.Context, db *gorm.DB) error {
		applied, err := appliedMigrations(ctx, db)
		if err != nil {
			return err
		}
		versions := make([]int, 0, len(applied))
		for v := range applied {
			versions = append(versions, v)
		}
		if len(versions) == 0 {
			return ekiterrors.New("账本为空，无可回退")
		}
		sort.Sort(sort.Reverse(sort.IntSlice(versions)))
		top := versions[0]
		var m *Migration
		for i := range migrations {
			if migrations[i].Version == top {
				m = &migrations[i]
				break
			}
		}
		if m == nil {
			return ekiterrors.Newf("账本版本 %d 不在注册表（注册表被裁剪？）——人工核对后删账本行", top)
		}
		if m.Down == nil {
			return ekiterrors.Newf("迁移 %d(%s) 不可逆（Down=nil）——回滚走备份还原，见 docs/UPGRADE_ROLLBACK_RUNBOOK.md", top, m.Name)
		}
		return gormx.InTransactionContext(ctx, db, func(tx *gorm.DB) error {
			if err := m.Down(ctx, tx); err != nil {
				return err
			}
			return tx.Where("version = ?", top).Delete(&model.SchemaMigration{}).Error
		})
	})
}

// MigrationStatus CLI status 行。
type MigrationStatus struct {
	Version      int
	Name         string
	Applied      bool
	AppliedAt    time.Time
	Irreversible bool
}

// MigrateStatus 账本×注册表对账视图（含账本有而注册表无的孤儿版本，Applied 标真
// Name 标 orphan）。
func MigrateStatus(ctx context.Context, db *gorm.DB) ([]MigrationStatus, error) {
	applied, err := appliedMigrations(ctx, db)
	if err != nil {
		return nil, err
	}
	out := make([]MigrationStatus, 0, len(migrations)+len(applied))
	seen := map[int]bool{}
	for _, m := range migrations {
		st := MigrationStatus{Version: m.Version, Name: m.Name, Irreversible: m.Down == nil}
		if row, ok := applied[m.Version]; ok {
			st.Applied = true
			st.AppliedAt = row.AppliedAt
		}
		seen[m.Version] = true
		out = append(out, st)
	}
	for v, row := range applied {
		if !seen[v] {
			out = append(out, MigrationStatus{Version: v, Name: row.Name + " (orphan)", Applied: true, AppliedAt: row.AppliedAt})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}

func appliedMigrations(ctx context.Context, db *gorm.DB) (map[int]model.SchemaMigration, error) {
	var rows []model.SchemaMigration
	if err := db.WithContext(ctx).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[int]model.SchemaMigration, len(rows))
	for _, r := range rows {
		out[r.Version] = r
	}
	return out, nil
}

// withMigrateLock 多副本串行化：PG 会话级咨询锁（拿锁→跑→释放）；sqlite/未知方言
// 直接跑（单写者语义已由 WAL+busy_timeout 承担）。
//
// 批次四百九十二收编：PG 路径委托上游 gormx.RunWithAdvisoryLock（gormx v0.10.0 /
// gormx#79——本仓提的库级原语）。它与本仓原实现同构（拿锁→执行→解锁钉同一条
// *sql.Conn，db.Connection 全程钉住），并多三面：解锁失败打 ERROR（本仓原实现
// 静默）、阻塞拿锁可被 ctx 取消中断、不支持方言返回类型化 ErrAdvisoryLockUnsupported
// 而非静默退化。历史病根（批次四百八十八实弹）：pg_advisory_lock 会话级，锁/解锁
// 落不同连接时空操作不报错 ⇒ 锁随连接归还池泄漏 ⇒ 第二副本首启挂死；单线程池
// LIFO 复用使其单进程不可见。
// sqlite 有意不走上游：上游对不支持方言显式报错，本仓 sqlite 的单写者直通是
// 既定语义（WAL+busy_timeout），在调用点按方言分流。
// 守门员回归见 migrate_lock_internal_test.go（锁内第二条独立连接必须拿不到 /
// 释放后立即可得——「解锁落错连接」变异精确红在泄漏判据上，真 PG16 实弹过）。
func withMigrateLock(ctx context.Context, db *gorm.DB, fn func(context.Context, *gorm.DB) error) error {
	if db.Name() != "postgres" {
		return fn(ctx, db)
	}
	if err := gormx.RunWithAdvisoryLock(ctx, db, migrateLockKey, func(tx *gorm.DB) error {
		return fn(ctx, tx)
	}); err != nil {
		return ekiterrors.Wrap(err, "迁移咨询锁")
	}
	return nil
}

// dropPendingInputColumn 迁移 0001（收编自原 dropLegacyColumns，语义不变）：
// pending_input 退役列探测式 DROP（AutoMigrate 只增不删；双方言探测分支）。
//
// ddl: breaking-ok 批次二百一十「兼容逻辑全量删除 + 老版本不再支持」裁定：pending_input
// 遗留列全链退役（引擎侧已无写入方）。**破坏性**：旧二进制仍写该列则 INSERT 失败——
// 故升级须「停旧起新」，不支持滚动双跑（与该裁定的前提一致）。
func dropPendingInputColumn(ctx context.Context, db *gorm.DB) error {
	var n int
	switch db.Name() {
	case "sqlite":
		if err := db.WithContext(ctx).Raw(
			`SELECT count(*) FROM pragma_table_info('bq_session') WHERE name = 'pending_input'`).Scan(&n).Error; err != nil {
			return err
		}
	case "postgres":
		if err := db.WithContext(ctx).Raw(
			`SELECT count(*) FROM information_schema.columns WHERE table_name = 'bq_session' AND column_name = 'pending_input'`).Scan(&n).Error; err != nil {
			return err
		}
	default:
		return nil // 未知方言不越位（AutoMigrate 已保证 schema 一致性）
	}
	if n == 0 {
		return nil
	}
	return db.WithContext(ctx).Exec(`ALTER TABLE bq_session DROP COLUMN pending_input`).Error
}

// backfillMemoryEntities 迁移 0002：把存量事实卡回填成实体行。
//
// # 为什么需要回填而不是「从今往后才有」
//
// 实体是事实卡的投影，但**投影是懒的**——只有新写入的事实卡才会带出实体行。
// 存量库里一张实体行都没有，于是「这个锚点有多少条事实」在存量数据上答不出来，
// 归一面与页面重生成也就无从起步。回填是让存量与增量同口径的唯一办法。
//
// # 幂等
//
// UpsertMemoryEntity 按派生标识 upsert，重复跑不产生重复行；计数每次重算，
// 不依赖上一轮的结果。
func backfillMemoryEntities(ctx context.Context, db *gorm.DB) error {
	// 表不存在 = 没有事实卡 = 无需回填。
	//
	// 正常路径（repo.Migrate）下 AutoMigrate 先建表再建账本，表必在；这里的
	// 存在性探测是为**单测的部分建库**与「库被裁剪到只剩部分表」的场合兜底。
	// 用方言探测而不是「跑一句 SQL 报错就当没有」——后者是拿错误文本做判定，
	// 而错误文本匹配在本仓已被列为系统性技术债（见 AGENTS.md 错误文本判定那节）。
	atomsExist, err := tableExists(ctx, db, "bq_memory_atom")
	if err != nil {
		return err
	}
	entityExist, err := tableExists(ctx, db, "bq_memory_entity")
	if err != nil {
		return err
	}
	if !atomsExist || !entityExist {
		return nil
	}
	var rows []model.MemoryAtom
	// subject 为空 = 全局锚点，无归属，不投影成实体（内核：全局事实是合法记忆）。
	if err := db.WithContext(ctx).Where("subject <> ''").Find(&rows).Error; err != nil {
		return err
	}
	type anchor struct{ kind, name string }
	seen := map[anchor]bool{}
	var order []anchor
	for _, r := range rows {
		a := anchor{kind: r.SubjectKind, name: r.Subject}
		if !seen[a] {
			seen[a] = true
			order = append(order, a)
		}
	}
	for _, a := range order {
		if _, err := UpsertMemoryEntity(ctx, db, a.kind, a.name); err != nil {
			return err
		}
	}
	return nil
}

// tableExists 表是否在（双方言探测；未知方言按「不在」处理，不越位）。
func tableExists(ctx context.Context, db *gorm.DB, table string) (bool, error) {
	var n int
	switch db.Name() {
	case "sqlite":
		if err := db.WithContext(ctx).Raw(
			`SELECT count(*) FROM pragma_table_info(?)`, table).Scan(&n).Error; err != nil {
			return false, err
		}
	case "postgres":
		if err := db.WithContext(ctx).Raw(
			`SELECT count(*) FROM information_schema.tables WHERE table_name = ?`, table).Scan(&n).Error; err != nil {
			return false, err
		}
	default:
		return false, nil
	}
	return n > 0, nil
}

// dropMemoryEntities 迁移 0002 的回退：清空实体与别名行。
//
// 别名表当前无写入源（归一面未接入），清空它不丢任何东西；实体行是事实卡的
// 投影，删掉之后重跑 Up 就能重建——所以这一步是可逆的，不需要走备份还原。
//
// 表不存在即无行可清（与 Up 侧同口径的探测，不拿错误文本做判定）。
func dropMemoryEntities(ctx context.Context, db *gorm.DB) error {
	for _, table := range []string{"bq_memory_entity", "bq_memory_alias"} {
		exists, err := tableExists(ctx, db, table)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		var row any = &model.MemoryEntity{}
		if table == "bq_memory_alias" {
			row = &model.MemoryAlias{}
		}
		if err := db.WithContext(ctx).Where("1 = 1").Delete(row).Error; err != nil {
			return err
		}
	}
	return nil
}

// resignMemoryAtoms 事实卡签名重算：签名口径加入**团队**（内核 v0.6.0 同一条纪律）。
//
// # 为什么必须重算
//
// 签名是**存起来的列**（且带唯一索引）。口径一改，老行的签名就与新口径不符——
// 于是「同一条事实」在老行上是旧签名、在新写入上是新签名，唯一索引拦不住重复
// （同一事实多出一张卡）；更要紧的是跨团队的同名事实在老行上撞成同一张卡
// ——那正是本次要修的**内容泄漏**（别队的事实建在别人的卡上）。
//
// # 幂等
//
// 新签名与（锚点, kind, 团队, 断言）绑定，重跑得到同一个值 ⇒ 幂等 ✓。
// 且重算不会撞唯一索引：老索引已保证 (锚点,kind,断言) 唯一，
// 新签名多一段团队 → 不同行的新签名必不同。
func resignMemoryAtoms(ctx context.Context, db *gorm.DB) error {
	// 表不存在 = 没有事实卡 = 无需重算（部分建库的单测/裁剪过的库）。
	// 用方言探测而不是「跑一句 SQL 报错就当没有」——错误文本匹配是本仓的系统性技术债。
	exists, err := tableExists(ctx, db, "bq_memory_atom")
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	const batch = 500
	var lastID uint64
	for {
		var rows []model.MemoryAtom
		if err := db.WithContext(ctx).Where("id > ?", lastID).Order("id ASC").Limit(batch).Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		for i := range rows {
			a := &rows[i]
			sig := MemorySignature(a.SubjectKind, a.Subject, a.Kind, a.TeamID, a.Assertion)
			if sig == a.Signature {
				continue
			}
			if err := db.WithContext(ctx).Model(&model.MemoryAtom{}).
				Where("id = ?", a.ID).Update("signature", sig).Error; err != nil {
				return err
			}
		}
		lastID = rows[len(rows)-1].ID
	}
}

// installTenantRLSPolicies 安装租户读面策略（批次三百八十三，P0 纵深防御第一步）。
//
// **只装不启用**——启用是显式运维动作（bianque rls enable），理由：
//  1. 策略一旦启用而调用点尚未传播租户上下文 ⇒ 未设上下文的读**读不到行**
//     （fail-closed）⇒ 直接把应用打瘫；
//  2. 启用必须是**留痕的运维动作**，不是"启动顺手做掉"——否则没人知道
//     某次启动把数据面防护的语义改了；
//  3. 策略本身**不改变任何行为**（未启用即惰性）⇒ 迁移是安全的。
//
// 幂等：同名策略走 ALTER POLICY，不存在才 CREATE（不先 DROP 再 CREATE——
// 那会在两条语句之间留一个无保护窗口）。
func installTenantRLSPolicies(ctx context.Context, db *gorm.DB) error {
	_, err := InstallTenantPolicies(ctx, db)
	return err
}

// addTeamToMemorySubjectPage 迁移 0005：画像表主键加 team_id（按队分页）。
//
// # 为什么必须改主键（而不是只加一列）
//
// 画像要「同一锚点每个队各一页」⇒ 键里必须有队 ✓。
// 而**只加一列不改主键**的话，SQLite 上主键仍是 (subject_kind, subject) ✓
// ⇒ 第二个队插同一锚点会撞 UNIQUE 约束 ✓ ⇒ 那一队的画像**根本存不下** ✓。
//
// ⚠️ 这不是推测，是实测（见 pk_spike 的同款实验）：
// AutoMigrate 只**加列**、**不动主键** ⇒ DDL 里 PRIMARY KEY 仍是两列 ✓
// ⇒ 插第二行报 `UNIQUE constraint failed: bq_memory_subject_page.subject_kind,
// bq_memory_subject_page.subject` ✓ ⇒ 跨队串页 ✓。
//
// ⇒ 所以这是「AutoMigrate 表达不了的 DDL」✓ ⇒ 归编号迁移 ✓（框架职责 ✓）。
//
// # 存量行怎么归队
//
// 归**全局页**（team_id=” ）✓：迁移前的画像是「全量事实的摘要」✓
// —— 它的内容**跨队** ✓，所以它不是一个干净的队页 ✓，
// 把它当全局页是最诚实的落法 ✓（读者仍能看到 ✓，不丢内容 ✓）。
// 真正的队页由**后续重生成**产出 ✓（事实卡变更会建占位行 ✓）。
//
// # 幂等
//
// 主键里已有 team_id ⇒ 直接跳过 ✓（重跑无副作用 ✓）。
func addTeamToMemorySubjectPage(ctx context.Context, db *gorm.DB) error {
	exists, err := tableExists(ctx, db, "bq_memory_subject_page")
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	switch db.Name() {
	case "sqlite":
		return rebuildSubjectPageTableSQLite(ctx, db)
	case "postgres":
		return addTeamColumnPostgres(ctx, db)
	default:
		return nil // 未知方言不越位
	}
}

// subjectPagePKHasTeam 主键里是否已经含 team_id（幂等判据）。
func subjectPagePKHasTeam(ctx context.Context, db *gorm.DB) (bool, error) {
	switch db.Name() {
	case "sqlite":
		var cols string
		if err := db.WithContext(ctx).Raw(
			`SELECT group_concat(name, ',') FROM pragma_table_info('bq_memory_subject_page') WHERE pk > 0`).
			Scan(&cols).Error; err != nil {
			return false, err
		}
		return strings.Contains(cols, "team_id"), nil
	case "postgres":
		var cols string
		if err := db.WithContext(ctx).Raw(
			`SELECT string_agg(a.attname, ',') FROM pg_index i
			 JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = ANY(i.indkey)
			 WHERE i.indrelid = 'bq_memory_subject_page'::regclass AND i.indisprimary`).
			Scan(&cols).Error; err != nil {
			return false, err
		}
		return strings.Contains(cols, "team_id"), nil
	default:
		return false, nil
	}
}

// rebuildSubjectPageTableSQLite：SQLite 改复合主键只能重建表。
//
// ⚠️ 顺序有讲究 ✓：先把老表**改名让位** ✓，再用 GORM 按新模型建**同名表**
// ⇒ 索引名与模型一致 ✓（若先建临时表再改名，索引会带着临时表名 ⇒
// 后续 AutoMigrate 会再建一个同名索引 ⇒ 两个索引 ✓ 冗余 ✓）。
//
// ⚠️ **改名不会带走索引名** ✓：SQLite 的索引名占 schema 全局命名空间 ✓，
// 老表的 `idx_bq_memory_subject_page_dirty` 随表改名后**仍占着这个名字** ✓
// ⇒ 随后的 CreateTable 建同名索引必撞「index ... already exists」✓
// ⇒ **新建 SQLite 库一律起不来** ✓（迁移 5 失败 ⇒ 平台不可用 ✓）。
// 实弹 2026-10-22：本机 data/bianque.db 与 e2e 沙箱库都卡在这条 ✓。
// ⇒ 修法：建新表**前**先把老表上那些显式索引删掉 ✓（新表建好时 GORM 按模型重建同名索引 ✓）。
//
// ⚠️ 整段在一个事务里 ✓（repo.Migrate 的单笔迁移事务 ✓）⇒ 半途失败整体回滚 ✓
// ⇒ 不会留下「表重建了一半」的悬空态 ✓。
func rebuildSubjectPageTableSQLite(ctx context.Context, db *gorm.DB) error {
	has, err := subjectPagePKHasTeam(ctx, db)
	if err != nil {
		return err
	}
	if has {
		return nil // 已是新主键（幂等）
	}
	const old = "bq_memory_subject_page_prev"
	_ = db.WithContext(ctx).Exec(`DROP TABLE IF EXISTS ` + old).Error
	if err := db.WithContext(ctx).Exec(
		`ALTER TABLE bq_memory_subject_page RENAME TO ` + old).Error; err != nil {
		return err
	}
	// 索引名腾位：删掉老表上的显式索引（sqlite_autoindex% 是主键/唯一约束的自动索引，
	// 随表存在，不占显式名，且改名后已随表改名 ⇒ 不必动）。
	if err := dropExplicitSQLiteIndexes(ctx, db, old); err != nil {
		return err
	}
	if err := db.Migrator().CreateTable(&model.MemorySubjectPage{}); err != nil {
		return err
	}
	// 搬数据：存量行归全局页（team_id='' ）✓。
	if err := db.WithContext(ctx).Exec(
		`INSERT INTO bq_memory_subject_page
		 (subject_kind, subject, team_id, content, user_notes, mock, dirty, generated_at, updated_at)
		 SELECT subject_kind, subject, '', content, user_notes, mock, dirty, generated_at, updated_at
		 FROM ` + old).Error; err != nil {
		return err
	}
	return db.WithContext(ctx).Exec(`DROP TABLE ` + old).Error
}

// dropExplicitSQLiteIndexes：删掉挂在 table 上的显式索引（跳过 sqlite_autoindex%）。
//
// 用途只有一个：表重建前把索引名腾出来——SQLite 的索引名占 schema 全局命名空间，
// 改表名不带走索引名 ⇒ 新表建同名索引必撞「already exists」。
func dropExplicitSQLiteIndexes(ctx context.Context, db *gorm.DB, table string) error {
	var names []string
	if err := db.WithContext(ctx).Table("sqlite_master").
		Where("type = 'index' AND tbl_name = ? AND name NOT LIKE 'sqlite_autoindex%'", table).
		Pluck("name", &names).Error; err != nil {
		return err
	}
	for _, n := range names {
		// 索引名来自 schema（不是外部输入），仍按标识符规则转义引号。
		quoted := `"` + strings.ReplaceAll(n, `"`, `""`) + `"`
		if err := db.WithContext(ctx).Exec(`DROP INDEX IF EXISTS ` + quoted).Error; err != nil {
			return err
		}
	}
	return nil
}

// addTeamColumnPostgres：PG 改主键不用重建表（换约束即可）。
func addTeamColumnPostgres(ctx context.Context, db *gorm.DB) error {
	has, err := subjectPagePKHasTeam(ctx, db)
	if err != nil {
		return err
	}
	if has {
		return nil
	}
	if err := db.WithContext(ctx).Exec(
		`ALTER TABLE bq_memory_subject_page ADD COLUMN IF NOT EXISTS team_id text NOT NULL DEFAULT ''`).Error; err != nil {
		return err
	}
	// ⚠️ ADD COLUMN IF NOT EXISTS 在**列已存在**时是**空操作**：不改列定义、也不回填存量行。
	// 生产实况（2026-10-22 发版实弹）：该列已由 AutoMigrate 建出（**可空、无 default**），
	// 存量 3 行 team_id 为 NULL ⇒ 上一句整句空转 ⇒ 随后的 ADD PRIMARY KEY 撞
	// SQLSTATE 23502（column "team_id" contains null values）⇒ 迁移失败 ⇒
	// 容器起不来 ⇒ **平台不可用**（健康闸正确拦下，没报假绿）。
	//
	// 故先回填再收紧，语义与 SQLite 方言的重建路径**同构**（那边把存量行抄成 team_id=''，
	// 即「归全局页」）。
	if err := db.WithContext(ctx).Exec(
		`UPDATE bq_memory_subject_page SET team_id = '' WHERE team_id IS NULL`).Error; err != nil {
		return err
	}
	// DEFAULT ''：列原本无 default ⇒ 后续**不显式带 team_id** 的 INSERT 会写 NULL
	// ⇒ 又撞 23502（这次是运行期而非迁移期，更难查）。
	if err := db.WithContext(ctx).Exec(
		`ALTER TABLE bq_memory_subject_page ALTER COLUMN team_id SET DEFAULT ''`).Error; err != nil {
		return err
	}
	if err := db.WithContext(ctx).Exec(
		`ALTER TABLE bq_memory_subject_page ALTER COLUMN team_id SET NOT NULL`).Error; err != nil {
		return err
	}
	if err := db.WithContext(ctx).Exec(
		`ALTER TABLE bq_memory_subject_page DROP CONSTRAINT IF EXISTS bq_memory_subject_page_pkey`).Error; err != nil {
		return err
	}
	return db.WithContext(ctx).Exec(
		`ALTER TABLE bq_memory_subject_page ADD PRIMARY KEY (subject_kind, subject, team_id)`).Error
}

// unifyCreatedByToCreator 迁移 0006：6 张隔离键表 created_by → creator（批733 列名
// 统一，归入 gormx/tenant 强制谓词罩，列名单列注册的前置）。
//
// # 为什么必须改列名而不是只加 gorm tag
//
// gormx/tenant 每库单列注册（WithColumn("creator")，按 Schema.LookUpField 匹配），
// created_by 列的表拿不到谓词 = 隔离静默缺口。六表（approval/session_share/artifact/
// eval_set/eval_run/automation）都是 per-user 私有面，语义就是行归属者 ⇒ 统一到
// creator。AutoMigrate 表达不了改列名 ⇒ 归编号迁移（0005 同款判据）。
//
// 探测式条件收敛（幂等可重入），三种形态三路径：
//   - 只有 created_by（未滚过的存量库）⇒ RENAME（最快，数据零拷贝）；
//   - 只有 creator（新库）⇒ 跳过；
//   - **双列并存（created_by + creator）⇒ 收敛：UPDATE 补数据 + DROP 旧列**。
//     这不是漂移，是必然中间态：GORM AutoMigrate「只加列不改名」铁律 ⇒ 带新 tag
//     的 AutoMigrate 先行会给存量表补一个空 creator 列（rev48 首滚实弹：旧 pod
//     在 RollingUpdate 双活窗口与新 pod 同跑迁移，AutoMigrate 加列成功、0006
//     rename 撞双列 fail-loud 拒启 ⇒ atomic 回滚 ⇒ 库里留下加了一半的列）。
//     收敛语义与 rename 等价（creator 最终含全部归属数据，created_by 消失）。
//
// 逆操作 Down 反向 rename（回滚到旧二进制前先 `bianque migrate down`——旧代码按
// created_by 取列；Down 只会见到 Up 成功后的单 creator 形态）。
func unifyCreatedByToCreator(ctx context.Context, db *gorm.DB) error {
	for _, tbl := range []string{
		"bq_approval", "bq_session_share", "bq_artifact", "bq_eval_set", "bq_eval_run", "bq_automation",
	} {
		// 表不存在 ⇒ no-op（家规容忍度：框架用例裸库跑注册表，探测式跳过；
		// 生产面 migrateAll 先行，表恒在）。
		exists, err := tableExists(ctx, db, tbl)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		hasOld, err := columnExists(ctx, db, tbl, "created_by")
		if err != nil {
			return err
		}
		hasNew, err := columnExists(ctx, db, tbl, "creator")
		if err != nil {
			return err
		}
		switch {
		case hasOld && hasNew:
			// 必然中间态收敛（AutoMigrate 先加列）：补数据 + 删旧列 ≡ rename。
			// creator 空位补 created_by；creator 已有值（重入/半程）不覆盖。
			if err := db.WithContext(ctx).Exec(fmt.Sprintf(
				`UPDATE %s SET creator = created_by WHERE creator IS NULL OR creator = ''`, tbl)).Error; err != nil {
				return err
			}
			if err := db.WithContext(ctx).Exec(
				fmt.Sprintf(`ALTER TABLE %s DROP COLUMN created_by`, tbl)).Error; err != nil {
				return err
			}
		case hasNew:
			continue // 新库 AutoMigrate 已建 creator，幂等跳过
		case hasOld:
			if err := db.WithContext(ctx).Exec(
				fmt.Sprintf(`ALTER TABLE %s RENAME COLUMN created_by TO creator`, tbl)).Error; err != nil {
				return err
			}
		default:
			return ekiterrors.Newf("迁移0006: %s 表在而两列全无，schema 漂移", tbl)
		}
	}
	return nil
}

// splitCreatorToCreatedBy 迁移 0006 的回退：反向 rename，恢复旧二进制兼容
// （helm 回滚前必须先跑本迁移 down——runbook 决策树见 docs/UPGRADE_ROLLBACK_RUNBOOK.md）。
func splitCreatorToCreatedBy(ctx context.Context, db *gorm.DB) error {
	for _, tbl := range []string{
		"bq_approval", "bq_session_share", "bq_artifact", "bq_eval_set", "bq_eval_run", "bq_automation",
	} {
		exists, err := tableExists(ctx, db, tbl)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		hasOld, err := columnExists(ctx, db, tbl, "created_by")
		if err != nil {
			return err
		}
		hasNew, err := columnExists(ctx, db, tbl, "creator")
		if err != nil {
			return err
		}
		switch {
		case hasOld && hasNew:
			return ekiterrors.Newf("迁移0006-down: %s 两列并存，schema 漂移", tbl)
		case hasOld:
			continue // 已是旧形态，幂等跳过
		case hasNew:
			if err := db.WithContext(ctx).Exec(
				fmt.Sprintf(`ALTER TABLE %s RENAME COLUMN creator TO created_by`, tbl)).Error; err != nil {
				return err
			}
		default:
			return ekiterrors.Newf("迁移0006-down: %s 表在而两列全无", tbl)
		}
	}
	return nil
}

// columnExists 双方言列探测（pragma_table_info / information_schema，与 tableExists
// 同一探测纪律：不拿错误文本做判定）。
func columnExists(ctx context.Context, db *gorm.DB, table, column string) (bool, error) {
	var n int
	switch db.Name() {
	case "sqlite":
		if err := db.WithContext(ctx).Raw(
			`SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&n).Error; err != nil {
			return false, err
		}
	case "postgres":
		if err := db.WithContext(ctx).Raw(
			`SELECT count(*) FROM information_schema.columns WHERE table_name = ? AND column_name = ?`,
			table, column).Scan(&n).Error; err != nil {
			return false, err
		}
	default:
		return false, nil
	}
	return n > 0, nil
}

// createRequirementSourceIndex 需求自动来源幂等索引（M1b，spec §4.1 E15/F25）：
// 部分唯一索引只约束**自动来源**（webhook/ticket/im）的 (source_type, source_ref)，
// 手动行（source_type='manual'，source_ref 恒空）不受约束——否则手动建两条同类
// 需求会撞约束（F25）。SQLite 与 PG 部分索引语法同形，双方言一条 SQL。
// 幂等形态：IF NOT EXISTS；重入/双活窗（批734 纪律）重跑无害。
func createRequirementSourceIndex(ctx context.Context, db *gorm.DB) error {
	// 表不存在 ⇒ no-op（0006 同款家规容忍度：注册表用例裸库跑注册表；生产面
	// migrateAll 先行，表恒在）。
	exists, err := tableExists(ctx, db, "bq_requirement")
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	sql := `CREATE UNIQUE INDEX IF NOT EXISTS bq_requirement_source_identity ` +
		`ON bq_requirement (source_type, source_ref) WHERE source_type <> 'manual'`
	return db.WithContext(ctx).Exec(sql).Error
}

func dropRequirementSourceIndex(ctx context.Context, db *gorm.DB) error {
	return db.WithContext(ctx).Exec(
		`DROP INDEX IF EXISTS bq_requirement_source_identity`).Error
}
