// 会话附件服务（批次八十三，spec docs/COMPETENCE_UPLIFT_SPEC.md §2，对标 CubePlex
// 聊天附件面）：先传后绑——上传即落盘落库（未绑定行启动清扫），创建/注入请求带
// file_ids 完成绑定；文本类内容由 scheduler 按轮消费注入 LLM（路由词表只见原始
// 输入，不受附件污染——与跨轮历史同纪律）。图片/二进制存盘可下载，kind=image 为
// 视觉通道（MultiContent 管道）预留语义，本批仅「存盘+报名字」。
package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"gorm.io/gorm"

	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
)

// textExts 文本类扩展名（注入 LLM 的判定面，白名单制——运维主载荷日志/配置/结构化
// 数据全覆盖；新增品类在此登记）。图像类单独列出，其余一律 binary。
var (
	textExts = map[string]bool{
		".log": true, ".txt": true, ".md": true, ".json": true, ".yaml": true,
		".yml": true, ".xml": true, ".csv": true, ".tsv": true, ".ini": true,
		".conf": true, ".cfg": true, ".toml": true, ".env": true, ".properties": true,
		".sh": true, ".bash": true, ".py": true, ".go": true, ".js": true, ".ts": true,
		".sql": true, ".service": true, ".yaml.orig": true, ".list": true, ".out": true,
		".j2": true, ".tf": true, ".hpp": true, ".h": true, ".c": true, ".cpp": true,
		".java": true, ".rb": true, ".php": true, ".rs": true, ".pem": true, ".crt": true,
	}
	imageExts = map[string]bool{
		".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true,
	}
	// unsafeNameRe 文件名里的路径分隔/控制字符兜底（含 Windows 盘符与 ..）。
	unsafeNameRe = regexp.MustCompile(`[\\/]+|\.\.+|[\x00-\x1f]`)
)

// AttachmentConfig 装配参数（run.go 从 conf 翻译，service 不上溯 conf——依赖方向红线）。
type AttachmentConfig struct {
	Dir            string // 落盘根
	MaxFileBytes   int64
	MaxFiles       int  // 单条消息附件数上限
	InjectMaxBytes int  // 单附件注入 LLM 的文本上限
	Enabled        bool // 总闸（false=上传/绑定一律拒绝，存量语义零变化）
}

type AttachmentSvc struct {
	db  *gorm.DB
	cfg AttachmentConfig
}

func NewAttachmentSvc(db *gorm.DB, cfg AttachmentConfig) *AttachmentSvc {
	return &AttachmentSvc{db: db, cfg: cfg}
}

// Save 上传：校验限额 → sanitize 文件名 → 判 kind → 生成 file_id → 落盘（temp+rename
// 半写不留脏）→ 落库。size 以实际写入为准（声明的 Content-Length 不可信）。
func (s *AttachmentSvc) Save(ctx context.Context, filename, mimeType, creator string, r io.Reader) (*model.Attachment, error) {
	if !s.cfg.Enabled {
		return nil, ekiterrors.NewForbiddenError("附件面未启用（attachments.enabled=false）")
	}
	name := SanitizeFilename(filename)
	if name == "" {
		return nil, ekiterrors.NewBadRequestError("附件文件名非法")
	}
	if s.cfg.MaxFileBytes > 0 {
		r = io.LimitReader(r, s.cfg.MaxFileBytes+1)
	}
	fileID := newFileID()
	rel := fmt.Sprintf("%s__%s", fileID, name)
	abs := filepath.Join(s.cfg.Dir, rel)
	if err := os.MkdirAll(s.cfg.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("附件目录创建失败: %w", err)
	}
	f, err := os.CreateTemp(s.cfg.Dir, "upload-*")
	if err != nil {
		return nil, fmt.Errorf("附件暂存失败: %w", err)
	}
	tmpName := f.Name()
	defer os.Remove(tmpName) // rename 成功后 no-op
	n, err := io.Copy(f, r)
	closeErr := f.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, fmt.Errorf("附件写入失败: %w", err)
	}
	if s.cfg.MaxFileBytes > 0 && n > s.cfg.MaxFileBytes {
		return nil, ekiterrors.NewBadRequestError(
			fmt.Sprintf("附件超过单文件上限 %d MB", s.cfg.MaxFileBytes/1024/1024))
	}
	att := &model.Attachment{
		FileID:   fileID,
		Creator:  creator,
		Filename: name,
		MimeType: mimeByExt(name, mimeType),
		Kind:     KindByExt(name),
		Size:     n,
		Path:     rel,
	}
	if err := os.Rename(tmpName, abs); err != nil {
		return nil, fmt.Errorf("附件落盘失败: %w", err)
	}
	if err := repo.CreateAttachment(ctx, s.db, att); err != nil {
		_ = os.Remove(abs) // 库写失败不留孤儿文件
		return nil, err
	}
	return att, nil
}

