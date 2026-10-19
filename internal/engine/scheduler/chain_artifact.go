// 链 tool 节点采集原文落库（会话产物 artifact）。
//
// 为什么要有这一层（易用性缺口 P1）：链 tool 节点此前只把采集原文**截断**后
// 进报告（400/600 字符，截断点还常常切在 JSON 中间）。后果是双重的：
//  1. 运维在报告里看到半截 JSON——既判断不出「到底哪一项异常」，也没法复算；
//  2. 全文根本没进过库（bq_artifact 0 行），事后无法审计、无法二次分析、
//     无法在专家复核时回看原貌。
//
// 分层口径（本层的核心约定）：
//   - **证据层**（本文件）：原文完整落 bq_artifact / bq_artifact_version，一个
//     工具节点一份产物（同名工具重复执行 → 追加版本）。
//   - **渲染层**（报告体）：仍是截断形态，给人看的那一份，形态不变（前端、
//     报告模板、既有断言都不受影响）。
//
// 落库失败**不让节点失败**：采集本身已经成功，产物登记是附加动作，失败只记
// warn + 在证据解释里注明「原文未落库」——不静默（静默会让「有原文」与
// 「没原文」在报告上看起来一样）。
package scheduler

import (
	"context"
	"fmt"
	"time"
	"unicode/utf8"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"

	ekituidgen "github.com/oekit/kitx/uidgen"
)

// toolArtifactContentMax 采集原文入库上限（字节）。与产物面 artifactContentMax
// 同档（256KB）；超限按字节截断并回退到合法 UTF-8 边界，截断事实写进产物
// reason（不静默丢尾）。
const toolArtifactContentMax = 256 * 1024

// persistToolArtifact 采集原文落会话产物：找或建产物头（session+kind+title
// 同源）→ 追加版本（内容=完整原文）→ 返回 (artifact_id, 是否截断, 错误)。
//
// title 带节点序号：链上同名工具的多次采集是**不同产物**（各自一份完整原文），
// 而不是同一产物的多个版本——版本语义留给「同一产物被重做」的场景，混用会让
// 「取最新一版」变成「取最后一次采集」，误以为是全量。
func (e *flowEngine) persistToolArtifact(ctx context.Context, sess *model.Session, seq int, tool, text string) (string, bool, error) {
	if text == "" {
		return "", false, nil
	}
	content, truncated := truncateUTF8Bytes(text, toolArtifactContentMax)
	title := fmt.Sprintf("链采集原文 %s #%d", tool, seq)
	head, _, err := repo.UpsertArtifact(ctx, e.c.d().DB, &model.Artifact{
		ArtifactID: ekituidgen.RandomHex(16),
		SessionID:  sess.SessionID,
		CaseID:     sess.CaseID,
		Kind:       "data",
		Title:      title,
		CreatedBy:  sess.Creator,
	})
	if err != nil {
		return "", truncated, err
	}
	reason := "tool"
	if truncated {
		reason = "tool:truncated" // 超限截断——留痕，不静默丢尾
	}
	v := &model.ArtifactVersion{
		MimeType:  "text/plain",
		Size:      len(content),
		Content:   content,
		Reason:    reason,
		Creator:   sess.Creator,
		CreatedAt: time.Now(),
	}
	if err := repo.AppendArtifactVersion(ctx, e.c.d().DB, head.ID, v); err != nil {
		return "", truncated, err
	}
	return head.ArtifactID, truncated, nil
}

// truncateUTF8Bytes 按字节上限截断，返回 (截断后内容, 是否发生截断)。截断点
// 回退到合法 UTF-8 边界（避免半个多字节字符进库导致内容不可解析）。
func truncateUTF8Bytes(s string, max int) (string, bool) {
	if len(s) <= max {
		return s, false
	}
	b := s[:max]
	for len(b) > 0 && !utf8.ValidString(b) {
		b = b[:len(b)-1]
	}
	return b, true
}
