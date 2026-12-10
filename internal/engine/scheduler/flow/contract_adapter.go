package flow

// 编排运行契约的**扁鹊侧适配层**（agent-harness/contract 的实现）。
//
// 本文件是 L2 继续下沉的出口所在：编排引擎只认 `hcontract.RunContext` /
// `hcontract.StepSink` / `contract.ToolBinder` 三个接口，不认 `model.Session` 的
// 37 个运维域字段。适配层把领域结构翻译成编排语义，翻译规则集中在这里——
// 编排侧要新增一个能力，只需扩展 harness 契约，不必再碰 `model.Session`。
//
// ## 三层分工（勿混）
//
//   编排语义（harness）：ID / CaseID / Status / CurrentStep / StepRef
//   领域状态（扁鹊）  ：Host / Cluster / TargetPending / PolicyMode / …
//   本文件            ：两者的翻译规则（唯一允许同时看见两侧的地方）
//
// ## 为什么领域字段走开放键而不是加接口方法
//
// `Session` 的运维域字段会持续增长（租户、分级、区域…）。若每个都变成接口方法，
// 内核契约就得跟着业务概念走，拆分就白做了。故：编排真需要的语义字段才进接口
// （Status/CurrentStep 这类），其余一律走 `Field/SetField` 开放键——
// 内核不解释键的含义，只搬运。

import (
	"context"
	"encoding/json"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/cloudwego/eino/components/tool"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	hcontract "github.com/yi-nology/goagent-kernel/contract"
)

// ── RunContext 适配 ─────────────────────────────────────────────────

// sessionCtx 把 *model.Session 适配为编排运行上下文。
//
// 并发安全说明：Session 行是**派发时载入的快照**（repo.LoadSession 返回值），
// 编排引擎在自己的流程里读写它；状态机的权威迁移仍走 repo 的条件 UPDATE
// （以 WHERE status=? 保证互斥），本适配层只负责**读快照 + 记意图**，
// 不承担并发写入仲裁——那条红线不动。
type sessionCtx struct {
	sess *model.Session
}

func newRunContext(sess *model.Session) hcontract.RunContext { return &sessionCtx{sess: sess} }

func (c *sessionCtx) ID() string          { return c.sess.SessionID }
func (c *sessionCtx) CaseID() string      { return c.sess.CaseID }
func (c *sessionCtx) Status() string      { return c.sess.Status }
func (c *sessionCtx) CurrentStep() string { return c.sess.CurrentStep }

func (c *sessionCtx) SetStatus(status string) error {
	if !validSessionStatus(status) {
		return ekiterrors.Newf("非法会话状态: %q", status)
	}
	c.sess.Status = status
	return nil
}

func (c *sessionCtx) SetCurrentStep(step string) error {
	c.sess.CurrentStep = step
	return nil
}

// 领域字段语义键 → Session 列。编排只认键名，不认列名。
const (
	sessFieldHost         = "host"         // 目标主机（主机/集群二态之一）
	sessFieldCluster      = "cluster"      // 目标集群
	sessFieldTitle        = "title"        // 会话标题
	sessFieldPolicyMode   = "policy_mode"  // 权限档
	sessFieldNeedsReview  = "needs_review" // 待人工复核
	sessFieldPendingQ     = "pending_ask"  // 反问/消歧挂起态（见 harness/pending）
	sessFieldTargetPendng = "target_pending"
)

func (c *sessionCtx) Field(key string) (string, bool) {
	switch key {
	case sessFieldHost:
		return c.sess.Host, c.sess.Host != ""
	case sessFieldCluster:
		return c.sess.Cluster, c.sess.Cluster != ""
	case sessFieldTitle:
		return c.sess.Title, true
	case sessFieldPolicyMode:
		return c.sess.PolicyMode, c.sess.PolicyMode != ""
	case sessFieldPendingQ:
		return c.sess.PendingClarify, c.sess.PendingClarify != ""
	}
	return "", false
}

