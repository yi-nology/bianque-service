// 执行层与连接池：security-assistant server.py 的运行时基座——统一命令入口
// （RunLocal = _run_command：按 IsLocal 分派本地 subprocess / 池化 SSH）、
// 错误不抛语义（一切执行异常写进 stderr，returncode 缺位以 nil 承载 Python
// None）、探针结果短时缓存（CheckHostCached，TTL 10s）与线程安全连接池
// （Pool：命中先 keepalive 探活，失效重建；远端异常 invalidate）。
//
// 错误形态钉点（server.py:460-467/487-509）：
//   - 本地 FileNotFoundError → "command not found: ..."（异常串为运行时各自
//     表述，钉前缀；Python 是 "[Errno 2] No such file or directory: 'x'"）；
//   - 本地超时 → "command timed out after %ds"；
//   - 其余本地异常 → "unexpected error: %v"；
//   - 远端 check_host 失败 → stderr = 校验/探测错误串，rc=nil；
//   - 远端 get/exec 任何异常 → "remote execution error: %v" + Invalidate(host)。
//
// server.py:112-118 的 paramiko 可选依赖语义（未安装时远程报配置错误、本地
// 照常）在 Go 无对应概念：SSH 能力始终可用，该分支不移植，远程不可用错误
// 形态归 _run_remote 的 "remote execution error: ..." 外壳。
//
// 真相源：security-assistant/server.py:144-156（env 快照——由 sshx 各 env 钩子
// 承载）、:274-302（探针缓存）、:305-403（SSHConnectionPool）、:406-469
// （_run_command/_run_local）、:472-510（_run_remote）、:513-558（_bound）。
package securityx

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"git.enjoye.top/enjoydream/bianque/tools/result"
	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// resultMarshal 信封/负载 JSON 序列化（ensure_ascii=False 等价：不转义 HTML、
// 原样 UTF-8，键序即 struct 字段序）。
func resultMarshal(v any) string { return result.Marshal(v) }

// ---- RunResult（_run_command 的 payload dict，键序 = Python 插入序） ----

