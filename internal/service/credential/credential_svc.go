// CredentialSvc 凭证平面 API 服务层（spec 2026-09-11 §8/§9/§10）：CRUD/启停/测试/审计查询
// 的薄壳——存储与加密在 internal/credentials，本层补审计 emit、测试执行与 API 形态组装。
package credential

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/oekit/gormx/tenant"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/egress"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	model "git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"git.enjoye.top/enjoydream/bianque/internal/service/hostdiag"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	agentkitmcp "github.com/oagentkit/mcpkit/mcp"
	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
	"gorm.io/gorm"
)

// testTimeout 单次连通性测试超时（与 HostSvc.Probe 同档：TCP 5s + ssh 10s 留信封开销）。
const testTimeout = 15 * time.Second

// TypeMeta 类型名册条目（控制台动态表单的数据源）。
type TypeMeta struct {
	Name     string                 `json:"name"`
	Title    string                 `json:"title"`
	Maturity string                 `json:"maturity"`
	Category string                 `json:"category"` // credential(凭据)|connection(连接)|service(服务)
	Fields   []credentials.FieldDef `json:"fields"`
	Testable bool                   `json:"testable"`
}

// CredentialRow 凭证实例的 API 形态（永不携带明文；Masked 已解析）。
type CredentialRow struct {
	Name           string            `json:"name"`
	Type           string            `json:"type"`
	Enabled        bool              `json:"enabled"`
	Masked         map[string]string `json:"masked"`
	Labels         []string          `json:"labels"`
	LastTestAt     *time.Time        `json:"last_test_at"`
	LastTestOK     *bool             `json:"last_test_ok"`
	LastTestReason string            `json:"last_test_reason"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
	StagedServers  []string          `json:"staged_servers"`  // 当前装载该凭证的运行中 server
	UsedByPacks    []string          `json:"used_by_packs"`   // requires_credentials 引用该类型的领域包
	Scope          string            `json:"scope,omitempty"` // 作用域三档（批次九十四）：global|team|user
	TeamID         string            `json:"team_id,omitempty"`
	Creator        string            `json:"creator,omitempty"`
}

// TestResult 连通性测试结论：Supported=false 表示类型未声明测试；Skipped=true 表示
// 前置守卫不满足（如 mode=local 无远程端点）；设施不可用 ≠ 凭证坏（spec §8）。
type TestResult struct {
	Supported bool   `json:"supported"`
	Skipped   bool   `json:"skipped"`
	OK        bool   `json:"ok"`
	Reason    string `json:"reason"`
	LatencyMS int64  `json:"latency_ms"`
}

// CredentialSvc 依赖：db/bus 与其他 svc 同源；pool 供测试执行（可 nil——降级路径）。
type CredentialSvc struct {
	db     *gorm.DB
	bus    *eventbus.Bus
	reg    *credentials.Registry
	store  *credentials.Store
	key    *credentials.MasterKey
	pool   *agentkitmcp.Pool
	poolFn func() *agentkitmcp.Pool // 活池 provider（批次一百八十七；非 nil 时优先于 pool）
	stager *credentials.Stager
	// warn 告警日志缝（SetWarn 注入；restage 失败等异常留痕，nil=静默）
	warn func(format string, args ...any)
	// teams 团队域（批次九十四；SetTeams 注入，可 nil=未启用——team 档过滤退化为不可见）。
	teams *identity.TeamSvc
	// oauthFlow/oauthRedirect OAuth2 授权流（批次一百九十七 R8；组合根注入，nil=未装配）
	oauthFlow     *credentials.Flow
	oauthRedirect func() string
	// packRequires 领域包 requires_credentials 快照读取（used_by 血缘；main 注入，可 nil）
	packRequires func() []agents.PackMeta
	// nlLLM 自然语言配置草稿路由（批次一百八十三；SetNlLLM 注入，nil=NL 端点报未装配）
	nlLLM *llm.ModelRouter
	// audit 管理操作审计（批次二百六十六；SetAudit 注入，nil=no-op）。凭证面此前
	// 留痕只进 bq_event（会被保留清扫）——长期审计面要求凭证操作不可清扫。
	audit *audit.AuditSvc
	// probeFixture 探针出站守卫的**测试夹具缝**（SetProbeFixture 注入，缺省 false）。
	//
	// 存在理由：HTTP 探测面（runHTTPTest）打的是 httptest 假服务器（127.0.0.1），
	// 而生产面按「回环=危险」**刻意拒回环**（防 DNS 改口到 127.0.0.1 的 rebinding，
	// 回环段跑着平台自己与旁路容器）⇒ 守卫不开缝，测试必以「探测不可达」的形式
	// **假红**（与 agent-harness issue #6 坑 1 同族：httptest 撞严格拨号守卫）。
	//
	// 语义与 internal/search 的 WithTestFixture 同一款：**守卫仍在**，只把放行面
	// 从 PrivateNoLoopback 放宽到 TestFixture（云元数据/链路本地段仍恒拒）。
	// 生产装配**不得**开这个缝——它等于在这个面上打开出站防线。
	probeFixture bool
}

// SetAudit 注入审计面（run.go 装配）。
func (s *CredentialSvc) SetAudit(a *audit.AuditSvc) { s.audit = a }

// SetTeams 注入团队域（批次九十四；可 nil=未启用）。
func (s *CredentialSvc) SetTeams(t *identity.TeamSvc) { s.teams = t }

// NewCredentialSvc 装配（pool 可为 nil：MCP 关闭部署下测试走不可用降级）。
func NewCredentialSvc(db *gorm.DB, bus *eventbus.Bus, reg *credentials.Registry,
	store *credentials.Store, key *credentials.MasterKey, pool *agentkitmcp.Pool) *CredentialSvc {
	return &CredentialSvc{db: db, bus: bus, reg: reg, store: store, key: key, pool: pool}
}

// SetStager 注入 staging 反查（删除提示 staged_servers；可省——单测场景）。
func (s *CredentialSvc) SetStager(st *credentials.Stager) { s.stager = st }

// SetProbeFixture 打开 HTTP 探测面的**测试夹具缝**（放行回环）。
//
// 生产装配**不得**调用：它等于把出站防线在这个面上打开（DNS 改口到 127.0.0.1 的
// rebinding 会被放行）。仅供打 httptest 假服务器的单测使用——守卫仍在，
// 云元数据/链路本地段仍恒拒。
func (s *CredentialSvc) SetProbeFixture(on bool) { s.probeFixture = on }

// probePolicy 探测面当前的出站放行面（生产面恒为 PrivateNoLoopback）。
//
// ⭐ 这是「生产面拒回环」这条不变量的**唯一判据点**：探针的写面校验与拨号层
// 必须取**同一份** Policy（两层各判一套 ⇒ 中间留 DNS rebinding 窗口），
// 因此两者都从这里取，不得在别处另写一份字面量。
func (s *CredentialSvc) probePolicy() egress.Policy {
	if s.probeFixture {
		return egress.TestFixture()
	}
	return egress.PrivateNoLoopback
}

// SetPoolProvider 注入活池 provider（批次一百八十七治理热换面；非 nil 时连通性测试
// 优先走活池——治理激活新 server 后测试立即可用，不用等重启）。
func (s *CredentialSvc) SetPoolProvider(fn func() *agentkitmcp.Pool) { s.poolFn = fn }

// activePool 当前可用池（provider 优先）。
func (s *CredentialSvc) activePool() *agentkitmcp.Pool {
	if s.poolFn != nil {
		return s.poolFn()
	}
	return s.pool
}

// SetWarn 注入告警日志缝（restage 失败等需要留痕的异常；nil=静默——生产装配必须注入）。
func (s *CredentialSvc) SetWarn(fn func(format string, args ...any)) { s.warn = fn }

func (s *CredentialSvc) logWarn(format string, args ...any) {
	if s.warn != nil {
		s.warn(format, args...)
	}
}

// SetPackRequires 注入包 requires_credentials 快照读取（used_by_packs 血缘；可省）。
func (s *CredentialSvc) SetPackRequires(fn func() []agents.PackMeta) { s.packRequires = fn }

// EmitUsed 会话级凭证使用归因（per-use 审计，spec §9.1 的 P2 扩展）：会话 host 命中
// 凭证实例名且 enabled 时，随会话发布 credential_used（进 bq_event 带会话游标，凭证页
// 审计轨迹可见；时间线对未知类型静默）。局限：会话级归因（一次会话=一次运维接入），
// 工具调用级回传需 ask-ops 扩展，暂缺。
func (s *CredentialSvc) EmitUsed(sessionID, caseID, host string) {
	row, err := s.store.Get(tenant.WithoutScope(context.Background()), host) // 批734 编排凭据解析=治理面
	if err != nil || !row.Enabled {
		return // 无同名凭证/已禁用：静默（localhost 等常规路径零开销）
	}
	common.PublishEvent(s.db, s.bus, sessionID, caseID, nil, eventbus.EventCredentialUsed, "info",
		map[string]any{"name": row.Name, "type": row.Type, "host": host}, nil)
	// 使用面留痕（批次二百六十六）：机器路径无操作者，归因键=会话/案例。
	s.audit.Record(audit.AuditEntry{Action: audit.AuditCredentialUse,
		ResourceType: "credential", ResourceID: row.Name,
		Detail: map[string]any{"type": row.Type, "host": host, "session_id": sessionID, "case_id": caseID}})
}

// usedByPacks 哪些领域包 requires_credentials 引用了该凭证类型。
func (s *CredentialSvc) usedByPacks(typ string) []string {
	if s.packRequires == nil {
		return []string{}
	}
	out := []string{}
	for _, m := range s.packRequires() {
		if slices.Contains(m.RequiresCredentials, typ) {
			out = append(out, m.Name)
		}
	}
	return out
}

// Types 类型名册。
func (s *CredentialSvc) Types(ctx context.Context) []TypeMeta {
	out := []TypeMeta{}
	for _, t := range s.reg.List() {
		out = append(out, TypeMeta{
			Name: t.Metadata.Name, Title: t.Metadata.Title, Maturity: t.Metadata.Maturity,
			Category: t.Category(), Fields: t.Spec.Fields, Testable: t.Testable(),
		})
	}
	return out
}

// Create 录入并留痕（scope/teamID：作用域三档，批次九十四——空=global 现状形态）。
// v 作用域写面闸（批次二百四十一写面下放）：team 档须本队成员（handler 已分档，
// 此处服务层第二道防御），global 维持 admin 档由 handler 把关。
//
// tenant:iso 作用域隔离跨两层——handler CreateCredential 按 scope 分档（global 档
// 仅 admin、team 档本队成员、user 档须登录），服务层 normalizeScope 对 team 档再验
// 成员/建团者（第二道防御）；本函数写的是调用者自建行，不按 team_id 过滤读面。
func (s *CredentialSvc) Create(ctx context.Context, typ, name string, fields map[string]string, labels []string, operator, scope, teamID string, v identity.Viewer) (*CredentialRow, error) {
	scope, teamID, err := s.normalizeScope(ctx, scope, teamID, operator, v)
	if err != nil {
		return nil, err
	}
	row, err := s.store.Create(ctx, typ, name, fields, labels, scope, teamID, operator)
	if err != nil {
		return nil, err
	}
	// 新实例同步物化（对齐 Update/Delete/SetEnabled 的 restage 纪律）：实例创建时 boot
	// 首扫已过，不 restage 则引用该类型的 server 直到重启都拿不到注入物（staging 缺文件）。
	s.restageAll(ctx, operator, "create")
	s.emit(eventbus.EventCredentialCreated, "info", map[string]any{"name": name, "type": typ, "operator": operator})
	s.audit.Record(audit.AuditEntry{Actor: operator, Action: audit.AuditCredentialCreate,
		ResourceType: "credential", ResourceID: name,
		Detail: map[string]any{"type": typ, "scope": scope, "team_id": teamID}})
	return s.toRow(ctx, row), nil
}

// normalizeScope 作用域规整：空=global；词表 global|team|user；team 须团队存在且
// teamID 必填、操作者为本队成员或 admin（批次二百四十一写面下放的服务层第二道防御
// ——handler 分档守卫漏改/内部路径直达时兜底）；user 的属主=operator。返回规整后的二元组。
func (s *CredentialSvc) normalizeScope(ctx context.Context, scope, teamID, operator string, v identity.Viewer) (string, string, error) {
	if scope == "" {
		return model.CredentialScopeGlobal, "", nil
	}
	switch scope {
	case model.CredentialScopeGlobal:
		return model.CredentialScopeGlobal, "", nil
	case model.CredentialScopeTeam:
		teamID = strings.TrimSpace(teamID)
		if teamID == "" {
			return "", "", ekiterrors.NewBadRequestError("scope=team 需指定 team_id")
		}
		if _, err := repo.GetTeam(ctx, s.db, teamID); err != nil {
			return "", "", ekiterrors.NewBadRequestError(fmt.Sprintf("团队不存在: %s", teamID))
		}
		if !v.Admin() && (s.teams == nil || (!s.teams.IsMember(ctx, teamID, v.Identity) && !s.teams.IsOwner(ctx, teamID, v.Identity))) {
			// IsOwner 并入（批次二百四十七）：建团者不入成员表——写面口径与 KB 团队档对齐
			return "", "", ekiterrors.NewForbiddenError(fmt.Sprintf("仅团队 %s 成员可建本队作用域凭证", teamID))
		}
		return model.CredentialScopeTeam, teamID, nil
	case model.CredentialScopeUser:
		return model.CredentialScopeUser, "", nil
	default:
		return "", "", ekiterrors.NewBadRequestError("scope 非法（global|team|user）: " + scope)
	}
}

// CredentialUsageAllowed 执行面作用域闸判定单源（批次二百四十一，评估拍板 P1 使用面
// 设闸）：global 恒可用（存量实例零感知）；team 档须会话挂同队（机器会话落团后按
// 同一规则自然可用）；user 档须会话创建者本人。会话归属由调用方（组合根）查行透传，
// 本函数零 DB 依赖可测。staging 进程级装配不设闸（无身份维度，models.go 契约注释同语义）。
func CredentialUsageAllowed(scope, credTeam, credCreator, sessionTeam, sessionCreator string) bool {
	switch scope {
	case model.CredentialScopeTeam:
		return sessionTeam != "" && sessionTeam == credTeam
	case model.CredentialScopeUser:
		return sessionCreator != "" && sessionCreator == credCreator
	default:
		return true
	}
}

// TestAllowed 连通性测试授权（批次二百四十一）：admin 恒可；team 档本队成员可测
// （成员自建本队凭证的闭环——建得起就要测得了）；user 档属主可测；global 维持 admin。
func (s *CredentialSvc) TestAllowed(ctx context.Context, name string, v identity.Viewer) error {
	row, err := s.store.Get(ctx, name)
	if err != nil {
		return err
	}
	if v.Admin() {
		return nil
	}
	switch row.Scope {
	case model.CredentialScopeTeam:
		if s.teams != nil && v.LoggedIn() && s.teams.IsMember(ctx, row.TeamID, v.Identity) {
			return nil
		}
	case model.CredentialScopeUser:
		if v.LoggedIn() && row.Creator == v.Identity {
			return nil
		}
	}
	return ekiterrors.NewForbiddenError("无权测试该凭证（团队档限本队成员，个人档限属主，全局档 admin）")
}

// Update 部分更新（secret 留空保留）并留痕。落库后同步重物化——轮换密钥若不同步
// staging，执行面会继续用旧密钥直至下次 resync/重启。
func (s *CredentialSvc) Update(ctx context.Context, name string, fields map[string]string, labels []string, operator string) (*CredentialRow, error) {
	row, err := s.store.Update(ctx, name, fields, labels)
	if err != nil {
		return nil, err
	}
	s.restageAll(ctx, operator, "update")
	changed := make([]string, 0, len(fields))
	for k := range fields {
		changed = append(changed, k)
	}
	s.emit(eventbus.EventCredentialUpdated, "info", map[string]any{
		"name": name, "type": row.Type, "fields": changed, "operator": operator,
	})
	s.audit.Record(audit.AuditEntry{Actor: operator, Action: audit.AuditCredentialUpdate,
		ResourceType: "credential", ResourceID: name,
		Detail: map[string]any{"type": row.Type, "fields": changed}}) // 只记字段名，值绝不入链
	return s.toRow(ctx, row), nil
}

// Delete 删除并留痕（返回删除前装载该凭证的 server 清单，供前端提示）。落库后同步
// 重物化剪除落盘残留：0600 明文密钥文件不得在凭证删除后继续留在 staging 目录。
func (s *CredentialSvc) Delete(ctx context.Context, name, operator string) ([]string, error) {
	row, err := s.store.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	staged := s.stagedServers(name)
	if err := s.store.Delete(ctx, name); err != nil {
		return nil, err
	}
	s.restageAll(ctx, operator, "delete")
	s.emit(eventbus.EventCredentialDeleted, "info", map[string]any{
		"name": name, "type": row.Type, "staged_servers": staged, "operator": operator,
	})
	s.audit.Record(audit.AuditEntry{Actor: operator, Action: audit.AuditCredentialDelete,
		ResourceType: "credential", ResourceID: name,
		Detail: map[string]any{"type": row.Type, "staged_servers": staged}})
	return staged, nil
}

// SetEnabled 启停并留痕。落库后同步重物化：禁用即剪除落盘文件（不留明文残留），
// 启用即物化生效（不等下次 resync/重启）。
func (s *CredentialSvc) SetEnabled(ctx context.Context, name string, enabled bool, operator string) (*CredentialRow, error) {
	row, err := s.store.SetEnabled(ctx, name, enabled)
	if err != nil {
		return nil, err
	}
	s.restageAll(ctx, operator, "toggle")
	s.emit(eventbus.EventCredentialToggled, "info", map[string]any{"name": name, "enabled": enabled, "operator": operator})
	s.audit.Record(audit.AuditEntry{Actor: operator, Action: audit.AuditCredentialEnable,
		ResourceType: "credential", ResourceID: name,
		Detail: map[string]any{"enabled": enabled}})
	return s.toRow(ctx, row), nil
}

// List 实例名册（批次九十四作用域过滤：admin=全量；登录态=global + 本人团队 team 档 +
// 本人 user 档；匿名/机器=仅 global——未配置作用域的存量实例恒 global 形态不变）。
func (s *CredentialSvc) List(ctx context.Context, v identity.Viewer) ([]CredentialRow, error) {
	rows, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}
	if v.Admin() {
		out := make([]CredentialRow, 0, len(rows))
		for i := range rows {
			out = append(out, *s.toRow(ctx, &rows[i]))
		}
		return out, nil
	}
	mine := map[string]bool{}
	if v.LoggedIn() && s.teams != nil {
		for _, slug := range s.teams.SlugsOf(ctx, v.Identity) {
			mine[slug] = true
		}
	}
	out := make([]CredentialRow, 0, len(rows))
	for i := range rows {
		r := rows[i]
		if !CredentialVisibleTo(&r, v, mine) {
			continue
		}
		out = append(out, *s.toRow(ctx, &r))
	}
	return out, nil
}

// SuggestTargetNames 主机建议面凭据源（组合根注入 hostdiag.HostSvc）：SSH 实例名 =
// 平台侧登记的目标主机名册（~/.ssh/config 别名），kubeconfig 实例名 = 集群名册。
// 只出 enabled 实例；可见性复用 List 单源（CredentialVisibleTo），不发掩码/明文。
func (s *CredentialSvc) SuggestTargetNames(ctx context.Context, v identity.Viewer) (hosts []string, clusters []string) {
	rows, err := s.List(ctx, v)
	if err != nil {
		return nil, nil
	}
	for i := range rows {
		if !rows[i].Enabled {
			continue
		}
		switch rows[i].Type {
		case "ssh":
			hosts = append(hosts, rows[i].Name)
		case "kubeconfig":
			clusters = append(clusters, rows[i].Name)
		}
	}
	return hosts, clusters
}

// CredentialVisibleTo 凭证作用域可见性判定单源（批次一百零四从 List 内联抽出）：
// global（空/词表）恒真；team=mine 含 TeamID；user=本人；未知词表=不可见。
// 入口平面引用校验（IM 通道/工单源建改时「非 admin 只能引可见凭证」）同源消费，
// 避免第二份 switch 副本漂移。mine=调用方预取的本队 slug 集（admin/匿名传空）。
func CredentialVisibleTo(r *model.Credential, v identity.Viewer, mine map[string]bool) bool {
	switch r.Scope {
	case "", model.CredentialScopeGlobal:
		return true
	case model.CredentialScopeTeam:
		return mine[r.TeamID]
	case model.CredentialScopeUser:
		return r.Creator != "" && r.Creator == v.Identity
	default:
		return false
	}
}

// ResyncResult 重物化结果（单 server）。
type ResyncResult struct {
	Server  string   `json:"server"`
	Refs    []string `json:"refs"`
	Staged  []string `json:"staged"`
	Skipped []string `json:"skipped"` // "name(reason)" 形态
}

// Resync 重物化全部已绑定 server 的 staging（P2-④）：ssh 类即时生效；env 路径绑定型
// （kubeconfig）新增实例需进程重启——响应如实返回，由前端提示。每次重物化留 staged 事件。
func (s *CredentialSvc) Resync(ctx context.Context, operator string) []ResyncResult {
	return s.restageAll(ctx, operator, "resync")
}

// restageAll 重物化核心（写-后-剪语义顺带剪除已失效实例的落盘残留）。删除/启停/改密
// 落库后必须同步调用：DB 行是唯一事实源，staging 密钥文件的生命周期必须随之收敛——
// 否则明文密钥在凭证删除/禁用/轮换后仍残留磁盘，直到人工 resync 或进程重启
// （boot 清扫只在启动时生效，管不到运行期生命周期变更）。
func (s *CredentialSvc) restageAll(ctx context.Context, operator, via string) []ResyncResult {
	if s.stager == nil {
		return []ResyncResult{}
	}
	bindings, stagedByServer, failed := s.stager.RestageBindings(ctx)
	out := make([]ResyncResult, 0, len(bindings))
	for server, refs := range bindings {
		staged, ok := stagedByServer[server]
		if !ok {
			// Stage 失败的 server 显式留痕（实弹审计）：旧明文文件仍留磁盘且继续被
			// 消费——静默丢弃会让「密钥文件随 DB 收敛」的承诺失守且无任何指向根因的日志。
			if serr, isErr := failed[server]; isErr {
				s.logWarn("staging 重物化失败（旧文件残留，凭证据实未收敛）: server=%s via=%s err=%v", server, via, serr)
			}
			continue
		}
		skipped := make([]string, 0, len(staged.Skipped))
		for _, sk := range staged.Skipped {
			skipped = append(skipped, sk.Name+"("+sk.Reason+")")
		}
		out = append(out, ResyncResult{Server: server, Refs: refs, Staged: staged.Staged, Skipped: skipped})
		s.EmitStaged(server, refs, staged, operator, via)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Server < out[j].Server })
	return out
}

// Audit 系统级审计分页（type 前缀过滤）。
func (s *CredentialSvc) Audit(ctx context.Context, typePrefix string, limit, offset int) ([]model.Event, error) {
	return repo.ListAuditEvents(ctx, s.db, typePrefix, limit, offset)
}

// Test 连通性测试（spec §8）：设施不可用 ≠ 凭证坏；类型未声明测试 → Supported=false 不落库。
func (s *CredentialSvc) Test(ctx context.Context, name, operator string) (TestResult, error) {
	row, err := s.store.Get(ctx, name)
	if err != nil {
		return TestResult{}, err
	}
	t, ok := s.reg.Get(row.Type)
	if !ok {
		return TestResult{}, ekiterrors.Newf("凭证 %s 的类型 %q 未注册", name, row.Type)
	}
	if !t.Testable() {
		return TestResult{Supported: false}, nil
	}
	if skipped := t.Spec.Test.When != "" && credentials.SkipByWhen(t.Spec.Test.When, s.fieldsOf(ctx, row)); skipped {
		return TestResult{Supported: true, Skipped: true, Reason: "前置字段未填（该实例不适用此测试）"}, nil
	}
	res := s.runTest(ctx, row, t)
	// 结果落 last_test_* + 留痕（设施不可用同样留痕——运维需要知道“为什么测不了”）
	now := time.Now()
	okb := res.OK
	if _, uerr := s.store.UpdateTestResult(ctx, name, &now, &okb, res.Reason); uerr != nil {
		return res, uerr
	}
	s.emit(eventbus.EventCredentialTested, "info", map[string]any{
		"name": name, "ok": res.OK, "reason": res.Reason, "latency_ms": res.LatencyMS, "operator": operator,
	})
	return res, nil
}

// fieldsOf 解密字段集（Test 前置守卫用；失败返回空表——守卫按未填处理走 skipped）。
func (s *CredentialSvc) fieldsOf(ctx context.Context, row *model.Credential) map[string]string {
	fields, err := s.store.DecryptFields(ctx, row)
	if err != nil {
		return map[string]string{}
	}
	return fields
}

// runTest 经既有 Pool 调测试工具（照 HostSvc.Probe 范式；pool nil/建连失败/工具缺失全部降级）。
func (s *CredentialSvc) runTest(ctx context.Context, row *model.Credential, t *credentials.CredentialType) TestResult {
	ts := t.Spec.Test
	if ts.HTTP != nil {
		return s.runHTTPTest(ctx, row, ts)
	}
	if s.activePool() == nil {
		return TestResult{Supported: true, Reason: "测试工具不可用: MCP 未装配"}
	}
	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()
	fields, err := s.store.DecryptFields(ctx, row)
	if err != nil {
		return TestResult{Supported: true, Reason: err.Error()}
	}
	args := map[string]string{}
	for k, v := range ts.Args {
		args[k] = credentials.Interpolate(v, row.Name, fields, "")
	}
	argsJSON, err := marshalArgs(args)
	if err != nil {
		return TestResult{Supported: true, Reason: err.Error()}
	}
	out, latencyMS, reason := hostdiag.InvokeMCPTool(ctx, s.activePool(), "测试", ts.Server, ts.Tool, argsJSON)
	res := TestResult{Supported: true, LatencyMS: latencyMS}
	if reason != "" {
		res.Reason = reason
		return res
	}
	inner, ok := unwrapMCPJSON(out)
	if !ok {
		res.Reason = "测试返回不可解析"
		return res
	}
	if v, exist := inner[ts.SuccessPath]; exist && fmt.Sprint(v) == ts.SuccessValue {
		res.OK = true
		return res
	}
	res.Reason = "连通性未达标: " + testFailureDetail(inner)
	return res
}

// testFailureDetail 失败根因提取：工具返回的 reason 字段优先（根因就在那个
// 字段里）。此前一律走 summarize(inner) 盲摘要——载荷超过 200 字符就退化成
// 「4 个字段」，运维看到一句废话还得自己去翻日志（实弹 2026-10-20：坏私钥
// 的认证失败原因被整个压掉，只剩字段个数）。无 reason 字段的工具形态（载荷
// 不带失败原因）退回载荷摘要。
//
// 截断 300 字符：失败原因可能含服务端长串（SSH 错误全文），UI 不必全量展示，
// 但根因必须留得住。
func testFailureDetail(inner map[string]any) string {
	if r, ok := inner["reason"].(string); ok {
		if t := strings.TrimSpace(r); t != "" {
			rs := []rune(t)
			if len(rs) > 300 {
				return string(rs[:300]) + "…"
			}
			return t
		}
	}
	return summarize(inner)
}

// EmitStaged MCP spawn/resync 装载留痕（spec §9.1）：只记名字与键名，绝不记值。
// operator 为空=系统行为（boot）；trigger=boot|resync。
func (s *CredentialSvc) EmitStaged(server string, refs []string, staged *credentials.Staged, operator, trigger string) {
	envKeys := make([]string, 0, len(staged.Env))
	for _, e := range staged.Env {
		if k, _, ok := strings.Cut(e, "="); ok {
			envKeys = append(envKeys, k)
		}
	}
	skipped := make([]map[string]string, 0, len(staged.Skipped))
	for _, sk := range staged.Skipped {
		skipped = append(skipped, map[string]string{"name": sk.Name, "reason": sk.Reason})
	}
	if operator == "" {
		operator = "system"
	}
	s.emit(eventbus.EventCredentialsStaged, "info", map[string]any{
		"server": server, "refs": refs, "staged": staged.Staged,
		"skipped": skipped, "env_keys": envKeys, "files": staged.Files,
		"operator": operator, "trigger": trigger,
	})
}

// ── 内部 ──

func (s *CredentialSvc) toRow(ctx context.Context, row *model.Credential) *CredentialRow {
	out := &CredentialRow{
		Name: row.Name, Type: row.Type, Enabled: row.Enabled,
		Masked: s.store.MaskOf(row), Labels: parseLabels(row.Labels),
		LastTestAt: row.LastTestAt, LastTestOK: row.LastTestOK, LastTestReason: row.LastTestReason,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		Scope: row.Scope, TeamID: row.TeamID, Creator: row.Creator,
	}
	out.StagedServers = s.stagedServers(row.Name)
	out.UsedByPacks = s.usedByPacks(row.Type)
	return out
}

func (s *CredentialSvc) stagedServers(name string) []string {
	if s.stager == nil {
		return []string{}
	}
	return s.stager.StagedServers(name)
}

// emit 系统级审计事件：委托 PublishEvent 唯一出口（批次二十七收敛）。
func (s *CredentialSvc) emit(typ, level string, payload map[string]any) {
	common.PublishEvent(s.db, s.bus, "", "", nil, typ, level, payload, nil)
}

// parseLabels Labels JSON []string 解析（坏数据容错为空表）。
func parseLabels(raw string) []string {
	out := []string{}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

// unwrapMCPJSON MCP 工具返回解析（structuredContent 优先，text 内层/直接内层兜底）——
// 信封骨架单源 protocol.PayloadCandidates（批次二十八信封骨架+一百零八 structured
// 主通道），谓词（非空 map）留在本处。
func unwrapMCPJSON(raw string) (map[string]any, bool) {
	try := func(s string) (map[string]any, bool) {
		m := map[string]any{}
		if err := json.Unmarshal([]byte(s), &m); err != nil {
			return nil, false
		}
		if len(m) == 0 {
			return nil, false
		}
		return m, true
	}
	// 信封优先：外层 {content:[…]} 本身也是合法 map，直解会误命中，故 structured/内层
	// 先行、直解兜底。
	for _, cand := range protocol.PayloadCandidates(raw, true) {
		if m, ok := try(cand); ok {
			return m, true
		}
	}
	return nil, false
}

// summarize 内层 JSON 的短摘要（测试失败原因）。
func summarize(m map[string]any) string {
	if b, err := json.Marshal(m); err == nil && len(b) <= 200 {
		return string(b)
	}
	return fmt.Sprintf("%d 个字段", len(m))
}

// runHTTPTest HTTP 探测型测试（集成平面 P2）：不依赖 MCP，引擎直连。
// expect_status 缺省 any=收到任意 HTTP 响应即视为可达（自建服务根路径常 403/301）。
func (s *CredentialSvc) runHTTPTest(ctx context.Context, row *model.Credential, ts *credentials.TestSpec) TestResult {
	h := ts.HTTP
	start := time.Now()
	res := TestResult{Supported: true}
	fields, err := s.store.DecryptFields(ctx, row)
	if err != nil {
		res.Reason = err.Error()
		return res
	}
	// kubeconfig 类型：自动提取 API server 地址（含 scheme）供 ${kubeconfig_server} 插值
	//（server 藏在多行 YAML 内，非顶层字段；2026-09-21 k8s 106 审计 P1）。
	if _, ok := fields["kubeconfig_server"]; !ok {
		if kc := fields["kubeconfig"]; kc != "" {
			fields["kubeconfig_server"] = credentials.KubeconfigServer(kc)
		}
	}
	url := credentials.Interpolate(h.URL, row.Name, fields, "")
	// 探测目标出站守卫（SSRF）：字段插值后的 URL 可能被凭证字段值改写 host——
	// 链路本地（云元数据）恒拒；**回环拒**（平台自己与旁路容器跑在回环段，
	// 这是最不该被打到的地方）；私网放行（探测内网自建服务是本能力的目的）。
	// 面选择：egress.PrivateNoLoopback（不是 Probe——Probe 放行回环）。
	// ⚠️ 口径漂移教训：本段注释此前写「拒回环」，而接线用的是 egress.Probe
	// （放行回环）——注释说拒、实际放行，评测据此差点漏判。
	// ⭐ 取面走 probePolicy()（唯一判据点）：写面校验与拨号层必须同源同一份
	// Policy——两层各判一套 ⇒ 中间留 DNS rebinding 窗口。
	policy := s.probePolicy()
	if err := policy.Check(url); err != nil {
		res.LatencyMS = time.Since(start).Milliseconds()
		res.Reason = "探测目标被出站守卫拒绝: " + err.Error()
		return res
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// 方法白名单 GET|HEAD（缺省 GET；schema.Validate 同规——YAML 声明面已拦，此处兜底）。
	method := strings.ToUpper(strings.TrimSpace(h.Method))
	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		res.Reason = "探测 URL 非法: " + err.Error()
		return res
	}
	// 鉴权头（批次一百八十三）：值按凭证字段插值——让「401≠健康」的鉴权探测可表达
	//（此前只发裸 GET，带 token 的探测表达不了，401 也算可达）。
	for k, v := range h.Headers {
		req.Header.Set(k, credentials.Interpolate(v, row.Name, fields, ""))
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// 出站守卫必须挂在**拨号层**：Proxy 非 nil 时拨号只见代理地址，守卫判据全落在
	// 代理上、真实目标一道判据都不过 ⇒ netguard 拒绝挂载（MustClient panic）。
	// 探针面按「守卫直连」设计（egress 明确要求去掉环境代理）⇒ 显式置 nil。
	transport.Proxy = nil
	if h.InsecureSkip {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // 自签证书的本地集成场景显式声明
	}
	probeClient := policy.MustClient(&http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: common.NoRedirect})
	resp, err := probeClient.Do(req)
	res.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		res.Reason = "探测不可达: " + err.Error()
		return res
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	res.Reason = fmt.Sprintf("HTTP %d", resp.StatusCode)
	if h.ExpectStatus != "" && h.ExpectStatus != "any" {
		want := false
		for code := range strings.SplitSeq(h.ExpectStatus, ",") {
			if strconv.Itoa(resp.StatusCode) == strings.TrimSpace(code) {
				want = true
				break
			}
		}
		if !want {
			return res
		}
	}
	if h.BodyContains != "" && !strings.Contains(string(body), h.BodyContains) {
		res.Reason = "响应体不含期望子串"
		return res
	}
	res.OK = true
	res.Reason = ""
	return res
}

// marshalArgs 测试工具入参序列化。
func marshalArgs(args map[string]string) (string, error) {
	b, err := json.Marshal(args)
	if err != nil {
		return "", ekiterrors.Wrap(err, "测试入参序列化失败")
	}
	return string(b), nil
}

// UpdateScope 作用域迁移（批次九十四；Update 端点 scope 带值路径；admin 面——
// handler requireAdmin 后传 admin viewer，membership 断言零漂移）。
//
// tenant:iso 作用域迁移隔离跨两层——handler UpdateCredential 走 requireAdmin，
// 服务层 normalizeScope 对 team 档再验成员/建团者；本函数按 name 定点改行，
// 不按 team_id 过滤读面。
func (s *CredentialSvc) UpdateScope(ctx context.Context, name, scope, teamID, operator string, v identity.Viewer) (*CredentialRow, error) {
	scope, teamID, err := s.normalizeScope(ctx, scope, teamID, operator, v)
	if err != nil {
		return nil, err
	}
	if err := s.store.SetScope(ctx, name, scope, teamID, operator); err != nil {
		return nil, err
	}
	row, err := s.store.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	s.emit(eventbus.EventCredentialUpdated, "info", map[string]any{
		"name": name, "scope": scope, "team_id": teamID, "operator": operator,
	})
	s.audit.Record(audit.AuditEntry{Actor: operator, Action: audit.AuditCredentialScope,
		ResourceType: "credential", ResourceID: name,
		Detail: map[string]any{"scope": scope, "team_id": teamID}})
	return s.toRow(ctx, row), nil
}

// ── OAuth2 动态授权（批次一百九十七 R8）──

// SetOAuthFlow 注入授权流引擎（组合根单例；nil=未装配——authorize 端点 400）。
func (s *CredentialSvc) SetOAuthFlow(f *credentials.Flow) { s.oauthFlow = f }

// SetOAuthRedirect 注入回调 URI 产缝（cfg.Notify.BaseURL + 固定端点；组合根注入）。
func (s *CredentialSvc) SetOAuthRedirect(fn func() string) { s.oauthRedirect = fn }

// OAuthAuthorizeURL 构造授权跳转 URL（admin 发起；事件留痕 authorized_url 状态）。
func (s *CredentialSvc) OAuthAuthorizeURL(ctx context.Context, name string) (string, error) {
	if s.oauthFlow == nil || s.oauthRedirect == nil {
		return "", ekiterrors.NewBadRequestError("OAuth2 授权流未装配")
	}
	u, err := s.oauthFlow.AuthorizeURL(ctx, s.store, name, s.oauthRedirect())
	if err != nil {
		return "", err
	}
	s.emit("credential_oauth", "info", map[string]any{"instance": name, "stage": "authorized_url"})
	return u, nil
}

// OAuthHandleCallback 回调落点（匿名+state 单次对账；错误细节只进日志）。
func (s *CredentialSvc) OAuthHandleCallback(ctx context.Context, code, state string) (string, error) {
	if s.oauthFlow == nil || s.oauthRedirect == nil {
		return "", ekiterrors.NewBadRequestError("OAuth2 授权流未装配")
	}
	inst, err := s.oauthFlow.CompleteExchange(ctx, s.store, code, state, s.oauthRedirect())
	if err != nil {
		s.emit("credential_oauth", "warn", map[string]any{"instance": inst, "stage": "failed"})
		return inst, err
	}
	s.emit("credential_oauth", "info", map[string]any{"instance": inst, "stage": "authorized"})
	return inst, nil
}

// oauthMu 刷新 sweep 串行（LLM/HTTP 秒级防并发重复刷）。
var oauthMu sync.Mutex

// SweepOAuthRefresh 到期续期 sweep（background 每 5min；临近 10min 窗内才刷——
// RefreshDue 判据）。失败恒事件留痕不静默（到期审计），实例保留旧 token 待人工重授权。
func (s *CredentialSvc) SweepOAuthRefresh(ctx context.Context) {
	if s.oauthFlow == nil {
		return
	}
	oauthMu.Lock()
	defer oauthMu.Unlock()
	rows, err := s.store.List(ctx)
	if err != nil {
		return
	}
	now := time.Now()
	for _, row := range rows {
		if row.Type != credentials.OAuth2TypeName || !row.Enabled {
			continue
		}
		fields, err := s.store.DecryptFields(ctx, &row)
		if err != nil || !credentials.RefreshDue(fields, now) {
			continue
		}
		if err := s.oauthFlow.Refresh(ctx, s.store, row.Name); err != nil {
			s.emit("credential_oauth", "warn", map[string]any{"instance": row.Name, "stage": "refresh_failed", "error": err.Error()})
			if s.warn != nil {
				s.warn("OAuth2 续期失败 %s: %v", row.Name, err)
			}
			continue
		}
		s.emit("credential_oauth", "info", map[string]any{"instance": row.Name, "stage": "refreshed"})
	}
}
