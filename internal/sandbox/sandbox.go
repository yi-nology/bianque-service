// Package sandbox —— per-run 沙箱会话驻留面（M3-B1，spec §5.2/§5A.5）。
//
// 形态：每个 run 一个驻留会话（containerbackend.Session：Create → Exec* → Destroy），
// 工作目录/依赖在会话内跨调用延续；run 结束或 TTL 到点回收。
// 后端双形态由装配决定（§5A.5）：k8s 部署=Pod/Job（ServiceAccount 最小权，不碰宿主
// Docker socket）；本地/单机=Docker（LoopForge 式）——接口单一，本包不感知差异。
//
// 边界（M3-B1 批次口径）：
//   - 本包只交付「生命周期 + 配置 + 回收」；工具面通道（terminalx 沙箱模式/独立
//     sandbox_exec）与审批联动随 B2/B3 接线，默认关闭时产线零变化。
//   - 远端真机 ops（SSH/kubectl）不经沙箱：按 §0.2 裁定 a 走宿主侧结构化代理带审批；
//     沙箱只承担本地草稿/采集隔离。
//   - 本面不承诺调用级「至多一次」（上游 Session 契约同款边界）：去重归宿主台账。
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	gxsandbox "github.com/oagentkit/guardx/sandbox"
	"github.com/yi-nology/goagent-kernel/backend"
	"github.com/yi-nology/goagent-runtime/containerbackend"
)

// 缺省与下限（对齐上游 containerbackend 的 TTL 形状：缺省 3600s、下限 60s）。
const (
	DefaultTTL = 3600 * time.Second
	MinTTL     = 60 * time.Second
	// DefaultBackend 缺省后端（本地/单机形态）。
	DefaultBackend = "docker"
	// BackendK8sJob 集群原生形态（§5A.5）。
	BackendK8sJob = "k8s-job"
	// probeTimeout 自检探针调用的墙钟预算。
	probeTimeout = 30 * time.Second
	// probeCleanupTimeout 自检探针会话的销毁兜底预算（与请求 ctx 取消解绑）。
	probeCleanupTimeout = 30 * time.Second
	// probeOutput 自检探针约定的输出（镜像需带基础 echo/coreutils 或 shell）。
	probeOutput = "bianque-sandbox-ok"
)

// 错误面（可判别，供上层降级）。
var (
	// ErrDisabled 沙箱未启用（配置缺省关）：调用方回落既有执行路径。
	ErrDisabled = errors.New("sandbox: 未启用")
	// ErrInvalidConfig 启用态配置不自洽（启动即拒，不半启用）。
	ErrInvalidConfig = errors.New("sandbox: 配置非法")
)

// Config 沙箱装配配置（host conf 的 sandbox 节映射）。
type Config struct {
	Enabled           bool
	Backend           string // docker | k8s-job（空=docker）
	Image             string // 启用态必填（离线环境需预热到私有 registry/本地镜像）
	WorkDir           string // 驻留环境缺省工作目录（空=镜像缺省）
	TTL               time.Duration
	DockerEndpoint    string // 空=宿主缺省 socket；unix:///path 或 http://host:port
	K8sNamespace      string // k8s-job 专用命名空间
	K8sServiceAccount string // k8s-job 专用 SA（RBAC 由集群侧预先准备）
}

// Factory 后端构造缝（单测注入假后端；nil=按 Config.Backend 构造 runtime 后端）。
type Factory func(Config) (containerbackend.SessionBackend, error)

// SessionView 活跃沙箱会话快照（管理面只读视图）。
type SessionView struct {
	RunKey     string
	SessionID  string
	CreatedAt  time.Time
	LastUsedAt time.Time
	Idle       time.Duration
	Expired    bool
}

// StatusView 沙箱运行态快照（配置 + 活跃会话；禁用态也可读，供管理面展示）。
type StatusView struct {
	Enabled           bool
	Backend           string
	Image             string
	WorkDir           string
	TTL               time.Duration
	DockerEndpoint    string
	K8sNamespace      string
	K8sServiceAccount string
	Sessions          []SessionView
}

// ProbeResult 沙箱自检结果（起一个一次性会话、执行探针命令、随即销毁）。
type ProbeResult struct {
	OK      bool
	Output  string
	Latency time.Duration
	Error   string
}

type entry struct {
	sess    containerbackend.Session
	created time.Time
	// used 最近一次使用时刻：TTL 是**闲置**兜底（活跃会话不应被创建时刻一刀切）。
	used time.Time
}

// Svc 沙箱生命周期服务（按 runKey 一键一会话）。
type Svc struct {
	cfg     Config
	backend containerbackend.SessionBackend

	mu      sync.Mutex
	entries map[string]*entry

	// now 时钟缝（TTL 单测；生产 time.Now）。
	now func() time.Time
}

