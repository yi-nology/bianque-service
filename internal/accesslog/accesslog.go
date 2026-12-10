// Package accesslog HTTP 访问行为日志（spec 2026-09-21-identity-isolation-accesslog §3/§6）：
// hertz 中间件采集（IP/行为/记录三要素）→ 带缓冲 channel 异步批量落库——日志面不得
// 拖慢主链路：写满丢弃并计数，绝不让业务请求等磁盘。保留期按天清扫。
package accesslog

import (
	"context"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/oekit/concurrency/async"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/oekit/pkg/convert"
	"github.com/oekit/pkg/stringx"
	"gorm.io/gorm"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/logging"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// sessionIDRe 会话域请求的 path 会话 ID 提取（/api/v1/sessions/<id>/...）。
var sessionIDRe = regexp.MustCompile(`^/api/v1/sessions/([^/]+)`)

// Logger 访问日志采集器（每进程一个）。
type Logger struct {
	db    *gorm.DB
	ch    chan model.AccessLog
	drop  atomic.Int64 // 写满丢弃计数（观测面：日志丢 = 面板缺口，不是数据错误）
	fail  atomic.Int64 // flush 失败计数（DB 抖动/关停时序异常；配合日志定位缺口）
	done  chan struct{}
	probe func(model.AccessLog) // 测试钩子（nil=仅落库）
	// trusted 可信反代网段（XFF 采信边界；CIDR 形态；nil=不信任 X-Forwarded-For，IP 记直连地址）。
	trusted []string
}

// 频道与批量参数：chan 1024 条余量（突发不丢）、批 64 条或 500ms flush 一次。
const (
	chanSize   = 1024
	batchSize  = 64
	flushEvery = 500 * time.Millisecond
)

// skipPrefixes 不采集的前缀：探活/指标/静态资源（噪音，非用户行为）。
var skipPrefixes = []string{"/health", "/ping", "/metrics", "/assets", "/console", "/favicon.ico"}

// New 构造并启动异步落库 worker（Stop 收尾）。trusted 为可信反代网段（可 nil=不信任
// X-Forwarded-For，IP 列记直连地址）。
func New(db *gorm.DB, trusted []string) *Logger {
	l := &Logger{db: db, ch: make(chan model.AccessLog, chanSize), done: make(chan struct{}), trusted: trusted}
	async.GoSafeLabeled("accesslog.worker", l.worker)
	return l
}

// sharePathRe 分享 resolve 路径：token 即凭据，原样落库等于把凭据写进日志
// （bq_access_log 保留 30 天、admin 可查）——归一为 ***。
var sharePathRe = regexp.MustCompile(`^(/api/v1/shares/)[^/]+`)

// redactPath 落库前对凭据型路径段打码。
func redactPath(path string) string {
	if i := strings.Index(path, "/api/v1/shares/"); i >= 0 {
		return path[:i] + sharePathRe.ReplaceAllString(path[i:], "$1***")
	}
	return path
}

// Middleware 返回采集中间件（须挂在 auth 中间件之后：身份取自其注入的上下文）。
func (l *Logger) Middleware() app.HandlerFunc {
	return func(ctx context.Context, c *app.RequestContext) {
		path := redactPath(string(c.Request.URI().Path()))
		for _, pre := range skipPrefixes {
			if strings.HasPrefix(path, pre) {
				c.Next(ctx)
				return
			}
		}
		start := time.Now()
		c.Next(ctx)

		// 身份取自 auth 中间件的注入（同一 RequestContext；disabled 模式解析成功才有）。
		identity := c.GetString(bianqueauth.OperatorContextKey)
		role := c.GetString(bianqueauth.RoleContextKey)
		if identity == "" {
			// 匿名请求：以 client_id 锚定记录（与 service.AnonIdentity 同构；缺头留空）。
			if cid := strings.TrimSpace(string(c.GetHeader("X-Client-ID"))); cid != "" {
				identity = "anon:" + cid
			}
		}
		if role == "" {
			role = bianqueauth.RoleAnonymous
		}
		row := model.AccessLog{
			Ts:        start,
			IP:        l.clientIP(c),
			RemoteIP:  remoteIP(c),
			Identity:  trunc(identity, 80),
			Role:      role,
			Method:    string(c.Method()),
			Path:      trunc(path, 255),
			Status:    c.Response.StatusCode(),
			LatencyMs: time.Since(start).Milliseconds(),
			UserAgent: trunc(string(c.UserAgent()), 255),
		}
		if m := sessionIDRe.FindStringSubmatch(path); m != nil {
			row.SessionID = m[1]
		}
		if l.probe != nil {
			l.probe(row)
		}
		select {
		case l.ch <- row:
		default:
			l.drop.Add(1) // 丢日志不丢请求：主链路永远不等日志面
		}
	}
}

// Dropped 已丢弃条数（观测/自检用）。
func (l *Logger) Dropped() int64 { return l.drop.Load() }

// FlushFailed 落库失败条数（观测面：正常应恒为 0，非零=DB 抖动或关停时序异常）。
func (l *Logger) FlushFailed() int64 { return l.fail.Load() }

// Stop 停止 worker 并 flush 余量（进程优雅退出路径；不等待落库完成外的额外时长）。
func (l *Logger) Stop() {
	close(l.ch)
	<-l.done
}

// worker 批量落库：批满 64 或 500ms flush；Stop 关 channel 后收尾退出。
// flush 定时必须走 ticker 消费——不能靠「channel 恰好为空」兜底，否则稳态低流量下
// 逐条 INSERT，批量语义失效。
func (l *Logger) worker() {
	defer close(l.done)
	batch := make([]model.AccessLog, 0, batchSize)
	tick := time.NewTicker(flushEvery)
	defer tick.Stop()
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if err := repo.InsertAccessLogs(context.Background(), l.db, batch); err != nil {
			l.fail.Add(int64(len(batch)))
			logging.For("accesslog").Warnf("批量落库失败 %d 条（累计失败 %d）: %v", len(batch), l.fail.Load(), err)
		}
		batch = batch[:0]
	}
	for {
		select {
		case row, ok := <-l.ch:
			if !ok {
				flush()
				return
			}
			batch = append(batch, row)
			if len(batch) >= batchSize {
				flush()
			}
		case <-tick.C:
			flush()
		}
	}
}

