// eval_svc.go — 评测在线化（批次九十七，G5；golden 评测升平台能力）：
// 案例集导入（TSV 与 eval-golden/cases.tsv 同构）→ 运行（逐案顺序回放，走 SessionSvc
// 治理链）→ 路由维度自动判分（期望 slug 命中任一步骤/粘性专家，宽口径同 cmd/evalgrade）
// → 成本取会话列（prompt/completion/llm_calls/cost_usd）。
// 结论/证据两维仍为人工（score.md 口径），平台只承载「回放+路由+成本」自动化部分。
package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/oagentkit/textx/textutil"
	"github.com/oekit/concurrency/async"
	ekitretry "github.com/oekit/concurrency/retry"
	"gorm.io/gorm"

	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/pagination"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"
)

// evalCase 单案例（案例集 JSON 元素形态）。
type evalCase struct {
	ID           string   `json:"id"`
	Entry        string   `json:"entry"`
	Host         string   `json:"host,omitempty"`
	Input        string   `json:"input"`
	ExpectRoutes []string `json:"expect_routes,omitempty"`
}

// GoldenExpectRoutes 金标准 20 工单的期望路由（宽口径表单源：service 跑批复填与
// cmd/evalgrade 离线判分共同消费，防两份拷贝漂移；按案例 id 命中——TSV 导入不带
// 显式路由时回填，用户自建案例集可用 expect_routes 显式声明）。
var GoldenExpectRoutes = map[string][]string{
	"cpu-load":            {"workflow/perf-tuning", "specialists/memory-analysis", "specialists/io-analysis", "workflow/system-patrol"},
	"mem-oom":             {"specialists/memory-analysis"},
	"disk-full":           {"specialists/io-analysis", "workflow/system-patrol"},
	"io-high":             {"specialists/io-analysis"},
	"net-loss":            {"specialists/network-analysis"},
	"port-conflict":       {"specialists/network-analysis", "specialists/io-analysis"},
	"sec-miner":           {"specialists/security-assistant"},
	"patrol-full":         {"workflow/system-patrol"},
	"nginx-502":           {"workflow/fault-diagnosis", "imports/nginx-employee"},
	"redis-slow":          {"imports/redis-employee"},
	"mysql-slow":          {"imports/mysql-dba-employee", "imports/mysql-ops-employee"},
	"kafka-lag":           {"workflow/rootcause-analysis", "workflow/fault-diagnosis", "imports/kafka-employee"},
	"es-yellow":           {"imports/es-employee", "imports/elk-employee"},
	"docker-restart":      {"workflow/rootcause-analysis", "workflow/fault-diagnosis", "imports/docker-employee", "imports/k8s-employee"},
	"prom-target-down":    {"imports/prometheus-employee", "platform/monitoring", "workflow/fault-diagnosis"},
	"zabbix-trigger":      {"workflow/fault-diagnosis", "imports/zabbix-employee"},
	"systemd-crash":       {"workflow/fault-diagnosis", "workflow/log-analysis", "specialists/io-analysis"},
	"log-flood":           {"specialists/io-analysis", "workflow/log-analysis"},
	"cert-expiry":         {"specialists/security-assistant", "imports/vault-employee"},
	"capacity-estimation": {"platform/knowledge-base", "platform/websearch", "imports/sre-employee"},
}

const (
	evalCaseTimeout  = 15 * time.Minute // 单案例等终态上限（真实 LLM 长链兜底）
	evalPollInterval = 2 * time.Second
	evalInputCap     = 200 // 结果行 input 截断
	evalMaxCaseCount = 50  // 单案例集上限（防误导入把额度烧穿）
)

// EvalSvc 评测域：sets/runs 持久化 + 顺序回放 runner（单飞；多运行排队互斥）。
type EvalSvc struct {
	db       *gorm.DB
	sessions *session.SessionSvc
	mu       sync.Mutex // runner 单飞锁（真实 LLM 额度面，不并发烧）
	// waitTerminal 等终态缝（SetWaitTerminal 注入；nil=生产轮询路径——测试注入即时
	// 收敛桩，mock 调度夹具在 scheduler 内部测试包无法上探）。
	waitTerminal func(ctx context.Context, db *gorm.DB, sessionID string) (*model.Session, error)
	teams        *identity.TeamSvc // 团队域（批次一百一十六评测集团队化；可 nil=全量退化）
}

