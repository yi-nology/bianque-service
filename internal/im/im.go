// Package im — IM 入站通道平面（批次八十二，对标 Octop octop-gateway 的「出站
// 连接型」选型）：通道全部以长连接/长轮询主动连出，无公网回调面（免证书/免验签）。
//
// 平面职责：统一入站模型 → 去重 → 会话绑定（channel:subject:chat_type 钉同一扁鹊
// 会话，跨重启续绑）→ 同键串行 + 连发合并（处理中到达的消息排队， pickup 时拼接
// 为一轮）→ 首轮建会话（机器身份 creator=im:<channel>）/续问走注入 → 轮询终态 →
// 定稿报告缓冲合并一次性回投（流式三档的默认档；企微/QQ 原生流后续叠加）→
// 审批挂起时一次性提醒到 IM。
//
// 依赖方向：本包为平面叶子（只依赖 repo/model），会话操作经 SessionAPI 接口由
// 组合根注入适配器（不 import service）。
package im

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"gorm.io/gorm"
)

// InboundMessage 统一入站模型（各通道适配器归一到此）。
type InboundMessage struct {
	Channel  string // 通道实例 id（lark-1 / loopback）
	Kind     string // 通道类型（lark/loopback）
	Subject  string // 回投目标（私聊=用户 open_id；群=群 id）
	ChatType string // p2p | group
	Text     string
	Sender   string // 发送者标识（群聊诊断用；私聊=Subject）
	MsgID    string // 通道侧消息 id（去重键）
	// Files 群/私聊附件（批次八十五）：惰性下载——Name/Mime 随消息带，Open 由通道
	// 适配器闭包提供（飞书 message resource 按 message_id+file_key 现取），process
	// 阶段才消费，通道回调线程零 IO。
	Files []InboundFile
}

// InboundFile 通道侧附件。
type InboundFile struct {
	Name     string
	MimeType string
	Open     func() (io.ReadCloser, error)
}

// maxInboundFiles 单轮附件总量钳制（对齐附件面缺省单消息上限；超量留名弃体——
// 防连发合并超服务侧绑定条数上限把整轮打 400）。
const maxInboundFiles = 5

// Channel 通道接口：Start 阻塞运行（ctx 取消退出），入站消息经 handler 回调；
// Send 回投文本（缓冲合并档：一次性完整消息）。
type Channel interface {
	ID() string
	Kind() string
	Start(ctx context.Context, handler func(InboundMessage)) error
	Send(subject, chatType, text string) error
	Connected() bool
}

// SessionAPI 会话操作面（组合根适配 SessionSvc；Create 首轮建会话，机器身份）。
type SessionAPI interface {
	CreateSession(entry, input, host, expert, creator string) (sessionID string, err error)
	InjectInput(sessionID, text string) error
	// SessionState 返回会话状态与定稿报告（非终态时 report 空）。
	SessionState(sessionID string) (status, finalReport string, err error)
	// 带附件变体（批次八十五）：服务侧先存后绑（Save→file_ids→Create/Inject），
	// user_input 事件携带附件元数据（控制台芯片+下载）。实现方保证 files 空时与
	// 无附件路径同语义。
	CreateSessionWithFiles(entry, input, host, expert, creator string, files []InboundFile) (sessionID string, err error)
	InjectInputWithFiles(sessionID, text string, files []InboundFile) error
}

// ChannelDefaults 通道默认参数（首轮建会话用；来自通道配置）。
type ChannelDefaults struct {
	Entry  string // 缺省 incident
	Host   string // 缺省 localhost
	Expert string // 空=自动路由
	// GroupRouting 群聊路由二态（批次八十五）：shared（缺省）=群一个会话；member=
	// 按成员各一会话（绑定键追加 sender）。仅影响 group 消息的绑定键。
	GroupRouting string
}

// ChannelStatus 管理面通道视图。
type ChannelStatus struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Running  bool   `json:"running"`
	Defaults ChannelDefaults `json:"defaults"`
}

// Manager 通道平面：通道生命周期 + 入站处理（串行/合并/绑定/回投）。
type Manager struct {
	db       *gorm.DB
	sessions SessionAPI
	defaults map[string]ChannelDefaults

	mu       sync.Mutex
	chans    []Channel
	pending  map[string][]InboundMessage // bindKey → 排队消息（处理中到达的，pickup 合并）
	busy     map[string]bool            // bindKey → worker 在途（串行闸）
	running  map[string]bool
	dedup    map[string]time.Time
}

