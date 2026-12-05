package bianque

import (
	"context"
	"strings"

	runner "git.enjoye.top/enjoydream/bianque/biz/model/runner"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
)

// runner 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type runnerHandlers struct{}

func (runnerHandlers) RunnerHeartbeat(ctx context.Context, c *app.RequestContext) {
	var req runner.RunnerHeartbeatReq
	if !bindReq(c, &req, "请求体非法") {
		return
	}
	token := strings.TrimPrefix(string(c.GetHeader("Authorization")), "Bearer ")
	running := 0
	if req.LoadRunning != nil {
		running = int(*req.LoadRunning)
	}
	v, err := deps.Runners.Heartbeat(ctx, token, running)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &runner.RunnerHeartbeatResp{Runner: toRunnerView(v)})
}
