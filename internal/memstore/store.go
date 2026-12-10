package memstore

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"gorm.io/gorm"

	"github.com/yi-nology/agent-memory/pipeline/entity"
	"github.com/yi-nology/agent-memory/store"
	"github.com/yi-nology/agent-memory/types"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 编译期契约自证：适配器确实满足内核要的那几片存储面。
//
// 刻意**不**声明 store.Store（全量 9 片 + Transaction + Close）：扁鹊当前没有
// 捕获面、候选面、树、情节、审计这些表，声称实现了全量 Store 就是造假——
// 那会让内核的流水线以为有面可用，实际一调就炸。
//
// 内核自己把存储拆成小接口正是为了这个：「阶段只允许碰哪些表在类型上可见」。
// 本层只实现实际有的三片：事实卡面、归一面、元数据面。
//
// ⚠️ 另有一片是**可选能力**（内核 v0.9.0 起）：宽松词面检索。
// 它**不在** store.AtomStore 里了——上游把它撤出契约面，正是为了不再让
// 仓外实现者「升级当天编译失败」（上游 issue #12）。故这行断言不是必需，
// 而是**主动认领**：本层实现了它 ⇒ 内核探测得到就会用（宽松路真的开着）；
// 将来上游改了这片能力的签名 ⇒ 这行当场红，而不是等到召回悄悄退化。
var (
	_ store.AtomStore         = (*Store)(nil)
	_ store.MetaStore         = (*Store)(nil)
	_ entity.Store            = (*Store)(nil)
	_ store.AtomLooseSearcher = (*Store)(nil)
)

// DefaultNamespace 扁鹊记忆面的默认命名空间。
//
// 团队维度挂在**事实卡**上（model.MemoryAtom.TeamID），不是挂在库上，所以扁鹊
// 记忆当前是单命名空间。这个常量把「单」这件事写明，而不是让调用方随手传个
// 空串——空串看不出是哪个库。
const DefaultNamespace store.Namespace = "default"

// searchScan 词法检索的扫描上限（Go 侧包含匹配）。
//
// 与宿主的 memory_search 工具同口径：记忆库规模小（无索引需求），一次全量
// 扫描比维护倒排索引便宜；且 Go 侧匹配不引入 SQL LIKE 的通配符语义
// （用户输入里的 % 会变成通配符，把搜索范围悄悄放大）。
const searchScan = 300

// ErrNamespaceMismatch 传入的命名空间与本适配器绑定的不一致。
//
// 不静默忽略的原因：内核的 store 契约把 namespace 做成显式参数，就是为了
// 「写错了 namespace 在调用点就看得到」。适配器若忽略它，传错会退化成静默
// 查空集——而空集看起来跟「没有记忆」一模一样。
var ErrNamespaceMismatch = errors.New("memstore: 命名空间与适配器绑定的不一致")

// ErrNoAnchor 事实卡没有可确定的锚点（内核形状里只有实体标识，宿主行必须
// 带锚点；全局事实两者都无法提供）。
var ErrNoAnchor = errors.New("memstore: 事实卡无法确定锚点（缺实体标识）")

// Store 扁鹊记忆面适配成内核存储契约的适配器。
//
// 生命周期：随进程装配一次，长期持有。不实现 Close——底层是宿主自己的数据库
// 连接，生命周期由宿主管（内核的 store.Store.Close 是给自带连接的后端用的）。
type Store struct {
	db *gorm.DB
	ns store.Namespace
}

// New 造适配器。
func New(db *gorm.DB, ns store.Namespace) *Store {
	if ns == "" {
		ns = DefaultNamespace
	}
	return &Store{db: db, ns: ns}
}

// atomStoreErr 宿主 repo 的「行不存在」哨兵 → 内核契约的 store.ErrNotFound。
//
// 必须在这里翻译，不能让内核看见 repo 的哨兵：内核只认 store.ErrNotFound，
// 别的错误一律当存储故障上抛——症状是「退役一条不存在的卡」被报成「数据库坏了」，
// 而前者的正确处置是 404、后者是重试/告警。
func atomStoreErr(err error) error {
	if errors.Is(err, repo.ErrMemoryAtomNotFound) {
		return store.ErrNotFound
	}
	return err
}