func NewEvalSvc(db *gorm.DB, sessions *session.SessionSvc) *EvalSvc {
	return &EvalSvc{db: db, sessions: sessions}
}

// SetTeams 注入团队域（批次一百一十六；组合根装配）。
func (s *EvalSvc) SetTeams(t *identity.TeamSvc) { s.teams = t }

// SetWaitTerminal 注入等终态缝（测试用；生产 nil=轮询 repo.GetSession 至终态/超时）。
func (s *EvalSvc) SetWaitTerminal(fn func(ctx context.Context, db *gorm.DB, sessionID string) (*model.Session, error)) {
	s.waitTerminal = fn
}

// ImportSetTSV 导入 TSV 案例集（表头 id/entry/host/input/hint，与
// eval-golden/cases.tsv 同构；hint 作期望域提示展示，路由期望按 golden 表回填）。
func (s *EvalSvc) ImportSetTSV(ctx context.Context, name, tsv, creator, teamID string) (*model.EvalSet, error) {
	cases, err := parseEvalTSV(tsv)
	if err != nil {
		return nil, err
	}
	return s.createSet(ctx, name, cases, creator, teamID)
}

// ImportSetJSON 导入 JSON 案例集（expect_routes 显式声明形态）。
func (s *EvalSvc) ImportSetJSON(ctx context.Context, name string, raw json.RawMessage, creator, teamID string) (*model.EvalSet, error) {
	var cases []evalCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		return nil, ekiterrors.NewBadRequestError("cases JSON 非法: " + err.Error())
	}
	return s.createSet(ctx, name, cases, creator, teamID)
}

func (s *EvalSvc) createSet(ctx context.Context, name string, cases []evalCase, creator, teamID string) (*model.EvalSet, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ekiterrors.NewBadRequestError("案例集名必填")
	}
	if len(cases) == 0 {
		return nil, ekiterrors.NewBadRequestError("案例集至少一条案例")
	}
	if len(cases) > evalMaxCaseCount {
		return nil, ekiterrors.NewBadRequestError(fmt.Sprintf("案例集上限 %d 条（防误导入烧额度）", evalMaxCaseCount))
	}
	for i := range cases {
		c := &cases[i]
		c.ID = strings.TrimSpace(c.ID)
		c.Input = strings.TrimSpace(c.Input)
		if c.ID == "" || c.Input == "" {
			return nil, ekiterrors.NewBadRequestError(fmt.Sprintf("第 %d 条缺 id 或 input", i+1))
		}
		if c.Entry == "" {
			c.Entry = "query"
		}
		if len(c.ExpectRoutes) == 0 {
			c.ExpectRoutes = GoldenExpectRoutes[c.ID] // 金标准 id 回填宽口径期望路由
		}
	}
	raw, err := json.Marshal(cases)
	if err != nil {
		return nil, err
	}
	set := &model.EvalSet{Name: name, CasesJSON: string(raw), CaseCount: len(cases),
		TeamID: strings.TrimSpace(teamID), CreatedBy: creator, CreatedAt: time.Now()}
	if err := repo.CreateEvalSet(ctx, s.db, set); err != nil {
		if identity.IsDuplicateErr(err) {
			return nil, ekiterrors.NewConflictError(fmt.Sprintf("案例集已存在: %s", name))
		}
		return nil, err
	}
	return set, nil
}

// parseEvalTSV 解析五/六列表格（首行表头；tab 分隔；缺 host/hint 容忍；第 6 列
// expect_routes 可缺省=分号分隔的路由 slug 列表，缺省走金标准回填——批次一百六十八）。
func parseEvalTSV(tsv string) ([]evalCase, error) {
	lines := strings.Split(strings.ReplaceAll(tsv, "\r\n", "\n"), "\n")
	var out []evalCase
	header := true
	for _, ln := range lines {
		ln = strings.TrimRight(ln, "\t ")
		if strings.TrimSpace(ln) == "" {
			continue
		}
		cols := strings.Split(ln, "\t")
		if header {
			header = false
			if strings.EqualFold(strings.TrimSpace(cols[0]), "id") {
				continue // 表头行
			}
		}
		if len(cols) < 4 {
			cut, _ := textutil.TruncBytes(ln, 60)
			return nil, ekiterrors.NewBadRequestError("TSV 行需至少 4 列（id/entry/host/input）: " + cut)
		}
		c := evalCase{ID: strings.TrimSpace(cols[0]), Entry: strings.TrimSpace(cols[1]),
			Host: strings.TrimSpace(cols[2]), Input: strings.TrimSpace(cols[3])}
		// 第 6 列 expect_routes：分号分隔路由 slug（中英分号都收），空/缺列=金标准回填。
		if len(cols) >= 6 {
			if rs := strings.TrimSpace(cols[5]); rs != "" {
				for r := range strings.SplitSeq(strings.ReplaceAll(rs, "；", ";"), ";") {
					if r = strings.TrimSpace(r); r != "" {
						c.ExpectRoutes = append(c.ExpectRoutes, r)
					}
				}
			}
		}
		out = append(out, c)
	}
	return out, nil
}