// RunCleaner 保留期清扫循环（每 6 小时一轮；ctx 取消即停）。
func (l *Logger) RunCleaner(ctx context.Context, retentionDays int) {
	if retentionDays <= 0 {
		retentionDays = 30
	}
	async.GoSafeLabeled("accesslog.cleaner", func() {
		t := time.NewTicker(6 * time.Hour)
		defer t.Stop()
		for {
			cleanCtx, cancel := context.WithTimeout(ctx, time.Minute)
			_, _ = repo.DeleteAccessLogsBefore(cleanCtx, l.db, time.Now().AddDate(0, 0, -retentionDays))
			cancel()
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	})
}

// clientIP 客户端 IP：与 handler 层共用上游 oekit/pkg/convert.ResolveClientIP
// （同一份实现——此前两侧各抄一份判定逻辑，漂移的后果是「一处采信
// X-Forwarded-For、另一处记直连地址」，即访问日志与风控看到两个客户端 IP）。
//
// 采信规则（上游口径）：仅当 TCP 对端落在可信反代网段内才采信 XFF；XFF 从右向左
// 扫描取第一个非可信跳；XFF 缺失时回退对端地址。RemoteIP 列恒记对端，供甄别。
//
// 不采信 X-Real-IP——网关会原样透传客户端自带的该头，采信它等于让客户端任意改写
// 自己的客户端 IP（上游 oekit/pkg v0.26.0 起默认同样不采信，#106），此处不再需要
// 显式传空占位。
func (l *Logger) clientIP(c *app.RequestContext) string {
	return trunc(convert.ResolveClientIP(
		c.RemoteAddr().String(),
		string(c.GetHeader("X-Forwarded-For")),
		l.trusted,
	), 64)
}

// remoteIP 直连地址（去端口）。
func remoteIP(c *app.RequestContext) string {
	addr := c.RemoteAddr().String()
	if i := strings.LastIndexByte(addr, ':'); i > 0 {
		addr = addr[:i]
	}
	return trunc(strings.Trim(addr, "[]"), 64) // IPv6 去方括号
}

// trunc 字节预算截断（口径单源 = oekit/pkg/stringx.TruncBytes，批次四百七十九收编：
// rune 对齐不碎多字节字符；n<0 不 panic。地址面为 ASCII，行为与旧裸切一致）。
func trunc(s string, n int) string {
	out, _ := stringx.TruncBytes(s, n)
	return out
}