// checkNS 命名空间守卫（见 ErrNamespaceMismatch 的理由）。
func (s *Store) checkNS(ns store.Namespace) error {
	if ns != s.ns {
		return ErrNamespaceMismatch
	}
	return nil
}

// ── 事实卡面（store.AtomStore）──

// SaveAtom 写事实卡。
//
// # 锚点从哪来
//
// 内核的 AtomCard 只有 EntityID，宿主的行要 (subject_kind, subject)。故先按
// EntityID 反查实体表拿锚点；查不到 → ErrNoAnchor（**不静默丢卡**）。
//
// # 已存在的卡按 ID 原地更新
//
// 读回来的卡再写回去时，必须保住原来的 kind（fact/decision/preference 是宿主
// 维度，内核形状里没有）与去重签名。签名里含 kind——若按内核那张卡重算签名，
// decision 卡会变成 fact 卡，签名随之改变，于是同一条事实多出一张卡。
//
// # 状态只进不退
//
// 退役是**单向**的：已退役的卡写回来时若把状态覆盖成 active，那条事实就被
// **复活**——而复活在内容上完全看不出来（看着还是那句断言，只是已经不是
// 当前事实了）。库里那份状态是权威：只有来件显式带着退役信息
// （DeprecatedAt/SupersededBy 非零）才允许改状态。
//
// 顺带管住 needs_review：待人工裁决的卡被写回来时不会被顺手提升成 active
// ——那等于绕过裁决直接进召回集。
//
// # 归属迁移
//
// 内核的归一合并会把卡改挂到另一个实体（entity.Store 契约明写「SaveAtom
// 写回事实卡（合并时要改归属）」）。宿主侧的归属就是 (subject_kind,
// subject)，故锚点变了要跟着改；签名里含锚点，不重算的话去重键与归属对不上
// （同一条事实在新锚点下会多出一张卡）。
//
// # 写内核没有的维度时取宿主默认值
//
// 新卡（内核写入的）没有 kind、没有 team、没有来源：kind 记 fact，来源按
// 内核声明的来源性质映射（见 createdByOf），团队维度留空（=全员可召回）。
func (s *Store) SaveAtom(ctx context.Context, ns store.Namespace, a *types.AtomCard) error {
	if err := s.checkNS(ns); err != nil {
		return err
	}
	if a == nil {
		return nil
	}
	kind, name, err := s.anchorOf(ctx, a.EntityID)
	if err != nil {
		return err
	}
	row, err := cardToAtom(a)
	if err != nil {
		return err
	}
	row.SubjectKind, row.Subject = kind, name
	// 时间戳兜底：零值会让 updated_at 落成零——排序退化（零值排最后），
	// 且「退役时刻以 updated_at 代偿」的判据失效（零值=从未退役）。
	if row.UpdatedAt.IsZero() {
		row.UpdatedAt = nowUTC()
	}

	// 已存在（同 ID）→ 原地更新，保住 kind/签名/团队维度。
	if id, perr := strconv.ParseUint(a.ID, 10, 64); perr == nil {
		var old model.MemoryAtom
		gerr := s.db.WithContext(ctx).Where("id = ?", id).First(&old).Error
		switch {
		case gerr == nil:
			old.Assertion = row.Assertion
			old.Quote = row.Quote
			old.Importance = row.Importance
			// 状态只进不退：库里那份是权威，来件显式退役才改（见函数注释）。
			if row.Status != model.MemoryAtomActive {
				old.Status = row.Status
			}
			old.UpdatedAt = row.UpdatedAt
			// 归属迁移：锚点变了要改归属并按存量口径重算签名。
			oldKind, oldName := old.SubjectKind, old.Subject
			moved := oldKind != kind || oldName != name
			if moved {
				old.SubjectKind, old.Subject = kind, name
				old.Signature = repo.MemorySignature(kind, name, old.Kind, old.TeamID, old.Assertion)
			}
			if err := s.db.WithContext(ctx).Save(&old).Error; err != nil {
				return err
			}
			a.ID = strconv.FormatUint(old.ID, 10)
			if moved {
				// 实体投影跟着迁：新实体挂上这张卡，旧实体的计数回落
				// （UpsertMemoryEntity 是重算，不是增量）。
				if err := AttachEntity(ctx, s.db, &old); err != nil {
					return err
				}
				if _, err := repo.UpsertMemoryEntity(ctx, s.db, oldKind, oldName); err != nil {
					return err
				}
			}
			return nil
		case errors.Is(gerr, gorm.ErrRecordNotFound):
			// 落新行
		default:
			return gerr
		}
	}

	row.Kind = model.MemoryAtomKindFact
	row.CreatedBy = createdByOf(a.Provenance.Origin)
	// 归属：内核的 types.Scope 就是宿主的 team_id（一一对应，空=global）。
	// 内核写入的卡**带归属**时按它落库——归属在捕获时定下，
	// 事后补是补不上的（那一条事实已经在别人的名下可见了）。
	row.TeamID = string(a.Scope)
	row.Signature = repo.MemorySignature(kind, name, row.Kind, row.TeamID, row.Assertion)
	if row.CreatedAt.IsZero() {
		row.CreatedAt = nowUTC()
	}
	if err := s.db.WithContext(ctx).Create(row).Error; err != nil {
		return err
	}
	// 回写自增标识：内核的调用方需要知道这张卡的标识（后续 supersede/deprecate 靠它）。
	a.ID = strconv.FormatUint(row.ID, 10)
	// 实体投影同步：事实卡有了，实体该跟着有。
	return AttachEntity(ctx, s.db, row)
}

