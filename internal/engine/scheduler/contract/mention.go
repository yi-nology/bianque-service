package contract

// mention.go -- @ 引用标记的单源解析器（M1b-2，service issue #17；spec
// section 0.3.5A 定性）：用户输入中的结构化标记 [@type:name] 在轮次启动时
// 解析、按类型检索资源内容、以注入块拼进 LLM 面（flowInput）——路由面仍用
// 原始输入（与附件块同纪律：技能/文档名不参与路由判定）。
//
// 词表（闭集）：skill=技能全文（Library.Get）；knowledge=知识检索（rag
// topK）；file=会话附件文本（Bind 过的本会话附件按 file_id）。**专家不在词表**：
// @专家=运行中钉扎快捷面（既有语义，批次二百五十五），不走消息标记——两义
// 共用一个 @ 符号会打架，见 spec 0.3.5A。
//
// fail-open 口径：不合法形态（未知 type/空 name）**不解析**，原样透传——
// 标记是只读增强面，解析失败永不阻断编排。

import (
	"context"
	"regexp"
	"strings"
)

// MentionRef 一个已解析的引用标记。
type MentionRef struct {
	Type string // skill | knowledge | file（闭集，见 MentionTypes）
	Name string // 标记名段（非空；前后空白已裁）
}

// MentionTypes 标记类型词表（闭集）。新增类型=扩表+宿主 Resolve 适配+本注释同步。
var MentionTypes = map[string]bool{
	"skill":     true,
	"knowledge": true,
	"file":      true,
}

// mentionRe [@type:name] 标记形态：type 必须是词表成员（解析即校验）；
// name 段不允许 [ ]（与标记定界符冲突）与换行。
var mentionRe = regexp.MustCompile(`\[@(skill|knowledge|file):([^\[\]\r\n]+)\]`)

// ParseMentions 解析输入中的全部引用标记（按出现序；同类同名的重复标记按
// 出现序各自保留，去重由渲染层负责）。
func ParseMentions(input string) []MentionRef {
	if !strings.Contains(input, "[@") {
		return nil
	}
	ms := mentionRe.FindAllStringSubmatch(input, -1)
	if len(ms) == 0 {
		return nil
	}
	out := make([]MentionRef, 0, len(ms))
	for _, m := range ms {
		name := strings.TrimSpace(m[2])
		if name == "" {
			continue // [@skill:] 空名段：不合法，原文透传（fail-open）
		}
		out = append(out, MentionRef{Type: m[1], Name: name})
	}
	return out
}

// MentionResolver 宿主检索渲染面（nil=关闭，注入面整体不启用）。单个 ref
// 的检索失败由实现降级为占位文案，不返回错误阻断编排。
type MentionResolver interface {
	// Resolve 取单个引用的资源内容（已渲染为可拼块的文本；含类型头行）。
	Resolve(ctx context.Context, sessionID string, ref MentionRef) (string, error)
	// RenderBlock 整输入解析+渲染：无标记=空串；单 ref 失败=占位行（不阻断）。
	RenderBlock(ctx context.Context, sessionID, input string) string
}