// New 构造沙箱服务。
// enabled=false ⇒ 返回禁用态实例（Ensure 报 ErrDisabled，不构造后端）；调用方可直接
// 持有而非判空。enabled=true ⇒ 配置校验 + 后端构造失败即返回错误（fail-fast）。
func New(cfg Config, factory Factory) (*Svc, error) {
	if !cfg.Enabled {
		return &Svc{cfg: cfg, now: time.Now}, nil
	}
	if cfg.Backend == "" {
		cfg.Backend = DefaultBackend
	}
	if cfg.Backend != DefaultBackend && cfg.Backend != BackendK8sJob {
		return nil, fmt.Errorf("%w: backend=%q（docker|k8s-job）", ErrInvalidConfig, cfg.Backend)
	}
	if cfg.Image == "" {
		return nil, fmt.Errorf("%w: 启用态必须显式指定 image（离线环境需预热镜像）", ErrInvalidConfig)
	}
	if cfg.TTL == 0 {
		cfg.TTL = DefaultTTL
	}
	if cfg.TTL < MinTTL {
		return nil, fmt.Errorf("%w: ttl=%s 低于下限 %s", ErrInvalidConfig, cfg.TTL, MinTTL)
	}
	if factory == nil {
		factory = newRuntimeBackend
	}
	b, err := factory(cfg)
	if err != nil {
		return nil, err
	}
	if b == nil {
		return nil, fmt.Errorf("%w: 后端构造返回空", ErrInvalidConfig)
	}
	return &Svc{cfg: cfg, backend: b, entries: map[string]*entry{}, now: time.Now}, nil
}

// Enabled 是否启用。
func (s *Svc) Enabled() bool { return s != nil && s.cfg.Enabled }

// TTL 当前 TTL（禁用态返回 0）。
func (s *Svc) TTL() time.Duration {
	if s == nil || !s.cfg.Enabled {
		return 0
	}
	return s.cfg.TTL
}

