// Runner 执行机器服务（M3-A，spec §5.1/§5A.6）：
//   - 管理面（admin）：登记/改名/限额/自动分配/启停/删除；
//   - 机器面：Runner 用心跳令牌上报 last_seen + 在跑负载（dial-out 拉模型的基础）；
//   - 选择面：PickForRun 自动分配（project 优先 → platform 回退 → personal），
//     在线/容量判据全在服务层单源（DB 时间戳，无 pod 内存态）。
//
// 边界说明（M3-A 批次口径）：本批只交付「登记+心跳+选择」；真正把 run 派给远端
// Runner 的拉取/回传通道随 M3-B（runtime 执行机接缝 runtime#67 已闭）接线。
package runner

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

const (
	maxConcurrencyLimit = 1024
	// tokenBytes 心跳令牌熵（256bit；明文只在创建响应出现一次）。
	tokenBytes = 32
)

// CreateInput 登记输入。
type CreateInput struct {
	Name             string
	Kind             string
	Owner            string
	TeamID           string
	ConcurrencyLimit int
	AutoAssign       bool
}

// UpdateInput 变更输入（nil=不动）。
type UpdateInput struct {
	Name             *string
	ConcurrencyLimit *int
	AutoAssign       *bool
	Enabled          *bool
}

// View 机器视图（online 派生字段；handler 映射到 thrift model）。
type View struct {
	Runner           model.Runner
	Online           bool
	LastSeenAtString string // RFC3339；空=从未上线
}

// RunnerSvc 执行机器服务。
type RunnerSvc struct {
	db *gorm.DB
}

// NewRunnerSvc 构造（直构单测免装配）。
func NewRunnerSvc(db *gorm.DB) *RunnerSvc { return &RunnerSvc{db: db} }

func runnerForbidden() error {
	return ekiterrors.NewForbiddenError("仅管理员可管理执行机器")
}

func (s *RunnerSvc) view(row *model.Runner, now time.Time) View {
	v := View{Runner: *row, Online: model.RunnerOnline(row, now)}
	if row.LastSeenAt != nil {
		v.LastSeenAtString = row.LastSeenAt.UTC().Format(time.RFC3339)
	}
	return v
}

// Create 登记执行机器；返回一次性明文令牌（仅此响应可见，库内只存 sha256）。
func (s *RunnerSvc) Create(ctx context.Context, v identity.Viewer, in CreateInput) (View, string, error) {
	if !v.Admin() {
		return View{}, "", runnerForbidden()
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return View{}, "", ekiterrors.NewBadRequestError("机器名不能为空")
	}
	if len([]rune(name)) > 128 {
		return View{}, "", ekiterrors.NewBadRequestError("机器名过长（≤128 字符）")
	}
	kind := strings.TrimSpace(in.Kind)
	if kind == "" {
		kind = model.RunnerKindPlatform
	}
	if !model.ValidRunnerKind(kind) {
		return View{}, "", ekiterrors.NewBadRequestError("机器类型词表非法（platform|personal|project）")
	}
	owner := strings.TrimSpace(in.Owner)
	teamID := strings.TrimSpace(in.TeamID)
	switch kind {
	case model.RunnerKindPersonal:
		if owner == "" {
			owner = v.Identity
		}
	case model.RunnerKindProject:
		if teamID == "" {
			return View{}, "", ekiterrors.NewBadRequestError("项目共享机器必须指定团队")
		}
	default:
		owner, teamID = "", ""
	}
	if in.ConcurrencyLimit < 0 || in.ConcurrencyLimit > maxConcurrencyLimit {
		return View{}, "", ekiterrors.NewBadRequestError("并发上限须在 0..1024（0=不设限）")
	}
	token, hash, err := newToken()
	if err != nil {
		return View{}, "", err
	}
	row := &model.Runner{
		Name: name, Kind: kind, Owner: owner, TeamID: teamID,
		TokenHash: hash, ConcurrencyLimit: in.ConcurrencyLimit,
		AutoAssign: in.AutoAssign, Enabled: true, CreatedBy: v.Identity,
	}
	if err := repo.CreateRunner(ctx, s.db, row); err != nil {
		return View{}, "", err
	}
	return s.view(row, time.Now()), token, nil
}

// List 全量名册（admin）。
func (s *RunnerSvc) List(ctx context.Context, v identity.Viewer) ([]View, error) {
	if !v.Admin() {
		return nil, runnerForbidden()
	}
	rows, err := repo.ListRunners(ctx, s.db)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := make([]View, 0, len(rows))
	for i := range rows {
		out = append(out, s.view(&rows[i], now))
	}
	return out, nil
}

