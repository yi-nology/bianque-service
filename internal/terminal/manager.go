// 终端管理器与一次性票据（批次四百五十五）。
//
// ⭐ 票据而不是「把 JWT 放 query」：浏览器的 WebSocket 握手**带不了
// Authorization 头**，常见做法是把长期令牌塞进 URL——那会落进访问日志、代理日志、
// 浏览器历史。octop 就是这么做的（`useTerminal.ts` 的 `params.set("token", …)`）。
// 本仓改用**一次性短时票据**：前端先用正常 Bearer 鉴权换一张 60s 的票，WS 握手
// 只带票；票用过即焚 ⇒ 抓到 URL 的人也用不了。
package terminal

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/oekit/logx"

	"git.enjoye.top/enjoydream/bianque/internal/auth"
)

// Config 终端面配置（缺省硬关：Enabled 缺省 false）。
type Config struct {
	// Enabled 是否开启本机终端面。**缺省 false**（配置齐即激活的纪律：显式开关）。
	Enabled bool
	// Shell 启动的 shell；空=从 $SHELL 推导，回落 /bin/bash。
	Shell string
	// IdleTimeout 会话空闲回收时限（无输入/无尺寸调整）。
	IdleTimeout time.Duration
	// MaxSessions 单进程并发会话上限（防资源打满）。
	MaxSessions int
	// TicketTTL 一次性票据有效期。
	TicketTTL time.Duration
}

// 缺省值。
const (
	DefaultIdleTimeout = 30 * time.Minute
	DefaultMaxSessions = 8
	DefaultTicketTTL   = 60 * time.Second
)

// ErrDisabled 终端面未开启。
var ErrDisabled = errors.New("terminal: 终端面未开启（console.terminal.enabled）")

// ErrTooManySessions 会话数超限。
var ErrTooManySessions = errors.New("terminal: 终端会话数已达上限")

// ErrBadTicket 票据无效/已过期/已使用。
var ErrBadTicket = errors.New("terminal: 终端票据无效或已过期")

// ticket 一张一次性票据。
type ticket struct {
	user      string
	expiresAt time.Time
	// target 会话目标：TargetLocal=本机；其余=目标主机地址（**服务端解析**，见 HostResolver）。
	target string
}

// ticketStore 票据存储（进程内；重启即失效——可接受，票据只活 60s）。
type ticketStore struct {
	mu  sync.Mutex
	m   map[string]ticket
	now func() time.Time
}

func newTicketStore() *ticketStore {
	return &ticketStore{m: map[string]ticket{}, now: time.Now}
}

func (t *ticketStore) issue(user, target string, ttl time.Duration) (string, time.Time) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		// 随机源失败属基础设施异常；此处退化为时间派生（票据仍一次性+短时，
		// 强度下降但不至于让整个终端面不可用）。
		return fallbackID(), t.now().Add(ttl)
	}
	id := hex.EncodeToString(raw)
	exp := t.now().Add(ttl)
	t.mu.Lock()
	t.m[id] = ticket{user: user, expiresAt: exp, target: target}
	t.mu.Unlock()
	return id, exp
}

// consume 校验并**原子消费**票据（用过即焚）。返回主体与目标。
func (t *ticketStore) consume(id string) (string, string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	tk, ok := t.m[id]
	if !ok {
		return "", "", false
	}
	delete(t.m, id)
	if t.now().After(tk.expiresAt) {
		return "", "", false
	}
	return tk.user, tk.target, true
}

func (t *ticketStore) gc() {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	for id, tk := range t.m {
		if now.After(tk.expiresAt) {
			delete(t.m, id)
		}
	}
}

func fallbackID() string {
	return hex.EncodeToString([]byte(time.Now().Format(time.RFC3339Nano)))
}

// Manager 终端面管理器（会话注册表 + 票据）。
type Manager struct {
	cfg Config
	log logx.Logger

	mu       sync.Mutex
	sessions map[string]*Session

	tickets *ticketStore
	now     func() time.Time

	// authn 鉴权器（装配面注入）：判定「鉴权总闸是否开启」。
	// ⭐ 终端面与平台其余部分**同语义**：auth-off（受信网络模式）下匿名=运维、放行；
	// 但登录的低权角色**仍拒**（低权账户不得因总闸关闭而拿到服务端 shell）。
	authn *auth.Authenticator

	// hostResolver 由装配面注入：从会话取诊断目标主机。
	// ⭐ **依赖注入而非 import service**（internal/terminal 不引 service ⇒ 模块
	// 依赖面保持最小，policy 的 requires 不必扩大）。注入点在 run.go。
	hostResolver func(ctx context.Context, sessionID, identity, role string) (string, error)
}

// New 构造管理器。
func New(cfg Config, log logx.Logger) *Manager {
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = DefaultIdleTimeout
	}
	if cfg.MaxSessions <= 0 {
		cfg.MaxSessions = DefaultMaxSessions
	}
	if cfg.TicketTTL <= 0 {
		cfg.TicketTTL = DefaultTicketTTL
	}
	return &Manager{
		cfg:      cfg,
		log:      log,
		sessions: map[string]*Session{},
		tickets:  newTicketStore(),
		now:      time.Now,
	}
}

