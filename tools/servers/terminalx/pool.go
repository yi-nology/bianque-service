// 会话池：terminal-assistant SSHPool 持久会话部分的 Go 等价物——互斥锁保护的
// map，TTL 惰性过期（ExecuteIn 时判定，无后台清扫线程），Dial 成功才入表。
//
// Python 语义要点（均有意保留）：
//   - session_id = 12 位小写 hex（Python 形态 uuid4().hex[:12]；随机源已收编
//     uidgen.RandomHex(6) 单源——批次四百七十九口径，熵同为 48 bit，构造面退役）；
//   - 过期判定严格大于：now - last_active > ttl（恰好 ttl 仍有效）；
//   - 缺失与过期统一抛 SESSION_EXPIRED 语义（Python KeyError 字符串逐字同源：
//     "SESSION_EXPIRED: 会话 {id} 不存在或已过期" / "已超时（TTL={ttl}s）"）；
//   - 取出即刷新 last_active 再执行；
//   - List 字段集 session_id/host/cwd/created_at/last_active，cwd 恒 "/"
//     ，迭代序=插入序；
//   - created_at/last_active 为 epoch 秒浮点（time.time() 语义）；
//   - TTL 读 env SESSION_TTL 默认 1800。
//
// 既知差异（均有意为之）：Python 在构造期不读配置防 import 崩溃，本侧 TTL/
// 超时每次现读 env，语义等价且可测；conn 的 Close 在锁外执行（Go 无 GIL，
// 不持锁做 IO）。
package terminalx

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	ekituidgen "github.com/oekit/authx/uidgen"

	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// SessionView 会话列表条目（list_sessions 返回 dict 的字段与 JSON 键序同源）。
type SessionView struct {
	SessionID  string  `json:"session_id"`
	Host       string  `json:"host"`
	Cwd        string  `json:"cwd"`
	CreatedAt  float64 `json:"created_at"`
	LastActive float64 `json:"last_active"`
}

// sessionEntry 单条持久会话。
type sessionEntry struct {
	id         string
	host       string
	conn       *sshx.Conn
	createdAt  time.Time
	lastActive time.Time
}

// Sessions 持久 SSH 会话池（互斥锁保护；零值不可直接用，经 NewSessions 构造）。
type Sessions struct {
	mu       sync.Mutex
	sessions map[string]*sessionEntry
	order    []string // 插入序
	nowFn    func() time.Time
	dialFn   func(host string, timeout int) (*sshx.Conn, error)
	execFn   func(conn *sshx.Conn, host, command string, timeout int) (ExecResult, error)
}

// NewSessions 构造会话池：默认时钟/拨号/执行实现。
func NewSessions() *Sessions {
	return &Sessions{
		sessions: map[string]*sessionEntry{},
		nowFn:    time.Now,
		dialFn:   sshx.Dial,
		execFn: func(conn *sshx.Conn, host, command string, timeout int) (ExecResult, error) {
			out, errOut, rc, err := conn.RunSingle(host, command, timeout, true)
			if err != nil {
				if errors.Is(err, sshx.ErrExecTimeout) {
					// 超时部分输出随错误带回（同 Dispatch 远端分支口径）
					return ExecResult{Stdout: out, Stderr: errOut, ExitCode: rc}, err
				}
				return ExecResult{}, err
			}
			return ExecResult{Stdout: out, Stderr: errOut, ExitCode: rc}, nil
		},
	}
}

// defaultSessions 进程级会话池单例，
// Dispatch 的 session 分支与会话工具共用。
var defaultSessions = NewSessions()

// DefaultSessions 返回进程级会话池单例。
func DefaultSessions() *Sessions { return defaultSessions }

// Create 建立到 host 的 SSH 连接并注册会话，返回 session_id（12 位小写 hex）。
// Dial 失败报错且不入表。拨号超时 = sshTimeout()。
func (s *Sessions) Create(host string) (string, error) {
	conn, err := s.dialFn(host, sshTimeout())
	if err != nil {
		return "", err
	}
	now := s.nowFn()
	id := ekituidgen.RandomHex(6)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[id] = &sessionEntry{id: id, host: host, conn: conn, createdAt: now, lastActive: now}
	s.order = append(s.order, id)
	return id, nil
}

// Close 关闭并移除会话；id 存在返回 true。
func (s *Sessions) Close(id string) bool {
	s.mu.Lock()
	entry, ok := s.sessions[id]
	if ok {
		delete(s.sessions, id)
		s.order = slices.DeleteFunc(s.order, func(x string) bool { return x == id })
	}
	s.mu.Unlock()
	if ok {
		_ = entry.conn.Close() // 锁外关连接（不做 IO 持锁）
	}
	return ok
}

// List 列出活跃会话。
func (s *Sessions) List() []SessionView {
	s.mu.Lock()
	defer s.mu.Unlock()
	views := make([]SessionView, 0, len(s.order))
	for _, id := range s.order {
		e := s.sessions[id]
		views = append(views, SessionView{
			SessionID:  e.id,
			Host:       e.host,
			Cwd:        "/",
			CreatedAt:  epochSeconds(e.createdAt),
			LastActive: epochSeconds(e.lastActive),
		})
	}
	return views
}

// ExecuteIn 在持久会话中执行命令：缺失或超过 TTL → ErrSessionExpired；否则取出即刷新 last_active 再执行。
func (s *Sessions) ExecuteIn(id, command string, timeout int) (ExecResult, error) {
	s.mu.Lock()
	entry, ok := s.sessions[id]
	if !ok {
		s.mu.Unlock()
		return ExecResult{}, fmt.Errorf("%w: 会话 %s 不存在或已过期", ErrSessionExpired, id)
	}
	now := s.nowFn()
	ttl := sessionTTL()
	if now.Sub(entry.lastActive) > time.Duration(ttl)*time.Second {
		delete(s.sessions, id)
		s.order = slices.DeleteFunc(s.order, func(x string) bool { return x == id })
		s.mu.Unlock()
		_ = entry.conn.Close()
		return ExecResult{}, fmt.Errorf("%w: 会话 %s 已超时（TTL=%ds）", ErrSessionExpired, id, ttl)
	}
	entry.lastActive = now
	execFn := s.execFn
	s.mu.Unlock()
	return execFn(entry.conn, entry.host, command, timeout)
}

// sessionTTL 会话 TTL（秒）：env SESSION_TTL，默认 1800。
func sessionTTL() int {
	if v := strings.TrimSpace(os.Getenv("SESSION_TTL")); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return 1800
}

// epochSeconds time.time() 语义：epoch 秒浮点（纳秒精度）。
func epochSeconds(t time.Time) float64 {
	return float64(t.Unix()) + float64(t.Nanosecond())/1e9
}
