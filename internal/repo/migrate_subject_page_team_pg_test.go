package repo

// 迁移 0005 的 **PostgreSQL 方言**真库判据（2026-10-22 生产发版实弹补）。
//
// # 为什么必须补这条（缺口本身就是事故根因）
//
// 该迁移的判据此前**只覆盖 SQLite**（重建表路径），而生产是 **PostgreSQL**（换约束路径）
// ⇒ PG 侧零判据 ⇒ 缺陷直接漏到生产：
//
//	ALTER TABLE … ADD COLUMN IF NOT EXISTS team_id text NOT NULL DEFAULT ''
//
// 在列**已存在**时是**空操作**（不改列定义、不回填存量行）。生产实况：该列已由
// AutoMigrate 建出（**可空、无 default**），存量 3 行 team_id 为 NULL ⇒ 上一句整句空转
// ⇒ 随后的 `ADD PRIMARY KEY (subject_kind, subject, team_id)` 撞 SQLSTATE 23502
// （column "team_id" contains null values）⇒ **迁移失败 ⇒ 容器起不来 ⇒ 平台不可用**
// （2026-10-22 215 发版实弹：健康闸正确拦下，没报假绿）。
//
// # 本用例钉的是「生产真实形状」
//
// 复刻生产的表形状（**列已存在 + 可空 + 无 default + 存量行为 NULL**），
// 而非「列不存在」的干净形状——后者是 SQLite 判据的形状，恰好绕开了缺陷。
//
// 断言：① 迁移能过（不撞 23502）；② 存量行不丢且归全局页（team_id=''），
// 与 SQLite 方言同构；③ 两队同锚点能各存一行（主键真换成功）；
// ④ 列被收紧（NOT NULL + DEFAULT ''，后续不显式带 team_id 的 INSERT 不会写 NULL）；
// ⑤ 幂等（重跑无副作用）。
//
// # 隔离形态：独立 schema + 事务内 SET LOCAL search_path
//
// ⚠️ **不得碰 public schema**（前车之鉴）：本判据第一版用 `DROP TABLE` + `defer DROP`
// 直接动共享 public 表 ⇒ 把表重建成 postgres 独占 ⇒ **丢了共享面**（授权/策略/其它
// 用例的依赖）⇒ 连累同包的真 PG 用例 ⇒ **判据自己成了事故源**。
//
// 现在的形态：事务内 `CREATE SCHEMA` + `SET LOCAL search_path` ⇒ 迁移的每条裸表名
// 语句都命中**探针 schema 里那张同名表**（`subjectPagePKHasTeam` 的 `'…'::regclass`
// 同理随 search_path 解析）⇒ 与生产解析规则同形 ⇒ 而 public 面**一根手指都不碰**。
// 末尾 ROLLBACK ⇒ 连 schema 都不留（PG 的 DDL 事务性）⇒ 零痕迹、可反复跑。
//
// 默认跳过（BQ_PG_DSN 未设置时）：与仓内其余真 PG 判据同约定。

