// 记忆适配层用例（批次三百五十三）：实体标识派生、锚点投影、事实卡↔内核形状
// 映射、store 契约往返、命名空间守卫、状态只进不退、归属迁移。
//
// 钉的是**行为**不是实现：派生标识的确定性、投影的边界（全局事实不挂实体）、
// 退役事实不再算活跃、命名空间错配必须报错而不是静默查空集、退役不可被写回
// 复活、待裁决不可被顺手提升、归属迁移要去重键与实体投影一起跟上。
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
	found, err := s.SearchAtoms(ctx, ns, "sdb", store.AtomFilter{Limit: 10})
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
// Test退役哨兵翻译 宿主 repo 的 ErrMemoryAtomNotFound 必须翻成内核的
// store.ErrNotFound，非法入参则**不得**混成 404。
//
// 两件事都是一个判据的两面：内核按 errors.Is(err, store.ErrNotFound) 决定 404，
// 其余错误一律当存储故障上抛。若 repo 的哨兵裸穿过去，症状是「退役一条不存在的
// 卡」被报成「数据库坏了」；反过来把参数错也归 not found，则「传错 id」被报成
// 「这条卡不存在」——两者都会把排查引向错误的方向。
func Test退役哨兵翻译(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	s := New(db, DefaultNamespace)

	if err := s.DeprecateAtom(ctx, DefaultNamespace, "987654", time.Now().UTC()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("作废不存在的卡应报 ErrNotFound: %v", err)
	}
	if err := s.SupersedeAtom(ctx, DefaultNamespace, "987654", "1"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("退役不存在的卡应报 ErrNotFound: %v", err)
	}
	if err := s.SupersedeAtom(ctx, DefaultNamespace, "1", "abc"); err == nil || errors.Is(err, store.ErrNotFound) {
		t.Fatalf("非法继任者标识应是参数错误而不是 not found: %v", err)
	}
}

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

// ── 状态与退役：只进不退 ──

// Test退役卡写回不被复活 已退役的卡写回来时不得被改回活跃。
//
// 「复活」是最阴的一类失效：内容上完全看不出来（还是那句断言），但它已经
// 不是当前事实了——过时的事实混进 prompt，模型会照着它答，且答得理直气壮。
//
// 这里复现最狠的那种：来件是内核现造的卡，**根本不知道**这张卡已经退役。
// 库里那份状态是权威，只有来件显式带退役信息才允许改状态。
func Test退役卡写回不被复活(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	s := New(db, DefaultNamespace)
	ns := DefaultNamespace

	ent := &types.Entity{EntityType: types.EntityType(model.MemorySubjectHost), CanonicalName: "web-03"}
	if err := s.SaveEntity(ctx, ns, ent); err != nil {
		t.Fatalf("存实体失败: %v", err)
	}
	card := &types.AtomCard{EntityID: ent.ID, Assertion: "磁盘 sdb 已更换", Importance: types.ImportanceHigh}
	if err := s.SaveAtom(ctx, ns, card); err != nil {
		t.Fatalf("存卡失败: %v", err)
	}
	if err := s.DeprecateAtom(ctx, ns, card.ID, time.Now().UTC()); err != nil {
		t.Fatalf("作废失败: %v", err)
	}

	// 内核现造一张卡（不带任何退役信息）写回去。
	again := &types.AtomCard{ID: card.ID, EntityID: ent.ID, Assertion: "磁盘 sdb 已更换"}
	if err := s.SaveAtom(ctx, ns, again); err != nil {
		t.Fatalf("回写失败: %v", err)
	}
	var row model.MemoryAtom
	if err := db.Where("id = ?", card.ID).First(&row).Error; err != nil {
		t.Fatalf("查行失败: %v", err)
	}
	if row.Status != model.MemoryAtomDeprecated {
		t.Fatalf("退役卡不得被写回复活: %q", row.Status)
	}
	// 退役也不该被「顺手」清成活跃——活跃数是 0
	st, err := s.CountStats(ctx, ns)
	if err != nil {
		t.Fatalf("计数失败: %v", err)
	}
	if st.ActiveAtoms != 0 {
		t.Fatalf("退役后活跃数应为 0: %d", st.ActiveAtoms)
	}
}

