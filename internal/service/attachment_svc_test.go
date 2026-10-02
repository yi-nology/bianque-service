// 会话附件服务单测（批次八十三）：kind 判定/文件名清洗/上传限额/绑定校验/按轮消费
// 渲染/清扫与级联。内存 SQLite + t.TempDir 落盘，零外部依赖。
package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newAttTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Attachment{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func newAttSvc(t *testing.T) (*AttachmentSvc, string) {
	t.Helper()
	dir := t.TempDir()
	return NewAttachmentSvc(newAttTestDB(t), AttachmentConfig{
		Dir: dir, MaxFileBytes: 1024, MaxFiles: 2, InjectMaxBytes: 16, Enabled: true,
	}), dir
}

func TestKindByExt(t *testing.T) {
	cases := map[string]string{
		"app.log": KindText, "config.yaml": KindText, "dump.json": KindText,
		"a.PNG": KindImage, "photo.jpeg": KindImage,
		"core.bin": KindBinary, "noext": KindBinary, "run.exe": KindBinary,
	}
	for name, want := range cases {
		if got := KindByExt(name); got != want {
			t.Errorf("KindByExt(%q)=%q want %q", name, got, want)
		}
	}
}

func TestSanitizeFilename(t *testing.T) {
	cases := map[string]string{
		"../../etc/passwd":                "passwd",                          // 路径穿越剥 base
		`C:\Windows\evil.log`:             "evil.log",                        // Windows 路径
		"日志 文件.txt":                       "日志 文件.txt",                       // 正常中文名保留
		"..":                              "attachment",                      // 全点回退
		"":                                "attachment",                      // 空回退
		strings.Repeat("a", 300) + ".log": strings.Repeat("a", 196) + ".log", // 超长保扩展名
	}
	for in, want := range cases {
		if got := SanitizeFilename(in); got != want {
			t.Errorf("SanitizeFilename(%q…)=%q want %q", in[:min(20, len(in))], got, want)
		}
	}
}

func TestSaveLimitAndKind(t *testing.T) {
	svc, _ := newAttSvc(t)
	ctx := context.Background()

	att, err := svc.Save(ctx, "app.log", "text/plain", "user-a", strings.NewReader(strings.Repeat("x", 2000)))
	if err == nil {
		t.Fatalf("超限应拒绝，得到 %+v", att)
	}
	att, err = svc.Save(ctx, "app.log", "", "user-a", strings.NewReader("hello log"))
	if err != nil {
		t.Fatalf("保存失败: %v", err)
	}
	if att.Kind != KindText || att.Size != 9 || att.MimeType == "" {
		t.Errorf("元数据不符: kind=%s size=%d mime=%s", att.Kind, att.Size, att.MimeType)
	}
	// 落盘存在且路径在受管目录内
	if _, err := os.Stat(filepath.Join(svc.cfg.Dir, att.Path)); err != nil {
		t.Errorf("文件未落盘: %v", err)
	}

	// 总闸关闭拒绝上传
	svc.cfg.Enabled = false
	if _, err := svc.Save(ctx, "a.txt", "", "u", strings.NewReader("x")); err == nil {
		t.Error("总闸关闭应 403")
	}
}

func TestBindAndConsume(t *testing.T) {
	svc, _ := newAttSvc(t)
	ctx := context.Background()

	a1, _ := svc.Save(ctx, "a.log", "", "user-a", strings.NewReader(strings.Repeat("X", 100)))
	a2, _ := svc.Save(ctx, "b.png", "", "user-a", strings.NewReader("PNGDATA"))
	a3, _ := svc.Save(ctx, "c.log", "", "user-b", strings.NewReader("CCC"))

	// 条数钳制
	if _, err := svc.Bind(ctx, []string{a1.FileID, a2.FileID, a3.FileID}, "sess-1", "user-a", false); err == nil {
		t.Error("超单消息条数应 400")
	}
	// 归属校验（非 admin 不能绑他人附件）
	if _, err := svc.Bind(ctx, []string{a3.FileID}, "sess-1", "user-a", false); err == nil {
		t.Error("绑定他人附件应 403")
	}
	// admin 可绑
	if _, err := svc.Bind(ctx, []string{a3.FileID}, "sess-1", "user-a", true); err != nil {
		t.Fatalf("admin 绑定失败: %v", err)
	}
	if _, err := svc.Bind(ctx, []string{a1.FileID, a2.FileID}, "sess-1", "user-a", false); err != nil {
		t.Fatalf("绑定失败: %v", err)
	}
	// 已绑定附件换会话拒绝
	if _, err := svc.Bind(ctx, []string{a1.FileID}, "sess-2", "user-a", false); err == nil {
		t.Error("已绑定附件换会话应 400")
	}
	// 已绑定再绑其他会话拒绝
	if _, err := svc.Bind(ctx, []string{a3.FileID}, "sess-2", "user-b", false); err == nil {
		t.Error("已绑定附件换会话应 400")
	}

	// 消费渲染：文本内联超限截断（inject 上限 16B，内容 100B）+ 图片不内联
	block, err := svc.ConsumeForRound(ctx, "sess-1")
	if err != nil || block == "" {
		t.Fatalf("消费失败: %v block=%q", err, block)
	}
	if !strings.Contains(block, "a.log") || !strings.Contains(block, "XXXX") {
		t.Errorf("文本附件未内联: %q", block)
	}
	if !strings.Contains(block, "已截断") {
		t.Errorf("超限未标注截断: %q", block)
	}
	if !strings.Contains(block, "b.png") || !strings.Contains(block, "二进制内容不内联") {
		t.Errorf("图片附件应为不内联占位: %q", block)
	}
	// 消费后不再重复注入
	if block2, err := svc.ConsumeForRound(ctx, "sess-1"); err != nil || block2 != "" {
		t.Errorf("已消费附件不应重复注入: %q %v", block2, err)
	}
}

func TestDownloadOwnershipAndCascade(t *testing.T) {
	svc, dir := newAttSvc(t)
	ctx := context.Background()

	a, _ := svc.Save(ctx, "secret.log", "", "user-a", strings.NewReader("top-secret"))
	if _, err := svc.Bind(ctx, []string{a.FileID}, "sess-9", "user-a", false); err != nil {
		t.Fatalf("绑定失败: %v", err)
	}

	if f, _, err := svc.OpenForDownload(ctx, a.FileID, "user-b", false); err == nil {
		f.Close()
		t.Error("他人下载应 404")
	}
	f, name, err := svc.OpenForDownload(ctx, a.FileID, "user-a", false)
	if err != nil {
		t.Fatalf("本人下载失败: %v", err)
	}
	if name != "secret.log" {
		t.Errorf("下载名不符: %s", name)
	}
	f.Close()
	// admin 豁免
	if f, _, err := svc.OpenForDownload(ctx, a.FileID, "user-b", true); err != nil {
		t.Errorf("admin 下载应放行: %v", err)
	} else {
		f.Close()
	}

	// 级联删除清文件
	if err := svc.DeleteForSession(ctx, "sess-9"); err != nil {
		t.Fatalf("级联删除失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, a.Path)); !os.IsNotExist(err) {
		t.Error("盘上文件未随会话删除")
	}
}

func TestSweepUnbound(t *testing.T) {
	svc, dir := newAttSvc(t)
	ctx := context.Background()

	stale, _ := svc.Save(ctx, "old.log", "", "user-a", strings.NewReader("old"))
	fresh, _ := svc.Save(ctx, "new.log", "", "user-a", strings.NewReader("new"))
	// 手工把 stale 行拨旧
	svc.db.Model(&model.Attachment{}).Where("file_id = ?", stale.FileID).
		Update("created_at", time.Now().Add(-48*time.Hour))

	n, err := svc.SweepUnbound(ctx, 24*time.Hour)
	if err != nil || n != 1 {
		t.Fatalf("清扫应回收 1 个: n=%d err=%v", n, err)
	}
	if _, err := os.Stat(filepath.Join(dir, stale.Path)); !os.IsNotExist(err) {
		t.Error("过期文件未清盘")
	}
	if _, err := os.Stat(filepath.Join(dir, fresh.Path)); err != nil {
		t.Error("未过期文件被误清")
	}
}
