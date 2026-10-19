// 记忆适配层用例（批次三百五十三）：实体标识派生、锚点投影、事实卡↔内核形状
// 映射、store 契约往返、命名空间守卫。
//
// 钉的是**行为**不是实现：派生标识的确定性、投影的边界（全局事实不挂实体）、
// 退役事实不再算活跃、命名空间错配必须报错而不是静默查空集。
package memstore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/yi-nology/agent-memory/store"
	"github.com/yi-nology/agent-memory/types"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(
		&model.MemoryAtom{},
		&model.MemoryEntity{},
		&model.MemoryAlias{},
		&model.MemorySubjectPage{},
		&model.Setting{},
	); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db
}

// TestEntityID确定性 派生标识必须处处相等且可重算。
//
// 跨宿主搬家用的是标识而不是自增 ID：同一个锚点在任何环境都要算出同一个
// 标识，否则记忆搬家后认不出自己。
func TestEntityID确定性(t *testing.T) {
	a := EntityID("host", "web-03")
	if a != EntityID("host", "web-03") {
		t.Fatalf("同锚点两次派生应相等: %s vs %s", a, EntityID("host", "web-03"))
	}
	if a != EntityID("host", "  WEB-03  ") {
		t.Fatalf("大小写/空白归一后应同标识: %s vs %s", a, EntityID("host", "  WEB-03  "))
	}
	if a == EntityID("cluster", "web-03") {
		t.Fatalf("不同类型的锚点应不同标识")
	}
	if a == EntityID("host", "web-04") {
		t.Fatalf("不同锚点应不同标识")
	}
}

// TestProjectEntity全局不投影 全局事实不挂实体。
//
// 内核的类型注释写明「无归属时为空串——全局事实是合法记忆」；把它硬塞进一个
// 叫 global 的实体，会让它在实体维度上与具体对象平级，挤掉别人的召回额度。
func TestProjectEntity全局不投影(t *testing.T) {
	if _, ok := ProjectEntity(model.MemorySubjectGlobal, ""); ok {
		t.Fatalf("全局锚点不应投影出实体")
	}
	if _, ok := ProjectEntity(model.MemorySubjectHost, "  "); ok {
		t.Fatalf("空锚点值不应投影出实体")
	}
	ent, ok := ProjectEntity(model.MemorySubjectHost, "web-03")
	if !ok {
		t.Fatalf("host 锚点应投影出实体")
	}
	if ent.EntityType != types.EntityType(model.MemorySubjectHost) {
		t.Fatalf("实体类型应透传宿主词表: %q", ent.EntityType)
	}
	if ent.CanonicalName != "web-03" {
		t.Fatalf("规范名应小写归一: %q", ent.CanonicalName)
	}
	if ent.ID != EntityID(model.MemorySubjectHost, "web-03") {
		t.Fatalf("实体标识应与派生一致")
	}
}

// TestAttachEntity幂等与计数 挂载幂等，计数是活跃事实卡数。
func TestAttachEntity幂等与计数(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)

	atom := &model.MemoryAtom{
		SubjectKind: model.MemorySubjectHost, Subject: "web-03",
		Assertion: "磁盘 sdb 已更换为新盘", Kind: model.MemoryAtomKindFact,
		Importance: "high", Status: model.MemoryAtomActive, CreatedBy: "distill",
	}
	if err := AttachEntity(ctx, db, atom); err != nil {
		t.Fatalf("挂载实体失败: %v", err)
	}
	// 再挂一次：不得产生第二行
	if err := AttachEntity(ctx, db, atom); err != nil {
		t.Fatalf("重复挂载失败: %v", err)
	}
	var rows []model.MemoryEntity
	if err := db.Find(&rows).Error; err != nil {
		t.Fatalf("查实体失败: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("实体行应只有一行（幂等）: %d", len(rows))
	}
	if rows[0].AtomCount != 0 {
		t.Fatalf("尚未落库的事实卡不计入活跃数: %d", rows[0].AtomCount)
	}
}

