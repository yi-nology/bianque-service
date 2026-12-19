package repo

import (
	"context"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// Store 按域组合仓储（LoopForge 对齐的渐进式域化）。
//
// 背景：本包长期是「包级函数 + *gorm.DB 首参」的平铺形态（149 文件），一次性
// 全量域化会触碰数千调用点、与各业务批次冲突。这里先落 **组合根**：Store 只持
// 连接与域指针，不承载业务逻辑；域 Repo 是既有包级函数的薄委托（零行为变化），
// 新代码与新读面只经域 Repo 访问，未迁移面继续用包级函数——两条路径共享同一
// 实现，迁移可逐域推进而不需要大爆炸。
//
// 纪律（与 LoopForge AGENTS 同源）：
//   - 每域一个 Repo 类型，方法只做「参数装配 + 委托」，不在 Repo 里写业务分支；
//   - 跨域组合经 Store 显式取域（repo.NewStore(db).Nodes），不让域之间互相引用；
//   - Store 不提供事务抽象捷径：需要跨域事务时调用方持 DB 显式开 tx（现有
//     busyRetry/事务函数保持不变）。
type Store struct {
	DB        *gorm.DB
	Sessions  *SessionRepo
	Inputs    *SessionInputRepo
	Events    *EventRepo
	Nodes     *ChainNodeResultRepo
	Approvals *ApprovalRepo
	Knowledge *KnowledgeRepo
}

// NewStore 组合根：域指针共享同一连接（Store 只做生命周期与装配）。
func NewStore(db *gorm.DB) *Store {
	return &Store{
		DB:        db,
		Sessions:  &SessionRepo{db: db},
		Inputs:    &SessionInputRepo{db: db},
		Events:    &EventRepo{db: db},
		Nodes:     &ChainNodeResultRepo{db: db},
		Approvals: &ApprovalRepo{db: db},
		Knowledge: &KnowledgeRepo{db: db},
	}
}

// ── Sessions 域 ──

type SessionRepo struct{ db *gorm.DB }

func (r *SessionRepo) Get(ctx context.Context, sessionID string) (*model.Session, error) {
	return GetSession(ctx, r.db, sessionID)
}

func (r *SessionRepo) ReopenTerminal(ctx context.Context, sessionID string) (bool, error) {
	return ReopenTerminalSession(ctx, r.db, sessionID)
}

// ── Inputs 域（多轮输入/队列）──

type SessionInputRepo struct{ db *gorm.DB }

func (r *SessionInputRepo) Admit(ctx context.Context, in *model.SessionInput) error {
	return AdmitSessionInput(ctx, r.db, in)
}

func (r *SessionInputRepo) AdmitGuarded(ctx context.Context, sessionID, text, author string, fromStatuses []string) (bool, error) {
	return AdmitSessionInputGuarded(ctx, r.db, sessionID, text, author, fromStatuses)
}

func (r *SessionInputRepo) ListAdmitted(ctx context.Context, sessionID string) ([]model.SessionInput, error) {
	return ListAdmittedInputs(ctx, r.db, sessionID)
}

func (r *SessionInputRepo) Consume(ctx context.Context, sessionID string) (string, error) {
	return ConsumeSessionInputs(ctx, r.db, sessionID)
}

func (r *SessionInputRepo) Settle(ctx context.Context, sessionID, status, reason string) (int64, error) {
	return SettleSessionInputs(ctx, r.db, sessionID, status, reason)
}

func (r *SessionInputRepo) Takeover(ctx context.Context, sessionID, text, author string) (bool, error) {
	return TakeoverSessionInput(ctx, r.db, sessionID, text, author)
}

func (r *SessionInputRepo) Promote(ctx context.Context, sessionID string, inputID uint64) (string, string, bool, error) {
	return PromoteSessionInput(ctx, r.db, sessionID, inputID)
}

func (r *SessionInputRepo) Update(ctx context.Context, sessionID string, inputID uint64, text string) (bool, error) {
	return UpdateSessionInput(ctx, r.db, sessionID, inputID, text)
}

func (r *SessionInputRepo) Discard(ctx context.Context, sessionID string, inputID uint64) (string, bool, error) {
	return DiscardSessionInput(ctx, r.db, sessionID, inputID)
}

// ── Events 域 ──

type EventRepo struct{ db *gorm.DB }

func (r *EventRepo) Between(ctx context.Context, sessionID string, start, end, after uint64, limit int) ([]model.Event, error) {
	return ListEventsBetween(ctx, r.db, sessionID, start, end, after, limit)
}

func (r *EventRepo) MaxID(ctx context.Context, sessionID string) (uint64, error) {
	return MaxSessionEventID(ctx, r.db, sessionID)
}

// ── Nodes 域（链节点产物）──

type ChainNodeResultRepo struct{ db *gorm.DB }

func (r *ChainNodeResultRepo) List(ctx context.Context, sessionID string) ([]model.ChainNodeResult, error) {
	return ListChainNodeResults(ctx, r.db, sessionID)
}

func (r *ChainNodeResultRepo) Get(ctx context.Context, sessionID, nodeID string) (*model.ChainNodeResult, error) {
	return GetChainNodeResult(ctx, r.db, sessionID, nodeID)
}

func (r *ChainNodeResultRepo) Save(ctx context.Context, row *model.ChainNodeResult) error {
	return SaveChainNodeResult(ctx, r.db, row)
}

// ── Approvals 域（审批单状态机落库面）──

type ApprovalRepo struct{ db *gorm.DB }

func (r *ApprovalRepo) Create(ctx context.Context, a *model.Approval) error {
	return CreateApproval(ctx, r.db, a)
}

func (r *ApprovalRepo) Get(ctx context.Context, approvalID string) (*model.Approval, error) {
	return GetApproval(ctx, r.db, approvalID)
}

func (r *ApprovalRepo) Decide(ctx context.Context, approvalID, status, decidedBy, note, tokenHash string) (bool, error) {
	return DecideApproval(ctx, r.db, approvalID, status, decidedBy, note, tokenHash)
}

func (r *ApprovalRepo) Expire(ctx context.Context, approvalID string) (bool, error) {
	return ExpireApproval(ctx, r.db, approvalID)
}

func (r *ApprovalRepo) CancelPending(ctx context.Context, approvalID, by, note string) (bool, error) {
	return CancelPendingApproval(ctx, r.db, approvalID, by, note)
}

func (r *ApprovalRepo) LatestForSession(ctx context.Context, sessionID string) (*model.Approval, error) {
	return LatestApprovalForSession(ctx, r.db, sessionID)
}

func (r *ApprovalRepo) ExpireDue(ctx context.Context, now time.Time) ([]string, error) {
	return ExpireDueApprovals(ctx, r.db, now)
}

func (r *ApprovalRepo) ConsumeToken(ctx context.Context, approvalID, tokenHash string) (bool, error) {
	return ConsumeToken(ctx, r.db, approvalID, tokenHash)
}

func (r *ApprovalRepo) List(ctx context.Context, status, creator string, limit, offset int) ([]model.Approval, error) {
	return ListApprovals(ctx, r.db, status, creator, limit, offset)
}

func (r *ApprovalRepo) ListBySession(ctx context.Context, sessionID string) ([]model.Approval, error) {
	return ListApprovalsBySession(ctx, r.db, sessionID)
}

func (r *ApprovalRepo) Count(ctx context.Context, status, creator string) (int64, error) {
	return CountApprovals(ctx, r.db, status, creator)
}

func (r *ApprovalRepo) ExistsPlanHash(ctx context.Context, caseID, planHash string) (bool, error) {
	return ExistsPlanHash(ctx, r.db, caseID, planHash)
}

// ── Knowledge 域（检索观测取数面）──

type KnowledgeRepo struct{ db *gorm.DB }

func (r *KnowledgeRepo) ListToolEventsSince(ctx context.Context, since time.Time, limit int, creator string) ([]model.Event, error) {
	return ListKnowledgeToolEventsSince(ctx, r.db, since, limit, creator)
}
