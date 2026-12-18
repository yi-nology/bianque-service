// sandbox 域 handler（LoopForge「沙箱管理」对齐，spec §5.2/§5A.5）：admin-only 四端点——
// 状态快照（配置+活跃会话）/ 一次性会话自检 / 闲置回收 / 按 runKey 销毁。
//
// 配置来自服务端 conf sandbox 节（只读呈现，禁用态返回归一缺省）；活跃会话来自进程内
// Svc 生命周期登记；自检起一次性会话执行 echo 探针并销毁（不残留，不污染会话清单）。
package bianque

import (
	"context"
	"strings"
	"time"

	common "git.enjoye.top/enjoydream/bianque/biz/model/common"
	sandbox "git.enjoye.top/enjoydream/bianque/biz/model/sandbox"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	hostsandbox "git.enjoye.top/enjoydream/bianque/internal/sandbox"
)

type sandboxHandlers struct{}

// sandboxReady 权限 + 装配守卫（返回 false=已写拒绝/503 响应）。
func sandboxReady(ctx context.Context, c *app.RequestContext) bool {
	if !requirePerm(ctx, c, bianqueauth.PermSandboxManage) {
		return false
	}
	if deps.Sandbox == nil {
		codedRespOfStatus(c, 503, "沙箱面未装配")
		return false
	}
	return true
}

func (sandboxHandlers) GetSandboxStatus(ctx context.Context, c *app.RequestContext) {
	if !sandboxReady(ctx, c) {
		return
	}
	mw.SuccessResp(c, toSandboxStatusView(deps.Sandbox.Status()))
}

func (sandboxHandlers) ProbeSandbox(ctx context.Context, c *app.RequestContext) {
	if !sandboxReady(ctx, c) {
		return
	}
	res := deps.Sandbox.Probe(ctx)
	mw.SuccessResp(c, &sandbox.SandboxProbeView{
		Ok:        res.OK,
		Output:    res.Output,
		LatencyMs: res.Latency.Milliseconds(),
		Error:     res.Error,
	})
}

func (sandboxHandlers) ReapSandboxSessions(ctx context.Context, c *app.RequestContext) {
	if !sandboxReady(ctx, c) {
		return
	}
	n, err := deps.Sandbox.ReapIdle(ctx)
	if err != nil {
		// 部分回收失败：已回收的计数照常返回（entry 已摘除，UI 以实际状态为准），
		// 失败面记日志可追；全部失败时按错误响应显形。
		logCodedError(ctx, "sandbox idle reap partial failure", "reaped", n, "error", err)
		if n == 0 {
			failCoded(ctx, c, err)
			return
		}
	}
	mw.SuccessResp(c, &sandbox.SandboxReapView{Reaped: int32(n)})
}

func (sandboxHandlers) DestroySandboxSession(ctx context.Context, c *app.RequestContext) {
	if !sandboxReady(ctx, c) {
		return
	}
	var req sandbox.DestroySandboxSessionReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	key := strings.TrimSpace(req.RunKey)
	if key == "" {
		codedRespOfStatus(c, 400, "run_key 不能为空")
		return
	}
	if err := deps.Sandbox.Destroy(ctx, key); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, new(common.EmptyResp))
}

// toSandboxStatusView 服务视图 → wire 视图（时间统一 UTC RFC3339；空会话列表落空切片）。
func toSandboxStatusView(st hostsandbox.StatusView) *sandbox.SandboxStatusView {
	sessions := make([]*sandbox.SandboxSessionView, 0, len(st.Sessions))
	for _, s := range st.Sessions {
		sessions = append(sessions, &sandbox.SandboxSessionView{
			RunKey:      s.RunKey,
			SessionID:   s.SessionID,
			CreatedAt:   s.CreatedAt.UTC().Format(time.RFC3339),
			LastUsedAt:  s.LastUsedAt.UTC().Format(time.RFC3339),
			IdleSeconds: int64(s.Idle.Seconds()),
			Expired:     s.Expired,
		})
	}
	return &sandbox.SandboxStatusView{
		Enabled:           st.Enabled,
		Backend:           st.Backend,
		Image:             st.Image,
		WorkDir:           st.WorkDir,
		TTLSeconds:        int64(st.TTL.Seconds()),
		DockerEndpoint:    st.DockerEndpoint,
		K8sNamespace:      st.K8sNamespace,
		K8sServiceAccount: st.K8sServiceAccount,
		Sessions:          sessions,
	}
}