// NewManager 构造（channels 由组合根装配；db 为绑定持久化）。
func NewManager(db *gorm.DB, sessions SessionAPI) *Manager {
	return &Manager{
		db: db, sessions: sessions,
		defaults: map[string]ChannelDefaults{},
		pending:  map[string][]InboundMessage{},
		busy:     map[string]bool{},
		running:  map[string]bool{},
		dedup:    map[string]time.Time{},
	}
}

// Register 注册通道（Run 前调用；defaults 为该通道建会话缺省参）。
func (m *Manager) Register(ch Channel, defaults ChannelDefaults) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.chans = append(m.chans, ch)
	m.defaults[ch.ID()] = defaults
}

// Run 启动全部通道并阻塞到 ctx 取消（组合根挂 GoBackground）。
func (m *Manager) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	m.mu.Lock()
	chans := append([]Channel(nil), m.chans...)
	for _, ch := range chans {
		m.running[ch.ID()] = true
	}
	m.mu.Unlock()
	for _, ch := range chans {
		wg.Add(1)
		go func(ch Channel) {
			defer wg.Done()
			defer func() { m.mu.Lock(); m.running[ch.ID()] = false; m.mu.Unlock() }()
			if err := ch.Start(ctx, m.HandleInbound); err != nil && ctx.Err() == nil {
				fmt.Printf("[im] 通道 %s 退出: %v\n", ch.ID(), err) // stderr 语义（无 logger 依赖）
			}
		}(ch)
	}
	<-ctx.Done()
	wg.Wait()
	return nil
}

// Statuses 管理面通道状态视图。
func (m *Manager) Statuses() []ChannelStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ChannelStatus, 0, len(m.chans))
	for _, ch := range m.chans {
		out = append(out, ChannelStatus{
			ID: ch.ID(), Kind: ch.Kind(), Running: m.running[ch.ID()],
			Defaults: m.defaults[ch.ID()],
		})
	}
	return out
}

// bindKeyFor 会话绑定键（Octop session_key 同构；批次八十五群二态）：
// p2p=`<channel>:<subject>:p2p`（存量形态不动）；
// group shared=`<channel>:group:<chat_id>`（群一个会话）；
// group member=`<channel>:group:<chat_id>:<sender>`（按成员各一；sender 空退 shared）。
// 旧群键 `<channel>:<chat_id>:group` 不再命中——群绑定自然重建（功能发布仅数日）。
func bindKeyFor(msg InboundMessage, def ChannelDefaults) string {
	if msg.ChatType == "group" {
		if def.GroupRouting == "member" && msg.Sender != "" {
			return fmt.Sprintf("%s:group:%s:%s", msg.Channel, msg.Subject, msg.Sender)
		}
		return fmt.Sprintf("%s:group:%s", msg.Channel, msg.Subject)
	}
	return fmt.Sprintf("%s:%s:%s", msg.Channel, msg.Subject, msg.ChatType)
}

// routingModeOf 绑定路由态（落 ImBinding.RoutingMode；空=p2p 存量语义）。
func routingModeOf(msg InboundMessage, def ChannelDefaults) string {
	if msg.ChatType != "group" {
		return ""
	}
	if def.GroupRouting == "member" && msg.Sender != "" {
		return "member"
	}
	return "shared"
}

