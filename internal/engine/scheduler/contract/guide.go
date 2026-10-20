package contract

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

// MetaAnswer 元问题/寒暄直答卡（intent_routed payload.meta / payload.chitchat 元素）。
type MetaAnswer struct {
	Question string `json:"question,omitempty"` // 触发原话
	Answer   string `json:"answer"`             // 直答正文（卡面直接可读）
}

// GuideTitles 卡候选标题清单（引导卡正文用）。
//
// 为什么进契约包：引导卡由澄清面组卡、编排面渲染正文——同一张卡两处消费，
// 标题抽取逻辑必须单源（两处各写一份必然漂移）。
func GuideTitles(c *GuideCard) []string {
	if c == nil {
		return nil
	}
	names := make([]string, 0, len(c.Types))
	for _, t := range c.Types {
		names = append(names, t.Title)
	}
	return names
}
