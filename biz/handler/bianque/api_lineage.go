package bianque

import (
	"context"

	lineage "git.enjoye.top/enjoydream/bianque/biz/model/lineage"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
)

// lineage 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type lineageHandlers struct{}

func (lineageHandlers) GetLineage(ctx context.Context, c *app.RequestContext) {
	var req lineage.GetLineageReq
	if !bindReq(c, &req, "请求参数非法") {
		return
	}
	res, err := deps.Inventory.LineageFocus(req.Focus, int(req.Depth))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	view := &lineage.LineageView{
		Focus: &lineage.LineageNodeView{Kind: res.Focus.Kind, Name: res.Focus.Name},
	}
	for _, n := range res.Nodes {
		view.Nodes = append(view.Nodes, &lineage.LineageNodeView{Kind: n.Kind, Name: n.Name})
	}
	for _, e := range res.Edges {
		view.Edges = append(view.Edges, &lineage.LineageEdgeView{
			From:     &lineage.LineageNodeView{Kind: e.From.Kind, Name: e.From.Name},
			To:       &lineage.LineageNodeView{Kind: e.To.Kind, Name: e.To.Name},
			Relation: e.Relation,
		})
	}
	mw.SuccessResp(c, view)
}
