// cron_create / cron_list / cron_update / cron_delete / cron_pause_self——会话侧定时任务
// 五工具（批609，对标 ZCode Automations 的 CronCreate/CronList/CronUpdate/CronDelete/
// CronPauseSelf）。专家在会话内把「巡检结论/成功会话」一键定时化（spec §5）。
//
// 架构纪律：
//   - CronPort 窄接口组合根注入（同 AskUserFn/ExploreFn 打法）——tools 包不依赖
//     service/automation（依赖方向红线：engine 不得依赖 service）。
//   - 身份反解/防递归/配额语义全在 port 实现（adapter 侧）：port 拿到的是「已裁定」的
//     业务结果；tools 层只做参数面+ctx 取会话归属+把业务失败包成 JSON 观察回喂。
//   - 业务失败（配额/校验拒/防递归拒/身份不可管理）一律 toolFailJSON——errorAsObservation
//     语义（AGENTS 推论3）：不让失败冒泡，LLM 看到错误文本才有机会自纠改参数。
//   - cron_pause_self 输入恒空（ZCode 同款）：目标=ctx 会话 creator 反解的本轮
//     automationId，LLM 不可指定——「发布成功后停止」类条件自停。
package tools

import (
	"context"
	"encoding/json"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"

	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
)

// CronCreateSpec cron_create 入参（落库前的规格；port 实现负责 normalize/校验/配额）。
type CronCreateSpec struct {
	Title       string `json:"title" jsonschema:"description=定时任务人读名（保留排期原话，如「每天早上9点巡检」）"`
	TriggerType string `json:"trigger_type" jsonschema:"description=触发形态：cron=周期（配 cron_expr 或 schedule_rule）|run_at=一次性（配 run_at）"`
	CronExpr    string `json:"cron_expr" jsonschema:"description=5 字段 cron（分 时 日 月 周）或 @daily/@every 等简语；trigger_type=cron 且不带 schedule_rule 时必填"`
	RunAt       string `json:"run_at" jsonschema:"description=RFC3339 一次性触发时刻；trigger_type=run_at 必填"`
	Input       string `json:"input" jsonschema:"description=到点发给会话执行的指令（≤8000，说清要做什么/目标是什么）"`
	Host        string `json:"host" jsonschema:"description=诊断目标主机；空=localhost"`
	Overlap     string `json:"overlap" jsonschema:"description=重叠策略：skip（默认，上一拍未结束跳过）|parallel"`
	MaxRuns     int    `json:"max_runs" jsonschema:"description=有限次数上限；0=无限"`
}

// CronCreated cron_create 出参。
type CronCreated struct {
	AutomationID string `json:"automation_id"`
	Title        string `json:"title"`
	Status       string `json:"status"` // active
	NextRunAt    string `json:"next_run_at,omitempty"`
	Message      string `json:"message"`
}

// CronUpdateSpec cron_update 入参（部分更新：空=不改）。
type CronUpdateSpec struct {
	AutomationID string `json:"automation_id" jsonschema:"required,description=要更新的定时任务 ID（cron_list 可查）"`
	Title        string `json:"title" jsonschema:"description=新标题；空=不改"`
	Input        string `json:"input" jsonschema:"description=新到点指令；空=不改"`
	CronExpr     string `json:"cron_expr" jsonschema:"description=新 cron；空=不改（改排期会重置锚点，从修改时刻起算）"`
	MaxRuns      int    `json:"max_runs" jsonschema:"description=新上限；0=不改（传正值才覆盖）"`
}

// CronSummary cron_list 出参行。
type CronSummary struct {
	AutomationID string `json:"automation_id"`
	Title        string `json:"title"`
	Status       string `json:"status"` // active|paused|completed|failed
	TriggerType  string `json:"trigger_type"`
	CronExpr     string `json:"cron_expr,omitempty"`
	NextRunAt    string `json:"next_run_at,omitempty"`
	RunCount     int    `json:"run_count"`
	// ConsecutiveFailures 当前连败数（批681；健康扫描维护，agent 据此决定是否 pause_self）。
	ConsecutiveFailures int `json:"consecutive_failures,omitempty"`
}

// CronPort 会话侧定时任务执行缝（组合根注入；tools 包不依赖 service——依赖方向红线）。
// 身份反解（会话 creator→Viewer）、防递归（automation 会话拒 mutation）、配额语义、
// PauseSelf 目标反解全部在 adapter 实现（internal/service/automation/cron_port.go）。
type CronPort interface {
	// Create 建规则（创建即激活）。业务失败（配额/校验/防递归）返回 error——由
	// 工具层包成 JSON 观察回喂 LLM。identityHint=会话归属（svc 反解身份用）。
	Create(ctx context.Context, sessionID string, spec CronCreateSpec) (CronCreated, error)
	List(ctx context.Context, sessionID string) ([]CronSummary, error)
	Update(ctx context.Context, sessionID string, spec CronUpdateSpec) error
	Delete(ctx context.Context, sessionID, automationID string) error
	// PauseSelf 暂停 ctx 会话所属的定时任务（仅 automation 派生会话可调；目标=该会话
	// creator 反解的 automationId，LLM 不可指定）。普通会话返回 error。
	PauseSelf(ctx context.Context, sessionID string) error
}

