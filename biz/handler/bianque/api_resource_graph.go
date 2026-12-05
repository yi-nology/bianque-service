package bianque

import (
	"context"

	resourcegraph "git.enjoye.top/enjoydream/bianque/biz/model/resourcegraph"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
)

// resource_graph 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type resource_graphHandlers struct{}

func (resource_graphHandlers) GetResourceGraph(ctx context.Context, c *app.RequestContext) {
	// 分享 token 不配看资源图谱（批次一百六十同款：分享是 URL 凭据不是身份）。
	if blockedShareReader(ctx, c) {
		return
	}
	var req resourcegraph.GetResourceGraphReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	viewer := viewerOf(c)
	creator := ""
	if viewer.LoggedIn() && !viewer.Admin() {
		creator = viewer.Identity
	}
	g, err := deps.ResourceGraph.Build(ctx, creator, int(req.Days))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &resourcegraph.ResourceGraphView{
		Nodes:      make([]*resourcegraph.ResourceGraphNodeView, 0, len(g.Nodes)),
		Edges:      make([]*resourcegraph.ResourceGraphEdgeView, 0, len(g.Edges)),
		WindowDays: int32(g.WindowDays),
		Resources:  g.Resources,
		Sessions:   g.Sessions,
		Truncated:  g.Truncated,
	}
	for _, n := range g.Nodes {
		resp.Nodes = append(resp.Nodes, &resourcegraph.ResourceGraphNodeView{
			ID: n.ID, Kind: n.Kind, Label: n.Label,
			Sessions: n.Sessions, Failed: n.Failed, LastAt: n.LastAt,
		})
	}
	for _, e := range g.Edges {
		resp.Edges = append(resp.Edges, &resourcegraph.ResourceGraphEdgeView{
			From: e.From, To: e.To, Sessions: e.Sessions, Failed: e.Failed,
		})
	}
	mw.SuccessResp(c, resp)
}
