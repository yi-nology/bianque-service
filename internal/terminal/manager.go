// 终端管理器与一次性票据（批次四百五十五）。
//
// ⭐ 票据而不是「把 JWT 放 query」：浏览器的 WebSocket 握手**带不了
// Authorization 头**，常见做法是把长期令牌塞进 URL——那会落进访问日志、代理日志、
// 浏览器历史。octop 就是这么做的（`useTerminal.ts` 的 `params.set("token", …)`）。
// 本仓改用**一次性短时票据**：前端先用正常 Bearer 鉴权换一张 60s 的票，WS 握手
// 只带票；票用过即焚 ⇒ 抓到 URL 的人也用不了。
//
// ⭐ 票据机制本身**已下沉到 guardx 的 `ticket` 包**（github.com/oagentkit/guardx/ticket，批次四百五十九）：
// 本仓此前自写了一份（随机 id + 单次消费 + TTL + 用途绑定）——与上游机制包
// 各写一套必然漂（上游修好了自己那份兜底就得撤）。现在本仓只留**策略面**
// （谁能签、TTL 多长、票据用于终端面），机制面走 guardx 共享原语。
package terminal

import (
	"context"
	"errors"
	"sync"
	"time"

	harnessticket "github.com/oagentkit/guardx/ticket"
	"github.com/oekit/concurrency/async"
	"github.com/oekit/logx"
	"github.com/oekit/pkg/timex"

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

// ticketPurpose 票据的用途标识（本仓策略面：这张票只用于终端面）。
const ticketPurpose = "terminal"

// Manager 终端面管理器（会话注册表 + 票据）。
type Manager struct {
	cfg Config
	log logx.Logger

	mu       sync.Mutex
	sessions map[string]*Session

	tickets *harnessticket.Store
	// clock 空闲判定时刻 + 回收协程 ticker 共用一只钟（批732）：nil 不可
	// 能——New 恒填 timex.SystemClock，测试可直接覆写为 clocktest.FakeClock。
	clock timex.Clock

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
		tickets:  harnessticket.New(),
		clock:    timex.SystemClock{},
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
	// ⭐ 机制面走 harness 共享原语（单次消费 + TTL + 用途绑定）；本仓只留策略面
	// （谁能签、TTL 多长、用于终端面）。随机源不可用/空间已满/绑定不完整 ⇒
	// **显式报错**（harness#25 修复后 IssueStrict 校验 Binding 三字段非空——
	// 此前本仓靠宿主自律填全三字段，防线现在库侧，漏填即签发期拒发而非
	// 消费期拿到全空绑定）。此前本地实现退化成时间派生的可预测 id ⇒ 票据可
	// 被伪造，单次消费失效。
	id, exp, err := m.tickets.IssueStrict(harnessticket.Binding{
		Subject: user, Purpose: ticketPurpose, Target: resolved,
	}, m.cfg.TicketTTL)
	if err != nil {
		return "", time.Time{}, "", err
	}
	return id, exp, resolved, nil
}

// ConsumeTicket 校验并消费票据（返回主体与目标）。
func (m *Manager) ConsumeTicket(id string) (string, string, error) {
	b, ok := m.tickets.Consume(id)
	if !ok {
		return "", "", ErrBadTicket
	}
	if b.Purpose != ticketPurpose {
		return "", "", ErrBadTicket
	}
	return b.Subject, b.Target, nil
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
	now := m.clock.Now()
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
	m.tickets.GC()
	return len(stale)
}

// StartReaper 启动空闲回收协程（ctx 取消即停）。
func (m *Manager) StartReaper(stop <-chan struct{}, interval time.Duration) {
	if interval <= 0 {
		interval = time.Minute
	}
	async.GoSafeLabeled("terminal.reaper", func() {
		t := m.clock.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				m.ReapIdle()
			}
		}
	})
}