// GetAtom 按标识取卡；无 → store.ErrNotFound。
func (s *Store) GetAtom(ctx context.Context, ns store.Namespace, id string) (*types.AtomCard, error) {
	if err := s.checkNS(ns); err != nil {
		return nil, err
	}
	row, err := s.getAtomRow(ctx, id)
	if err != nil {
		return nil, err
	}
	return atomToCard(row), nil
}

// getAtomRow 按标识取行；无 → store.ErrNotFound。
func (s *Store) getAtomRow(ctx context.Context, id string) (*model.MemoryAtom, error) {
	nid, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		return nil, store.ErrNotFound
	}
	var row model.MemoryAtom
	if err := s.db.WithContext(ctx).Where("id = ?", nid).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, store.ErrNotFound
		}
		return nil, err
	}
	return &row, nil
}

// ListAtoms 按过滤条件列卡。
//
// 过滤语义照搬内核的 store.AtomFilter：ActiveOnly 恒由调用方决定（内核的召回
// 链恒置位，漏了它意味着已退役与已作废的事实照进 prompt——那种失效在内容上
// 完全看不出来，只是过时了）。
func (s *Store) ListAtoms(ctx context.Context, ns store.Namespace, f store.AtomFilter) ([]*types.AtomCard, error) {
	if err := s.checkNS(ns); err != nil {
		return nil, err
	}
	q := s.db.WithContext(ctx).Model(&model.MemoryAtom{})
	if f.ActiveOnly {
		q = q.Where("status = ?", model.MemoryAtomActive)
	}
	if len(f.EntityIDs) > 0 {
		conds, cerr := s.entityConditions(ctx, f.EntityIDs)
		if cerr != nil {
			return nil, cerr
		}
		if len(conds) == 0 {
			return nil, nil // 给了实体却一个都解析不出 → 命中集为空，不放宽成「全部」
		}
		q = q.Where(conds[0], conds[1:]...)
	}
	if f.Scope != "" {
		// 归属条件（内核 types.Scope ↔ 宿主 team_id，一一对应）：
		// 非空归属 ⇒ 取「global ∪ 本队」，别队的不给。
		//
		// 过滤**进 SQL**（不是取数后滤）：后置过滤时别队的事实已经占掉了
		// limit 配额，于是「该给我的那条」根本没进候选池。
		//
		// 空归属 = **不过滤**（内核契约的语义，见 store.AtomFilter.Scope）：
		// 宿主自己的读路径另有更紧的口径（repo.ListActiveMemoryAtomsForTeam：
		// 无团队只看 global），两者别混。
		q = q.Where("(team_id = ? OR team_id = ?)", "", string(f.Scope))
	}
	if len(f.Importance) > 0 {
		vals := make([]string, 0, len(f.Importance))
		for _, i := range f.Importance {
			vals = append(vals, string(i))
		}
		q = q.Where("importance IN ?", vals)
	}
	if !f.OccurredFrom.IsZero() {
		q = q.Where("created_at >= ?", f.OccurredFrom)
	}
	if !f.OccurredTo.IsZero() {
		q = q.Where("created_at < ?", f.OccurredTo)
	}
	limit := f.Limit
	if limit <= 0 {
		limit = repo.ClampLimitFallback(0)
	}
	var rows []model.MemoryAtom
	if err := q.Order("updated_at DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]*types.AtomCard, 0, len(rows))
	for i := range rows {
		out = append(out, atomToCard(&rows[i]))
	}
	return out, nil
}

// entityConditions 把实体标识列表翻成 (subject_kind, subject) 条件组。
//
// 实体标识是派生的，库里没有可 JOIN 的列——只能逐个翻成锚点。返回 (SQL, 参数)，
// 无解时返回空切片（调用方据此返回空命中集，不放宽成「全部」）。
func (s *Store) entityConditions(ctx context.Context, ids []string) ([]any, error) {
	clauses := make([]string, 0, len(ids))
	args := make([]any, 0, len(ids)*2)
	for _, id := range ids {
		row, err := repo.GetMemoryEntity(ctx, s.db, id)
		if err != nil {
			return nil, err
		}
		if row == nil {
			continue
		}
		clauses = append(clauses, "(subject_kind = ? AND subject = ?)")
		args = append(args, row.EntityType, row.CanonicalName)
	}
	if len(clauses) == 0 {
		return nil, nil
	}
	return append([]any{strings.Join(clauses, " OR ")}, args...), nil
}

// FindAtomBySignature 按去重签名查卡。
//
// # 走**存量**签名，不是内核签名
//
// 存量的唯一索引是 repo.MemorySignature（锚点 + kind + 断言），内核的
// AtomCard.Signature() 是（实体 + 断言）——语义不同。查错签名 = 查不到 =
// 每次写入都当新卡，记忆库被同一个事实塞满。
func (s *Store) FindAtomBySignature(ctx context.Context, ns store.Namespace, signature string) (*types.AtomCard, error) {
	if err := s.checkNS(ns); err != nil {
		return nil, err
	}
	var row model.MemoryAtom
	err := s.db.WithContext(ctx).Where("signature = ?", signature).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, store.ErrNotFound
		}
		return nil, err
	}
	return atomToCard(&row), nil
}

