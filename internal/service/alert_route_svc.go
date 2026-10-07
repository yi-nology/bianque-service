// alert_route_svc.go — 告警→链/团队路由规则服务（批次一百一十二 DB 化）：CRUD/启停
// + conf chain_routes 一次性幂等 seed（Origin=conf 留痕，IM 通道同套路）+ DB 化匹配
// （Webhook 主路径与 tryChainSession 消费）。写路径统一「校验→落库→审计」——规则
// 无运行态、无 Resync 面（告警接入是每请求热路径直查 DB，写后即时生效）。
//
// 团队纪律：命中路由的 TeamID 决定告警产出会话归属（入口挂团收官）；labels["chain"]
// 直指（显式最高）不走路由表——显式直指无团队语义，产出为全局机器会话。
package service

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
)

// AlertRouteSvc 告警路由规则服务（CRUD + seed + 匹配单源）。
type AlertRouteSvc struct {
	db    *gorm.DB
	bus   *eventbus.Bus
	teams *TeamSvc // 团队域（批次一百一十二；可 nil=退化 global 语义）
}

func NewAlertRouteSvc(db *gorm.DB, bus *eventbus.Bus) *AlertRouteSvc {
	return &AlertRouteSvc{db: db, bus: bus}
}

// SetTeams 注入团队域（批次一百一十二；组合根装配）。
func (s *AlertRouteSvc) SetTeams(t *TeamSvc) { s.teams = t }

// AlertRouteInput 创建/更新入参。
type AlertRouteInput struct {
	Name     string
	Severity string
	Source   string
	Labels   string // JSON map 字符串（可空）
	Chain    string // 空=纯挂团路由
	TeamID   string // 空=全局（仅 admin 可建全局路由）
	Enabled  *bool
}

// validateRoute 结构校验：labels JSON map、词表域。
func (in *AlertRouteInput) validateRoute() error {
	in.Name = strings.TrimSpace(in.Name)
	in.Severity = strings.TrimSpace(in.Severity)
	in.Source = strings.TrimSpace(in.Source)
	in.Chain = strings.TrimSpace(in.Chain)
	in.TeamID = strings.TrimSpace(in.TeamID)
	if strings.TrimSpace(in.Labels) != "" {
		var m map[string]string
		if err := json.Unmarshal([]byte(in.Labels), &m); err != nil {
			return ekiterrors.NewBadRequestError("labels 必须是 JSON 对象（string→string）: " + err.Error())
		}
	} else {
		in.Labels = ""
	}
	return nil
}

// routeLabelsMatch 匹配热路径的 labels 解码（坏 JSON 行按不命中处理——规则行写面已
// 校验，防御历史脏行不炸告警主路径）。
func routeLabelsMatch(raw string, in map[string]string) bool {
	if strings.TrimSpace(raw) == "" {
		return true
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return false
	}
	for k, v := range m {
		if in[k] != v {
			return false
		}
	}
	return true
}

