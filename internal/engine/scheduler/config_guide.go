// 接入引导卡（批次一百八十六，四轴通用化之对话轴）：对话里说「配置 gitlab 凭证/token」
// 此前落点漂移——词面零命中，LLM 语义面碰运气路到领域专家产指导报告，一步配置动作被
// 拆成「读完报告→自己找页面」。确定性接引导：凭证词×配置动词双锚定构式（「配置 nginx」
// 这类无凭证词的请求不拦）+ 名册匹配候选类型，卡面深链凭证页「用一句话创建」（nl 参数
// 预填话术）——对话永远只指路，落库在凭证页表单人工确认（nl-draft 草稿制的前置面，
// secret 不进对话的红线由此保持）。
package scheduler

import (
	"regexp"
	"strings"
)

// CredentialTypeMeta 凭证类型名册条目（组合根从凭证注册表 List() 投影；engine 不依赖
// credentials——policy 红线，经 Deps 函数缝注入）。
type CredentialTypeMeta struct {
	Name     string `json:"name"`
	Title    string `json:"title"`
	Category string `json:"category,omitempty"`
}

// GuideCard intent_routed payload.guide（前端 IntentRouteCard 渲染候选深链按钮）。
type GuideCard struct {
	Input string      `json:"input,omitempty"` // 用户原话（凭证页 ?nl= 预填一句话创建）
	Hint  string      `json:"hint"`            // 引导话术（卡面直接可读）
	Types []GuideType `json:"types"`           // 候选类型（名册匹配序；空=泛引导，指路泛型 http_api）
}

// GuideType 候选类型条目（深链按钮：#/credentials?nl=<input>&type=<name>）。
type GuideType struct {
	Name     string `json:"name"`
	Title    string `json:"title"`
	Category string `json:"category,omitempty"`
}

// 双锚定词面：凭证词与配置动词同句出现才拦——「配置 nginx 反代」「token 怎么用」单侧
// 命中不拦（前者是配置域对象，后者是使用咨询，各有既有路由）。word-boundary 版 token
// 防 next_token 类误伤（中文语境裸 token 即凭证语义）。
var (
	guideCredRe = regexp.MustCompile(`凭证|凭据|密钥|令牌|token|api[ _-]?key|access[ _-]?key|账号密码|secret`)
	guideCfgRe  = regexp.MustCompile(`配置|设置|录入|接入|绑定|添加|注册|填一下|配一下|配上|配好|配个|怎么配|在哪配|如何配`)
)

// credentialGuideFace 判定+组卡（nil=非凭证配置构式，按既有决策走）。在 dec 已定后
// 调用（routeInput）：构式命中即接卡，即便分类已选出真实专家——指导报告不如可点卡片。
// 机器身份会话不拦（auto 由调用侧保证）。
func (cl *clarifier) credentialGuideFace(input, lower string) *GuideCard {
	fn := cl.d().CredentialTypes
	if fn == nil || !guideCredRe.MatchString(lower) || !guideCfgRe.MatchString(lower) {
		return nil
	}
	card := &GuideCard{Input: strings.TrimSpace(input)}
	for _, t := range fn() {
		if t.Name == "" {
			continue
		}
		name, title := strings.ToLower(t.Name), strings.ToLower(t.Title)
		if strings.Contains(lower, name) || (title != "" && strings.Contains(lower, title)) {
			card.Types = append(card.Types, GuideType(t)) // 同构字段集，直接转换（staticcheck S1016）
		}
	}
	if len(card.Types) > 0 {
		names := make([]string, 0, len(card.Types))
		for _, t := range card.Types {
			names = append(names, t.Title)
		}
		card.Hint = "要配置「" + strings.Join(names, "」「") + "」的凭证？点下方按钮直达凭证页，对话里的话术已带上（生成草稿后人工确认，token 在表单里粘贴，不要发进对话）。"
	} else {
		card.Hint = "凭证类配置在控制台「凭证页」完成：点下方按钮带上这句话术，用「用一句话创建」生成草稿（人工确认后保存）。没找到专属类型时选「通用 HTTP 服务」，或到插件页装对应领域包（如 gitlab-ops）。"
		// 泛引导把 generic 域类型垫底（有 http_api 就给一个直达按钮）。
		for _, t := range fn() {
			if t.Category == "generic" {
				card.Types = append(card.Types, GuideType(t))
				break
			}
		}
	}
	return card
}

// guideTitles 卡候选标题（self 分支 guidanceReport 正文用）。
func guideTitles(c *GuideCard) []string {
	names := make([]string, 0, len(c.Types))
	for _, t := range c.Types {
		names = append(names, t.Title)
	}
	return names
}