// Bind 绑定 file_ids 到会话：归属（creator 本人或 admin）、单消息条数、重复绑定
// 三道校验；返回绑定行（供 PublishUserInput payload 与注入预览）。
func (s *AttachmentSvc) Bind(ctx context.Context, fileIDs []string, sessionID, creator string, isAdmin bool) ([]model.Attachment, error) {
	if len(fileIDs) == 0 {
		return nil, nil
	}
	if !s.cfg.Enabled {
		return nil, ekiterrors.NewForbiddenError("附件面未启用（attachments.enabled=false）")
	}
	if s.cfg.MaxFiles > 0 && len(fileIDs) > s.cfg.MaxFiles {
		return nil, ekiterrors.NewBadRequestError(
			fmt.Sprintf("单条消息附件最多 %d 个（收到 %d 个）", s.cfg.MaxFiles, len(fileIDs)))
	}
	seen := make(map[string]bool, len(fileIDs))
	rows := make([]model.Attachment, 0, len(fileIDs))
	for _, id := range fileIDs {
		if seen[id] {
			return nil, ekiterrors.NewBadRequestError(fmt.Sprintf("附件重复引用: %s", id))
		}
		seen[id] = true
		row, err := repo.GetAttachment(ctx, s.db, id)
		if err != nil {
			return nil, err
		}
		if row == nil {
			return nil, ekiterrors.NewNotFoundError(fmt.Sprintf("附件不存在: %s", id))
		}
		if !isAdmin && row.Creator != creator {
			return nil, ekiterrors.NewForbiddenError(fmt.Sprintf("附件 %s 不属于当前用户", row.Filename))
		}
		if row.SessionID != "" && row.SessionID != sessionID {
			return nil, ekiterrors.NewBadRequestError(fmt.Sprintf("附件 %s 已绑定其他会话", row.Filename))
		}
		rows = append(rows, *row)
	}
	if err := repo.BindAttachments(ctx, s.db, fileIDs, sessionID); err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].SessionID = sessionID
	}
	return rows, nil
}

// AttachmentMeta 事件 payload 的附件元数据（时间线芯片渲染源）。
type AttachmentMeta struct {
	FileID   string `json:"file_id"`
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
	MimeType string `json:"mime_type,omitempty"`
	Kind     string `json:"kind,omitempty"`
}

// MetasOf 行 → 事件元数据。
func MetasOf(rows []model.Attachment) []AttachmentMeta {
	if len(rows) == 0 {
		return nil
	}
	out := make([]AttachmentMeta, 0, len(rows))
	for _, r := range rows {
		out = append(out, AttachmentMeta{
			FileID: r.FileID, Filename: r.Filename, Size: r.Size,
			MimeType: r.MimeType, Kind: r.Kind,
		})
	}
	return out
}

// ConsumeForRound 取会话待消费附件并渲染注入块（本轮 HandleTask 调用一次）：
// 渲染后即标 consumed——同批附件不重复注入后续轮；失败不阻断编排（附件缺失
// 只降级，不让会话挂掉）。块内文件读盘失败该条降级为「内容不可读」占位。
func (s *AttachmentSvc) ConsumeForRound(ctx context.Context, sessionID string) (string, error) {
	rows, err := repo.ListUnconsumedAttachments(ctx, s.db, sessionID)
	if err != nil || len(rows) == 0 {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "【用户附件】共 %d 个：", len(rows))
	for i, r := range rows {
		b.WriteString("\n─ 附件 " + r.Filename + "（" + r.MimeType + "，" + humanSize(r.Size) + "）")
		if r.Kind == KindText {
			b.WriteString("：\n```\n")
			b.WriteString(s.readCapped(r.Path, s.cfg.InjectMaxBytes))
			b.WriteString("\n```")
		} else {
			b.WriteString("：二进制内容不内联")
			if r.Kind == KindImage {
				b.WriteString("（图片，暂无法直接查看，可依据文件名与上下文推断用途）")
			}
		}
		if i == len(rows)-1 {
			b.WriteString("\n")
		}
	}
	ids := make([]uint64, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	if err := repo.MarkAttachmentsConsumed(ctx, s.db, ids); err != nil {
		return "", err
	}
	return b.String(), nil
}

// readCapped 读文本附件内容，超 inject 上限截断并标注。
func (s *AttachmentSvc) readCapped(relPath string, capBytes int) string {
	f, err := os.Open(filepath.Join(s.cfg.Dir, relPath))
	if err != nil {
		return "（内容读取失败：" + err.Error() + "）"
	}
	defer f.Close()
	if capBytes <= 0 {
		capBytes = 48 * 1024
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(capBytes)+1))
	if err != nil {
		return "（内容读取失败：" + err.Error() + "）"
	}
	if int64(len(data)) > int64(capBytes) {
		return string(data[:capBytes]) + "\n…（已截断，完整文件可通过平台下载）"
	}
	return string(data)
}

