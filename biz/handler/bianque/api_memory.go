package bianque

import (
	"context"
	"strings"

	"github.com/cloudwego/hertz/pkg/protocol/consts"

	common "git.enjoye.top/enjoydream/bianque/biz/model/common"
	memory "git.enjoye.top/enjoydream/bianque/biz/model/memory"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
	ekiterrors "github.com/oekit/pkg/errors"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service"
)

// memory 域 handler（LoopForge 对齐：每域一个 handler，路由薄壳留在 bianque_api.go 保 hz update 不被吞）。
type memoryHandlers struct{}

func (memoryHandlers) ListMemoryAtoms(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	var err error
	var req memory.ListMemoryAtomsReq
	err = c.BindAndValidate(&req)
	if err != nil {
		c.String(consts.StatusBadRequest, err.Error())
		return
	}
	page, size := int(req.GetPage()), int(req.GetSize())
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	rows, total, err := deps.Memory.List(ctx, req.GetStatus(), req.GetSubjectKind(), req.GetSubject(), page, size, viewerOf(c)) // 批次一百一十五：成员=global+本队
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &memory.MemoryAtomListView{Items: make([]*memory.MemoryAtomView, 0, len(rows)), Total: total}
	for i := range rows {
		resp.Items = append(resp.Items, memoryAtomView(&rows[i]))
	}
	c.JSON(consts.StatusOK, resp)
}

// memoryAtomView model 行 → 契约视图（单源）。
func memoryAtomView(a *model.MemoryAtom) *memory.MemoryAtomView {
	sb := int64(0)
	if a.SupersededBy != nil {
		sb = int64(*a.SupersededBy)
	}
	return &memory.MemoryAtomView{
		ID: int64(a.ID), SubjectKind: a.SubjectKind, Subject: a.Subject,
		Assertion: a.Assertion, Quote: a.Quote, Kind: a.Kind, Importance: a.Importance,
		Status: a.Status, SupersededBy: sb,
		SourceCaseID: a.SourceCaseID, SourceSessionID: a.SourceSessionID,
		CreatedBy: a.CreatedBy, Hits: int32(a.Hits), TeamID: a.TeamID,
		CreatedAt: isoTime(a.CreatedAt), UpdatedAt: isoTime(a.UpdatedAt),
	}
}

func (memoryHandlers) CreateMemoryAtom(ctx context.Context, c *app.RequestContext) {
	if !requireLogin(ctx, c) {
		return
	}
	var err error
	var req memory.CreateMemoryAtomReq
	err = c.BindAndValidate(&req)
	if err != nil {
		c.String(consts.StatusBadRequest, err.Error())
		return
	}
	kind := req.GetKind()
	if kind == "" {
		kind = "fact"
	}
	importance := req.GetImportance()
	if importance == "" {
		importance = "medium"
	}
	// 团队维度守卫（批次一百一十五）：挂团建卡须本队成员（admin 恒可；authn 关闭
	// 特权升格）。
	teamID := req.GetTeamID()
	if teamID != "" {
		ve := entryViewerOf(c)
		if !ve.Admin() && !deps.Teams.IsMember(ctx, teamID, ve.Identity) {
			failCoded(ctx, c, ekiterrors.NewForbiddenError("非团队成员不可挂团队 "+teamID))
			return
		}
	}
	atom, created, err := deps.Memory.CreateManual(ctx, service.MemoryManualInput{
		SubjectKind: req.GetSubjectKind(), Subject: req.GetSubject(),
		Assertion: req.GetAssertion(), Quote: req.GetQuote(),
		Kind: kind, Importance: importance, TeamID: teamID,
	}, operatorOf(c))
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &memory.CreateMemoryAtomView{ID: int64(atom.ID), Created: created})
}