// Test计数重算 活跃事实卡数随状态变化重算，不是增量累加。
func Test计数重算(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)

	for _, assertion := range []string{"磁盘 sdb 已更换", "内核参数已调优"} {
		a := &model.MemoryAtom{
			SubjectKind: model.MemorySubjectHost, Subject: "web-03",
			Assertion: assertion, Kind: model.MemoryAtomKindFact,
			Importance: "medium", Status: model.MemoryAtomActive, CreatedBy: "user",
		}
		// 走宿主的真实写入路径（签名由 repo 计算并占唯一索引），
		// 再挂实体——实体计数数的是**库里**的活跃事实卡，没落库的卡不算数。
		if _, _, err := repo.CreateMemoryAtom(ctx, db, a); err != nil {
			t.Fatalf("落库失败: %v", err)
		}
		if err := AttachEntity(ctx, db, a); err != nil {
			t.Fatalf("挂载失败: %v", err)
		}
	}
	var row model.MemoryEntity
	if err := db.Where("canonical_name = ?", "web-03").First(&row).Error; err != nil {
		t.Fatalf("取实体失败: %v", err)
	}
	if row.AtomCount != 2 {
		t.Fatalf("活跃事实卡数应为 2: %d", row.AtomCount)
	}
	// 作废一条 → 计数重算为 1
	if err := db.Model(&model.MemoryAtom{}).Where("assertion = ?", "磁盘 sdb 已更换").
		Update("status", model.MemoryAtomDeprecated).Error; err != nil {
		t.Fatalf("作废失败: %v", err)
	}
	if err := AttachEntity(ctx, db, &model.MemoryAtom{
		SubjectKind: model.MemorySubjectHost, Subject: "web-03",
	}); err != nil {
		t.Fatalf("重算失败: %v", err)
	}
	if err := db.Where("canonical_name = ?", "web-03").First(&row).Error; err != nil {
		t.Fatalf("取实体失败: %v", err)
	}
	if row.AtomCount != 1 {
		t.Fatalf("作废一条后活跃数应为 1: %d", row.AtomCount)
	}
}

// TestRebuildEntities 存量事实卡（没挂过实体）可全量重建。
func TestRebuildEntities(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)

	// 存量行：直接落库，不走挂载
	for _, assertion := range []string{"事实 A", "事实 B", "事实 C"} {
		a := &model.MemoryAtom{
			SubjectKind: model.MemorySubjectCluster, Subject: "c1",
			Assertion: assertion, Kind: model.MemoryAtomKindFact,
			Importance: "low", Status: model.MemoryAtomActive, CreatedBy: "distill",
		}
		if _, _, err := repo.CreateMemoryAtom(ctx, db, a); err != nil {
			t.Fatalf("落库失败: %v", err)
		}
	}
	n, err := RebuildEntities(ctx, db)
	if err != nil {
		t.Fatalf("重建失败: %v", err)
	}
	if n != 1 {
		t.Fatalf("应重建出 1 个实体: %d", n)
	}
	var row model.MemoryEntity
	if err := db.Where("canonical_name = ?", "c1").First(&row).Error; err != nil {
		t.Fatalf("取实体失败: %v", err)
	}
	if row.AtomCount != 3 {
		t.Fatalf("重建后活跃数应为 3: %d", row.AtomCount)
	}
}