// OpenForDownload 下载取数：归属=creator 本人或 admin，否则 404（不泄露存在性）。
// 返回打开的文件与展示名，调用方负责 Close 与 Content-Disposition。
func (s *AttachmentSvc) OpenForDownload(ctx context.Context, fileID, creator string, isAdmin bool) (*os.File, string, error) {
	row, err := repo.GetAttachment(ctx, s.db, fileID)
	if err != nil {
		return nil, "", err
	}
	if row == nil || (!isAdmin && row.Creator != creator) {
		return nil, "", ekiterrors.NewNotFoundError("文件不存在")
	}
	f, err := os.Open(filepath.Join(s.cfg.Dir, row.Path))
	if err != nil {
		return nil, "", fmt.Errorf("附件读取失败: %w", err)
	}
	return f, row.Filename, nil
}

// SweepUnbound 清扫超期未绑定附件（启动调用；库行与盘上文件都清）。
func (s *AttachmentSvc) SweepUnbound(ctx context.Context, retention time.Duration) (int, error) {
	if retention <= 0 {
		retention = 24 * time.Hour
	}
	rows, err := repo.ListStaleUnboundAttachments(ctx, s.db, time.Now().Add(-retention))
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range rows {
		if _, err := repo.DeleteAttachmentByID(ctx, s.db, r.FileID); err == nil {
			_ = os.Remove(filepath.Join(s.cfg.Dir, r.Path))
			n++
		}
	}
	return n, nil
}

// UnconsumedRows 会话待消费附件行（QueuePromote 元数据补发用）。
func (s *AttachmentSvc) UnconsumedRows(ctx context.Context, sessionID string) ([]model.Attachment, error) {
	return repo.ListUnconsumedAttachments(ctx, s.db, sessionID)
}

// MarkAllConsumed 静默消费全部待消费附件（取消结算路径：作废的排队文本不进下一轮，
// 其附件也不得在后续轮被静默注入——语义对齐）。
func (s *AttachmentSvc) MarkAllConsumed(ctx context.Context, sessionID string) error {
	rows, err := repo.ListUnconsumedAttachments(ctx, s.db, sessionID)
	if err != nil || len(rows) == 0 {
		return err
	}
	ids := make([]uint64, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return repo.MarkAttachmentsConsumed(ctx, s.db, ids)
}

// DeleteForSession 会话硬删级联（DeleteSessionCascade 后调用）。
func (s *AttachmentSvc) DeleteForSession(ctx context.Context, sessionID string) error {
	rows, err := repo.DeleteAttachments(ctx, s.db, sessionID)
	if err != nil {
		return err
	}
	for _, r := range rows {
		_ = os.Remove(filepath.Join(s.cfg.Dir, r.Path))
	}
	return nil
}

// ── 纯函数（单测钉点）──

// 附件 kind 常量。
const (
	KindText   = "text"
	KindImage  = "image"
	KindBinary = "binary"
)

// KindByExt 扩展名判 kind（白名单制）。
func KindByExt(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return KindImage
	}
	if textExts[strings.ToLower(path.Ext(name))] {
		return KindText
	}
	return KindBinary
}

// mimeByExt 客户端 mime 优先（限 text//image/ 前缀防伪造怪值），否则按扩展名猜。
func mimeByExt(name, declared string) string {
	if strings.HasPrefix(declared, "text/") || strings.HasPrefix(declared, "image/") ||
		declared == "application/json" || declared == "application/yaml" {
		return declared
	}
	if m := mime.TypeByExtension(strings.ToLower(path.Ext(name))); m != "" {
		return m
	}
	switch KindByExt(name) {
	case KindImage:
		return "image/" + strings.TrimPrefix(strings.ToLower(path.Ext(name)), ".")
	case KindText:
		return "text/plain; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}

// SanitizeFilename 文件名兜底清洗：取 base、剥路径/盘符/控制字符/连续点，超长截断
// 保留扩展名；空结果回退「attachment」。
func SanitizeFilename(name string) string {
	name = strings.TrimSpace(name)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = unsafeNameRe.ReplaceAllString(name, "_")
	if name == "" || name == "_" {
		return "attachment"
	}
	if len(name) > 200 {
		ext := path.Ext(name)
		name = name[:200-len(ext)] + ext
	}
	return name
}

// humanSize 人读体积（注入块与前端芯片同口径）。
func humanSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%dB", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1fKB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1fMB", float64(n)/1024/1024)
	}
}

// newFileID 32 hex 随机（公开 ID 不含用户语义）。
func newFileID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("附件 fileID 熵源不可用: " + err.Error())
	}
	return hex.EncodeToString(b)
}