// Test待裁决卡不被提升 needs_review 是待人工裁决，写回来不得被顺手提升成 active。
//
// 提升成 active 等于绕过裁决直接进召回集——那条卡本身就被标记为「疑似矛盾」。
func Test待裁决卡不被提升(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	s := New(db, DefaultNamespace)
	ns := DefaultNamespace

	ent := &types.Entity{EntityType: types.EntityType(model.MemorySubjectHost), CanonicalName: "web-03"}
	if err := s.SaveEntity(ctx, ns, ent); err != nil {
		t.Fatalf("存实体失败: %v", err)
	}
	card := &types.AtomCard{EntityID: ent.ID, Assertion: "疑似矛盾的事实"}
	if err := s.SaveAtom(ctx, ns, card); err != nil {
		t.Fatalf("存卡失败: %v", err)
	}
	if err := db.Model(&model.MemoryAtom{}).Where("id = ?", card.ID).
		Update("status", model.MemoryAtomNeedsReview).Error; err != nil {
		t.Fatalf("标待裁决失败: %v", err)
	}

	again := &types.AtomCard{ID: card.ID, EntityID: ent.ID, Assertion: "疑似矛盾的事实"}
	if err := s.SaveAtom(ctx, ns, again); err != nil {
		t.Fatalf("回写失败: %v", err)
	}
	var row model.MemoryAtom
	if err := db.Where("id = ?", card.ID).First(&row).Error; err != nil {
		t.Fatalf("查行失败: %v", err)
	}
	if row.Status != model.MemoryAtomNeedsReview {
		t.Fatalf("待裁决的卡不得被写回提升: %q", row.Status)
	}
}

// Test待裁决与无时刻都不算活跃 映射到内核形状后，这两种都不得算活跃。
//
// 宿主的召回只取 active（needs_review 明确不参与召回）；映射成「活跃」等于
// 让待裁决的卡绕过人审直接进 prompt。
//
// 无时刻的退役行同理：内核的 Active() 判据是「退役时刻为零」，零值就是
// 「从未退役」——兜底必须落非零值。
func Test待裁决与无时刻都不算活跃(t *testing.T) {
	pending := atomToCard(&model.MemoryAtom{
		ID: 10, SubjectKind: model.MemorySubjectHost, Subject: "web-03",
		Assertion: "疑似矛盾的事实", Status: model.MemoryAtomNeedsReview,
	})
	if pending.Active() {
		t.Fatalf("待裁决的事实不得算活跃")
	}
	if pending.DeprecatedAt.IsZero() {
		t.Fatalf("待裁决的卡也要落非零时刻（Active() 靠它判）")
	}
	// 退役行两个时刻都没有（手工造的老行）→ 兜底不得落成零
	legacy := atomToCard(&model.MemoryAtom{
		ID: 11, SubjectKind: model.MemorySubjectHost, Subject: "web-03",
		Assertion: "老行：没有时刻", Status: model.MemoryAtomDeprecated,
	})
	if legacy.Active() {
		t.Fatalf("无时刻的退役行也不得算活跃")
	}
	if legacy.DeprecatedAt.IsZero() {
		t.Fatalf("退役时刻兜底必须落非零值")
	}
}

// ── 归属迁移与时间戳 ──

// Test归属迁移改签名 归一合并把卡改挂到另一个实体时，归属、去重键、实体投影
// 都要跟着走。
//
// 内核的 entity.Resolver.Merge 就是这么干的（改 EntityID 后 SaveAtom 回去）。
// 宿主侧若只改内容不改归属，卡会留在旧实体上——合并静默失效，而症状是
// 「两个实体各自记着同一条事实」，在内容上完全看不出来。
func Test归属迁移改签名(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	s := New(db, DefaultNamespace)
	ns := DefaultNamespace

	entA := &types.Entity{EntityType: types.EntityType(model.MemorySubjectHost), CanonicalName: "web-03"}
	entB := &types.Entity{EntityType: types.EntityType(model.MemorySubjectHost), CanonicalName: "web-04"}
	for _, e := range []*types.Entity{entA, entB} {
		if err := s.SaveEntity(ctx, ns, e); err != nil {
			t.Fatalf("存实体失败: %v", err)
		}
	}
	card := &types.AtomCard{EntityID: entA.ID, Assertion: "磁盘 sdb 已更换", Importance: types.ImportanceHigh}
	if err := s.SaveAtom(ctx, ns, card); err != nil {
		t.Fatalf("存卡失败: %v", err)
	}
	before := repo.MemorySignature(model.MemorySubjectHost, "web-03", model.MemoryAtomKindFact, "", "磁盘 sdb 已更换")

	// 归一合并：卡改挂到另一个实体。
	card.EntityID = entB.ID
	card.UpdatedAt = time.Now().UTC()
	if err := s.SaveAtom(ctx, ns, card); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	var row model.MemoryAtom
	if err := db.Where("id = ?", card.ID).First(&row).Error; err != nil {
		t.Fatalf("查行失败: %v", err)
	}
	if row.SubjectKind != model.MemorySubjectHost || row.Subject != "web-04" {
		t.Fatalf("归属应迁到新实体: %s/%s", row.SubjectKind, row.Subject)
	}
	after := repo.MemorySignature(model.MemorySubjectHost, "web-04", model.MemoryAtomKindFact, "", "磁盘 sdb 已更换")
	if row.Signature != after {
		t.Fatalf("去重签名应按新锚点重算: %s vs %s", row.Signature, after)
	}
	if row.Signature == before {
		t.Fatalf("换锚点后签名不该不变（去重键与归属会对不上）")
	}
	// 实体投影跟着迁：旧实体 0 条，新实体 1 条
	var oldEnt, newEnt model.MemoryEntity
	if err := db.Where("id = ?", entA.ID).First(&oldEnt).Error; err != nil {
		t.Fatalf("取旧实体失败: %v", err)
	}
	if err := db.Where("id = ?", entB.ID).First(&newEnt).Error; err != nil {
		t.Fatalf("取新实体失败: %v", err)
	}
	if oldEnt.AtomCount != 0 {
		t.Fatalf("旧实体的活跃数应回落: %d", oldEnt.AtomCount)
	}
	if newEnt.AtomCount != 1 {
		t.Fatalf("新实体的活跃数应为 1: %d", newEnt.AtomCount)
	}
}

