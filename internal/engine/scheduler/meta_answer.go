// meta_answer.go 平台元问题短路（批次二百三十五）：「你是谁/什么大模型/token 哪来/怎么
// 配置你」这类问平台自身的问句不进诊断与巡检编排，零环节直答。实弹 sess-1008-3gfvw7ed：
// explore 模式下「你是谁？」被 modeDecision 无条件派 TargetPatrol（模式档对输入不做任何
// 判定，HandleTask 的模式短路又先于整条 classifyAll），跑完整条巡检链给用户回了宿主机
// 体检报告——身份问句被巡检语义碾过。故本判定必须前置在 adviceHandoff 与 modeDecision
// 之间（pre-mode 第三面；判定次序即正确性，同 generalist_handoff 注释）——插进 classifyAll
// 任何一层都够不着 explore/quick/deep 的模式短路。
package scheduler

import (
	"regexp"
	"strings"
)

// MetaAnswer 元问题直答卡（intent_routed payload.meta）：结构化直答正文随路由台账下发
// （前端未识别键自动忽略，增量兼容同 guide）；终报本体走 guidanceReport（answer 档）。
type MetaAnswer struct {
	Question string `json:"question,omitempty"` // 触发原话
	Answer   string `json:"answer"`             // 直答正文（卡面直接可读）
}

// 元问题词面三族。设计纪律同 credentialGuideFace（宁可放过不可错杀）：构式自带第二人称
// 或平台自指锚定，普通运维输入（「检查内存」「配置 nginx」「token 怎么用」）单侧不命中；
// 命中后再过诉求尾缀排除（带诊断/巡检诉求的复合句不是元问题）。
var (
	// metaIdentityRe 身份族：你是谁/你叫什么/自我介绍/谁开发的你/你能做什么。
	// 裸「自我介绍」首锚定（防「帮我写个自我介绍」写稿诉求误伤）。
	metaIdentityRe = regexp.MustCompile(
		`你是谁|你叫什[么麼]|你是(个|一个)?(ai|机器人|智能体|助手|大模型|专家|agent|程序)` +
			`|(自我)?介绍(一下|下)?你|你(自我)?介绍|^自我介绍(一下|下)?` +
			`|你有哪些?功(能|力)|你能(做|干|处理)什[么麼]|你会(什[么麼]|干嘛)` +
			`|谁(开发|做|造|创建|训练|设计|发明)(了|的)?你|你(是|属于|来自)哪(家|个)(公司|团队|厂|组织)|你的(名字|大名|来历)`)
	// metaModelRe 模型/来源族：什么模型/底层大模型/token 哪里来/参数量/知识截止。
	// 「(你|底层|平台).{0,10}(大模型|llm)」吃「你底层配置大模型了嘛」这类无疑问词的陈述问法。
	metaModelRe = regexp.MustCompile(
		`(什[么麼]|哪个|啥)(大)?模型|模型(是什[么麼]|是啥|用的|哪来|哪里来)|(你|底层|平台|系统|扁鹊)[^。？！?!\n]{0,10}(大模型|llm)` +
			`|token(哪来|哪里来|从哪|怎么来|来的|来源)|上下文(长度|窗口|多长|多少)|知识(截止|cutoff)|参数(量|规模|有多少)`)
	// metaSelfCfgRe 自我配置族：怎么配置你/你的设定/灵魂设定/系统提示词在哪。
	metaSelfCfgRe = regexp.MustCompile(
		`(怎么|如何|在哪|哪里)(配置|设置|设定|调教|定制|调校)(你|扁鹊|平台)` +
			`|你(的)?(配置|设定|灵魂|人格|人设|系统提示)(是什[么麼]|是啥|在哪|哪里|吗)` +
			`|(灵魂设定|人格设定|人设|系统提示词?)(是|在|看|有)`)
)

// metaTailExclude 输入含这些词=带运维诉求的复合句，不是元问题（「你是谁？顺便巡检一下」
// 「你是什么模型？帮我检查内存」——整句按既有路由走，身份诉求随正常流程带过）。
// 逐一 contains，量小不值得词表化（同 conceptQTailExclude 形态）。
var metaTailExclude = []string{
	"排查", "诊断", "修复", "检查", "巡检", "体检", "执行", "重启", "kill", "审批",
	"方案", "告警", "看看", "看下", "看一下", "分析", "内存", "磁盘", "cpu", "负载",
	"进程", "端口", "日志", "网络", "pod", "容器", "ssh",
}

// metaQuestionFace 元问题构式判定（三族任一命中且无诉求尾缀；lower=已小写输入）。
func metaQuestionFace(lower string) bool {
	if !metaIdentityRe.MatchString(lower) && !metaModelRe.MatchString(lower) && !metaSelfCfgRe.MatchString(lower) {
		return false
	}
	for _, w := range metaTailExclude {
		if strings.Contains(lower, w) {
			return false
		}
	}
	return true
}

// metaAnswerFor 组直答正文（结论在前不铺垫，同灵魂气质纪律）：身份一句、纪律一句、
// 模型与配置指路一句。模型名取意图路由实际模型（Deps.IntentModel，空=部署未注名则
// 不冒认具体型号）。
func (cl *clarifier) metaAnswerFor(question string) *MetaAnswer {
	modelLine := "底层由部署侧配置的大模型驱动"
	if m := cl.d().IntentModel; m != "" {
		modelLine += "（当前意图路由模型：" + m + "）"
	}
	answer := "我是「扁鹊 · 智能运维」的调度与诊断助手：确定性路由在前，领域专家协作在后" +
		"（故障诊断、巡检、安全、合议等），统一纪律——证据指向哪就写哪、先查证再反问、诚实是底线；" +
		"只读动作直接做，变更动作只出方案、经审批链执行，绝不自行落地。" +
		modelLine + "，调用大模型的密钥在部署侧配置，与你业务系统的凭证无关。" +
		"模型/检索等运行配置在控制台「设置」页；业务系统凭证在「凭证」页配置，token 等密钥不要发进对话。"
	return &MetaAnswer{Question: strings.TrimSpace(question), Answer: answer}
}

// metaQuestionDecision 元问题短路判定（HandleTask pre-mode 第三面调用）。命中返回
// TargetSelf + Source=meta 决策（终报由 dispatchFlow 的 Meta 分支零环节收口）；未命中
// 返回零值 Decision 由调用方照常走 modeDecision/routeInput。
//
// 语义边界：本面只在「本轮」接管，不碰会话状态——粘性锚点不读不写（updatePinned 在
// routeInput 内，本面先于它，钉扎会话问一句「你是谁」不会丢锚）、澄清挂起态不清
// （用户答完身份还能继续答反问）、机器身份会话同拦（IM 里问「你是谁」同样该答，
// 词面第二人称锚定使告警文本误入面趋近于零）。
func (cl *clarifier) metaQuestionDecision(input string) Decision {
	if !metaQuestionFace(strings.ToLower(input)) {
		return Decision{}
	}
	return Decision{
		Priority: "P5", Target: TargetSelf, Source: "meta",
		Reason: "平台元问题直答：身份/模型/配置类问句不进诊断与巡检编排",
		Meta:   cl.metaAnswerFor(input),
		Trace: []TraceNode{{Layer: "self", Label: "元问题直答", Hit: true, Winner: true,
			Detail: "问平台自身的问句，零环节直答（先于模式语义，explore/quick/deep 同面生效）"}},
	}
}
