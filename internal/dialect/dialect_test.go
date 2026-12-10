package dialect

// 方言差异吸收层的判据（批次三百八十 · D1 修复）：
//
// 钉住四件事：
//  1. **双方言都能判中**：SQLite（2067）与 PG（23505）真实唯一冲突 ⇒ true；
//  2. **文本兜底走窄判据**：各驱动确切措辞（含大小写变体）命中；裸词不命中（批次 592 删宽兜底）；
//  3. **类型面优先**：错误链里带结构化码但码不对 ⇒ false，**文本面不翻案**；
//  4. **包装不失真**：`%w` 包装后仍能取回类型面。

import (
	"errors"
	"os"
	"testing"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fakeCoder 自造带结构化码的错误（用来钉「类型面优先于文本面」）。
type fakeCoder struct {
	code int
	msg  string
}

func (e fakeCoder) Error() string { return e.msg }
func (e fakeCoder) Code() int     { return e.code }

func TestIsUniqueViolationSQLite(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE probe (id INTEGER PRIMARY KEY, slug TEXT NOT NULL UNIQUE)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO probe (slug) VALUES ('x')`).Error; err != nil {
		t.Fatal(err)
	}
	dupErr := db.Exec(`INSERT INTO probe (slug) VALUES ('x')`).Error
	if dupErr == nil {
		t.Fatal("预期唯一冲突")
	}
	if !IsUniqueViolation(dupErr) {
		t.Fatalf("SQLite 唯一冲突应判真: %v", dupErr)
	}
	// 非唯一冲突 ⇒ 假
	notNull := db.Exec(`INSERT INTO probe (slug) VALUES (NULL)`).Error
	if notNull == nil {
		t.Fatal("预期 NOT NULL 冲突")
	}
	if IsUniqueViolation(notNull) {
		t.Fatalf("NOT NULL 冲突不应判成唯一冲突: %v", notNull)
	}
}

func TestIsUniqueViolationPostgres(t *testing.T) {
	dsn := os.Getenv("BQ_PG_DSN")
	if dsn == "" {
		t.Skip("BQ_PG_DSN 未设置，跳过 PG 方言判定")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("连 PG 失败: %v", err)
	}
	if err := db.Exec(`DROP TABLE IF EXISTS probe_dialect_uniq`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TABLE probe_dialect_uniq (id SERIAL PRIMARY KEY, slug TEXT UNIQUE)`).Error; err != nil {
		t.Fatal(err)
	}
	defer db.Exec(`DROP TABLE IF EXISTS probe_dialect_uniq`)
	if err := db.Exec(`INSERT INTO probe_dialect_uniq (slug) VALUES ('x')`).Error; err != nil {
		t.Fatal(err)
	}
	dupErr := db.Exec(`INSERT INTO probe_dialect_uniq (slug) VALUES ('x')`).Error
	if dupErr == nil {
		t.Fatal("预期唯一冲突")
	}
	if !IsUniqueViolation(dupErr) {
		t.Fatalf("PG 唯一冲突应判真: %v", dupErr)
	}
}

func TestIsUniqueViolationTextFallback(t *testing.T) {
	// 类型面取不到（普通错误）时，交 gormx 的窄判据：SQLite / PG / MySQL 的
	// **确切措辞**都要命中。
	for _, msg := range []string{
		"constraint failed: UNIQUE constraint failed: bq_user.username (2067)",
		"unique constraint failed: bq_user.username", // 小写形态（短语级大小写不敏感兜底）
		`ERROR: duplicate key value violates unique constraint "bq_user_username_key"`,
		"Error 1062: Duplicate entry 'x' for key 'bq_user.username'",
	} {
		if !IsUniqueViolation(errors.New(msg)) {
			t.Fatalf("文本兜底应命中 %q", msg)
		}
	}
	// 裸词不再是判据（批次 592 删掉旧宽兜底）：非约束错误里出现 unique/duplicate
	// 字样不再误判成唯一冲突。
	for _, msg := range []string{
		"connection refused",
		"disk I/O error",
		"no such table: bq_user",
		"UNIQUE",
		"duplicate",
		"duplicate field name in request",
		"",
	} {
		if IsUniqueViolation(errors.New(msg)) {
			t.Fatalf("窄判据不应命中 %q", msg)
		}
	}
}

func TestIsUniqueViolationTypeBeatsText(t *testing.T) {
	// 类型面说「不是唯一冲突」时，**文本面不翻案**（哪怕文本里含 unique）。
	err := fakeCoder{code: 1555, msg: "UNIQUE constraint failed: fake"}
	if IsUniqueViolation(err) {
		t.Fatalf("类型面码不符时不应判真（文本面不翻案）: %v", err)
	}
	// 类型面说「是」时同样直接定论。
	if !IsUniqueViolation(fakeCoder{code: 2067, msg: "whatever"}) {
		t.Fatal("类型面码相符应判真")
	}
}

func TestIsUniqueViolationWrappedKeepsType(t *testing.T) {
	// 错误被 %w 包装后仍能取回类型面（errors.As 走链）。
	inner := fakeCoder{code: 2067, msg: "boom"}
	wrapped := ekiterrors.Wrapf(inner, "写入用户失败")
	if !IsUniqueViolation(wrapped) {
		t.Fatalf("包装后仍应判真: %v", wrapped)
	}
}

func TestIsUniqueViolationNil(t *testing.T) {
	if IsUniqueViolation(nil) {
		t.Fatal("nil 不应判真")
	}
}

// ── 批次五百五十九收编增量（gormx.IsUniqueViolation 内核）──

// TestIsUniqueViolationGormxDedupSentinel gorm.ErrDuplicatedKey 哨兵（GORM 类型化）
// 此前被本层漏判——旧版文本兜底看文案含不含 unique/duplicate，哨兵文案若不含
// 这两个词即漏判。收编 gormx 单源后哨兵命中（errors.Is 链）。
func TestIsUniqueViolationGormxDedupSentinel(t *testing.T) {
	if !IsUniqueViolation(gorm.ErrDuplicatedKey) {
		t.Fatal("gorm.ErrDuplicatedKey 哨兵应判唯一冲突（收编增量）")
	}
	if !IsUniqueViolation(ekiterrors.Wrapf(gorm.ErrDuplicatedKey, "wrapped")) {
		t.Fatal("包装后的哨兵应经 errors.Is 链命中")
	}
}

// TestIsUniqueViolationSQLState23505TextForm pgconn.Error() 的码邻接文案形态
// ("(SQLSTATE 23505)")——旧裸词兜底不覆盖（不含 unique/duplicate 词），
// gormx 单源覆盖（收编增量）。
func TestIsUniqueViolationSQLState23505TextForm(t *testing.T) {
	if !IsUniqueViolation(errors.New("insert failed (SQLSTATE 23505)")) {
		t.Fatal("23505 邻接文案应命中（gormx 单源增量）")
	}
}
