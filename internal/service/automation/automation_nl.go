// 自然语言创建定时任务（批次一百七十九）：text → LLM 一次抽取 → 结构化草稿（不落库）。
// 治理边界：NL 只产草稿——回填新建抽屉人工确认后仍走 Create 全量校验（排期/团队/审计）。
// LLM 形态同 memory/runbook distill（ModelRouter platform/* slug，未命中回落缺省链）。
package automation

import (
	"context"
	"fmt"
	"strings"
	"time"

	einoschema "github.com/cloudwego/eino/schema"
	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/jsonrepair"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

const automationNlModelSlug = "platform/automation-nl"

// AutomationNlDraft NL 抽取草稿（wire 视图见 idl AutomationNlDraftView）。
type AutomationNlDraft struct {
	OK          bool
	Title       string
	TriggerType string
	CronExpr    string
	RunAt       string
	Entry       string
	Input       string
	Host        string
	Message     string
}

// automationNlPrompt 定时任务抽取提示词：字段规则 + entry 白名单 + 当前时间（相对时间锚）。
const automationNlPrompt = `你是运维平台的定时任务创建助手。从用户的一句话里抽取定时任务字段，只输出一个 JSON 对象，不要解释、不要 markdown 代码块。

字段规则：
- title：人读名（≤30 字，保留用户原话关键词）
- trigger_type："cron"（周期性）或 "run_at"（一次性指定时刻）
- cron_expr：5 字段 cron（分 时 日 月 周，服务器本地时区）；trigger_type=cron 时必填。支持 @daily/@hourly/@every 30m 简语；"每天"缺省时刻用 0 9 * * *，用户给了具体时刻按 24 小时制；"工作日"=周一到周五（* * 1-5）
- run_at：RFC3339（带时区偏移）；trigger_type=run_at 时必填，相对时间（如"10分钟后"）按当前时间推算
- entry：任务类型，只能取 patrol（巡检/体检/例行检查）/incident（报障/故障处理）/query（查询/看状态）/chain（明确要跑某个具名工作流）之一
- input：到点要执行的任务内容，用用户原话风格改写成一句给 AI 执行的指令（≤200 字）
- host：目标主机名；用户没提就是空字符串
当前时间：%s（本地时区）
排期无法确定时给最接近的猜测；title/input 抽不出时用空字符串。`

// automationNlEntryWhitelist entry 白名单（白名单外回落 patrol——自动化以巡检为主场景）。
var automationNlEntryWhitelist = map[string]bool{"incident": true, "patrol": true, "query": true, "chain": true}

// SetNlLLM 注入 LLM 路由（组合根；nil=NL 端点报未装配）。
func (s *AutomationSvc) SetNlLLM(r *llm.ModelRouter) { s.nlLLM = r }

// NlDraft 自然语言抽取定时任务草稿：LLM 一次调用 + 规则归一 + cron 预验，不落库。
func (s *AutomationSvc) NlDraft(ctx context.Context, text string) (AutomationNlDraft, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return AutomationNlDraft{}, ekiterrors.NewBadRequestError("请输入一段话描述要创建的定时任务")
	}
	if n := len([]rune(text)); n > 500 {
		return AutomationNlDraft{}, ekiterrors.NewBadRequestError(fmt.Sprintf("描述过长（%d 字），请压到 500 字以内", n))
	}
	if s.nlLLM == nil {
		return AutomationNlDraft{}, ekiterrors.NewBizErrorWithStatus(503, 503, "自然语言创建未装配（LLM 路由缺失），请联系管理员")
	}
	mdl := s.nlLLM.For(automationNlModelSlug)
	sys := fmt.Sprintf(automationNlPrompt, time.Now().Format("2006-01-02 15:04 -07:00"))
	resp, err := mdl.Generate(ctx, []*einoschema.Message{
		{Role: einoschema.System, Content: sys},
		{Role: einoschema.User, Content: text},
	})
	if err != nil {
		return AutomationNlDraft{}, ekiterrors.WrapBizErrorWithStatus(500, 500, fmt.Sprintf("抽取失败（LLM 调用）: %v", err), err)
	}
	var aux automationNlAux
	// 宽容解析（oekit/pkg/jsonrepair）：剥围栏/抽对象/语法修复一条链走完——
	// 此前是本仓自写的「取首个 { 到末个 }」切片，模型多给一段 JSON 或正文夹
	// 带引号时整段报废，用户只看到「模型没有返回可解析的结果」。
	if err := parseAutomationNl(resp.Content, &aux); err != nil {
		return AutomationNlDraft{Message: "模型没有返回可解析的结果，请换个说法重试"}, nil
	}
	// 归一：trigger_type / entry 白名单；cron/run_at 二选一互斥（同 Create 语义）。
	if aux.TriggerType != "run_at" {
		aux.TriggerType = "cron"
	}
	if !automationNlEntryWhitelist[aux.Entry] {
		aux.Entry = "patrol"
	}
	out := AutomationNlDraft{
		OK:          true,
		Title:       strings.TrimSpace(aux.Title),
		TriggerType: aux.TriggerType,
		CronExpr:    strings.TrimSpace(aux.CronExpr),
		RunAt:       strings.TrimSpace(aux.RunAt),
		Entry:       aux.Entry,
		Input:       strings.TrimSpace(aux.Input),
		Host:        strings.TrimSpace(aux.Host),
	}
	if out.TriggerType == "run_at" {
		out.CronExpr = ""
		if _, err := time.Parse(time.RFC3339, out.RunAt); err != nil {
			return AutomationNlDraft{Message: "推算不出触发时刻，请直接在表单里选时间"}, nil
		}
		return out, nil
	}
	out.RunAt = ""
	if out.CronExpr == "" {
		out.CronExpr = "0 9 * * *" // 抽不出排期回落缺省档（与建议卡同语义），用户可在表单改
	}
	if err := validateCronExpr(out.CronExpr); err != nil {
		return AutomationNlDraft{Message: "排期表达式解析失败（" + out.CronExpr + "），请手动填写 cron"}, nil
	}
	return out, nil
}

// automationNlAux 自然语言抽取的模型输出结构（字段面与 Create 语义对齐）。
type automationNlAux struct {
	Title       string `json:"title"`
	TriggerType string `json:"trigger_type"`
	CronExpr    string `json:"cron_expr"`
	RunAt       string `json:"run_at"`
	Entry       string `json:"entry"`
	Input       string `json:"input"`
	Host        string `json:"host"`
}

// parseAutomationNl 解析模型输出（宽容口径单源 = oekit/pkg/jsonrepair）。
// 单独成函数是为了让「格式瑕疵不该让整段报废」这条契约可被精确单测——
// NlDraft 整条路径依赖 LLM 路由与规则归一，钉不住解析这一层。
func parseAutomationNl(content string, aux *automationNlAux) error {
	return jsonrepair.Unmarshal(content, aux)
}

// stripJSONFence 已由 oekit/pkg/jsonrepair 取代（剥围栏+抽对象+语法修复一条链），
// 本仓自写的那份只取「首个 { 到末个 }」，模型多给一段 JSON 时整段报废。
