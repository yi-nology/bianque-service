// 会话产物服务（批次八十六，spec docs/COMPETENCE_UPLIFT_SPEC §5，对标 CubePlex
// artifacts 版本化交付物）：报告导出/脚本/数据件/显式登记的工具产物作为版本化
// 交付物挂在会话下——同 (session, kind, title) 即同一产物，重复登记追加版本
// （seq 单调递增），内容内联（文本类，256KB 上限）。登记即发布 artifact_registered
// 事件（时间线产物卡 + SSE 实时）。可见性随会话（handler 走 sessGuard/CanView）。
package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"gorm.io/gorm"

	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
)

// 产物口径：种类白名单、内容上限、登记原因。
const (
	artifactContentMax = 256 * 1024
	artifactTitleMax   = 128

	ArtifactKindScript = "script"
	ArtifactKindReport = "report"
	ArtifactKindData   = "data"
	ArtifactKindFile   = "file"
)

var artifactKinds = map[string]bool{
	ArtifactKindScript: true, ArtifactKindReport: true,
	ArtifactKindData: true, ArtifactKindFile: true,
}

// 登记原因（可溯源；不强制白名单——集成方自定义原因也允许，前 32 字截断）。
const (
	ArtifactReasonExport = "export" // 报告卡一键导出
	ArtifactReasonManual = "manual" // 管理面/操作者登记
	ArtifactReasonTool   = "tool"   // 工具/链执行产物登记
)

type ArtifactSvc struct {
	db  *gorm.DB
	pub func(sessionID, caseID string, payload map[string]any) // 事件发布缝（run.go 接 bus+落库）
}

func NewArtifactSvc(db *gorm.DB) *ArtifactSvc {
	return &ArtifactSvc{db: db}
}

// SetPublisher 接事件发布缝（run.go 装配 scheduler 侧 pub 闭包；nil=不发布，仅落库）。
func (s *ArtifactSvc) SetPublisher(fn func(sessionID, caseID string, payload map[string]any)) {
	s.pub = fn
}

// RegisterInput 登记入参（handler 从 IDL 平移）。
type RegisterInput struct {
	SessionID string
	Kind      string
	Title     string
	MimeType  string
	Content   string
	Reason    string
	Creator   string
}