// SearchAtoms 词法检索（Go 侧包含匹配，见 searchScan 的理由）。
//
// # 过滤条件**进 SQL**（内核 v0.6.0 起 SearchAtoms 收 AtomFilter）
//
// 归属/实体/状态/重要度/时间窗一律在取数层生效：后置过滤的话，
// 别队的事实已经占掉了取数配额（scan 上限），于是「该给我的那条」
// 根本没进候选池——症状是「召回变少了」，看着像排序问题，根因在取数。
func (s *Store) SearchAtoms(ctx context.Context, ns store.Namespace, query string,
	f store.AtomFilter) ([]*types.AtomCard, error) {
	if err := s.checkNS(ns); err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil, nil
	}
	dbq, limit, err := s.atomQuery(ctx, f)
	if err != nil {
		return nil, err
	}
	if dbq == nil {
		return nil, nil
	}
	var rows []model.MemoryAtom
	if err := dbq.Order("updated_at DESC").Limit(searchScan).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]*types.AtomCard, 0, limit)
	for i := range rows {
		r := &rows[i]
		if !strings.Contains(strings.ToLower(r.Assertion), q) &&
			!strings.Contains(strings.ToLower(r.Quote), q) {
			continue
		}
		out = append(out, atomToCard(r))
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// SearchAtomsLoose **宽松**词法检索：命中**任一**词元即算（OR 匹配）。
//
// # 为什么要有它（内核 v0.8.0 新增的一片）
//
// 严格路是**词的合取**（每个词都得在正文里出现）。后果是「多话题查询」几乎
// 打不中：「磁盘 内存 清理」里只要有一条事实没有同时含这三个词，它就不在
// 命中集里——而它对这条查询明明是相关的。上游的解法不是把 AND 改成 OR
// （噪声会一次性灌进候选池，而池内排序只能靠打分器救，打分器又是词面重叠，
// 于是「命中任一词」与「词面重叠高」高度相关，噪声反而排前面），而是
// **另加一路**宽松检索，再由 RRF 融合两路名次：严格命中在两路都出现
// （融合分最高），部分匹配的那些在宽松路里排后面。
//
// # 词元切分走上游的钉子
//
// 用 store.LexicalTokens（= oagentkit/textx 的 textutil.Tokens：汉字逐字成词元、
// 拉丁与数字按空白与标点切词、只产裸词元），**不在本层另写一套切法**：两套
// 切法会让「同一串查询在两个后端给出不同结果」——而那正是上游把切法收到
// store.LexicalTokens 一处要防的事。
//
// # 过滤条件与 SearchAtoms 完全一致
//
// 归属/实体/状态/重要度/时间窗在**取数层**生效（见 atomQuery 的理由），
// 且与严格路**同一次求值**：两路的 TopK 配额不该被对方的过滤口径吃掉。
func (s *Store) SearchAtomsLoose(ctx context.Context, ns store.Namespace, query string,
	f store.AtomFilter) ([]*types.AtomCard, error) {
	if err := s.checkNS(ns); err != nil {
		return nil, err
	}
	toks := store.LexicalTokens(query)
	if len(toks) == 0 {
		return nil, nil
	}
	dbq, limit, err := s.atomQuery(ctx, f)
	if err != nil {
		return nil, err
	}
	if dbq == nil {
		return nil, nil
	}
	var rows []model.MemoryAtom
	if err := dbq.Order("updated_at DESC").Limit(searchScan).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]*types.AtomCard, 0, limit)
	for i := range rows {
		r := &rows[i]
		if !matchesAnyToken(r, toks) {
			continue
		}
		out = append(out, atomToCard(r))
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// atomQuery 按 AtomFilter 造取数查询（检索两路共用 ⇒ 过滤口径单源）。
//
// 返回的 dbq 为 nil 表示「命中集必为空」（给了实体却一个都解析不出）——
// 此时**不放宽成「全部」**：放宽的话，调用方拿到的是一整库事实。
func (s *Store) atomQuery(ctx context.Context, f store.AtomFilter) (*gorm.DB, int, error) {
	limit := repo.ClampLimitFallback(f.Limit)
	dbq := s.db.WithContext(ctx).Model(&model.MemoryAtom{})
	if f.ActiveOnly {
		dbq = dbq.Where("status = ?", model.MemoryAtomActive)
	}
	if f.Scope != "" {
		dbq = dbq.Where("(team_id = ? OR team_id = ?)", "", string(f.Scope))
	}
	if len(f.Importance) > 0 {
		vals := make([]string, 0, len(f.Importance))
		for _, i := range f.Importance {
			vals = append(vals, string(i))
		}
		dbq = dbq.Where("importance IN ?", vals)
	}
	if !f.OccurredFrom.IsZero() {
		dbq = dbq.Where("created_at >= ?", f.OccurredFrom)
	}
	if !f.OccurredTo.IsZero() {
		dbq = dbq.Where("created_at < ?", f.OccurredTo)
	}
	if len(f.EntityIDs) > 0 {
		conds, cerr := s.entityConditions(ctx, f.EntityIDs)
		if cerr != nil {
			return nil, 0, cerr
		}
		if len(conds) == 0 {
			return nil, 0, nil // 给了实体却一个都解析不出 → 命中集为空，不放宽成「全部」
		}
		dbq = dbq.Where(conds[0], conds[1:]...)
	}
	return dbq, limit, nil
}

// matchesAnyToken 正文（断言 + 引语）是否含**任一**词元。
//
// 匹配在 Go 侧做（与 searchScan 的理由同款）：SQL LIKE 的通配符语义会把用户
// 输入里的 % 变成通配符，把匹配范围悄悄放大。
func matchesAnyToken(r *model.MemoryAtom, toks []string) bool {
	assertion := strings.ToLower(r.Assertion)
	quote := strings.ToLower(r.Quote)
	for _, t := range toks {
		t = strings.ToLower(t)
		if t == "" {
			continue
		}
		if strings.Contains(assertion, t) || strings.Contains(quote, t) {
			return true
		}
	}
	return false
}

// SupersedeAtom 软退役（被继任者推翻）。
func (s *Store) SupersedeAtom(ctx context.Context, ns store.Namespace, id, supersededBy string) error {
	if err := s.checkNS(ns); err != nil {
		return err
	}
	nid, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		return store.ErrNotFound
	}
	by, err := strconv.ParseUint(supersededBy, 10, 64)
	if err != nil {
		return ekiterrors.Newf("memstore: 继任者标识非法: %q", supersededBy)
	}
	if err := repo.MarkMemoryAtomSuperseded(ctx, s.db, nid, by, ""); err != nil {
		return atomStoreErr(err)
	}
	return nil
}

