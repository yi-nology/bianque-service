// Package dialect 数据库**方言差异吸收**（叶子层：gormx 方言单源 + 本仓强语义层，
// 零驱动 import——鸭子类型取结构化面不变）。
//
// ⭐ 批次五百五十九收编：文本兜底内核换成 gormx.IsUniqueViolation（gormx#77/#163
// 修复族的方言吸收单源——补本仓版漏掉的 gorm.ErrDuplicatedKey 哨兵、
// pgconn 的 "(SQLSTATE 23505)" 邻接文案、mysql 方言）；批次 592 删掉本层最后的
// 「裸词宽兜底」（小写 unique/duplicate 子串）——三方言真实措辞已被 gormx 窄判据
// 覆盖，裸词只会把非约束错误误判成唯一冲突。本仓只保留**类型面优先不翻案**。
//
// # 为什么需要它
//
// 本仓默认驱动是 SQLite（`github.com/glebarez/sqlite`），PG 部署走
// `gorm.io/driver/postgres`（pgx）。两者**唯一索引冲突**的错误形态不同：
//
//	SQLite: "constraint failed: UNIQUE constraint failed: bq_user.username (2067)"     ← **大写 UNIQUE**
//	PG:     "duplicate key value violates unique constraint \"...\" (SQLSTATE 23505)"  ← **小写 duplicate**
//
// 上层若用文本匹配判定「唯一冲突」，必然**各漏一方方言**——本仓实测两处判据口径
// **正好相反**：`service/identity` 用小写 ⇒ **SQLite 漏判**（SQLite 是本仓默认驱动！）；
// `credentials` 用大写 ⇒ **PG 漏判**。同一件事，两处判定面不一致 ⇒ 两条都不可靠。
//
// # 为什么落在这一层（而不是 repo 层）
//
// repo 层本可以吸收，但 `internal/credentials` 的依赖声明（`docs/architecture-policy.yaml`
// 的 modules 段）是 `[model, ext:github.com/oekit]`——**零编排层依赖**，不允许它依赖 repo
// ⇒ 谓词若只在 repo 层，`credentials` 就用不上 ⇒ **单源就落不了地**。
//
// 故下沉到**纯 stdlib 叶子包**：`repo` / `service` / `credentials` 都能依赖它，
// 且**谁都不把驱动耦合进业务层**——本包**零 import 驱动**，只用**鸭子类型**取结构化面。
//
// # 判定顺序
//
//  1. **类型面**（主路径）：
//     - SQLite → 错误链里 `Code() int` == 2067（`SQLITE_CONSTRAINT_UNIQUE`）；
//     - PG → 错误链里 `SQLState() string` == "23505"（`unique_violation`）。
//
//     两者都**零 import**（只用接口断言），错误被 `%w` 包装也能取回（`errors.As` 走链）。
//
//  2. **文本兜底**：类型面取不到时交 gormx 的**窄判据**（各驱动确切措辞 +
//     gorm 哨兵 + 码邻接形态），外加一层**短语级**大小写不敏感兜底
//     （`unique constraint failed` / `duplicate key value` / `duplicate entry`）；
//     **不认裸词**（unique/duplicate 单独出现不构成判据）。
//
// 兜底留在本层（不是业务层）⇒ 不把「错误文本长什么样」的债散进上层。
//
// # 与「busy 判定」的关系
//
// busy 判定已收编（批次四百八十八）：`repo.isBusyErr` = `gormx.IsBusyErr` 单源委托
// （gormx v0.9.0/gormx#77 类型化判定 + 上游「真 busy」集成用例闭合了本仓无法验证
// 等价性的历史待办）。本包只管 duplicate 一族；两条判据仍**不要合并成一个大判定面**
// （busy 的重试语义与 duplicate 的拒绝语义不同）。
package dialect

import (
	"errors"
	"strings"

	"github.com/oekit/gormx"
)

const (
	// sqliteUniqueCode SQLITE_CONSTRAINT_UNIQUE（SQLite 唯一索引冲突）。
	//
	// 为什么只认 2067、不认 1555（PRIMARY KEY 冲突）：本仓的唯一冲突场景全是
	// **业务唯一索引**（用户名 / team_slug / 邀请码），主键是自增不会撞。
	sqliteUniqueCode = 2067
	// pgUniqueViolationState PG unique_violation 的 SQLSTATE。
	pgUniqueViolationState = "23505"
)

// sqliteCoder SQLite 驱动的结构化错误面
// （`github.com/glebarez/go-sqlite.Error` 的 `Code() int`）。
//
// **鸭子类型**：本包零 import 驱动（见包注释「为什么落在这一层」）。
type sqliteCoder interface{ Code() int }

// pgSQLState PG 驱动的结构化错误面
// （`github.com/jackc/pgx/v5/pgconn.PgError` 的 `SQLState() string`）。
type pgSQLState interface{ SQLState() string }

// IsUniqueViolation 唯一索引冲突判定（双方言）。
//
// 返回 true ⇒ 这次失败是**唯一约束冲突**（可安全地转成 409 之类的业务语义）。
//
// 判定面：**类型面优先**（命中类型但码不符 ⇒ 直接 false，不再看文本——
// 类型面说「不是」时，文本面不该翻案）；类型面取不到 ⇒ gormx 窄判据 +
// 短语级大小写不敏感兜底。
func IsUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	// 1. 类型面优先（不翻案）：命中类型但码不符 ⇒ false，文本面不翻案。
	var sq sqliteCoder
	if errors.As(err, &sq) {
		return sq.Code() == sqliteUniqueCode
	}
	var pg pgSQLState
	if errors.As(err, &pg) {
		return pg.SQLState() == pgUniqueViolationState
	}
	// 2. gormx 方言吸收单源兜底（批次五百五十九收编）：gorm.ErrDuplicatedKey
	//    哨兵（本层旧版漏判面）+ pgconn "(SQLSTATE 23505)" 邻接文案 + mysql 方言。
	if gormx.IsUniqueViolation(err) {
		return true
	}
	// 3. gormx 的方言措辞匹配**区分大小写**（SQLite 生产形态是大写 UNIQUE、MySQL
	//    是大写 Duplicate）——补一层**短语级**大小写不敏感兜底。只认完整短语，
	//    不认裸词（裸词宽兜底已于批次 592 删除：它会把「duplicate field name」
	//    这类非约束错误误判成唯一冲突）。
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint failed") ||
		strings.Contains(msg, "duplicate key value") ||
		strings.Contains(msg, "duplicate entry")
}