func (memoryHandlers) ListMemorySubjects(ctx context.Context, c *app.RequestContext) {
	// 分享 token 不配读记忆名册（批次一百六十）：事实卡含主机/根因等运维情报。
	if blockedShareReader(ctx, c) {
		return
	}
	var err error
	rows, err := deps.Memory.Subjects(ctx)
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	resp := &memory.MemorySubjectListView{Items: make([]*memory.MemorySubjectView, 0, len(rows))}
	for _, r := range rows {
		resp.Items = append(resp.Items, &memory.MemorySubjectView{
			SubjectKind: r.SubjectKind, Subject: r.Subject,
			Active: r.Active, NeedsReview: r.NeedsReview, Total: r.Total,
			UpdatedAt: r.UpdatedAt,
		})
	}
	c.JSON(consts.StatusOK, resp)
}

func (memoryHandlers) DeprecateMemoryAtom(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermMemoryManage) {
		return
	}
	var err error
	var req memory.DeprecateMemoryAtomReq
	err = c.BindAndValidate(&req)
	if err != nil {
		c.String(consts.StatusBadRequest, err.Error())
		return
	}
	if err := deps.Memory.Deprecate(ctx, uint64(req.GetID())); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &common.EmptyResp{})
}

func (memoryHandlers) ResolveMemoryAtom(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermMemoryManage) {
		return
	}
	var err error
	var req memory.ResolveMemoryAtomReq
	err = c.BindAndValidate(&req)
	if err != nil {
		c.String(consts.StatusBadRequest, err.Error())
		return
	}
	if err := deps.Memory.Resolve(ctx, uint64(req.GetID()), req.GetAction()); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &common.EmptyResp{})
}

func (memoryHandlers) GetMemorySubjectPage(ctx context.Context, c *app.RequestContext) {
	// 分享 token 不配读记忆页（批次一百六十）。
	if blockedShareReader(ctx, c) {
		return
	}
	var err error
	var req memory.MemorySubjectPageReq
	err = c.BindAndValidate(&req)
	if err != nil {
		c.String(consts.StatusBadRequest, err.Error())
		return
	}
	page, err := deps.Memory.SubjectPage(ctx, req.GetKind(), req.GetSubject())
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	view := &memory.MemorySubjectPageView{SubjectKind: req.GetKind(), Subject: strings.ToLower(strings.TrimSpace(req.GetSubject()))}
	if page != nil {
		view = memorySubjectPageView(page)
	}
	c.JSON(consts.StatusOK, view)
}

// memorySubjectPageView 画像行 → 契约视图（单源）。
func memorySubjectPageView(p *model.MemorySubjectPage) *memory.MemorySubjectPageView {
	gen := ""
	if !p.GeneratedAt.IsZero() {
		gen = isoTime(p.GeneratedAt)
	}
	return &memory.MemorySubjectPageView{
		SubjectKind: p.SubjectKind, Subject: p.Subject,
		Content: p.Content, UserNotes: p.UserNotes,
		Mock: p.Mock, Dirty: p.Dirty, GeneratedAt: gen,
	}
}

func (memoryHandlers) GenerateMemorySubjectPage(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermMemoryManage) {
		return
	}
	var err error
	var req memory.MemorySubjectPageReq
	err = c.BindAndValidate(&req)
	if err != nil {
		c.String(consts.StatusBadRequest, err.Error())
		return
	}
	page, err := deps.Memory.GenerateSubjectPage(ctx, req.GetKind(), req.GetSubject())
	if err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, memorySubjectPageView(page))
}

func (memoryHandlers) SaveMemorySubjectNotes(ctx context.Context, c *app.RequestContext) {
	if !requirePerm(ctx, c, bianqueauth.PermMemoryManage) {
		return
	}
	var err error
	var req memory.SaveSubjectNotesReq
	err = c.BindAndValidate(&req)
	if err != nil {
		c.String(consts.StatusBadRequest, err.Error())
		return
	}
	if err := deps.Memory.SaveSubjectNotes(ctx, req.GetKind(), req.GetSubject(), req.GetNotes()); err != nil {
		failCoded(ctx, c, err)
		return
	}
	mw.SuccessResp(c, &common.EmptyResp{})
}