// DeprecateAtom 软退役（人工作废）。
//
// 宿主只记状态不记退役时刻，退役时刻取当前时间——内核的 Active() 判据是
// 「SupersededBy 为空且 DeprecatedAt 为零」，状态改了还不够，退役时刻也得落。
func (s *Store) DeprecateAtom(ctx context.Context, ns store.Namespace, id string, at time.Time) error {
	if err := s.checkNS(ns); err != nil {
		return err
	}
	nid, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		return store.ErrNotFound
	}
	if err := repo.MarkMemoryAtomDeprecated(ctx, s.db, nid, "", at); err != nil {
		return atomStoreErr(err)
	}
	return nil
}

// CountStats 各类计数。
//
// 宿主没有捕获面/候选面/树/情节，那些计数恒为 0——**不编造**。看板读到 0 会
// 以为「还没有捕获事件」，而真相是「这个宿主根本没有捕获面」，两者的处置
// 完全不同（前者去查采集，后者不用查）。
func (s *Store) CountStats(ctx context.Context, ns store.Namespace) (store.Stats, error) {
	if err := s.checkNS(ns); err != nil {
		return store.Stats{}, err
	}
	var st store.Stats
	// 计数走 int64 中转：store.Stats 的字段是 int，而 gorm 的 Count 只收 *int64。
	count := func(dst *int, m any, where string, args ...any) error {
		var n int64
		q := s.db.WithContext(ctx).Model(m)
		if where != "" {
			q = q.Where(where, args...)
		}
		if err := q.Count(&n).Error; err != nil {
			return err
		}
		*dst = int(n)
		return nil
	}
	if err := count(&st.Atoms, &model.MemoryAtom{}, ""); err != nil {
		return st, err
	}
	if err := count(&st.ActiveAtoms, &model.MemoryAtom{}, "status = ?", model.MemoryAtomActive); err != nil {
		return st, err
	}
	if err := count(&st.Entities, &model.MemoryEntity{}, ""); err != nil {
		return st, err
	}
	if err := count(&st.Pages, &model.MemorySubjectPage{}, ""); err != nil {
		return st, err
	}
	if err := count(&st.DirtyPages, &model.MemorySubjectPage{}, "dirty = ?", true); err != nil {
		return st, err
	}
	return st, nil
}