// Test退役事实不算活跃 映射到内核形状后已退役的卡不能被当成活跃。
//
// 这条最要紧：内核的 Active() 判据是「继任者为空且退役时刻为零」，映射错了
// 会把作废的事实照送进 prompt，而那种失效在内容上完全看不出来。
func Test退役事实不算活跃(t *testing.T) {
	dep := &model.MemoryAtom{
		ID: 7, SubjectKind: model.MemorySubjectHost, Subject: "web-03",
		Assertion: "已作废的事实", Kind: model.MemoryAtomKindFact,
		Importance: "high", Status: model.MemoryAtomDeprecated, CreatedBy: "user",
		UpdatedAt: time.Now().UTC(),
	}
	card := atomToCard(dep)
	if card.Active() {
		t.Fatalf("已作废的事实不得算活跃")
	}
	if card.DeprecatedAt.IsZero() {
		t.Fatalf("退役时刻须落值（否则 Active() 判不出来）")
	}
	active := atomToCard(&model.MemoryAtom{
		ID: 8, SubjectKind: model.MemorySubjectHost, Subject: "web-03",
		Assertion: "在用的事实", Status: model.MemoryAtomActive, Importance: "high",
	})
	if !active.Active() {
		t.Fatalf("活跃事实应算活跃")
	}
	if active.EntityID == "" {
		t.Fatalf("host 锚点的事实卡应带实体标识")
	}
}

// Test映射脱敏与来源 内核的 Provenance 字段要拿到真实值。
func Test映射脱敏与来源(t *testing.T) {
	card := atomToCard(&model.MemoryAtom{
		SubjectKind: model.MemorySubjectHost, Subject: "web-03",
		Assertion: "x", Status: model.MemoryAtomActive, Importance: "high",
		CreatedBy: "distill", Redacted: true,
	})
	if !card.Provenance.Redacted {
		t.Fatalf("Redacted 标记应透传")
	}
	if card.Provenance.Origin != types.OriginModel {
		t.Fatalf("distill 应映射为 OriginModel: %q", card.Provenance.Origin)
	}
	if card.Provenance.Host != HostID {
		t.Fatalf("宿主标识应透传: %q", card.Provenance.Host)
	}
	if card.Confidence != types.ConfidenceMed {
		t.Fatalf("宿主无置信度维度，应恒为中档: %q", card.Confidence)
	}
	unknown := atomToCard(&model.MemoryAtom{
		SubjectKind: model.MemorySubjectHost, Subject: "web-03",
		CreatedBy: "某个没见过的来源",
	})
	if unknown.Provenance.Origin != "" {
		t.Fatalf("未知来源应留空而不是猜: %q", unknown.Provenance.Origin)
	}
}

// TestStore契约往返 适配器满足内核的事实卡面。
func TestStore契约往返(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	s := New(db, DefaultNamespace)
	ns := DefaultNamespace

	// 先有实体（SaveAtom 要靠它反查锚点）
	ent := &types.Entity{EntityType: types.EntityType(model.MemorySubjectHost), CanonicalName: "web-03"}
	if err := s.SaveEntity(ctx, ns, ent); err != nil {
		t.Fatalf("存实体失败: %v", err)
	}
	if ent.ID == "" {
		t.Fatalf("实体标识应被回填")
	}

	card := &types.AtomCard{
		EntityID:      ent.ID,
		Assertion:     "磁盘 sdb 已更换为新盘",
		VerbatimQuote: "更换了 sdb 盘",
		Importance:    types.ImportanceHigh,
	}
	if err := s.SaveAtom(ctx, ns, card); err != nil {
		t.Fatalf("存卡失败: %v", err)
	}
	if card.ID == "" {
		t.Fatalf("落库后应回填事实卡标识")
	}

	got, err := s.GetAtom(ctx, ns, card.ID)
	if err != nil {
		t.Fatalf("取卡失败: %v", err)
	}
	if got.Assertion != card.Assertion {
		t.Fatalf("断言应原样往返: %q", got.Assertion)
	}
	if got.EntityID != ent.ID {
		t.Fatalf("实体标识应往返: %q", got.EntityID)
	}
	if got.Importance != types.ImportanceHigh {
		t.Fatalf("重要度应往返: %q", got.Importance)
	}

	// 按实体过滤
	atoms, err := s.ListAtoms(ctx, ns, store.AtomFilter{ActiveOnly: true, EntityIDs: []string{ent.ID}})
	if err != nil {
		t.Fatalf("列卡失败: %v", err)
	}
	if len(atoms) != 1 {
		t.Fatalf("按实体过滤应命中 1 条: %d", len(atoms))
	}

	// 词法检索
	found, err := s.SearchAtoms(ctx, ns, "sdb", 10)
	if err != nil {
		t.Fatalf("检索失败: %v", err)
	}
	if len(found) != 1 {
		t.Fatalf("检索应命中 1 条: %d", len(found))
	}

	// 计数
	st, err := s.CountStats(ctx, ns)
	if err != nil {
		t.Fatalf("计数失败: %v", err)
	}
	if st.Atoms != 1 || st.ActiveAtoms != 1 || st.Entities != 1 {
		t.Fatalf("计数不对: %+v", st)
	}

	// 软退役后不再算活跃
	if err := s.DeprecateAtom(ctx, ns, card.ID, time.Now().UTC()); err != nil {
		t.Fatalf("作废失败: %v", err)
	}
	st, err = s.CountStats(ctx, ns)
	if err != nil {
		t.Fatalf("计数失败: %v", err)
	}
	if st.ActiveAtoms != 0 {
		t.Fatalf("作废后活跃数应为 0: %d", st.ActiveAtoms)
	}
}

