package repo

import (
	"context"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// 迁移 0005：画像表主键加 team_id（按队分页）。
//
// # 为什么这条迁移必须自己写（不能靠 AutoMigrate）
//
// 实测（探针）：AutoMigrate 只**加列**、**不动主键** ⇒ DDL 里
// PRIMARY KEY 仍是 (subject_kind, subject) ⇒ 第二个队插同一锚点直接
// `UNIQUE constraint failed` ⇒ 跨队串页 ⇒ 队页根本存不下。
//
// ⇒ 这是「AutoMigrate 表达不了的 DDL」⇒ 归编号迁移（框架职责）。
//
// # 用例钉三件事
//
//	① **迁移后主键含 team_id** ⇒ 两队同锚点能各存一行；
//	② **存量行不丢** ⇒ 迁移前写的行还在（且归全局页）；
//	③ **幂等** ⇒ 重跑无副作用（不重复搬、不报错）。
func TestMigration0005AddsTeamToSubjectPage(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}

	// 造一张**旧形状**的表（主键两列，无 team_id）。
	if err := db.WithContext(ctx).Exec(`CREATE TABLE bq_memory_subject_page (
		subject_kind text NOT NULL, subject text NOT NULL, content text,
		user_notes text, mock numeric, dirty numeric, generated_at datetime, updated_at datetime,
		PRIMARY KEY (subject_kind, subject))`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(ctx).Exec(
		`INSERT INTO bq_memory_subject_page (subject_kind, subject, content, mock, dirty)
		 VALUES ('host', 'h1', '存量画像', 1, 0)`).Error; err != nil {
		t.Fatal(err)
	}

	// 跑迁移。
	if err := addTeamToMemorySubjectPage(ctx, db); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	// ① 两队同锚点能各存一行。
	if err := db.WithContext(ctx).Create(&model.MemorySubjectPage{
		SubjectKind: "host", Subject: "h1", TeamID: "team-a", Content: "A 队画像",
	}).Error; err != nil {
		t.Fatalf("A 队行插不进（主键没换成功）: %v", err)
	}
	if err := db.WithContext(ctx).Create(&model.MemorySubjectPage{
		SubjectKind: "host", Subject: "h1", TeamID: "team-b", Content: "B 队画像",
	}).Error; err != nil {
		t.Fatalf("B 队行插不进（主键没换成功）: %v", err)
	}

	// ② 存量行不丢，且归全局页。
	var legacy model.MemorySubjectPage
	if err := db.WithContext(ctx).
		Where("subject_kind = ? AND subject = ? AND team_id = ''", "host", "h1").
		Take(&legacy).Error; err != nil {
		t.Fatalf("存量行丢了: %v", err)
	}
	if legacy.Content != "存量画像" {
		t.Errorf("存量行内容不对: %q", legacy.Content)
	}

	// ③ 幂等：重跑不报错、不重复搬。
	if err := addTeamToMemorySubjectPage(ctx, db); err != nil {
		t.Fatalf("重跑迁移报错（不幂等）: %v", err)
	}
	var cnt int64
	if err := db.WithContext(ctx).Model(&model.MemorySubjectPage{}).Count(&cnt).Error; err != nil {
		t.Fatal(err)
	}
	if cnt != 3 {
		t.Fatalf("重跑后行数应仍是 3（存量 + 两队），实际 %d", cnt)
	}
}

// 迁移 0005 的 **生产真实形状**：老表带着 AutoMigrate 建出来的显式索引
// （`idx_bq_memory_subject_page_dirty`）。
//
// # 为什么这条必须单列（上面那条为什么没抓到）
//
// 上面那条判据造的老表是**裸 CREATE TABLE** ⇒ 没有 dirty 索引 ⇒ 恰好绕开了缺陷。
// 而生产实况是 AutoMigrate 先建过表 ⇒ `dirty` 列带显式索引 ⇒ 迁移时：
//
//	① ALTER TABLE ... RENAME TO ..._prev ⇒ **索引名仍占着**（SQLite 索引名在 schema
//	   全局命名空间里，改表名不带走索引名）；
//	② CreateTable 建同名索引 ⇒ 撞「index idx_bq_memory_subject_page_dirty already exists」
//	   ⇒ 迁移 5 失败 ⇒ **新建 SQLite 库一律起不来**（平台不可用）。
//
// 判据纪律：**复刻生产真实形状**（列已存在 + 索引已存在），不是干净形状。
func TestMigration0005SQLiteWithExistingIndex(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}

	// 老形状表 + AutoMigrate 留下的显式索引（生产真实形状）。
	if err := db.WithContext(ctx).Exec(`CREATE TABLE bq_memory_subject_page (
		subject_kind text NOT NULL, subject text NOT NULL, content text,
		user_notes text, mock numeric, dirty numeric, generated_at datetime, updated_at datetime,
		PRIMARY KEY (subject_kind, subject))`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(ctx).Exec(
		`CREATE INDEX idx_bq_memory_subject_page_dirty ON bq_memory_subject_page(dirty)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(ctx).Exec(
		`INSERT INTO bq_memory_subject_page (subject_kind, subject, content, mock, dirty)
		 VALUES ('host', 'h1', '存量画像', 1, 0)`).Error; err != nil {
		t.Fatal(err)
	}

	// 迁移不得因索引重名失败。
	if err := addTeamToMemorySubjectPage(ctx, db); err != nil {
		t.Fatalf("迁移失败（索引重名？）: %v", err)
	}

	// 存量行不丢，且归全局页。
	var legacy model.MemorySubjectPage
	if err := db.WithContext(ctx).
		Where("subject_kind = ? AND subject = ? AND team_id = ''", "host", "h1").
		Take(&legacy).Error; err != nil {
		t.Fatalf("存量行丢了: %v", err)
	}
	if legacy.Content != "存量画像" {
		t.Errorf("存量行内容不对: %q", legacy.Content)
	}

	// 新表上索引要真的建起来（删老索引腾位不是为了把索引删没了）。
	var idx int64
	if err := db.WithContext(ctx).Table("sqlite_master").
		Where("type = 'index' AND name = ?", "idx_bq_memory_subject_page_dirty").
		Count(&idx).Error; err != nil {
		t.Fatal(err)
	}
	if idx != 1 {
		t.Fatalf("dirty 索引应在新表上存在（1 个），实际 %d", idx)
	}
}

// 迁移 0005 之后的**读写面**：画像按 (锚点, 队) 分行，读面取「全局 + 可见队」。
//
// 这条钉的是**可见口径** ✓：读者看到的页 = 全局页 + 自己所属队的页 ✓
// ⇒ 与事实卡面的可见口径同款 ✓（两面不一致 ⇒ 画像会带出读者看不到的事实 ✓）。
func TestSubjectPageTeamScopedRead(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(ctx).AutoMigrate(&model.MemorySubjectPage{}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []model.MemorySubjectPage{
		{SubjectKind: "host", Subject: "h1", TeamID: "", Content: "全局页"},
		{SubjectKind: "host", Subject: "h1", TeamID: "team-a", Content: "A 队页"},
		{SubjectKind: "host", Subject: "h1", TeamID: "team-b", Content: "B 队页"},
	} {
		if err := db.WithContext(ctx).Create(&p).Error; err != nil {
			t.Fatal(err)
		}
	}

	// A 队读者：全局页 + A 队页，**不含 B 队页** ✓。
	pages, err := ListSubjectPagesForTeams(ctx, db, "host", "h1", []string{"team-a"})
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 {
		t.Fatalf("A 队读者应看到 2 页（全局 + 本队），实际 %d: %+v", len(pages), pages)
	}
	for _, p := range pages {
		if p.Content == "B 队页" {
			t.Fatal("A 队读者看到了 B 队页：跨队泄漏")
		}
	}

	// 无队读者：只看全局页 ✓。
	pages, err = ListSubjectPagesForTeams(ctx, db, "host", "h1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 1 || pages[0].TeamID != "" {
		t.Fatalf("无队读者应只看全局页，实际 %+v", pages)
	}
}

// SaveSubjectPage 的 upsert 语义：全局页（team_id 为空串）**第二次保存要更新**。
//
// ⚠️ 这条钉的是一个 GORM 陷阱 ✓：db.Save 靠「主键有没有值」判断 insert/update ✓，
// 而全局页的 team_id 是**空串** ⇒ GORM 认定主键不全 ⇒ 每次都 INSERT ⇒
// 第二次保存撞 UNIQUE ⇒「画像生成一次之后就再也存不进去」。
func TestSaveSubjectPageUpsertsGlobalPage(t *testing.T) {
	ctx := context.Background()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(ctx).AutoMigrate(&model.MemorySubjectPage{}); err != nil {
		t.Fatal(err)
	}
	p := &model.MemorySubjectPage{SubjectKind: "host", Subject: "h1", TeamID: "", Content: "第一版"}
	if err := SaveSubjectPage(ctx, db, p); err != nil {
		t.Fatalf("首次保存失败: %v", err)
	}
	p.Content = "第二版"
	if err := SaveSubjectPage(ctx, db, p); err != nil {
		t.Fatalf("二次保存失败（upsert 退化成 insert 了？）: %v", err)
	}
	got, err := GetSubjectPage(ctx, db, "host", "h1", "")
	if err != nil || got == nil {
		t.Fatalf("取不到全局页: %v %+v", err, got)
	}
	if got.Content != "第二版" {
		t.Fatalf("全局页没被更新: %q", got.Content)
	}
}