// ── 归一面（entity.Store）──

// anchorOf 实体标识 → 锚点 (kind, name)。
func (s *Store) anchorOf(ctx context.Context, entityID string) (string, string, error) {
	if entityID == "" {
		return "", "", ErrNoAnchor
	}
	row, err := repo.GetMemoryEntity(ctx, s.db, entityID)
	if err != nil {
		return "", "", err
	}
	if row == nil {
		return "", "", ErrNoAnchor
	}
	return row.EntityType, row.CanonicalName, nil
}

// SaveEntity 写实体（按标识 upsert）。
//
// 标识为空时按 (类型, 规范名) 派生——宿主的实体身份是派生的，不该由调用方
// 凭空给一个。
func (s *Store) SaveEntity(ctx context.Context, ns store.Namespace, e *types.Entity) error {
	if err := s.checkNS(ns); err != nil {
		return err
	}
	if e == nil {
		return nil
	}
	if e.ID == "" {
		e.ID = repo.MemoryEntityID(string(e.EntityType), e.CanonicalName)
	}
	row, err := repo.UpsertMemoryEntity(ctx, s.db, string(e.EntityType), e.CanonicalName)
	if err != nil {
		return err
	}
	// 派生标识与来件不一致时以派生为准（身份是派生的，不是调用方说了算）。
	e.ID = row.ID
	e.AtomCount = row.AtomCount
	return nil
}