// HandleInbound 入站统一口：去重 → 排队 → 串行处理（同键合并）。
// 由通道 goroutine 回调（可能多通道并发）；处理同步执行——通道若需非阻塞投递，
// 自行包 goroutine（回环通道同步便于 e2e 断言）。
func (m *Manager) HandleInbound(msg InboundMessage) {
	key := bindKeyFor(msg, m.defaults[msg.Channel])
	m.mu.Lock()
	if id := msg.Channel + "/" + msg.MsgID; id != "" && msg.MsgID != "" {
		if _, dup := m.dedup[id]; dup {
			m.mu.Unlock()
			return // 通道重投（飞书 WS 至少一次语义）
		}
		m.dedup[id] = time.Now()
		if len(m.dedup) > 2048 { // 有界：清最老一代（粗粒度足够，重投窗口秒级）
			cut := time.Now().Add(-10 * time.Minute)
			for k, t := range m.dedup {
				if t.Before(cut) {
					delete(m.dedup, k)
				}
			}
		}
	}
	m.pending[key] = append(m.pending[key], msg)
	if m.busy[key] {
		m.mu.Unlock()
		return // worker 在途：留在队列，pickup 时与同键后续消息合并为一轮
	}
	m.busy[key] = true
	m.mu.Unlock()
	// 异步派发：① 通道回调不阻塞（长连接回调线程不被诊断时长拖住）；② 同键连发
	// 在 worker 忙时自然入队，下一轮 pickup 合并（Octop「抽干同 session 队列」同款）。
	go func() {
		defer func() { m.mu.Lock(); delete(m.busy, key); m.mu.Unlock() }()
		m.drain(key)
	}()
}

// drain 串行处理一个绑定键：pickup 时把队列里已排到的消息合并为一轮（连发合并，
// Octop「非阻塞抽干同 session 队列」同款；上限 20 条防一轮吃成怪物）。
func (m *Manager) drain(key string) {
	for {
		m.mu.Lock()
		all := m.pending[key]
		if len(all) == 0 {
			delete(m.pending, key)
			m.mu.Unlock()
			return
		}
		queue := all
		if len(all) > 20 { // 单轮合并上限，超出部分留队下轮
			queue = all[:20]
			m.pending[key] = all[20:]
		} else {
			delete(m.pending, key)
		}
		m.mu.Unlock()

		merged := queue[0]
		if n := len(queue); n > 1 {
			texts := make([]string, 0, n)
			files := make([]InboundFile, 0, n)
			for _, q := range queue {
				seg := strings.TrimSpace(q.Text)
				if len(q.Files) > 0 {
					names := fileNames(q.Files)
					seg = strings.TrimSpace(seg + "\n（附件：" + strings.Join(names, "、") + "）")
				}
				texts = append(texts, seg)
				files = append(files, q.Files...)
			}
			merged.Text = strings.Join(texts, "\n")
			merged.Files = files
		}
		// 纯附件消息合成正文（无文本可注入——服务侧 input 必填）；连发合并超量钳制。
		if strings.TrimSpace(merged.Text) == "" && len(merged.Files) > 0 {
			merged.Text = fmt.Sprintf("（发来 %d 个附件：%s）", len(merged.Files), strings.Join(fileNames(merged.Files), "、"))
		}
		if len(merged.Files) > maxInboundFiles {
			merged.Text += fmt.Sprintf("\n（附件超量：仅带入前 %d 个，其余 %d 个未随诊断）",
				maxInboundFiles, len(merged.Files)-maxInboundFiles)
			merged.Files = merged.Files[:maxInboundFiles]
		}
		m.process(context.Background(), merged)
	}
}

// process 单轮：绑定解析 → 建会话/续问 → 等终态 → 回投；任何失败以错误文本回投
//（IM 侧不能静默吞——用户在等）。
func (m *Manager) process(ctx context.Context, msg InboundMessage) {
	ch := m.channel(msg.Channel)
	if ch == nil {
		return
	}
	def := m.defaults[msg.Channel]
	bind, err := m.resolveBinding(ctx, msg, def, model.CreatorIM+ch.Kind())
	if err != nil {
		_ = ch.Send(msg.Subject, msg.ChatType, "接入扁鹊失败："+err.Error())
		return
	}
	status, report, err := m.waitTerminal(ctx, bind.SessionID, ch, msg)
	if err != nil {
		_ = ch.Send(msg.Subject, msg.ChatType, "诊断未收敛："+err.Error())
		return
	}
	text := strings.TrimSpace(report)
	if text == "" {
		switch status {
		case model.SessionSucceeded:
			text = "（会话成功但无定稿报告）"
		default:
			text = "会话终态：" + status
		}
	}
	_ = ch.Send(msg.Subject, msg.ChatType, text)
}