// Enabled 终端面是否开启。
func (m *Manager) Enabled() bool { return m.cfg.Enabled }

// IdleTimeout 空闲回收时限（供装配面打日志）。
func (m *Manager) IdleTimeout() time.Duration { return m.cfg.IdleTimeout }

// SetAuthn 注入鉴权器（装配面）。
func (m *Manager) SetAuthn(a *auth.Authenticator) { m.authn = a }

// Authorize 判定该角色能否用终端面。
//
// ⭐ 与 biz/handler 的 requirePerm **同语义**（批次四百四十六修复的同款口径）：
//
//	· 鉴权开启 ⇒ 按能力词矩阵判（console.terminal 仅 admin）；
//	· 鉴权关闭（受信网络模式）⇒ **匿名放行**（受信网络里匿名=运维），
//	  但**登录的低权角色仍拒**（低权账户不得因总闸关闭而获得服务端 shell）。
func (m *Manager) Authorize(role string) bool {
	authOn := m.authn != nil && m.authn.Enabled()
	if authOn {
		return auth.Can(role, auth.PermConsoleTerminal)
	}
	if role == "" || role == auth.RoleAnonymous {
		return true
	}
	return auth.Can(role, auth.PermConsoleTerminal)
}

// SetHostResolver 注入会话→主机解析器（装配面）。
//
// ⭐ 解析器同时承担**会话可见性校验**（装配面在解析器里先 CanView 再取 host）
// ⇒ 终端模块自己不引 service、也不自己判权限。
func (m *Manager) SetHostResolver(fn func(ctx context.Context, sessionID, identity, role string) (string, error)) {
	m.hostResolver = fn
}

// IssueTicket 签发一次性票据。
//
// @param target 会话目标：TargetLocal=本机；否则由 hostResolver 从 sessionID 解析
//
//	（**客户端不能指定任意主机**——那是横向移动面）。
func (m *Manager) IssueTicket(ctx context.Context, user, sessionID, identity, role, target string) (string, time.Time, string, error) {
	if !m.cfg.Enabled {
		return "", time.Time{}, "", ErrDisabled
	}
	resolved := target
	if target != TargetLocal {
		if m.hostResolver == nil {
			return "", time.Time{}, "", errors.New("terminal: 主机解析器未装配")
		}
		host, err := m.hostResolver(ctx, sessionID, identity, role)
		if err != nil {
			return "", time.Time{}, "", err
		}
		if host == "" {
			return "", time.Time{}, "", errors.New("terminal: 会话无目标主机")
		}
		resolved = host
	}
	id, exp := m.tickets.issue(user, resolved, m.cfg.TicketTTL)
	return id, exp, resolved, nil
}

// ConsumeTicket 校验并消费票据（返回主体与目标）。
func (m *Manager) ConsumeTicket(id string) (string, string, error) {
	user, target, ok := m.tickets.consume(id)
	if !ok {
		return "", "", ErrBadTicket
	}
	return user, target, nil
}

// Open 开启一条会话（受并发上限约束）。
//
// @param target TargetLocal=本机；其余=目标主机地址（SSH 交互式 shell）。
func (m *Manager) Open(id, user, target string, cols, rows int, onOutput func(string), onExit func(int)) (*Session, error) {
	if !m.cfg.Enabled {
		return nil, ErrDisabled
	}
	m.mu.Lock()
	if len(m.sessions) >= m.cfg.MaxSessions {
		m.mu.Unlock()
		return nil, ErrTooManySessions
	}
	m.mu.Unlock()

	var s *Session
	var err error
	if target == TargetLocal || target == "" {
		s, err = startLocalPTY(id, m.cfg.Shell, cols, rows, onOutput, onExit)
	} else {
		s, err = startRemoteShell(id, target, cols, rows, onOutput, onExit)
	}
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.sessions[id] = s
	m.mu.Unlock()
	m.log.Infof("terminal: 会话开启 id=%s user=%s（%s）", id, user, m.cfg.Shell)
	return s, nil
}

// Close 关闭并注销一条会话。
func (m *Manager) Close(id string) {
	m.mu.Lock()
	s := m.sessions[id]
	delete(m.sessions, id)
	m.mu.Unlock()
	if s != nil {
		s.Close()
		m.log.Infof("terminal: 会话关闭 id=%s", id)
	}
}

// Sessions 当前会话数。
func (m *Manager) Sessions() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}

// ReapIdle 回收空闲超时的会话（后台定时调用）。
func (m *Manager) ReapIdle() int {
	now := m.now()
	m.mu.Lock()
	var stale []string
	for id, s := range m.sessions {
		if s.IdleFor(now) > m.cfg.IdleTimeout {
			stale = append(stale, id)
		}
	}
	m.mu.Unlock()
	for _, id := range stale {
		m.log.Warnf("terminal: 会话空闲超时回收 id=%s（阈值 %s）", id, m.cfg.IdleTimeout)
		m.Close(id)
	}
	m.tickets.gc()
	return len(stale)
}

// StartReaper 启动空闲回收协程（ctx 取消即停）。
func (m *Manager) StartReaper(stop <-chan struct{}, interval time.Duration) {
	if interval <= 0 {
		interval = time.Minute
	}
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				m.ReapIdle()
			}
		}
	}()
}