// ListSets / GetSetCases 名册与案例明细。
// ListSets 名册（批次一百一十六接 Viewer：admin 全量；成员=global+本队；authn 关闭
// 特权视图全量）。
func (s *EvalSvc) ListSets(ctx context.Context, v identity.Viewer) ([]model.EvalSet, error) {
	rows, err := repo.ListEvalSets(ctx, s.db)
	if err != nil || v.Admin() || s.teams == nil {
		return rows, err
	}
	mine := map[string]bool{}
	for _, slug := range s.teams.SlugsOf(ctx, v.Identity) {
		mine[slug] = true
	}
	return identity.TeamRowsVisible(rows, mine, func(r model.EvalSet) string { return r.TeamID }), nil
}

func (s *EvalSvc) GetSetCases(ctx context.Context, id uint64) ([]evalCase, error) {
	set, err := repo.GetEvalSet(ctx, s.db, id)
	if err != nil {
		// 同 GetRun：裸哨兵须翻译成 404 BizError（否则 mw.Fail 落兜底 500）。
		if ekiterrors.Is(err, repo.ErrEvalSetNotFound) {
			return nil, ekiterrors.WrapBizErrorWithStatus(404, 404,
				fmt.Sprintf("评测案例集不存在: %d", id), err)
		}
		return nil, err
	}
	var cases []evalCase
	if err := json.Unmarshal([]byte(set.CasesJSON), &cases); err != nil {
		return nil, err
	}
	return cases, nil
}

// ListRuns / GetRun / GetCaseResults 运行面。
func (s *EvalSvc) ListRuns(ctx context.Context, limit int) ([]model.EvalRun, error) {
	limit = pagination.Policy{DefaultPageSize: 50, MaxPageSize: 100, OverMax: pagination.OverMaxFallback}.NormalizeLimit(limit)
	return repo.ListEvalRuns(ctx, s.db, limit)
}

// GetRun 运行详情（run + 逐案结果）。
//
// ⚠️ **哨兵在此翻译成 404**（2026-10-22 生产环境实弹修，与 team_svc 同族）：
// `repo.GetEvalRun` 返的是**裸哨兵** `repo.ErrEvalRunNotFound`（`errors.New`，**不是**
// `*ekiterrors.BizError`）⇒ handler 的 `mw.Fail` 用 `errors.As` **匹配不上**
// ⇒ 落兜底 **500**（不是 404）。
//
// 同文件的 `CancelRun`（`:395` 附近）**显式包了** `NewNotFoundError` ⇒ 404 正常；
// 这里**直接透传** ⇒ 500 ⇒ **同一个 service 里两套写法**。
// 修法与 team_svc 同款：`WrapBizErrorWithStatus` 带 `Cause` 且实现 `Unwrap`
// ⇒ 既落 404，又保住 `ekiterrors.Is(err, repo.ErrEvalRunNotFound)` 的哨兵可判性。
func (s *EvalSvc) GetRun(ctx context.Context, id uint64) (*model.EvalRun, []model.EvalCaseResult, error) {
	run, err := repo.GetEvalRun(ctx, s.db, id)
	if err != nil {
		if ekiterrors.Is(err, repo.ErrEvalRunNotFound) {
			return nil, nil, ekiterrors.WrapBizErrorWithStatus(404, 404,
				fmt.Sprintf("评测运行不存在: %d", id), err)
		}
		return nil, nil, err
	}
	cases, err := repo.ListEvalCaseResults(ctx, s.db, id)
	if err != nil {
		return nil, nil, err
	}
	return run, cases, nil
}

