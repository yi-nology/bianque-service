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
package flow

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/oagentkit/textx/textutil"
	"github.com/yi-nology/agent-harness/protocol"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"

	ekituidgen "github.com/oekit/kitx/uidgen"
)

// artifactNotePrefix 产物登记号在报告里的**结构化前缀**（批次四百二十一）。
//
// ⭐ 为什么要结构化：artifact id 需要在**续跑**时回到变量池（`output.artifact_id`），
// 而续跑只复用「报告 JSON」⇒ id 必须在报告里有承载面。此前它只出现在
// `artifact_note` 的**散文**里（「；完整原文见产物 xxx」）⇒ 要取回来只能解析散文
// （脆：文案一改就断）。
// ⇒ 改为**固定前缀 + 散文**：前缀是机器可解析的契约，散文仍给人读。
// 写入与解析在**同一对函数**里（artifactNoteOf / artifactIDFromNote）⇒ 不会分叉。
const artifactNotePrefix = "[artifact_id="

// artifactNoteOf 产物登记说明（写入侧）。
//
// 三种形态：未落库 / 截断 / 完整。带 id 时**前置结构化前缀**（供续跑回填解析），
// 其后仍是给人读的散文（既有文案逐字不变 ⇒ 报告观感零变化）。
func artifactNoteOf(aid string, truncated bool, err error) string {
	switch {
	case err != nil:
		return "；原文未落库（产物登记失败）"
	case truncated:
		return fmt.Sprintf("；原文超长已截断并落产物 %s%s", aid, artifactNotePrefix+aid+"]")
	default:
		return fmt.Sprintf("；完整原文见产物 %s%s", aid, artifactNotePrefix+aid+"]")
	}
}

// artifactIDFromNote 从产物说明里取回登记号（解析侧；空串=无/未落库）。
//
// ⭐ 只认本包的固定前缀（不解析散文）⇒ 文案调整不会误伤。
func artifactIDFromNote(note string) string {
	i := strings.Index(note, artifactNotePrefix)
	if i < 0 {
		return ""
	}
	rest := note[i+len(artifactNotePrefix):]
	j := strings.Index(rest, "]")
	if j < 0 {
		return ""
	}
	return rest[:j]
}

// artifactIDFromReport 从报告的证据解释里取回产物登记号（续跑回填用）。
func artifactIDFromReport(rep *protocol.Report) string {
	if rep == nil {
		return ""
	}
	for _, ev := range rep.Evidence {
		if aid := artifactIDFromNote(ev.Interpretation); aid != "" {
			return aid
		}
	}
	return ""
}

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
func (e *Engine) persistToolArtifact(ctx context.Context, sess *model.Session, seq int, tool, text string) (string, bool, error) {
	if text == "" {
		return "", false, nil
	}
	content, truncated := textutil.TruncBytes(text, toolArtifactContentMax)
	title := fmt.Sprintf("链采集原文 %s #%d", tool, seq)
	head, _, err := repo.UpsertArtifact(ctx, e.c.Deps().DB, &model.Artifact{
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
	if err := repo.AppendArtifactVersion(ctx, e.c.Deps().DB, head.ID, v); err != nil {
		return "", truncated, err
	}
	return head.ArtifactID, truncated, nil
}

// 截断实现交给上游（批次三百八十九）：字节预算截断的**口径单源**是
// `oagentkit/textx/textutil.TruncBytes`（rune 对齐：预算落点切进多字节字符时
// 回退到 RuneStart 边界，不产生非法 UTF-8 尾字节）。
//
// 本仓原先自写一份逐字节回退的 `truncateUTF8Bytes`——语义与上游一致，但
// **负预算会 panic**（`s[:max]` 负下标），而上游按「全部截断」处理（返回空串，
// 不 panic）。同一语义的第二副本 + 一个 panic 面 ⇒ 交给上游。
//
// 保留为**薄壳**（判据钉的是行为：字节预算 ≤ N、结果仍是合法 UTF-8、真发生了
// 截断——不是实现细节）。
func truncateUTF8Bytes(s string, max int) (string, bool) {
	return textutil.TruncBytes(s, max)
}
