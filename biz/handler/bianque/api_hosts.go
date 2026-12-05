package bianque

import (
	"context"

	session "git.enjoye.top/enjoydream/bianque/biz/model/session"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
)

// hosts 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type hostsHandlers struct{}

func (hostsHandlers) ProbeHost(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermProbeExecute) {
		return
	}
	var req session.HostProbeReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}

	probe := deps.Hosts.Probe(ctx, req.Host)
	mw.SuccessResp(c, &session.HostProbeView{
		Available: probe.Available,
		Local:     probe.Local,
		Reachable: probe.Reachable,
		Reason:    probe.Reason,
		LatencyMs: probe.LatencyMS,
	})
}

func (hostsHandlers) HostSuggest(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	sug := deps.Hosts.Suggest(ctx, viewerOf(c))
	resp := &session.HostSuggestView{
		Hosts:    make([]*session.HostSuggestItem, 0, len(sug.Hosts)),
		Clusters: sug.Clusters,
	}
	for i := range sug.Hosts {
		resp.Hosts = append(resp.Hosts, &session.HostSuggestItem{
			Host:     sug.Hosts[i].Host,
			Source:   sug.Hosts[i].Source,
			LastUsed: sug.Hosts[i].LastUsed,
		})
	}
	mw.SuccessResp(c, resp)
}
