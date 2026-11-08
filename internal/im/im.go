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
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	ekitretry "github.com/oekit/concurrency/retry"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// imWaitTerminalTimeout 等会话终态上限；imPollInterval 轮询间隔。
const (
	imWaitTerminalTimeout = 10 * time.Minute
	imPollInterval        = 2 * time.Second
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
	// CreateSession 建会话；teamSlug 非空=产出会话落该团队（批次一百零四入口平面
	// 团队化：通道挂团队则产出随入口落团，成员只读可见）。实现方对不存在团队静默
	// 忽略（通道回投不因 stamp 失败而炸）。
	CreateSession(entry, input, host, expert, creator, teamSlug string) (sessionID string, err error)
	InjectInput(sessionID, text string) error
	// SessionState 返回会话状态与定稿报告（非终态时 report 空）。
	SessionState(sessionID string) (status, finalReport string, err error)
	// 带附件变体（批次八十五）：服务侧先存后绑（Save→file_ids→Create/Inject），
	// user_input 事件携带附件元数据（控制台芯片+下载）。实现方保证 files 空时与
	// 无附件路径同语义。
	CreateSessionWithFiles(entry, input, host, expert, creator, teamSlug string, files []InboundFile) (sessionID string, err error)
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
	// TeamID 团队作用域（批次一百零四）：该通道产出会话落 bq_team.slug；空=全局
	// 机器会话（现状语义）。随 specHash 变更→Resync 重启。
	TeamID string
}

// ChannelStatus 管理面通道视图。
type ChannelStatus struct {
	ID       string          `json:"id"`
	Kind     string          `json:"kind"`
	Running  bool            `json:"running"`
	Defaults ChannelDefaults `json:"defaults"`
	// Error 最近一次 Start 失败原因（批次九十三 Resync 动态生命周期：假凭证等
	// 快速失败在此显形，不炸其他通道；空=无失败）。
	Error string `json:"error,omitempty"`
	// Fixed 组合根 Register 的常驻通道（回环调试件）——Resync 不可摘，页面只读。
	Fixed bool `json:"fixed"`
}

// ChannelSpec 期望态通道描述（批次九十三 DB 化：svc 层由 bq_im_channel 行装配，
// 凭证解密值封在 NewChannel 闭包里——密钥不进 Manager）。
type ChannelSpec struct {
	ID       string
	Kind     string
	Defaults ChannelDefaults
	// NewChannel 构造闭包：每次（重）启动现造通道实例（重启换新凭证值）。
	NewChannel func() Channel
	// Rev 行版本戳（svc 层传 UpdatedAt.UnixNano()）：同 slug 任意写→Rev 变→重启。
	// 凭证实例内容变更不在此列（v1 已知边界：用测试/停启用重启消化，页面有引导）。
	Rev int64
}

// specHash 变更判定键（Resync diff 用）。
func specHash(s ChannelSpec) string {
	return fmt.Sprintf("%s|%s|%+v|%d", s.ID, s.Kind, s.Defaults, s.Rev)
}

// chanEntry 运行条目：fixed=组合根 Register 的常驻通道（回环调试件，Resync 不可
// 摘）；spec=DB 驱动的动态通道（Resync 全权增删改重启）。
type chanEntry struct {
	ch       Channel
	fixed    bool
	spec     ChannelSpec
	specHash string
	cancel   context.CancelFunc
	running  bool
	err      string
}