// GetEntity 按标识取实体；无 → store.ErrNotFound。
func (s *Store) GetEntity(ctx context.Context, ns store.Namespace, id string) (*types.Entity, error) {
	if err := s.checkNS(ns); err != nil {
		return nil, err
	}
	row, err := repo.GetMemoryEntity(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, store.ErrNotFound
	}
	return entityRowToEntity(row), nil
}

// FindEntityByName 按名字查实体（规范名或别名，两条路径都走）。
//
// 缺一条就会漏归一：只查规范名则别名查不到实体，只查别名则规范名查不到。
func (s *Store) FindEntityByName(ctx context.Context, ns store.Namespace, name string) (*types.Entity, error) {
	if err := s.checkNS(ns); err != nil {
		return nil, err
	}
	n := strings.ToLower(strings.TrimSpace(name))
	if n == "" {
		return nil, store.ErrNotFound
	}
	var row model.MemoryEntity
	err := s.db.WithContext(ctx).Where("canonical_name = ?", n).First(&row).Error
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		// 规范名没命中 → 走别名
		aliasID, aerr := repo.FindMemoryEntityByAlias(ctx, s.db, n)
		if aerr != nil {
			return nil, aerr
		}
		if aliasID == "" {
			return nil, store.ErrNotFound
		}
		row, err = model.MemoryEntity{}, s.db.WithContext(ctx).Where("id = ?", aliasID).First(&row).Error
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, store.ErrNotFound
			}
			return nil, err
		}
	}
	return entityRowToEntity(&row), nil
}

// ListEntities 列实体（类型空=全部）。
func (s *Store) ListEntities(ctx context.Context, ns store.Namespace, entityType types.EntityType, limit int) ([]*types.Entity, error) {
	if err := s.checkNS(ns); err != nil {
		return nil, err
	}
	rows, err := repo.ListMemoryEntities(ctx, s.db, string(entityType), limit)
	if err != nil {
		return nil, err
	}
	out := make([]*types.Entity, 0, len(rows))
	for i := range rows {
		out = append(out, entityRowToEntity(&rows[i]))
	}
	return out, nil
}