// Test时间戳兜底 零值时刻不得原样落库。
//
// 零值 updated_at 有两个后果：排序退化（零值排最后），以及「退役时刻以
// updated_at 代偿」的判据失效（零=从未退役）。
func Test时间戳兜底(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	s := New(db, DefaultNamespace)
	ns := DefaultNamespace

	ent := &types.Entity{EntityType: types.EntityType(model.MemorySubjectHost), CanonicalName: "web-03"}
	if err := s.SaveEntity(ctx, ns, ent); err != nil {
		t.Fatalf("存实体失败: %v", err)
	}
	card := &types.AtomCard{EntityID: ent.ID, Assertion: "无时刻的事实", UpdatedAt: time.Now().UTC()}
	if err := s.SaveAtom(ctx, ns, card); err != nil {
		t.Fatalf("存卡失败: %v", err)
	}
	// 更新路径：来件不带时刻
	card.UpdatedAt = time.Time{}
	if err := s.SaveAtom(ctx, ns, card); err != nil {
		t.Fatalf("回写失败: %v", err)
	}
	var row model.MemoryAtom
	if err := db.Where("id = ?", card.ID).First(&row).Error; err != nil {
		t.Fatalf("查行失败: %v", err)
	}
	if row.UpdatedAt.IsZero() {
		t.Fatalf("零值时刻不得原样落库")
	}
}

// Test来源映射 内核声明的来源性质要落到宿主的建卡来源上。
//
// 宿主只有三个来源槽位（distill/user/event），内核有五种来源性质。映射错了
// 的代价是审计链指错人——「谁建立的这张卡」指错了人去查，方向就错了。
func Test来源映射(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	s := New(db, DefaultNamespace)
	ns := DefaultNamespace

	ent := &types.Entity{EntityType: types.EntityType(model.MemorySubjectHost), CanonicalName: "web-03"}
	if err := s.SaveEntity(ctx, ns, ent); err != nil {
		t.Fatalf("存实体失败: %v", err)
	}
	cases := []struct {
		origin types.OriginKind
		want   string
		why    string
	}{
		{types.OriginModel, "distill", "模型产出即蒸馏产物"},
		{types.OriginOperator, "user", "人工显式写入"},
		{types.OriginExternal, "event", "外部系统推送"},
		{types.OriginTool, "event", "工具产出既非人工也非模型蒸馏"},
		{"", "distill", "没标来源按内核写卡的实际路径取：蒸馏产物"},
	}
	for i, tc := range cases {
		card := &types.AtomCard{
			EntityID:   ent.ID,
			Assertion:  "来源映射用例 " + string(rune('A'+i)),
			Provenance: types.Provenance{Origin: tc.origin},
		}
		if err := s.SaveAtom(ctx, ns, card); err != nil {
			t.Fatalf("存卡失败: %v", err)
		}
		var row model.MemoryAtom
		if err := db.Where("id = ?", card.ID).First(&row).Error; err != nil {
			t.Fatalf("查行失败: %v", err)
		}
		if row.CreatedBy != tc.want {
			t.Fatalf("%s：来源应落 %q，实际 %q", tc.why, tc.want, row.CreatedBy)
		}
		// 反向映射要能读回去
		if got := originOf(row.CreatedBy); got == "" {
			t.Fatalf("%s：来源应能反向映射回内核性质", tc.why)
		}
	}
}