// resolveBinding 取/建绑定：已有绑定续会话；失效（会话不存在/终态后已清理）重建。
// 附件路径（批次八十五）：WithFiles 变体把 file_ids 随建会话/注入下发（先存后绑）。
func (m *Manager) resolveBinding(ctx context.Context, msg InboundMessage, def ChannelDefaults, creator string) (*model.ImBinding, error) {
	key := bindKeyFor(msg, def)
	bind, _ := repo.GetImBinding(ctx, m.db, key)
	if bind != nil && bind.SessionID != "" {
		if st, _, err := m.sessions.SessionState(bind.SessionID); err == nil && st != "" {
			var ierr error
			if len(msg.Files) > 0 {
				ierr = m.sessions.InjectInputWithFiles(bind.SessionID, msg.Text, msg.Files)
			} else {
				ierr = m.sessions.InjectInput(bind.SessionID, msg.Text)
			}
			if ierr != nil {
				// 注入失败（排队满/超长/状态竞态/附件下载失败）不能吞——否则回投上一轮
				// 陈旧报告冒充应答（审查 P1-1）。process 会以错误文本回投。
				return nil, fmt.Errorf("追问投递失败: %w", ierr)
			}
			return bind, nil
		}
	}
	entry := def.Entry
	if entry == "" {
		entry = "incident"
	}
	host := def.Host
	if host == "" {
		host = "localhost"
	}
	var sid string
	var err error
	if len(msg.Files) > 0 {
		sid, err = m.sessions.CreateSessionWithFiles(entry, msg.Text, host, def.Expert, creator, msg.Files)
	} else {
		sid, err = m.sessions.CreateSession(entry, msg.Text, host, def.Expert, creator)
	}
	if err != nil {
		return nil, err
	}
	nb, err := repo.UpsertImBindingMeta(ctx, m.db, &model.ImBinding{
		BindKey: key, SessionID: sid, Creator: creator,
		ChatID:      groupChatID(msg),
		SenderID:    groupSenderID(msg, def),
		RoutingMode: routingModeOf(msg, def),
	})
	if err != nil {
		// 绑定落库失败不弃本轮（审查 P2-1）：诊断已在跑，丢绑定只影响续问
		//（下一条消息会再建会话）——回内存绑定让本轮照常回投。
		return &model.ImBinding{BindKey: key, SessionID: sid, Creator: creator}, nil
	}
	return nb, nil
}

// groupChatID 群锚点（仅 group 落列；p2p 的 subject 即锚点不重复存）。
func groupChatID(msg InboundMessage) string {
	if msg.ChatType == "group" {
		return msg.Subject
	}
	return ""
}

// groupSenderID member 档成员锚点。
func groupSenderID(msg InboundMessage, def ChannelDefaults) string {
	if routingModeOf(msg, def) == "member" {
		return msg.Sender
	}
	return ""
}

// fileNames 附件名列表（合成正文/合并标注共用）。
func fileNames(files []InboundFile) []string {
	names := make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, f.Name)
	}
	return names
}

// waitTerminal 轮询至终态（10 分钟上限）；waiting_approval 首次出现时提醒一次。
func (m *Manager) waitTerminal(ctx context.Context, sid string, ch Channel, msg InboundMessage) (string, string, error) {
	deadline := time.Now().Add(10 * time.Minute)
	notified := false
	for time.Now().Before(deadline) {
		st, report, err := m.sessions.SessionState(sid)
		if err != nil {
			return "", "", err
		}
		switch st {
		case model.SessionSucceeded, model.SessionFailed, model.SessionCancelled, model.SessionTimedOut:
			return st, report, nil
		case model.SessionWaitingApproval:
			if !notified {
				notified = true
				_ = ch.Send(msg.Subject, msg.ChatType,
					"该操作需要审批：请到扁鹊控制台「审批」处理（会话 "+sid+"），批准后自动继续并回投结果。")
			}
		}
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return "", "", fmt.Errorf("等待终态超时")
}

func (m *Manager) channel(id string) Channel {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, ch := range m.chans {
		if ch.ID() == id {
			return ch
		}
	}
	return nil
}

// LoopbackChannelByID 取回环通道（管理面注入按 channel 字段选目标；id 不存在或非
// 回环实现返回 nil——注入端点报「通道不存在/非回环」）。
func (m *Manager) LoopbackChannelByID(id string) *LoopbackChannel {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, ch := range m.chans {
		if ch.ID() == id {
			if lb, ok := ch.(*LoopbackChannel); ok {
				return lb
			}
			return nil
		}
	}
	return nil
}
