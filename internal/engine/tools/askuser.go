// ask_user 通用提问卡（批次二百五十一，spec 2026-10-09-dialog-zcode-alignment §2）：
// 对话型专家运行中向用户发起结构化提问——参数面在本文件，挂起/超时/决策语义全在
// scheduler.AskUserBySession（执行缝组合根注入，同 dispatch_explore 打法）。
// 非变更工具：名字不在 MutatingVerbs 表且内置工具不经审计门装饰，confirm 档不会被
// 拦成审批（提问本身就该免审直抵用户）。
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
)

// AskUserFn 提问执行缝（组合根注入 scheduler.AskUserBySession；同 ExploreFn 打法，
// tools 包不依赖 scheduler——依赖方向红线）。
type AskUserFn func(ctx context.Context, sessionID, question, assumption string, options []string) (answer, outcome string, err error)

// AskUserArgs 入参（schema 自动推导）。assumption 必填：等待有界是扁鹊预算硬约束，
// 无假设可声明的问题不该问（模型被迫想清楚「用户不在时怎么继续」才允许挂起轮次）。
type AskUserArgs struct {
	Question   string   `json:"question" jsonschema:"required,description=向用户提出的单一问题（一句话，聚焦一个决策点）"`
	Options    []string `json:"options,omitempty" jsonschema:"description=可选的结构化选项（建议 2~4 个，最多 6 个；用户也可自由文本回答，选项非穷尽）"`
	Assumption string   `json:"assumption" jsonschema:"required,description=超时/拒答时采用的兜底假设（必须可推进工作且可事后纠正，如「默认按生产环境 nginx 处理」）"`
}

// NewAskUser 构造 ask_user 工具；fn=AskUserFn 执行缝（组合根注入现役调度器的
// AskUserBySession，签名逐字一致由编译器在装配处校验）。
func NewAskUser(fn AskUserFn) (tool.InvokableTool, error) {
	return utils.InferTool("ask_user",
		"向会话用户提出一个必须人来定的问题并等待回答：仅当存在影响后续工作方向、且你无法安全自决的关键歧义时使用（如多目标择一、方案分叉点、缺失的用户侧约束）。禁止用于：礼貌性确认、复述用户已给过的信息、能自行按安全缺省推进的事项。点击选项即回答；用户可能不在场——超窗未答时你将以 assumption 假设继续，请确保该假设可推进且可事后纠正。",
		func(ctx context.Context, args AskUserArgs) (string, error) {
			if fn == nil {
				return askUserFail("ask_user 未装配执行缝（组合根缺装）")
			}
			if strings.TrimSpace(args.Question) == "" {
				return askUserFail("question 不能为空")
			}
			if strings.TrimSpace(args.Assumption) == "" {
				return askUserFail("assumption 必填：先想清楚用户不在场时如何继续")
			}
			sess := metaSessionID(ctx)
			if sess == "" {
				return askUserFail("无法归属会话（ctx 缺 session 元数据），拒绝执行")
			}
			answer, outcome, err := fn(ctx, sess, args.Question, args.Assumption, args.Options)
			if err != nil {
				return askUserFail("%v", err)
			}
			out := map[string]any{"ok": true, "outcome": outcome, "answer": answer}
			if outcome != "answered" {
				out["instruction"] = fmt.Sprintf("用户未给出有效回答（%s），按假设继续并在工作记录中声明：%s", outcome, args.Assumption)
			}
			b, _ := json.Marshal(out)
			return string(b), nil
		})
}

// askUserFail 失败也走 JSON 文本回包（LLM 可判读，不中断轮次；同 dispatchExploreFail 纪律）。
func askUserFail(format string, a ...any) (string, error) {
	b, _ := json.Marshal(map[string]any{"ok": false, "error": fmt.Sprintf(format, a...)})
	return string(b), nil
}