// Test命名空间守卫 错配必须报错，不能静默查空集。
//
// 静默查空集看起来跟「没有记忆」一模一样——那是最难查的一类故障。
func Test命名空间守卫(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	s := New(db, DefaultNamespace)

	_, err := s.ListAtoms(ctx, "别的库", store.AtomFilter{})
	if !errors.Is(err, ErrNamespaceMismatch) {
		t.Fatalf("错命名空间应报 ErrNamespaceMismatch: %v", err)
	}
	_, err = s.GetAtom(ctx, "别的库", "1")
	if !errors.Is(err, ErrNamespaceMismatch) {
		t.Fatalf("错命名空间应报 ErrNamespaceMismatch: %v", err)
	}
	if err := s.SetMeta(ctx, "别的库", "k", "v"); !errors.Is(err, ErrNamespaceMismatch) {
		t.Fatalf("错命名空间应报 ErrNamespaceMismatch: %v", err)
	}
}

// TestSaveAtom无锚点 缺实体标识必须报错，不能静默丢卡。
func TestSaveAtom无锚点(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	s := New(db, DefaultNamespace)

	err := s.SaveAtom(ctx, DefaultNamespace, &types.AtomCard{Assertion: "没有归属的事实"})
	if !errors.Is(err, ErrNoAnchor) {
		t.Fatalf("无锚点应报 ErrNoAnchor: %v", err)
	}
}

// Test取不到时是哨兵 不存在的卡/实体必须返回内核的哨兵错误。
func Test取不到时是哨兵(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	s := New(db, DefaultNamespace)

	if _, err := s.GetAtom(ctx, DefaultNamespace, "999"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("应返 store.ErrNotFound: %v", err)
	}
	if _, err := s.GetEntity(ctx, DefaultNamespace, "ent_x"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("应返 store.ErrNotFound: %v", err)
	}
	if _, err := s.FindEntityByName(ctx, DefaultNamespace, "没有这个实体"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("应返 store.ErrNotFound: %v", err)
	}
}

// Test元数据带命名空间前缀 记忆的元数据键不能与别的域撞名。
func Test元数据带命名空间前缀(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	s := New(db, DefaultNamespace)

	if err := s.SetMeta(ctx, DefaultNamespace, "schema_version", "1"); err != nil {
		t.Fatalf("写元数据失败: %v", err)
	}
	v, err := s.GetMeta(ctx, DefaultNamespace, "schema_version")
	if err != nil {
		t.Fatalf("读元数据失败: %v", err)
	}
	if v != "1" {
		t.Fatalf("元数据应原样往返: %q", v)
	}
	var row model.Setting
	if err := db.First(&row).Error; err != nil {
		t.Fatalf("查设置失败: %v", err)
	}
	if row.Key == "schema_version" {
		t.Fatalf("元数据键应带命名空间前缀，实际: %q", row.Key)
	}
}