import (
	"context"
	"os"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func TestMigration0005AddsTeamToSubjectPagePostgres(t *testing.T) {
	dsn := os.Getenv("BQ_PG_DSN")
	if dsn == "" {
		t.Skip("BQ_PG_DSN 未设置，跳过迁移 0005 的 PG 方言判定")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("连 PG 失败: %v", err)
	}
	ctx := context.Background()

	// 整段跑在**一个事务**里，末尾回滚：PG 的 DDL 是事务性的 ⇒ 建 schema/建表/
	// 迁移/断言全在事务内做 ⇒ 回滚即完全复原（连 schema 都不留）。
	tx := db.Begin()
	defer tx.Rollback()

	// 探针 schema + search_path：迁移代码里的裸表名（bq_memory_subject_page）由此
	// 解析到探针表 ⇒ public 面**零接触**。
	if err := tx.WithContext(ctx).Exec(`CREATE SCHEMA migrate_probe`).Error; err != nil {
		t.Fatalf("建探针 schema 失败: %v", err)
	}
	if err := tx.WithContext(ctx).Exec(`SET LOCAL search_path = migrate_probe`).Error; err != nil {
		t.Fatalf("切探针 search_path 失败: %v", err)
	}

	// 造一张**生产真实形状**的表：team_id 列**已存在**、**可空**、**无 default**，
	// 存量行 team_id 为 NULL，主键仍是旧的两列。
	if err := tx.WithContext(ctx).Exec(`CREATE TABLE bq_memory_subject_page (
		subject_kind varchar(16) NOT NULL, subject varchar(128) NOT NULL,
		content text, user_notes text, mock boolean, dirty boolean,
		generated_at timestamptz, updated_at timestamptz,
		team_id varchar(64),
		PRIMARY KEY (subject_kind, subject))`).Error; err != nil {
		t.Fatal(err)
	}
	if err := tx.WithContext(ctx).Exec(
		`INSERT INTO bq_memory_subject_page (subject_kind, subject, content, mock, dirty, team_id)
		 VALUES ('host', 'h1', '存量画像', true, false, NULL)`).Error; err != nil {
		t.Fatal(err)
	}

	// 跑迁移（生产走的就是这条路径）。
	if err := addTeamToMemorySubjectPage(ctx, tx); err != nil {
		t.Fatalf("迁移失败（生产实况：team_id 含 NULL 时 ADD PRIMARY KEY 撞 23502）: %v", err)
	}

	// ② 存量行不丢且归全局页。
	var legacy model.MemorySubjectPage
	if err := tx.WithContext(ctx).
		Where("subject_kind = ? AND subject = ? AND team_id = ''", "host", "h1").
		Take(&legacy).Error; err != nil {
		t.Fatalf("存量行丢了（或没归全局页）: %v", err)
	}
	if legacy.Content != "存量画像" {
		t.Errorf("存量行内容不对: %q", legacy.Content)
	}

	// ③ 两队同锚点能各存一行（主键真换成功）。
	for _, tc := range []struct{ team, content string }{
		{"team-a", "A 队画像"}, {"team-b", "B 队画像"},
	} {
		if err := tx.WithContext(ctx).Create(&model.MemorySubjectPage{
			SubjectKind: "host", Subject: "h1", TeamID: tc.team, Content: tc.content,
		}).Error; err != nil {
			t.Fatalf("%s 队行插不进（主键没换成功）: %v", tc.team, err)
		}
	}

	// ④ 列被收紧：NOT NULL + DEFAULT ''（否则后续不带 team_id 的 INSERT 写 NULL）。
	var nullable, hasDefault string
	if err := tx.WithContext(ctx).Raw(
		`SELECT is_nullable, column_default FROM information_schema.columns
		 WHERE table_schema = 'migrate_probe' AND table_name = 'bq_memory_subject_page'
		   AND column_name = 'team_id'`).
		Row().Scan(&nullable, &hasDefault); err != nil {
		t.Fatal(err)
	}
	if nullable != "NO" {
		t.Errorf("team_id 应为 NOT NULL，实际 is_nullable=%s", nullable)
	}
	if hasDefault == "" || hasDefault == "NULL" {
		t.Errorf("team_id 应有 DEFAULT ''，实际 column_default=%q", hasDefault)
	}

	// ⑤ 幂等：重跑无副作用。
	if err := addTeamToMemorySubjectPage(ctx, tx); err != nil {
		t.Fatalf("重跑迁移报错（不幂等）: %v", err)
	}
	var cnt int64
	if err := tx.WithContext(ctx).Model(&model.MemorySubjectPage{}).Count(&cnt).Error; err != nil {
		t.Fatal(err)
	}
	if cnt != 3 {
		t.Fatalf("重跑后行数应仍是 3（存量 + 两队），实际 %d", cnt)
	}
}