// Manager 通道平面：通道生命周期 + 入站处理（串行/合并/绑定/回投）。
// IntakeGate 入口准入闸（批次五百二十五，方案 §3.2）。
//
// 接口放在本包、而不是让通道层依赖 internal/intake：通道只该知道「问一句能不能接」，
// 不该知道矩阵、台账与档位——那些是治理面的事。装配为空 = 不判（存量行为逐字不变）。
// IntakeVerdict 一次入站判定的结论。
//
// 为什么把事实面一起带回（而不是只回「放不放行」）：接单之后要立**授权快照**
// （§3.3），而快照要记的正是这次判定的强度与依据——那是判定侧的产物，让调用方
// 自己再推一遍就是第二个判定，两处必漂。
type IntakeVerdict struct {
	// Allow 是否接单；Reason 是拒接时的回投文案（人话 + 原因码）。
	Allow  bool
	Reason string
	// LogID 台账行 id（0=没记账），供接单后回填 session_id。
	LogID uint64
	// Strength/Basis/Scope 授权快照的依据（判定原话，不翻译；Scope 为 JSON 快照）。
	Strength string
	Basis    string
	Scope    string
}

// IntakeGate 入口准入闸。
type IntakeGate interface {
	// AdmitInbound 判定一条入站。
	AdmitInbound(ctx context.Context, msg InboundMessage) IntakeVerdict
	// OnAccepted 接单落地钩子：回填台账 session_id + 立授权快照。
	//
	// 为什么分成两段：判定发生在建会话**之前**（闸必须在一切副作用之前），此刻
	// 会话 id 还不存在。两段式是事实顺序，不是设计冗余。
	OnAccepted(ctx context.Context, v IntakeVerdict, sessionID string) error
}

type Manager struct {
	db       *gorm.DB
	sessions SessionAPI
	intake   IntakeGate
	defaults map[string]ChannelDefaults

	mu      sync.Mutex
	chans   map[string]*chanEntry
	pending map[string][]InboundMessage // bindKey → 排队消息（处理中到达的，pickup 合并）
	busy    map[string]bool             // bindKey → worker 在途（串行闸）
	dedup   map[string]time.Time
}

// NewManager 构造（fixed 通道由组合根 Register；db 为绑定持久化）。
func NewManager(db *gorm.DB, sessions SessionAPI) *Manager {
	return &Manager{
		db: db, sessions: sessions,
		defaults: map[string]ChannelDefaults{},
		chans:    map[string]*chanEntry{},
		pending:  map[string][]InboundMessage{},
		busy:     map[string]bool{},
		dedup:    map[string]time.Time{},
	}
}

// Register 注册常驻通道（Run 前调用；defaults 为该通道建会话缺省参）。仅回环等
// 调试件走此路径——真实通道经 Resync（批次九十三 DB 化动态生命周期）。
// SetIntake 装配入口准入闸（nil = 不判，存量行为）。
func (m *Manager) SetIntake(g IntakeGate) { m.intake = g }

func (m *Manager) Register(ch Channel, defaults ChannelDefaults) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.chans[ch.ID()] = &chanEntry{ch: ch, fixed: true}
	m.defaults[ch.ID()] = defaults
}

// Run 启动常驻通道并阻塞到 ctx 取消（组合根挂 GoBackground）。DB 驱动的动态
// 通道不在此列——由 Resync 以本 ctx 为父按需拉起/停止。
func (m *Manager) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	m.mu.Lock()
	var fixed []*chanEntry
	for _, e := range m.chans {
		if e.fixed {
			fixed = append(fixed, e)
			e.running = true
		}
	}
	m.mu.Unlock()
	for _, e := range fixed {
		wg.Add(1)
		go func(e *chanEntry) {
			defer wg.Done()
			defer func() { m.mu.Lock(); e.running = false; m.mu.Unlock() }()
			if err := e.ch.Start(ctx, m.HandleInbound); err != nil && ctx.Err() == nil {
				fmt.Printf("[im] 通道 %s 退出: %v\n", e.ch.ID(), err) // stderr 语义（无 logger 依赖）
			}
		}(e)
	}
	<-ctx.Done()
	wg.Wait()
	return nil
}

