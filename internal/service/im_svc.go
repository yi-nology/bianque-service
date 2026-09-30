// im_svc.go — IM 入站平面服务层（批次八十二）：SessionAPI 适配（SessionSvc 的
// 进程内桥——不走 HTTP，IM 轮次与控制台共享同一调度/审批/观测面）+ 管理面
//（通道状态/绑定列表/回环注入与回执）。
package service

import (
	"context"
	"fmt"

	"git.enjoye.top/enjoydream/bianque/internal/im"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
	"gorm.io/gorm"
)

// sessionAPIAdapter SessionSvc → im.SessionAPI 适配（机器身份 Viewer{} 零值，
// alerts:webhook 同款；状态直查 repo 避免绕经详情视图）。
type sessionAPIAdapter struct {
	sessions *SessionSvc
	db       *gorm.DB
}

func (a *sessionAPIAdapter) CreateSession(entry, input, host, expert, creator string) (string, error) {
	sess, err := a.sessions.Create(context.Background(), entry, input, host, "", expert, "", creator, Viewer{})
	if err != nil {
		return "", err
	}
	return sess.SessionID, nil
}

func (a *sessionAPIAdapter) InjectInput(sessionID, text string) error {
	_, _, err := a.sessions.InjectInput(context.Background(), sessionID, text, false, Viewer{})
	return err
}

func (a *sessionAPIAdapter) SessionState(sessionID string) (string, string, error) {
	sess, err := repo.GetSession(context.Background(), a.db, sessionID)
	if err != nil {
		return "", "", err
	}
	return sess.Status, sess.FinalReport, nil
}

// NewSessionAPI SessionSvc → im.SessionAPI 适配器构造（组合根装配 Manager 用）。
func NewSessionAPI(sessions *SessionSvc, db *gorm.DB) im.SessionAPI {
	return &sessionAPIAdapter{sessions: sessions, db: db}
}

// ImSvc 管理面（handler 消费）：通道状态/绑定/回环。
type ImSvc struct {
	db      *gorm.DB
	manager *im.Manager
	loop    *im.LoopbackChannel
}

// NewImSvc 构造（manager/loop 可为 nil=未装配，端点回 503 语义错误）。
func NewImSvc(db *gorm.DB, manager *im.Manager, loop *im.LoopbackChannel) *ImSvc {
	return &ImSvc{db: db, manager: manager, loop: loop}
}

// Channels 通道状态列表。
func (s *ImSvc) Channels() []im.ChannelStatus {
	if s.manager == nil {
		return []im.ChannelStatus{}
	}
	return s.manager.Statuses()
}

// Bindings 绑定列表。
func (s *ImSvc) Bindings(ctx context.Context, limit int) ([]model.ImBinding, error) {
	return repo.ListImBindings(ctx, s.db, limit)
}

// LoopbackInject 回环注入（模拟 IM 用户发言；处理异步，回执经 Outbox 查询）。
func (s *ImSvc) LoopbackInject(subject, text string) error {
	if s.loop == nil {
		return ekiterrors.NewBadRequestError("回环通道未启用（im.loopback / BQ_IM_LOOPBACK=1）")
	}
	if subject == "" || text == "" {
		return ekiterrors.NewBadRequestError("subject/text 必填")
	}
	if len([]rune(text)) > 4000 {
		return ekiterrors.NewBadRequestError("text 超长（≤4000 字）")
	}
	s.loop.Inject(im.InboundMessage{
		Channel: s.loop.ID(), Kind: "loopback", Subject: subject, ChatType: "p2p",
		Text: text, Sender: subject, MsgID: fmt.Sprintf("lb-%d", nextLoopMsgID()),
	})
	return nil
}

// LoopbackOutbox 回环出站回执（subject 空=全部）。
func (s *ImSvc) LoopbackOutbox(subject string) ([]im.OutboundItem, error) {
	if s.loop == nil {
		return nil, ekiterrors.NewBadRequestError("回环通道未启用（im.loopback / BQ_IM_LOOPBACK=1）")
	}
	return s.loop.Outbox(subject), nil
}

// loopSeq 回环消息号（进程内去重键）。
var loopSeq struct {
	ch  chan uint64
	set bool
}

func nextLoopMsgID() uint64 {
	if !loopSeq.set {
		loopSeq.ch = make(chan uint64, 1)
		loopSeq.ch <- 1
		loopSeq.set = true
	}
	v := <-loopSeq.ch
	loopSeq.ch <- v + 1
	return v
}