func (c *sessionCtx) SetField(key, value string) error {
	switch key {
	case sessFieldHost:
		c.sess.Host = value
	case sessFieldCluster:
		c.sess.Cluster = value
	case sessFieldTitle:
		c.sess.Title = value
	case sessFieldPolicyMode:
		c.sess.PolicyMode = value
	case sessFieldPendingQ:
		c.sess.PendingClarify = value
	default:
		// fail-closed：未知键直接报错，绝不静默吞——
		// 静默吞会让编排以为写成功了，状态在重启后消失且无人察觉。
		return ekiterrors.Newf("宿主不认识的领域字段键: %q", key)
	}
	return nil
}

// validSessionStatus 状态取值白名单（与 repo 侧迁移常量同源，见 status.go）。
func validSessionStatus(s string) bool {
	switch s {
	case "created", "running", "waiting_approval", "succeeded",
		"failed", "cancelled", "timed_out":
		return true
	}
	return false
}

// ── StepSink 适配 ──────────────────────────────────────────────────

// stepSink 把环节建行/收口接到宿主存储（bq_case_step）。
type stepSink struct {
	sess *model.Session
	db   repoDB
}

// repoDB 是本层对存储的最小需求（便于测试注入替身）。
type repoDB interface {
	CreateCaseStep(step *model.CaseStep) error
	FinishCaseStep(id uint64, status, agent, report string) error
}

func newStepSink(sess *model.Session, db repoDB) hcontract.StepSink {
	return &stepSink{sess: sess, db: db}
}

func (s *stepSink) Open(name, label string) (hcontract.StepRef, error) {
	step := &model.CaseStep{
		CaseID: s.sess.CaseID, SessionID: s.sess.SessionID,
		AgentSlug: name, Status: "running",
	}
	if err := s.db.CreateCaseStep(step); err != nil {
		return hcontract.StepRef{}, err
	}
	return hcontract.StepRef{ID: step.ID, Name: name}, nil
}

func (s *stepSink) Finish(ref hcontract.StepRef, status string) error {
	return s.db.FinishCaseStep(ref.ID, status, ref.Name, "")
}

// ── ToolBinder 适配 ─────────────────────────────────────────────────

// poolBinder 把编排的「取某 server 的某几个工具」接到已装配的 MCP 池。
type poolBinder struct {
	e *Engine
}

func (b poolBinder) Tools(ctx context.Context, server string, allow []string) (hcontract.Tools, error) {
	bt, err := b.e.ToolsForServer(ctx, server, allow)
	if err != nil {
		return nil, err
	}
	return mcpToolSet{bt: bt}, nil
}

// mcpToolSet 把 eino 的工具包装成契约的 Tools。
//
// 形状差异是刻意的：eino 的 InvokableRun 走 **JSON 串**入出（model SDK 的形状），
// 契约走 **map**（编排的通用形状）。内核因此不被绑在某个模型 SDK 上——
// 换 SDK 只改这一个文件，不改编排逻辑。
type mcpToolSet struct {
	bt tool.BaseTool
}

func (s mcpToolSet) invokable() (tool.InvokableTool, error) {
	inv, ok := s.bt.(tool.InvokableTool)
	if !ok {
		return nil, ekiterrors.Newf("工具 %v 不可调用（非 Invokable）", s.bt)
	}
	return inv, nil
}

func (s mcpToolSet) Names() []string {
	info, err := s.bt.Info(context.Background())
	if err != nil || info == nil {
		return nil
	}
	return []string{info.Name}
}

func (s mcpToolSet) Invoke(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
	inv, err := s.invokable()
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	out, err := inv.InvokableRun(ctx, string(raw))
	if err != nil {
		return nil, err
	}
	// 池已开 TextResult（mcpkit#39，批次五百一十九）：InvokableRun 返回即剥壳
	// 文本，无需再剥。工具返回体各 server 形状不一，
	// 这里统一成 map 交编排侧，无法解析成对象时原样塞进 text 键——
	// 编排只做「转发与展示」，不该因某 server 的返回形状不同而失败。
	text := out
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		m = map[string]any{"text": text}
	}
	return m, nil
}