// Update 改名/限额/自动分配/启停（admin）。
func (s *RunnerSvc) Update(ctx context.Context, id uint64, v identity.Viewer, in UpdateInput) (View, error) {
	if !v.Admin() {
		return View{}, runnerForbidden()
	}
	row, err := repo.GetRunner(ctx, s.db, id)
	if err != nil {
		return View{}, err
	}
	fields := map[string]any{}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return View{}, ekiterrors.NewBadRequestError("机器名不能为空")
		}
		if len([]rune(name)) > 128 {
			return View{}, ekiterrors.NewBadRequestError("机器名过长（≤128 字符）")
		}
		fields["name"] = name
	}
	if in.ConcurrencyLimit != nil {
		if *in.ConcurrencyLimit < 0 || *in.ConcurrencyLimit > maxConcurrencyLimit {
			return View{}, ekiterrors.NewBadRequestError("并发上限须在 0..1024（0=不设限）")
		}
		fields["concurrency_limit"] = *in.ConcurrencyLimit
	}
	if in.AutoAssign != nil {
		fields["auto_assign"] = *in.AutoAssign
	}
	if in.Enabled != nil {
		fields["enabled"] = *in.Enabled
	}
	if len(fields) == 0 {
		return s.view(row, time.Now()), nil
	}
	if err := repo.UpdateRunnerFields(ctx, s.db, id, fields); err != nil {
		return View{}, err
	}
	fresh, err := repo.GetRunner(ctx, s.db, id)
	if err != nil {
		return View{}, err
	}
	return s.view(fresh, time.Now()), nil
}

// Delete 删除登记（admin）。
func (s *RunnerSvc) Delete(ctx context.Context, id uint64, v identity.Viewer) error {
	if !v.Admin() {
		return runnerForbidden()
	}
	return repo.DeleteRunner(ctx, s.db, id)
}

// Heartbeat 机器面心跳：令牌鉴权 + 在跑负载上报。返回机器视图（不含令牌）。
func (s *RunnerSvc) Heartbeat(ctx context.Context, token string, running int) (View, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return View{}, ekiterrors.NewUnauthorizedError("缺少执行机器令牌")
	}
	row, err := repo.GetRunnerByTokenHash(ctx, s.db, hashToken(token))
	if err != nil {
		// 统一 401 文案，不泄露「令牌存在但机器已删」等差异。
		return View{}, ekiterrors.NewUnauthorizedError("执行机器令牌无效")
	}
	if !row.Enabled {
		return View{}, ekiterrors.NewForbiddenError("执行机器已被停用")
	}
	if running < 0 {
		running = 0
	}
	now := time.Now()
	if err := repo.HeartbeatRunner(ctx, s.db, row.ID, running, now); err != nil {
		return View{}, err
	}
	row.LastSeenAt = &now
	row.LoadRunning = running
	return s.view(row, now), nil
}

// PickForRun 自动分配：enabled+auto_assign+在线+有余量；优先级 project → platform →
// personal，同级按负载比（load/limit，limit=0 视为 0.5 中性）升序、id 升序。
// 无候选返回 nil（调用方回落本机执行——M3-A 不改变单机产线行为）。
func (s *RunnerSvc) PickForRun(ctx context.Context) (*model.Runner, error) {
	rows, err := repo.RunnerCandidates(ctx, s.db)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	type cand struct {
		row   model.Runner
		rank  int
		ratio float64
	}
	var out []cand
	for _, r := range rows {
		if !model.RunnerOnline(&r, now) {
			continue
		}
		if r.ConcurrencyLimit > 0 && r.LoadRunning >= r.ConcurrencyLimit {
			continue
		}
		ratio := 0.5
		if r.ConcurrencyLimit > 0 {
			ratio = float64(r.LoadRunning) / float64(r.ConcurrencyLimit)
		}
		rank := 2
		switch r.Kind {
		case model.RunnerKindProject:
			rank = 0
		case model.RunnerKindPlatform:
			rank = 1
		}
		out = append(out, cand{row: r, rank: rank, ratio: ratio})
	}
	if len(out) == 0 {
		return nil, nil
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].rank != out[j].rank {
			return out[i].rank < out[j].rank
		}
		if out[i].ratio != out[j].ratio {
			return out[i].ratio < out[j].ratio
		}
		return out[i].row.ID < out[j].row.ID
	})
	picked := out[0].row
	return &picked, nil
}

// newToken 生成 256bit 令牌与 sha256 落库值。
func newToken() (token, hash string, err error) {
	buf := make([]byte, tokenBytes)
	if _, err = rand.Read(buf); err != nil {
		return "", "", err
	}
	token = hex.EncodeToString(buf)
	return token, hashToken(token), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