// RunResult 单条命令执行结果。ReturnCode 用 *int 承载 Python None（check_host
// 失败/执行异常等 returncode 缺位场景序列化为 JSON null）。
type RunResult struct {
	Command    string `json:"command"`
	ReturnCode *int   `json:"returncode"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
}

// RunLocal 统一命令入口（_run_command 逐字对齐，server.py:406-439）：按
// IsLocal(host) 分派——本机 subprocess 直跑（stdout/stderr strip + universal
// newlines），否则池化 SSH 远程执行。command = " ".join(argv)。
//
// 命名承袭任务契约（RunLocal/RunRemote 双入口）；Python 全部 Tool 只经
// _run_command 单入口分派，故本函数即 Task 侧的统一消费入口，host 参数即
// 分派依据。
func RunLocal(host string, argv []string, timeout int) RunResult {
	payload := RunResult{Command: strings.Join(argv, " ")}
	if sshx.IsLocal(host) {
		return runLocalProcess(argv, timeout, payload)
	}
	return runRemote(host, argv, timeout, payload)
}

// RunRemote 远程执行入口（_run_remote 直达形态，server.py:472-510）：不做
// IsLocal 分派（Python 直调 _run_remote 同样不回退本地分支，仅经 check_host
// 的 is_local 跳过探测）。
func RunRemote(host string, argv []string, timeout int) RunResult {
	return runRemote(host, argv, timeout, RunResult{Command: strings.Join(argv, " ")})
}

// runLocalProcess 本地分支（_run_local，server.py:442-469）：Python
// subprocess.run(list, capture_output=True, text=True, timeout, check=False)
// 等价——argv 直 exec 不经 shell；成功路径 stdout/stderr 经 universal newlines
// 归一（text=True）后 strip；异常路径 stdout/stderr 保持 ""（Python 异常分支
// 不触碰 payload 的输出键）。
func runLocalProcess(argv []string, timeout int, payload RunResult) RunResult {
	if len(argv) == 0 {
		// Python subprocess.run([]) 在 Popen 内 IndexError，被 _run_local 的
		// except Exception 捕获 → unexpected error 分支。
		payload.Stderr = "unexpected error: empty command"
		return payload
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err != nil && ctx.Err() != nil {
		// subprocess.TimeoutExpired 等价：kill 直达子进程，输出丢弃。
		payload.Stderr = fmt.Sprintf("command timed out after %ds", timeout)
		return payload
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			// 命令已退出（含 rc!=0 与信号终止）：rc 按 Python Popen.returncode
			// 语义（信号 → -signum），输出照常返回。
			rc := localReturnCode(ee)
			payload.ReturnCode = &rc
			payload.Stdout = strings.TrimSpace(sshx.UniNL(stdout.String()))
			payload.Stderr = strings.TrimSpace(sshx.UniNL(stderr.String()))
			return payload
		}
		if isNotFound(err) {
			payload.Stderr = fmt.Sprintf("command not found: %v", err)
		} else {
			payload.Stderr = fmt.Sprintf("unexpected error: %v", err)
		}
		return payload
	}
	rc := 0
	payload.ReturnCode = &rc
	payload.Stdout = strings.TrimSpace(sshx.UniNL(stdout.String()))
	payload.Stderr = strings.TrimSpace(sshx.UniNL(stderr.String()))
	return payload
}

// localReturnCode Popen.returncode 语义：正常退出即 rc；被信号杀死 → -signum
// （Go ExitCode 对信号统一 -1，需经 WaitStatus 还原；与 sshx.pyReturnCode 同构，
// 该 helper 未导出故在此落底）。
func localReturnCode(ee *exec.ExitError) int {
	if rc := ee.ExitCode(); rc != -1 {
		return rc
	}
	if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return -int(ws.Signal())
	}
	return -1
}

// isNotFound FileNotFoundError 等价判定：LookPath 失败（exec.ErrNotFound，
// 经 exec.Error.Unwrap 传导）与已解析路径的文件缺失（*fs.PathError ENOENT，
// Python FileNotFoundError 的另一形态）均算；权限拒绝等其他启动异常归
// unexpected error（Python PermissionError 同）。
func isNotFound(err error) bool {
	return errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist)
}

// runRemote 远程分支（_run_remote，server.py:472-510）：check_host（缓存版）
// 失败 → stderr=错误串 rc=nil；池连接 get/exec 任何异常 → stderr =
// "remote execution error: %v" 并 Invalidate(host)（下次重拨新传输）。
// 远程 stdout/stderr strip 但**不归一换行**（Python bytes.decode().strip()，
// 无 text=True；与本地分支的既知差异，见 RunArgv）。
func runRemote(host string, argv []string, timeout int, payload RunResult) RunResult {
	if err := CheckHostCached(host); err != nil {
		payload.Stderr = err.Error()
		return payload
	}
	conn, err := GetConn(host)
	if err == nil {
		var out, errOut string
		var rc int
		out, errOut, rc, err = conn.RunArgv(host, argv, timeout)
		if err == nil {
			payload.ReturnCode = &rc
			payload.Stdout = strings.TrimSpace(out)
			payload.Stderr = strings.TrimSpace(errOut)
			return payload
		}
	}
	payload.Stderr = fmt.Sprintf("remote execution error: %v", err)
	Invalidate(host)
	return payload
}

// ---- BoundLines（_bound，server.py:513-540） ----

// BoundLines 行级截断：stdout 超过 max 行时保留头（tail=false）或尾（tail=true）
// max 行（"\n" join），返回 (截断后 stdout, 总行数, 是否截断)。未超限原样返回
// 且 truncated=false（Python 不写 stdout_truncated/total_lines 键——Task 侧由
// truncated 决定是否附键）。行切分基于 splitlines 语义：空串 0 行；入参来自
// RunLocal/RunRemote 已做 universal-newlines 归一（本地）或 strip（远端），
// \r 形态不单独处理（splitlines 的 \v/\f/\u2028 等罕见边界不钉）。
//
// 既知差异：Python lines[-max:] 在 max=0 时因 -0==0 返回全部行（CPython 切片
// 语义伪影，实际调用面 max_lines 经 ValidateInt 下限 ≥1 不可达），Go 侧按自然
// 切片返回空。
func BoundLines(out string, max int, tail bool) (string, int, bool) {
	lines := splitLines(out)
	if len(lines) <= max {
		return out, len(lines), false
	}
	kept := lines[:max]
	if tail {
		kept = lines[len(lines)-max:]
	}
	return strings.Join(kept, "\n"), len(lines), true
}

// splitLines str.splitlines 子集（\n 切分；空串 → 0 行；尾随 \n 不产生空末行
// ——"a\nb\n" 为 2 行，Go Split 会得 3）。
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	if strings.HasSuffix(s, "\n") {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// ---- 探针缓存（server.py:272-302） ----

// probeTTL 探测结果缓存时长（秒）：一次巡检对同一 host 发出大量命令，逐条
// 重探徒增延迟且增加触发目标限流（fail2ban）的风险。Python _PROBE_TTL = 10.0。
const probeTTL = 10 * time.Second

type probeEntry struct {
	at  time.Time
	err error // nil = 探测通过
}

var (
	probeMu    sync.Mutex
	probeCache = map[string]probeEntry{}
	probeNow   = time.Now // Python time.monotonic 等价（time.Now 含单调读数）
	probeFn    = probeHost
)

// probeHost security probe_host 等价（server.py:255-269）：ssh_config 的
// HostName/Port 覆盖（容器端口映射/别名机场景，server.py:259-264）+ 纯 TCP
// 探测（无跳板分支——security 原语义即如此），错误串与 Python 逐字同源
// （"host %s 不可达: SSH 端口 %d 连接失败 (%v)"）。复用 sshx.ProbeReason 单源
// 消重：其语义与之完全同构（同为 ConfigFor 覆盖 + 纯 TCP + 同串；ask-ops 的
// ProxyJump ssh 子进程探测分支在本侧本就未移植，见 sshx.ProbeReason 注释）——
// 若未来 ProbeReason 引入跳板分支，此处需重审（security 原版无跳板探测）。
func probeHost(host string) error {
	if reason := sshx.ProbeReason(host); reason != "" {
		return errors.New(reason)
	}
	return nil
}

// CheckHostCached host 预检（check_host，server.py:285-302）：格式校验 +
// 远程可达性探测（本地 host 跳过探测），结果按 host（strip 后键）缓存
// probeTTL；命中条件 now-at < TTL 严格小于（恰满 TTL 重新探测）。nil=通过。
// 失败结果同样缓存（一次巡检内对不可达 host 不反复撞超时）。
// 时间戳在探测前取（Python now = time.monotonic() 位于加锁与 probe 之前的
// 语义——缓存条目龄期自本次检查起点起算，不含探测本身耗时）。
func CheckHostCached(host string) error {
	if err := sshx.ValidateHost(host); err != nil {
		return err
	}
	if sshx.IsLocal(host) {
		return nil
	}
	key := strings.TrimSpace(host)
	now := probeNow()
	probeMu.Lock()
	defer probeMu.Unlock()
	if e, ok := probeCache[key]; ok && now.Sub(e.at) < probeTTL {
		return e.err
	}
	// Python 在持锁状态下探测（_probe_lock 内调 probe_host）：并发首检串行、
	// 只发一次真实探测，缓存命中率最大化。
	err := probeFn(key)
	probeCache[key] = probeEntry{at: now, err: err}
	return err
}

// ---- 连接池（SSHConnectionPool，server.py:305-403） ----

// Pool 线程安全的 host→*sshx.Conn 缓存：一次巡检对同一 host 发大量命令，
// 复用已认证连接免去逐命令重连重认证。Get 命中时经 keepalive 探活
// （Python transport.is_active() 等价，见 sshx.Conn.Alive），失效丢弃重建。
type Pool struct {
	mu      sync.Mutex
	clients map[string]*sshx.Conn
	// dialFn 建连入口（默认 sshx.Dial(host, 10)——Python client.connect
	// timeout=10 硬编码），测试可注入。
	dialFn func(host string) (*sshx.Conn, error)
}

// NewPool 构造连接池（默认真实拨号）。
func NewPool() *Pool {
	return &Pool{
		clients: map[string]*sshx.Conn{},
		dialFn:  func(host string) (*sshx.Conn, error) { return sshx.Dial(host, 10) },
	}
}

// Get 返回 host 的存活连接，必要时（无缓存/探活失败）重建。与 Python 同序：
// 锁内完成命中判定与重建（Python `with self._lock` 包裹 build client）——
// 并发 Get 对不同 host 也串行，语义忠实优先（Python 同样串行化）。
func (p *Pool) Get(host string) (*sshx.Conn, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if c, ok := p.clients[host]; ok {
		if c.Alive() {
			return c, nil
		}
		// Stale connection; drop and rebuild.
		delete(p.clients, host)
		_ = c.Close()
	}
	c, err := p.dialFn(host)
	if err != nil {
		return nil, err
	}
	p.clients[host] = c
	return c, nil
}

// Invalidate 丢弃连接以便下次重建：host != "" 丢单条；host == "" 丢全部
// （Python invalidate(None)/close_all 语义）。连接在锁外关闭（Go 不持锁做 IO）。
func (p *Pool) Invalidate(host string) {
	p.mu.Lock()
	var victims []*sshx.Conn
	if host == "" {
		victims = make([]*sshx.Conn, 0, len(p.clients))
		for _, c := range p.clients {
			victims = append(victims, c)
		}
		p.clients = map[string]*sshx.Conn{}
	} else if c, ok := p.clients[host]; ok {
		delete(p.clients, host)
		victims = []*sshx.Conn{c}
	}
	p.mu.Unlock()
	for _, c := range victims {
		_ = c.Close()
	}
}

// defaultPool 进程级连接池单例（Python _SSH_POOL = SSHConnectionPool() 等价）。
var defaultPool = NewPool()

// GetConn 进程级池入口（_SSH_POOL.get）。
func GetConn(host string) (*sshx.Conn, error) { return defaultPool.Get(host) }

// Invalidate 进程级池入口（_SSH_POOL.invalidate；host="" → closeAll）。
func Invalidate(host string) { defaultPool.Invalidate(host) }

// CloseAll 关闭全部缓存连接（server shutdown 用，close_all 等价）。
func CloseAll() { Invalidate("") }