// StartRun 发起运行（admin；真实 LLM 消耗额度面）：落 running 行后单飞 goroutine 顺序
// 回放。同一时刻仅一个运行在跑（mu 持有至收尾）——评测额度面不做并发。
func (s *EvalSvc) StartRun(ctx context.Context, setID uint64, note, creator string) (*model.EvalRun, error) {
	set, err := repo.GetEvalSet(ctx, s.db, setID)
	if err != nil {
		return nil, ekiterrors.NewNotFoundError(fmt.Sprintf("案例集不存在: %d", setID))
	}
	if !s.mu.TryLock() {
		return nil, ekiterrors.NewConflictError("已有评测运行在跑（额度面串行）")
	}
	var cases []evalCase
	if err := json.Unmarshal([]byte(set.CasesJSON), &cases); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	run := &model.EvalRun{SetID: set.ID, SetName: set.Name, Status: model.EvalRunRunning,
		Total: len(cases), Note: strings.TrimSpace(note), CreatedBy: creator,
		CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := repo.CreateEvalRun(ctx, s.db, run); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	async.GoSafeLabeled("eval.execute", func() { s.execute(run, cases) })
	return run, nil
}

// execute 顺序回放（单飞 goroutine；cancel 语义=当前案例跑完即停）。每案：建会话
// （治理链机器路径，creator=eval:run:<id>）→ 等终态 → 路由判分 + 成本落结果行。
func (s *EvalSvc) execute(run *model.EvalRun, cases []evalCase) {
	defer s.mu.Unlock()
	bg := context.Background()
	for _, c := range cases {
		// 取最新行：被取消则停（当前案例不中途杀——会话照跑完，只是不再计新案例）。
		latest, err := repo.GetEvalRun(bg, s.db, run.ID)
		if err != nil || latest.Status != model.EvalRunRunning {
			s.finish(bg, run, model.EvalRunCancelled)
			return
		}
		result := s.replayCase(bg, run.ID, c)
		if err := repo.CreateEvalCaseResult(bg, s.db, &result); err != nil {
			s.finish(bg, run, model.EvalRunFailed)
			return
		}
		latest.Done++
		if result.RouteHit {
			latest.RouteHits++
		}
		latest.UpdatedAt = time.Now()
		// 进度回写**不碰 status**（repo 层刻意分面）：旧写法整行回写会用循环开头的
		// 旧快照覆盖管理面刚落的 cancelled ⇒「点了停止仍继续跑下一条」。
		if err := repo.UpdateEvalRunProgress(bg, s.db, latest); err != nil {
			s.finish(bg, run, model.EvalRunFailed)
			return
		}
		run.Done, run.RouteHits = latest.Done, latest.RouteHits
	}
	s.finish(bg, run, model.EvalRunSucceeded)
}

// replayCase 单案例回放：建会话 → 等终态 → 路由判分 + 成本快照。
func (s *EvalSvc) replayCase(ctx context.Context, runID uint64, c evalCase) model.EvalCaseResult {
	input, _ := textutil.TruncBytes(c.Input, evalInputCap)
	result := model.EvalCaseResult{RunID: runID, CaseID: c.ID, Entry: c.Entry, Host: c.Host,
		Input:        input,
		ExpectRoutes: marshalJSON(c.ExpectRoutes), CreatedAt: time.Now(), UpdatedAt: time.Now()}
	sess, err := s.sessions.Create(ctx, c.Entry, c.Input, c.Host, "", "", "", "", fmt.Sprintf("%srun:%d", model.CreatorEval, runID), identity.Viewer{})
	if err != nil {
		result.Error, _ = textutil.TruncBytes(err.Error(), 255)
		result.Status = "create_failed"
		return result
	}
	result.SessionID = sess.SessionID
	var cur *model.Session
	if s.waitTerminal != nil {
		cur, err = s.waitTerminal(ctx, s.db, sess.SessionID)
	} else {
		cur, err = s.waitTerminalPoll(ctx, sess.SessionID)
	}
	if err != nil {
		result.Error, _ = textutil.TruncBytes(err.Error(), 255)
		return result
	}
	result.Status = cur.Status
	result.PromptTokens, result.CompletionTokens = cur.PromptTokens, cur.CompletionTokens
	result.LLMCalls, result.CostUSD = cur.LLMCalls, cur.CostUSD
	result.RouteHit = s.routeHit(ctx, cur, c.ExpectRoutes)
	if cur.Status != model.SessionSucceeded {
		result.Error = "会话未成功收敛: " + cur.Status
	}
	return result
}

// waitTerminalPoll 生产路径：轮询会话至终态（超时兜底防 LLM 挂死拖穿额度）。
//
// 轮询骨架走 ekitretry.Poll（批次五百零三收编）：原实现是 `time.Sleep(2s)` +
// 自己算 deadline——**sleep 不感知 ctx**，评测被取消/服务的 ctx 到期后这条
// goroutine 仍要睡满一轮才醒（15 分钟档的循环里这是纯延迟）；且「先睡后判」让
// 已终态的会话白等 2s。Poll 的口径是先判后睡、等待感知 ctx、超时返回 ErrTimeout
// （此处翻回既有「TimedOut 会话」返回面，调用方与结果行口径不变）。
func (s *EvalSvc) waitTerminalPoll(ctx context.Context, sessionID string) (*model.Session, error) {
	var cur *model.Session
	err := ekitretry.Poll(ctx, evalPollInterval, evalCaseTimeout, func() (bool, error) {
		got, err := repo.GetSession(ctx, s.db, sessionID)
		if err != nil {
			return false, err
		}
		cur = got
		if model.IsSessionTerminal(got.Status) {
			return true, nil
		}
		// 回放完成口径（非终态）：评测对象是路由/链路形态而非治理执行——处方类
		// 产出挂 waiting_approval 无人可批，等下去只会烧满 15 分钟超时（e2e A96
		// 四红实弹：mock 方案夹具的 incident 案例即此形态）。视为回放完成，原样
		// 返回（结果行 status 忠实记录 waiting_approval，人工可判）。
		return got.Status == model.SessionWaitingApproval, nil
	})
	if ekiterrors.Is(err, ekitretry.ErrTimeout) {
		return &model.Session{SessionID: sessionID, Status: model.SessionTimedOut}, nil
	}
	if err != nil {
		return nil, err
	}
	return cur, nil
}

// routeHit 路由判分（宽口径同 evalgrade）：期望 slug 命中粘性专家或任一步骤 agent_slug
// 即计分；无期望路由的案例不计分（route_hit=false 且不参与 RouteHits 分母语义）。
func (s *EvalSvc) routeHit(ctx context.Context, sess *model.Session, expect []string) bool {
	if len(expect) == 0 {
		return false
	}
	slugs := map[string]bool{}
	if sess.PinnedExpert != "" {
		slugs[sess.PinnedExpert] = true
	}
	steps, err := repo.ListStepsBySession(ctx, s.db, sess.SessionID)
	if err == nil {
		for _, st := range steps {
			if st.AgentSlug != "" {
				slugs[st.AgentSlug] = true
			}
		}
	}
	for _, e := range expect {
		if slugs[e] {
			return true
		}
	}
	return false
}

// finish 终态收口（状态机单向：仅 running → 终态，先到者胜）。
//
// 条件推进（WHERE status='running'）：管理面「停止」与 runner 收口并发时，**先落
// 终态者定案**——取消落在案例执行途中时终态=cancelled，不会被随后的收口改写成
// succeeded。旧写法是「读行→改 status→整行回写」，会与进度回写/取消三方互相覆盖。
func (s *EvalSvc) finish(ctx context.Context, run *model.EvalRun, status string) {
	_, _ = repo.TransitionEvalRunStatus(ctx, s.db, run.ID, status)
}

// Cancel 取消在途运行（当前案例跑完即停）。
func (s *EvalSvc) Cancel(ctx context.Context, id uint64) error {
	run, err := repo.GetEvalRun(ctx, s.db, id)
	if err != nil {
		return ekiterrors.NewNotFoundError(fmt.Sprintf("评测运行不存在: %d", id))
	}
	if run.Status != model.EvalRunRunning {
		return ekiterrors.NewConflictError(fmt.Sprintf("运行已是终态（%s）", run.Status))
	}
	// 条件推进：与 runner 收口竞态时不覆盖已落的终态（刚读完时可能已被推进）。
	ok, err := repo.TransitionEvalRunStatus(ctx, s.db, id, model.EvalRunCancelled)
	if err != nil {
		return err
	}
	if !ok {
		latest, lerr := repo.GetEvalRun(ctx, s.db, id)
		if lerr != nil {
			return ekiterrors.NewNotFoundError(fmt.Sprintf("评测运行不存在: %d", id))
		}
		return ekiterrors.NewConflictError(fmt.Sprintf("运行已是终态（%s）", latest.Status))
	}
	return nil
}

// marshalJSON 小助手（错误降级为空数组字面量——ExpectRoutes 是诊断展示面非关键路径）。
func marshalJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "[]"
	}
	return string(b)
}