// Resync 期望态对账（批次九十三）：锁内 diff——期望新增/变更（specHash 变）→
// 重启；期望缺失（删除/停用）→ cancel 摘除；fixed 常驻通道不动。执行（造通道/
// 起停 goroutine）在锁外——持锁段零回调零 IO（共享锁自锁教训）。
// 期望集由 svc 层从 DB 全量装配；同 slug 重复调用安全（幂等对账）。
func (m *Manager) Resync(ctx context.Context, desired []ChannelSpec) {
	m.mu.Lock()
	want := make(map[string]ChannelSpec, len(desired))
	for _, s := range desired {
		want[s.ID] = s
	}
	for id, e := range m.chans {
		if e.fixed {
			continue
		}
		s, ok := want[id]
		if !ok { // 删除/停用：摘除并停 goroutine
			if e.cancel != nil {
				e.cancel()
			}
			delete(m.chans, id)
			delete(m.defaults, id)
			continue
		}
		if e.specHash != specHash(s) { // 配置变更：旧的摘除，下面按新增重启
			if e.cancel != nil {
				e.cancel()
			}
			delete(m.chans, id)
		}
	}
	var starts []ChannelSpec
	for id, s := range want {
		if _, exists := m.chans[id]; !exists {
			starts = append(starts, s)
			m.defaults[id] = s.Defaults
		}
	}
	m.mu.Unlock()
	for _, s := range starts {
		m.launch(ctx, s)
	}
}

// launch 造实例并起 goroutine（锁外调用；Start 失败 err 显形，条目保留供状态面）。
func (m *Manager) launch(ctx context.Context, s ChannelSpec) {
	if s.NewChannel == nil {
		return
	}
	ch := s.NewChannel()
	cctx, cancel := context.WithCancel(ctx)
	m.mu.Lock()
	if _, dup := m.chans[s.ID]; dup { // 并发对账兜底（svc 层写路径串行，理论不达）
		cancel()
		m.mu.Unlock()
		return
	}
	m.chans[s.ID] = &chanEntry{ch: ch, spec: s, specHash: specHash(s), cancel: cancel, running: true}
	m.mu.Unlock()
	go func() {
		defer func() {
			m.mu.Lock()
			if e, ok := m.chans[s.ID]; ok && e.ch == ch {
				e.running = false
			}
			m.mu.Unlock()
		}()
		if err := ch.Start(cctx, m.HandleInbound); err != nil && cctx.Err() == nil {
			m.mu.Lock()
			if e, ok := m.chans[s.ID]; ok && e.ch == ch {
				e.err = err.Error()
				e.running = false
			}
			m.mu.Unlock()
			fmt.Printf("[im] 通道 %s 启动失败: %v\n", s.ID, err) // stderr 语义（无 logger 依赖）
		}
	}()
}