// Ensure 取（或建）runKey 的驻留会话。同 key 的活会话在**闲置 TTL** 内复用（每次
// 命中刷新 used——活跃会话不被创建时刻一刀切）；闲置超时先销毁（泄漏面显式收场，
// 失败即返回错误）再重建。
func (s *Svc) Ensure(ctx context.Context, runKey string) (containerbackend.Session, error) {
	if !s.Enabled() {
		return nil, ErrDisabled
	}
	if runKey == "" {
		return nil, errors.New("sandbox: runKey 不能为空（会话幂等键）")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if e, ok := s.entries[runKey]; ok {
		if now.Sub(e.used) <= s.cfg.TTL {
			e.used = now
			return e.sess, nil
		}
		if err := e.sess.Destroy(ctx); err != nil {
			// 过期对象收场失败 = 泄漏面，不静默；保留登记让下次重试回收。
			return nil, ekiterrors.Wrapf(err, "sandbox: 回收过期会话 %q", runKey)
		}
		delete(s.entries, runKey)
	}
	sess, err := s.backend.Create(ctx, containerbackend.SessionSpec{
		Image:       s.cfg.Image,
		WorkDir:     s.cfg.WorkDir,
		ExecutionID: runKey,
	})
	if err != nil {
		return nil, ekiterrors.Wrapf(err, "sandbox: 创建会话 %q", runKey)
	}
	s.entries[runKey] = &entry{sess: sess, created: now, used: now}
	return sess, nil
}

// Exec 在 runKey 的驻留会话内执行一次调用（自动 Ensure）。
// 判据与上游同源：error=基础设施故障；Result.OK=false=调用自身失败。
func (s *Svc) Exec(ctx context.Context, runKey string, call containerbackend.SessionCall) (backend.Result, error) {
	sess, err := s.Ensure(ctx, runKey)
	if err != nil {
		return backend.Result{}, err
	}
	return sess.Exec(ctx, call)
}

// Destroy 销毁 runKey 的会话（幂等：无登记=成功）。销毁失败不静默（对象仍是泄漏面），
// 但登记已删除——下次 Ensure 重建新会话，旧对象由后端 TTL 兜底。
func (s *Svc) Destroy(ctx context.Context, runKey string) error {
	if !s.Enabled() {
		return ErrDisabled
	}
	s.mu.Lock()
	e, ok := s.entries[runKey]
	delete(s.entries, runKey)
	s.mu.Unlock()
	if !ok {
		return nil
	}
	if err := e.sess.Destroy(ctx); err != nil {
		return ekiterrors.Wrapf(err, "sandbox: 销毁会话 %q", runKey)
	}
	return nil
}

// ReapIdle 回收 TTL 到点的会话，返回回收数。逐会话销毁失败不中断其余回收。
func (s *Svc) ReapIdle(ctx context.Context) (int, error) {
	if !s.Enabled() {
		return 0, nil
	}
	now := s.now()
	s.mu.Lock()
	var expired []*entry
	for key, e := range s.entries {
		if now.Sub(e.used) > s.cfg.TTL {
			expired = append(expired, e)
			delete(s.entries, key)
		}
	}
	s.mu.Unlock()
	var errs []error
	for _, e := range expired {
		if err := e.sess.Destroy(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	return len(expired), errors.Join(errs...)
}

// Close 销毁全部会话（进程退出/测试收尾）。
func (s *Svc) Close(ctx context.Context) error {
	if !s.Enabled() {
		return nil
	}
	s.mu.Lock()
	all := make([]*entry, 0, len(s.entries))
	for key, e := range s.entries {
		all = append(all, e)
		delete(s.entries, key)
	}
	s.mu.Unlock()
	var errs []error
	for _, e := range all {
		if err := e.sess.Destroy(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Status 沙箱运行态快照（管理面）：配置（禁用态也归一展示）+ 活跃会话清单。
// 会话按最近使用时间倒序（同一时刻按 runKey 稳定排序），Idle/Expired 用同一时钟缝派生。
func (s *Svc) Status() StatusView {
	if s == nil {
		return StatusView{Backend: DefaultBackend, TTL: DefaultTTL}
	}
	st := StatusView{
		Enabled:           s.cfg.Enabled,
		Backend:           s.cfg.Backend,
		Image:             s.cfg.Image,
		WorkDir:           s.cfg.WorkDir,
		TTL:               s.cfg.TTL,
		DockerEndpoint:    s.cfg.DockerEndpoint,
		K8sNamespace:      s.cfg.K8sNamespace,
		K8sServiceAccount: s.cfg.K8sServiceAccount,
	}
	if st.Backend == "" {
		st.Backend = DefaultBackend
	}
	if st.TTL <= 0 {
		st.TTL = DefaultTTL
	}
	nowFn := s.now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()
	s.mu.Lock()
	st.Sessions = make([]SessionView, 0, len(s.entries))
	for key, e := range s.entries {
		idle := now.Sub(e.used)
		st.Sessions = append(st.Sessions, SessionView{
			RunKey:     key,
			SessionID:  e.sess.ID(),
			CreatedAt:  e.created,
			LastUsedAt: e.used,
			Idle:       idle,
			Expired:    idle > st.TTL,
		})
	}
	s.mu.Unlock()
	sort.Slice(st.Sessions, func(i, j int) bool {
		if !st.Sessions[i].LastUsedAt.Equal(st.Sessions[j].LastUsedAt) {
			return st.Sessions[i].LastUsedAt.After(st.Sessions[j].LastUsedAt)
		}
		return st.Sessions[i].RunKey < st.Sessions[j].RunKey
	})
	return st
}

// Probe 自检：起一个一次性会话执行探针命令并销毁（成功/失败都回收，不污染 entries）。
// 禁用态不建会话，直接返回 OK=false + ErrDisabled 文案；基础设施错误与命令失败都落 Error。
func (s *Svc) Probe(ctx context.Context) ProbeResult {
	start := time.Now()
	if !s.Enabled() {
		return ProbeResult{Latency: time.Since(start), Error: ErrDisabled.Error()}
	}
	nowFn := s.now
	if nowFn == nil {
		nowFn = time.Now
	}
	key := fmt.Sprintf("probe-%d", nowFn().UnixNano())
	sess, err := s.Ensure(ctx, key)
	if err != nil {
		return ProbeResult{Latency: time.Since(start), Error: err.Error()}
	}
	res, execErr := sess.Exec(ctx, containerbackend.SessionCall{
		CallID: key,
		Args:   []string{"echo", probeOutput},
		Budget: gxsandbox.Budget{WallClock: probeTimeout},
	})
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), probeCleanupTimeout)
	defer cancel()
	destroyErr := s.Destroy(cleanupCtx, key)

	out := ProbeResult{Latency: time.Since(start)}
	switch {
	case execErr != nil:
		out.Error = execErr.Error()
	case res.OK:
		out.OK = true
		out.Output = strings.TrimSpace(res.Stdout)
	default:
		out.Output = strings.TrimSpace(res.Stdout)
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = fmt.Sprintf("exit code %d", res.ExitCode)
		}
		out.Error = msg
	}
	if destroyErr != nil {
		out.OK = false
		if out.Error != "" {
			out.Error += "; "
		}
		out.Error += "清理探针会话失败: " + destroyErr.Error()
	}
	return out
}