// NewCronCreate cron_create 工具。
func NewCronCreate(port CronPort) (tool.InvokableTool, error) {
	return utils.InferTool("cron_create",
		"创建一个定时任务（创建即激活，到点自动创建会话执行你的指令）：用于把本次巡检/成功会话一键定时化（如「每天早上9点巡检」）。到点动作=创建会话，编排/审批/审计与手工会话完全同一，不提供任何绕过。达配额/校验失败会返回明确原因，请据原因调整（不会自动清理已有任务；不得擅自删除他人任务）。",
		func(ctx context.Context, args CronCreateSpec) (string, error) {
			if port == nil {
				return toolFailJSON("cron_create 未装配执行缝（组合根缺装）")
			}
			sess := mcpclient.StringFromCtx(ctx, mcpclient.MetaSessionID)
			if sess == "" {
				return toolFailJSON("无法归属会话（ctx 缺 session 元数据），拒绝执行")
			}
			created, err := port.Create(ctx, sess, args)
			if err != nil {
				return toolFailJSON("%v", err)
			}
			b, _ := json.Marshal(created)
			return string(b), nil
		})
}

// NewCronList cron_list 工具（只读，automation 执行轮也保留）。
func NewCronList(port CronPort) (tool.InvokableTool, error) {
	return utils.InferTool("cron_list",
		"列出当前可见的定时任务（本会话归属范围内）：返回 ID/标题/状态/调度/已跑次数。用 ID 配合 cron_update/cron_delete。",
		func(ctx context.Context, _ struct{}) (string, error) {
			if port == nil {
				return toolFailJSON("cron_list 未装配执行缝（组合根缺装）")
			}
			sess := mcpclient.StringFromCtx(ctx, mcpclient.MetaSessionID)
			if sess == "" {
				return toolFailJSON("无法归属会话（ctx 缺 session 元数据），拒绝执行")
			}
			rows, err := port.List(ctx, sess)
			if err != nil {
				return toolFailJSON("%v", err)
			}
			if rows == nil {
				rows = []CronSummary{}
			}
			b, _ := json.Marshal(map[string]any{"ok": true, "automations": rows, "count": len(rows)})
			return string(b), nil
		})
}

// NewCronUpdate cron_update 工具。
func NewCronUpdate(port CronPort) (tool.InvokableTool, error) {
	return utils.InferTool("cron_update",
		"更新一个定时任务（部分语义：空字段=不改；改 cron_expr 会重置锚点从修改时刻起算）。仅可改你归属范围内的任务；automation 执行轮不可改（防递归）。",
		func(ctx context.Context, args CronUpdateSpec) (string, error) {
			if port == nil {
				return toolFailJSON("cron_update 未装配执行缝（组合根缺装）")
			}
			sess := mcpclient.StringFromCtx(ctx, mcpclient.MetaSessionID)
			if sess == "" {
				return toolFailJSON("无法归属会话（ctx 缺 session 元数据），拒绝执行")
			}
			if args.AutomationID == "" {
				return toolFailJSON("automation_id 必填（cron_list 可查）")
			}
			if err := port.Update(ctx, sess, args); err != nil {
				return toolFailJSON("%v", err)
			}
			b, _ := json.Marshal(map[string]any{"ok": true, "automation_id": args.AutomationID, "message": "已更新"})
			return string(b), nil
		})
}

// NewCronDelete cron_delete 工具。
func NewCronDelete(port CronPort) (tool.InvokableTool, error) {
	return utils.InferTool("cron_delete",
		"删除一个定时任务（运行历史保留可追溯；不可恢复）。仅可删你归属范围内的任务；automation 执行轮不可删（防递归）。不得擅自删除他人任务。",
		func(ctx context.Context, args struct {
			AutomationID string `json:"automation_id" jsonschema:"required,description=要删除的定时任务 ID"`
		}) (string, error) {
			if port == nil {
				return toolFailJSON("cron_delete 未装配执行缝（组合根缺装）")
			}
			sess := mcpclient.StringFromCtx(ctx, mcpclient.MetaSessionID)
			if sess == "" {
				return toolFailJSON("无法归属会话（ctx 缺 session 元数据），拒绝执行")
			}
			if err := port.Delete(ctx, sess, args.AutomationID); err != nil {
				return toolFailJSON("%v", err)
			}
			b, _ := json.Marshal(map[string]any{"ok": true, "automation_id": args.AutomationID, "message": "已删除"})
			return string(b), nil
		})
}

// NewCronPauseSelf cron_pause_self 工具（输入恒空；ZCode CronPauseSelf 同款）。
func NewCronPauseSelf(port CronPort) (tool.InvokableTool, error) {
	return utils.InferTool("cron_pause_self",
		"暂停本次运行所属的定时任务（用于「目标达成后停止」类条件自停）：只有由定时任务派生的会话可调，且只能停自己所属的那一条；普通会话调用会返回不可用的原因。",
		func(ctx context.Context, _ struct{}) (string, error) {
			if port == nil {
				return toolFailJSON("cron_pause_self 未装配执行缝（组合根缺装）")
			}
			sess := mcpclient.StringFromCtx(ctx, mcpclient.MetaSessionID)
			if sess == "" {
				return toolFailJSON("无法归属会话（ctx 缺 session 元数据），拒绝执行")
			}
			if err := port.PauseSelf(ctx, sess); err != nil {
				return toolFailJSON("%v", err)
			}
			b, _ := json.Marshal(map[string]any{"ok": true, "message": "已暂停本任务（不再到点触发）"})
			return string(b), nil
		})
}

// NewCronTools 构造五工具（组合根一次注入；缺 port 时各工具仍返回「未装配」观察）。
func NewCronTools(port CronPort) ([]tool.InvokableTool, error) {
	create, err := NewCronCreate(port)
	if err != nil {
		return nil, err
	}
	list, err := NewCronList(port)
	if err != nil {
		return nil, err
	}
	update, err := NewCronUpdate(port)
	if err != nil {
		return nil, err
	}
	del, err := NewCronDelete(port)
	if err != nil {
		return nil, err
	}
	pause, err := NewCronPauseSelf(port)
	if err != nil {
		return nil, err
	}
	return []tool.InvokableTool{create, list, update, del, pause}, nil
}
