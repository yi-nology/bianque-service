// 专家插拔服务（平台化，spec §4/§5）：名册查询 / 页面启停 / 包目录重载。
// 单写者语义：SetEnabled 与 Reload 共用 mu 串行（视图读走 SnapshotStore 无锁），
// 消除「reload 读库→换视图窗口内写入丢失」竞态。启停落 DB 后以 DB 为准重建 Plugboard
// 整体原子换新——并发窗口内的写入不丢（重读而非增量改）。
package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/eventbus"
	"git.enjoye.top/enjoydream/bianque/internal/logredact"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/skills"
	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
	"gorm.io/gorm"
)

// ErrLocked 基座锁定（页面 403）。
var ErrLocked = errors.New("expert locked")

// ExpertRow 名册行（handler 层视图转换的来源）。
type ExpertRow struct {
	Slug          string
	Name          string
	Pack          string
	Layer         string
	Kind          string
	Priority      string
	Group         string
	Keywords      []string
	Domain        []string
	Symptoms      []string
	RouteDesc     string
	Enabled       bool
	Locked        bool
	Extras        map[string]string
	Skills        []skills.SkillMeta // 专家引用的技能（名字+描述；agent.yaml skills 跨包自由组合）
}

// ExpertSvc 专家插拔服务。
type ExpertSvc struct {
	db         *gorm.DB
	bus        *eventbus.Bus
	store      *agents.SnapshotStore
	expertsDir string
	maxDepth   int

	mu      sync.Mutex
	rebuild func(*agents.Snapshot) error // main 注入：重建 Guard/Runner/Intent 并 Swap；nil=no-op（测试）
}

// NewExpertSvc 构造。expertsDir/maxDepth 供 Reload 重扫目录用。
func NewExpertSvc(db *gorm.DB, bus *eventbus.Bus, store *agents.SnapshotStore, expertsDir string, maxDepth int) *ExpertSvc {
	return &ExpertSvc{db: db, bus: bus, store: store, expertsDir: expertsDir, maxDepth: maxDepth}
}

// SetRebuild 注入引擎重建钩子（toggle/reload 换视图后同步重建 Guard/Runner/Intent）。
func (s *ExpertSvc) SetRebuild(fn func(*agents.Snapshot) error) { s.rebuild = fn }

// List 名册：注册表全量 + 路由元数据 + 启停态 + 锁标记。排序（包名, slug）稳定。
func (s *ExpertSvc) List(ctx context.Context) ([]ExpertRow, []string, error) {	snap := s.store.Load()
	if snap == nil {
		return nil, nil, fmt.Errorf("引擎快照未就绪")
	}
	var out []ExpertRow
	for _, slug := range snap.Reg.Slugs() {
		def, _ := snap.Reg.Get(slug)
		row := ExpertRow{
			Slug: slug, Name: def.Name, Pack: snap.Reg.PackOf(slug),
			Layer: def.Layer, Kind: def.Kind, Enabled: snap.Plug.Enabled(slug), Locked: def.Locked(),
			Extras: def.Extras,
		}
		for _, sn := range def.Skills {
			row.Skills = append(row.Skills, snap.Skills.Describe(sn))
		}
		if e, ok := snap.Table.BySlug(slug); ok {
			row.Priority, row.Group = e.RoutePriority, e.RouteGroup
			row.Keywords, row.Domain, row.Symptoms = e.RouteKeywords, e.Domain, e.Symptoms
			row.RouteDesc = e.RouteDesc
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Pack != out[j].Pack {
			return out[i].Pack < out[j].Pack
		}
		return out[i].Slug < out[j].Slug
	})
	groups := []string{}
	seen := map[string]bool{}
	for _, e := range snap.Table.Entries() {
		if e.RouteGroup != "" && e.RouteGroup != "-" && !seen[e.RouteGroup] {
			seen[e.RouteGroup] = true
			groups = append(groups, e.RouteGroup)
		}
	}
	sort.Strings(groups)
	return out, groups, nil
}

// SetEnabled 页面启停：落库 → 重读 DB 重建插拔视图 → 原子换快照 → 重建引擎 → 审计事件。
func (s *ExpertSvc) SetEnabled(ctx context.Context, slug string, enabled bool, operator string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := s.store.Load()
	if snap == nil {
		return fmt.Errorf("引擎快照未就绪")
	}
	def, ok := snap.Reg.Get(slug)
	if !ok {
		return ekiterrors.NewNotFoundError(fmt.Sprintf("未注册的专家: %s", slug)) // 404 业务错误（mw.Fail 直映 HTTPCode）
	}
	if def.Locked() {
		return ErrLocked
	}
	if err := repo.UpsertExpertToggle(ctx, s.db, &model.ExpertToggle{
		Slug: slug, Disabled: !enabled, UpdatedBy: operator, UpdatedAt: time.Now(),
	}); err != nil {
		return fmt.Errorf("写插拔状态失败: %w", err)
	}
	if err := s.swapPlugLocked(snap); err != nil {
		return err
	}
	s.emit(eventbus.EventExpertToggled, "info", map[string]any{
		"slug": slug, "enabled": enabled, "operator": operator, "locked": false,
	})
	return nil
}