// BumpEntityAtomCount 事实卡增减时同步计数。
//
// # delta 被忽略：实现为**重算**
//
// 增量接口的漂移不可自愈——漏一次加一次就永远差一，而且没有任何症状。重算
// 永远正确，代价是一次 count（记忆库规模小，无索引需求）。副作用是调用不幂等
// 的假设不成立：重复调多次，结果一样。
func (s *Store) BumpEntityAtomCount(ctx context.Context, ns store.Namespace, entityID string, delta int) error {
	if err := s.checkNS(ns); err != nil {
		return err
	}
	row, err := repo.GetMemoryEntity(ctx, s.db, entityID)
	if err != nil {
		return err
	}
	if row == nil {
		return store.ErrNotFound
	}
	_, err = repo.UpsertMemoryEntity(ctx, s.db, row.EntityType, row.CanonicalName)
	return err
}

// SaveAlias 写别名。
func (s *Store) SaveAlias(ctx context.Context, ns store.Namespace, a *types.Alias) error {
	if err := s.checkNS(ns); err != nil {
		return err
	}
	if a == nil {
		return nil
	}
	return repo.SaveMemoryAlias(ctx, s.db, &model.MemoryAlias{
		Alias:      a.Alias,
		EntityID:   a.EntityID,
		EntityType: string(a.EntityType),
		CreatedBy:  string(a.CreatedBy),
		CreatedAt:  a.CreatedAt,
	})
}

// ListAliases 列某实体的别名。
func (s *Store) ListAliases(ctx context.Context, ns store.Namespace, entityID string) ([]*types.Alias, error) {
	if err := s.checkNS(ns); err != nil {
		return nil, err
	}
	rows, err := repo.ListMemoryAliases(ctx, s.db, entityID)
	if err != nil {
		return nil, err
	}
	out := make([]*types.Alias, 0, len(rows))
	for i := range rows {
		out = append(out, aliasRowToAlias(&rows[i]))
	}
	return out, nil
}

// ListAtomsByEntity 取某实体下的事实卡（归一合并时要迁移）。
func (s *Store) ListAtomsByEntity(ctx context.Context, ns store.Namespace, entityID string) ([]*types.AtomCard, error) {
	if err := s.checkNS(ns); err != nil {
		return nil, err
	}
	kind, name, err := s.anchorOf(ctx, entityID)
	if err != nil {
		return nil, err
	}
	var rows []model.MemoryAtom
	if err := s.db.WithContext(ctx).Where("subject_kind = ? AND subject = ?", kind, name).
		Order("updated_at DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]*types.AtomCard, 0, len(rows))
	for i := range rows {
		out = append(out, atomToCard(&rows[i]))
	}
	return out, nil
}

// ── 元数据面（store.MetaStore）──

// GetMeta 读命名空间级元数据；无 → 空串。
//
// 复用宿主的通用设置表（model.Setting），不另立记忆专用元数据表——元数据就
// 是键值对，另立一张表只是把同一件事存两遍。
func (s *Store) GetMeta(ctx context.Context, ns store.Namespace, key string) (string, error) {
	if err := s.checkNS(ns); err != nil {
		return "", err
	}
	var row model.Setting
	err := s.db.WithContext(ctx).Where("key = ?", metaKey(ns, key)).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	return row.Value, nil
}

// SetMeta 写命名空间级元数据。
func (s *Store) SetMeta(ctx context.Context, ns store.Namespace, key, value string) error {
	if err := s.checkNS(ns); err != nil {
		return err
	}
	row := model.Setting{Key: metaKey(ns, key), Value: value, UpdatedAt: nowUTC()}
	return s.db.WithContext(ctx).Save(&row).Error
}

// metaKey 元数据键加命名空间前缀。
//
// 加前缀是因为设置表是**跨域共用**的（凭据、自动化、记忆共用一张表）：不加
// 前缀的话，记忆的 schema 版本号会跟别的域的同名键撞上。
func metaKey(ns store.Namespace, key string) string {
	return "memory:" + string(ns) + ":" + key
}