// ArtifactVersionMeta 版本元数据（视图/事件 payload 共用）。
type ArtifactVersionMeta struct {
	Seq       int    `json:"seq"`
	MimeType  string `json:"mime_type,omitempty"`
	Size      int    `json:"size"`
	Reason    string `json:"reason,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

// Register 登记（或追加版本）：校验 → 会话存在性 → 找或建产物头 → 追加版本 →
// 发布事件。返回 (产物公开 ID, 版本号)。
func (s *ArtifactSvc) Register(ctx context.Context, in RegisterInput) (string, int, error) {
	in.Kind = strings.TrimSpace(in.Kind)
	if !artifactKinds[in.Kind] {
		return "", 0, ekiterrors.NewBadRequestError(
			fmt.Sprintf("kind 非法（script|report|data|file）: %q", in.Kind))
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		return "", 0, ekiterrors.NewBadRequestError("title 必填")
	}
	if len([]rune(in.Title)) > artifactTitleMax {
		return "", 0, ekiterrors.NewBadRequestError(fmt.Sprintf("title 过长（≤%d 字）", artifactTitleMax))
	}
	if in.Content == "" {
		return "", 0, ekiterrors.NewBadRequestError("content 必填（文本类产物内联存储）")
	}
	if len(in.Content) > artifactContentMax {
		return "", 0, ekiterrors.NewBadRequestError(
			fmt.Sprintf("content 超限（%d 字节 > 上限 %d）", len(in.Content), artifactContentMax))
	}
	in.MimeType = normalizeArtifactMime(in.MimeType, in.Kind)
	sess, err := repo.GetSession(ctx, s.db, in.SessionID)
	if err != nil {
		return "", 0, err
	}
	head, _, err := repo.UpsertArtifact(ctx, s.db, &model.Artifact{
		ArtifactID: newArtifactID(), SessionID: sess.SessionID, CaseID: sess.CaseID,
		Kind: in.Kind, Title: in.Title, CreatedBy: in.Creator,
	})
	if err != nil {
		return "", 0, err
	}
	v := &model.ArtifactVersion{
		MimeType: in.MimeType, Size: len(in.Content), Content: in.Content,
		Reason: truncateReason(in.Reason), Creator: in.Creator, CreatedAt: time.Now(),
	}
	if err := repo.AppendArtifactVersion(ctx, s.db, head.ID, v); err != nil {
		return "", 0, err
	}
	if s.pub != nil {
		s.pub(sess.SessionID, sess.CaseID, map[string]any{
			"artifact_id": head.ArtifactID, "kind": head.Kind, "title": head.Title,
			"seq": v.Seq, "mime_type": v.MimeType, "size": v.Size, "reason": v.Reason,
		})
	}
	return head.ArtifactID, v.Seq, nil
}

// ArtifactView 聚合视图（头+版本元数据列表，最新在前；不含内容体）。
type ArtifactView struct {
	ArtifactID string                `json:"artifact_id"`
	Kind       string                `json:"kind"`
	Title      string                `json:"title"`
	LatestSeq  int                   `json:"latest_seq"`
	CreatedBy  string                `json:"created_by,omitempty"`
	CreatedAt  string                `json:"created_at,omitempty"`
	Versions   []ArtifactVersionMeta `json:"versions"`
}

// List 会话产物聚合视图。
func (s *ArtifactSvc) List(ctx context.Context, sessionID string) ([]ArtifactView, error) {
	heads, versions, err := repo.ListArtifactsWithVersions(ctx, s.db, sessionID)
	if err != nil {
		return nil, err
	}
	byArtifact := map[string][]ArtifactVersionMeta{}
	for _, v := range versions {
		byArtifact[v.ArtifactID] = append(byArtifact[v.ArtifactID], ArtifactVersionMeta{
			Seq: v.Seq, MimeType: v.MimeType, Size: v.Size, Reason: v.Reason,
			CreatedAt: v.CreatedAt.Format(time.RFC3339),
		})
	}
	out := make([]ArtifactView, 0, len(heads))
	for _, h := range heads {
		out = append(out, ArtifactView{
			ArtifactID: h.ArtifactID, Kind: h.Kind, Title: h.Title,
			LatestSeq: h.LatestSeq, CreatedBy: h.CreatedBy,
			CreatedAt: h.CreatedAt.Format(time.RFC3339),
			Versions:  byArtifact[h.ArtifactID],
		})
	}
	return out, nil
}

// ArtifactContent 版本内容（下载/预览取数）。
type ArtifactContent struct {
	ArtifactID string
	SessionID  string
	Kind       string
	Title      string
	Seq        int
	MimeType   string
	Content    string
}

// OpenVersion 取版本内容（seq 0=最新）；产物不存在 404。
func (s *ArtifactSvc) OpenVersion(ctx context.Context, artifactID string, seq int) (*ArtifactContent, error) {
	head, err := repo.GetArtifact(ctx, s.db, artifactID)
	if err != nil {
		return nil, err
	}
	if head == nil {
		return nil, ekiterrors.NewNotFoundError("产物不存在")
	}
	v, err := repo.GetArtifactVersion(ctx, s.db, artifactID, seq)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, ekiterrors.NewNotFoundError(fmt.Sprintf("版本不存在: %s#%d", artifactID, seq))
	}
	return &ArtifactContent{
		ArtifactID: head.ArtifactID, SessionID: head.SessionID, Kind: head.Kind,
		Title: head.Title, Seq: v.Seq, MimeType: v.MimeType, Content: v.Content,
	}, nil
}

// normalizeArtifactMime 客户端 mime 优先（限文本族白名单），否则按种类给缺省。
func normalizeArtifactMime(declared, kind string) string {
	switch {
	case strings.HasPrefix(declared, "text/"),
		declared == "application/json", declared == "application/yaml", declared == "application/xml":
		return declared
	case kind == ArtifactKindReport:
		return "text/markdown"
	case kind == ArtifactKindScript:
		return "text/x-script"
	default:
		return "text/plain"
	}
}

func truncateReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return ArtifactReasonManual
	}
	if len(reason) > 32 {
		return reason[:32]
	}
	return reason
}

// newArtifactID 32 hex 随机（公开 ID）。
func newArtifactID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("产物 ID 熵源不可用: " + err.Error())
	}
	return hex.EncodeToString(b)
}