// Reload 重扫包目录 → 全量校验 → 漂移清理 → 原子换快照 → 重建引擎。
// 校验失败原样返回错误（含逐条清单），旧快照继续服务（spec §7）。
func (s *ExpertSvc) Reload(ctx context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reg, tbl, metas, warns, err := agents.LoadExperts(os.DirFS(s.expertsDir), s.maxDepth)
	if err != nil {
		return nil, fmt.Errorf("领域包校验失败（旧视图继续服务）: %w", err)
	}
	// 技能库同步刷新：改技能内容/改 skills 组合 → reload 即生效（引用存在性已由 LoadExperts 校验）。
	skillLib, err := skills.LoadFromFS(os.DirFS(s.expertsDir))
	if err != nil {
		return nil, fmt.Errorf("技能库加载失败（旧视图继续服务）: %w", err)
	}
	// 漂移清理：卸载包残留的 toggle 行（重装同名包 = 重置启用，spec §4）。
	if err := repo.DeleteExpertTogglesNotIn(ctx, s.db, reg.Slugs()); err != nil {
		return warns, fmt.Errorf("清理漂移插拔状态失败: %w", err)
	}
	snap := &agents.Snapshot{Reg: reg, Table: tbl, Metas: metas, Skills: skillLib}
	if err := s.swapPlugLocked(snap); err != nil {
		return warns, err
	}
	s.emit(eventbus.EventExpertsReloaded, "info", map[string]any{
		"packs": len(metas), "experts": len(reg.Slugs()), "warnings": len(warns),
	})
	return warns, nil
}

// listToggles 当前插拔行（测试与漂移断言用）。
func (s *ExpertSvc) listToggles() ([]model.ExpertToggle, error) {
	return repo.ListExpertToggles(context.Background(), s.db)
}

// Count 当前注册专家数（reload 响应回显用）。
func (s *ExpertSvc) Count() int {
	snap := s.store.Load()
	if snap == nil {
		return 0
	}
	return len(snap.Reg.Slugs())
}

// swapPlugLocked 以 DB 为准重建 Plugboard 并整体换快照（须持 mu）。
func (s *ExpertSvc) swapPlugLocked(snap *agents.Snapshot) error {
	toggles, err := repo.ListExpertToggles(context.Background(), s.db)
	if err != nil {
		return fmt.Errorf("读插拔状态失败: %w", err)
	}
	disabled := map[string]bool{}
	for _, t := range toggles {
		if t.Disabled {
			disabled[t.Slug] = true
		}
	}
	next := &agents.Snapshot{Reg: snap.Reg, Table: snap.Table, Metas: snap.Metas, Skills: snap.Skills,
		Plug: agents.NewPlugboard(snap.Reg.Slugs(), disabled)}
	s.store.Store(next)
	if s.rebuild != nil {
		return s.rebuild(next)
	}
	return nil
}

// emit 系统级审计事件（无会话归属）：先同步落库拿 bq_event 自增 ID（SSE 游标唯一单调
// 空间），再广播实时面；落库失败放弃广播（与审批/调度发布点同一语义）。
func (s *ExpertSvc) emit(typ, level string, payload map[string]any) {
	if s.bus == nil {
		return
	}
	payload, _ = logredact.RedactValue(payload).(map[string]any)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	row := model.Event{
		SessionID: "", CaseID: "", Type: typ, Level: level,
		Payload: repo.MustPayload(payload), CreatedAt: time.Now(),
	}
	if err := repo.InsertEvent(ctx, s.db, &row); err != nil {
		return
	}
	s.bus.Broadcast(eventbus.Event{
		ID: row.ID, SessionID: "", CaseID: "",
		Type: typ, Level: level, Payload: payload, OccurredAt: row.CreatedAt,
	})
}

// ToggleDigest 行展示摘要（日志/调试用）。
func (r ExpertRow) ToggleDigest() string {
	state := "enabled"
	if !r.Enabled {
		state = "disabled"
	}
	return strings.Join([]string{r.Slug, r.Pack, state}, "/")
}