// Statuses 管理面通道状态视图（fixed + 动态，slug 升序稳定展示）。
func (m *Manager) Statuses() []ChannelStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	ids := make([]string, 0, len(m.chans))
	for id := range m.chans {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]ChannelStatus, 0, len(ids))
	for _, id := range ids {
		e := m.chans[id]
		out = append(out, ChannelStatus{
			ID: e.ch.ID(), Kind: e.ch.Kind(), Running: e.running,
			Defaults: m.defaults[id], Error: e.err, Fixed: e.fixed,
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
// （IM 侧不能静默吞——用户在等）。
func (m *Manager) process(ctx context.Context, msg InboundMessage) {
	ch := m.channel(msg.Channel)
	if ch == nil {
		return
	}
	// 入口准入闸（批次五百二十五）：判在**一切副作用之前**——建会话、注入输入、
	// 落绑定都在它后面。observe/legacy 档恒放行，只有 enforce 会在这里真的拦下。
	var (
		verdict    IntakeVerdict
		hasVerdict bool
	)
	if m.intake != nil {
		verdict = m.intake.AdmitInbound(ctx, msg)
		if !verdict.Allow {
			_ = ch.Send(msg.Subject, msg.ChatType, "未接单："+verdict.Reason)
			return
		}
		hasVerdict = true
	}
	def := m.defaults[msg.Channel]
	bind, err := m.resolveBinding(ctx, msg, def, model.CreatorIM+ch.Kind())
	if err != nil {
		_ = ch.Send(msg.Subject, msg.ChatType, "接入扁鹊失败："+err.Error())
		return
	}
	// 接单落地：回填台账 + 立授权快照（§3.3）。
	// 失败不回投：业务已经接单，治理面的断链不该变成用户看到的错误——
	// 但也不能静默，故进 stderr（排障第一现场就是通道日志）。
	if hasVerdict {
		if err := m.intake.OnAccepted(ctx, verdict, bind.SessionID); err != nil {
			fmt.Printf("[im] 接单落地失败（log=%d session=%s）: %v\n", verdict.LogID, bind.SessionID, err)
		}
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
		sid, err = m.sessions.CreateSessionWithFiles(entry, msg.Text, host, def.Expert, creator, def.TeamID, msg.Files)
	} else {
		sid, err = m.sessions.CreateSession(entry, msg.Text, host, def.Expert, creator, def.TeamID)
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
//
// 轮询骨架走 ekitretry.Poll（与 alert 认领等待同一单源）：手写 for+select 的副本
// 各写各的「先判还是先睡」「超时判在 cond 前还是后」「sleep 是否感知 ctx」，
// 三处漂移的症状都是「偶发多等一拍 / 取消后仍等满」这类不报警的形态。Poll 口径 =
// 先判后睡、等待感知 ctx、超时返回 ErrTimeout（此处翻回本平面既有的中文错误，
// 调用方面不变）。
func (m *Manager) waitTerminal(ctx context.Context, sid string, ch Channel, msg InboundMessage) (string, string, error) {
	var (
		status, report string
		notified       bool
	)
	err := ekitretry.Poll(ctx, imPollInterval, imWaitTerminalTimeout, func() (bool, error) {
		st, rep, err := m.sessions.SessionState(sid)
		if err != nil {
			return false, err
		}
		status, report = st, rep
		switch {
		case model.IsSessionTerminal(st):
			return true, nil
		case st == model.SessionWaitingApproval:
			if !notified {
				notified = true
				_ = ch.Send(msg.Subject, msg.ChatType,
					"该操作需要审批：请到扁鹊控制台「审批」处理（会话 "+sid+"），批准后自动继续并回投结果。")
			}
		}
		return false, nil
	})
	if errors.Is(err, ekitretry.ErrTimeout) {
		return "", "", fmt.Errorf("等待终态超时")
	}
	if err != nil {
		return "", "", err
	}
	return status, report, nil
}

func (m *Manager) channel(id string) Channel {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.chans[id]; ok {
		return e.ch
	}
	return nil
}

// LoopbackChannelByID 取回环通道（管理面注入按 channel 字段选目标；id 不存在或非
// 回环实现返回 nil——注入端点报「通道不存在/非回环」）。
func (m *Manager) LoopbackChannelByID(id string) *LoopbackChannel {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.chans[id]
	if !ok {
		return nil
	}
	if lb, ok2 := e.ch.(*LoopbackChannel); ok2 {
		return lb
	}
	return nil
}

// WecomCallbackChannel 企微 HTTP 回调形态通道（批次一百零一）：非阻塞 Start + 显式
// 回调处理入口——Channel 接口的回调形态扩展。
type WecomCallbackChannel interface {
	Channel
	HandleCallback(ctx context.Context, msgSignature, timestamp, nonce, body string) (encrypted, signature string, err error)
	VerifyURL(msgSignature, timestamp, nonce, echostr string) (string, error)
}

// CallbackChannel 按 id 取回调形态通道（类型断言失败/不存在=nil）。
func (m *Manager) CallbackChannel(id string) WecomCallbackChannel {
	m.mu.Lock()
	e := m.chans[id]
	m.mu.Unlock()
	if e == nil {
		return nil
	}
	if wcc, ok := e.ch.(WecomCallbackChannel); ok {
		return wcc
	}
	return nil
}