// Test宽松检索命中任一词 宽松路是 OR 匹配：只含查询里**一个**词的那条事实也进候选。
//
// # 为什么钉它
//
// 严格路是词的合取 ⇒ 多话题查询（「磁盘 内存 清理」）几乎打不中——上游的宽松路
// 专门补这个洞（两路名次再由 RRF 融合）。
//
// ⚠️ **上游 v0.9.0 起那一片换了位置**：它不再是 `store.AtomStore` 的方法，
// 而是**可选能力** `store.AtomLooseSearcher`（内核运行时探测 + 缺了就回落严格路）。
// 起因是上游 issue #12：那一版把宽松路加进已发布接口 ⇒ 仓外实现者
// （含本层）**升级当天编译失败**。上游 v0.9.0 撤回该要求。
// ⇒ 本层继续实现它**照旧有效**（本仓有自己的召回链要用），
// 且不再是被上游强制的那一片；上游那边也**不实现也能编译**
// （代价是召回回落到严格路，症状是「多话题查询打不中」）。
// 本层若把它实现成「和严格路一样」，那这一片就是**空实现**：接口在、行为没变，
// 上游融合器拿到的两路名次完全一样 ⇒ 融合等于没做，而症状是「Recall 上不去」
// 且看不出原因。
//
// # 顺带钉住两件事
//
// ① 宽松**不等于**放宽归属：别队的事实仍进不来（过滤在取数层生效）；
// ② 切不出词元的查询（纯标点）⇒ 命中集为空而不是报错。
func Test宽松检索命中任一词(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	s := New(db, DefaultNamespace)
	ns := DefaultNamespace

	ent := &types.Entity{EntityType: types.EntityType(model.MemorySubjectHost), CanonicalName: "web-03"}
	if err := s.SaveEntity(ctx, ns, ent); err != nil {
		t.Fatalf("存实体失败: %v", err)
	}
	// 本队事实：只含「磁盘」，不含「内存」「清理」。
	mine := &types.AtomCard{EntityID: ent.ID, Assertion: "磁盘长期偏小",
		Scope: types.Scope("t1"), Importance: types.ImportanceHigh}
	if err := s.SaveAtom(ctx, ns, mine); err != nil {
		t.Fatalf("存卡失败: %v", err)
	}
	// 别队事实：含「内存」——若归属过滤失效，它会混进命中集。
	other := &types.AtomCard{EntityID: ent.ID, Assertion: "内存占用偏高",
		Scope: types.Scope("t2"), Importance: types.ImportanceHigh}
	if err := s.SaveAtom(ctx, ns, other); err != nil {
		t.Fatalf("存卡失败: %v", err)
	}

	// 严格路：整串匹配 ⇒ 「磁盘 内存 清理」打不中只含一个词的那条。
	strict, err := s.SearchAtoms(ctx, ns, "磁盘 内存 清理", store.AtomFilter{Limit: 10, Scope: types.Scope("t1")})
	if err != nil {
		t.Fatalf("严格检索失败: %v", err)
	}
	if len(strict) != 0 {
		t.Fatalf("严格路不该命中只含一个词的卡: %d", len(strict))
	}

	// 宽松路：命中任一词 ⇒ 本队那条进候选（别队那条被归属过滤挡掉——两件事在
	// 同一条查询里一起钉，避免只钉了 OR 却漏了归属）。
	loose, err := s.SearchAtomsLoose(ctx, ns, "磁盘 内存 清理", store.AtomFilter{Limit: 10, Scope: types.Scope("t1")})
	if err != nil {
		t.Fatalf("宽松检索失败: %v", err)
	}
	if len(loose) != 1 {
		t.Fatalf("宽松路应只命中本队那条: %d", len(loose))
	}
	if loose[0].Assertion != mine.Assertion {
		t.Fatalf("宽松路命中的应是本队那条: %q", loose[0].Assertion)
	}

	// 查别队：宽松路能命中它（OR 匹配生效），但不含本队那条。
	scoped, err := s.SearchAtomsLoose(ctx, ns, "内存", store.AtomFilter{Limit: 10, Scope: types.Scope("t2")})
	if err != nil {
		t.Fatalf("宽松检索失败: %v", err)
	}
	if len(scoped) != 1 || scoped[0].Assertion != other.Assertion {
		t.Fatalf("查别队应只命中别队那条: %d", len(scoped))
	}

	// 切不出词元（纯标点）⇒ 空命中集，不是报错。
	none, err := s.SearchAtomsLoose(ctx, ns, "!!!", store.AtomFilter{Limit: 10})
	if err != nil {
		t.Fatalf("纯标点查询不该报错: %v", err)
	}
	if len(none) != 0 {
		t.Fatalf("纯标点查询应无命中: %d", len(none))
	}
}