// Create 建路由（批次一百一十二接 Viewer：admin 任意含全局；成员须挂本队）。
func (s *AlertRouteSvc) Create(ctx context.Context, in AlertRouteInput, v Viewer) (*model.AlertRoute, error) {
	mine := mineTeamsOf(ctx, s.teams, v)
	if !entryTeamWriteAllowed(v, in.TeamID, mine) {
		return nil, ekiterrors.NewForbiddenError("全局路由仅管理员可建；团队路由须挂本队")
	}
	if err := entryTeamClaimable(ctx, s.db, s.teams, v, in.TeamID, mine); err != nil {
		return nil, err
	}
	if err := in.validateRoute(); err != nil {
		return nil, err
	}
	enabled := in.Enabled == nil || *in.Enabled
	row := &model.AlertRoute{Name: in.Name, Severity: in.Severity, Source: in.Source,
		Labels: strings.TrimSpace(in.Labels), Chain: in.Chain, TeamID: in.TeamID,
		Enabled: enabled, Origin: "user", CreatedBy: v.Identity,
		CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := repo.CreateAlertRoute(ctx, s.db, row); err != nil {
		return nil, err
	}
	s.emit(ctx, eventbus.EventAlertRouteCreated, row, v.Identity)
	return row, nil
}

// Update 更新路由（批次一百一十二：非 admin 仅本队路由；整对象语义，in.TeamID 空即
// 回全局——成员操作本队路由传空会被守卫拒）。
func (s *AlertRouteSvc) Update(ctx context.Context, id uint64, in AlertRouteInput, v Viewer) (*model.AlertRoute, error) {
	row, err := repo.GetAlertRoute(ctx, s.db, id)
	if err != nil {
		return nil, ekiterrors.NewNotFoundError("路由不存在")
	}
	mine := mineTeamsOf(ctx, s.teams, v)
	if !entryTeamWriteAllowed(v, row.TeamID, mine) {
		return nil, ekiterrors.NewForbiddenError("仅管理员或本队成员可改该路由")
	}
	if err := entryTeamClaimable(ctx, s.db, s.teams, v, in.TeamID, mine); err != nil {
		return nil, err
	}
	if err := in.validateRoute(); err != nil {
		return nil, err
	}
	row.Name, row.Severity, row.Source = in.Name, in.Severity, in.Source
	row.Labels, row.Chain, row.TeamID = strings.TrimSpace(in.Labels), in.Chain, in.TeamID
	if in.Enabled != nil {
		row.Enabled = *in.Enabled
	}
	row.UpdatedAt = time.Now()
	if err := repo.SaveAlertRoute(ctx, s.db, row); err != nil {
		return nil, err
	}
	s.emit(ctx, eventbus.EventAlertRouteUpdated, row, v.Identity)
	return row, nil
}

// SetEnabled 启停（非 admin 仅本队路由）。
func (s *AlertRouteSvc) SetEnabled(ctx context.Context, id uint64, enabled bool, v Viewer) (*model.AlertRoute, error) {
	row, err := repo.GetAlertRoute(ctx, s.db, id)
	if err != nil {
		return nil, ekiterrors.NewNotFoundError("路由不存在")
	}
	if !entryTeamWriteAllowed(v, row.TeamID, mineTeamsOf(ctx, s.teams, v)) {
		return nil, ekiterrors.NewForbiddenError("仅管理员或本队成员可启停该路由")
	}
	if err := repo.SetAlertRouteEnabled(ctx, s.db, id, enabled); err != nil {
		return nil, err
	}
	row.Enabled = enabled
	s.emit(ctx, eventbus.EventAlertRouteToggled, row, v.Identity)
	return row, nil
}

// Delete 删路由（非 admin 仅本队路由）。
func (s *AlertRouteSvc) Delete(ctx context.Context, id uint64, v Viewer) error {
	row, err := repo.GetAlertRoute(ctx, s.db, id)
	if err != nil {
		return ekiterrors.NewNotFoundError("路由不存在")
	}
	if !entryTeamWriteAllowed(v, row.TeamID, mineTeamsOf(ctx, s.teams, v)) {
		return ekiterrors.NewForbiddenError("仅管理员或本队成员可删该路由")
	}
	ok, err := repo.DeleteAlertRoute(ctx, s.db, id)
	if err != nil {
		return err
	}
	if !ok {
		return ekiterrors.NewNotFoundError("路由不存在")
	}
	s.emit(ctx, eventbus.EventAlertRouteDeleted, row, v.Identity)
	return nil
}

// List 名册（批次一百一十二接 Viewer 过滤：admin 全量；成员=全局+本队）。
func (s *AlertRouteSvc) List(ctx context.Context, v Viewer) ([]model.AlertRoute, error) {
	rows, err := repo.ListAlertRoutes(ctx, s.db)
	if err != nil {
		return nil, err
	}
	if v.Admin() {
		return rows, nil
	}
	return teamRowsVisible(rows, mineTeamsOf(ctx, s.teams, v), func(r model.AlertRoute) string { return r.TeamID }), nil
}

// emit 规则级审计留痕（bq_event + 总线；/audit?type=alert_route_ 前缀可见）。
func (s *AlertRouteSvc) emit(ctx context.Context, typ string, row *model.AlertRoute, operator string) {
	payload := map[string]any{"id": row.ID, "operator": operator, "team_id": row.TeamID}
	if s.bus != nil {
		publishEvent(s.db, s.bus, "", "", nil, typ, "info", payload, nil)
	} else {
		publishEvent(s.db, nil, "", "", nil, typ, "info", payload, nil)
	}
}
