package plugin

// plugin_upload.go 按值上传安装面（批次一百四十，G1 行业对标）：插件 API 原有
// install/upgrade 走「同机路径传引用」（stagePack 只 os.Stat），远端/容器部署装包=
// 先拷文件进宿主。这里补 multipart zip 直传通道——**独立文件定义 PluginSvc 方法，
// 不动 plugin_svc.go**（该文件有并行批次悬置 diff，git add 文件级会卷入）。
//
// 语义：落 _staging 临时 zip 后完全复用既有 Install/Upgrade 原子管线（结构校验+
// reload+失败回滚+登记+core 接管闸门），上传通道只负责「字节→临时 zip」一跳。
// 上限与行业安装器同口径（OpenOcta 50MB；领域包 zip 远小于此）。

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"
)

// installMaxUpload 上传 zip 字节上限（50MB）。
const installMaxUpload = 50 << 20

// InstallUpload zip 直传安装：读 r（预期 size 字节）落临时 zip 后走 Install。
// expectedFingerprint：供应链完整性期望值（批次四百三十八；空=TOFU 语义不变）。
func (s *PluginSvc) InstallUpload(ctx context.Context, r io.Reader, size int64, expectedFingerprint string, allowMissingDeps, allowDestructiveTools bool, operator string) (*PluginAdminView, error) {
	path, cleanup, err := s.stageUpload(r, size)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	return s.Install(ctx, path, expectedFingerprint, allowMissingDeps, allowDestructiveTools, operator)
}

// UpgradeUpload zip 直传升级：同 InstallUpload，走 Upgrade（core 接管闸门在 Upgrade 内）。
func (s *PluginSvc) UpgradeUpload(ctx context.Context, name string, r io.Reader, size int64, expectedFingerprint string, allowMissingDeps, allowDestructiveTools bool, operator string) (*PluginAdminView, error) {
	path, cleanup, err := s.stageUpload(r, size)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	return s.Upgrade(ctx, name, path, expectedFingerprint, allowMissingDeps, allowDestructiveTools, operator)
}

// stageUpload 把上传字节落 _staging/upload-<ts>.zip。size>0 时先拒绝超限请求；
// 实际落盘字节数再核一次（Content-Length 可伪造，LimitReader 兜底）。
// size<0（未知长度）跳过预检，只靠落盘核数。
func (s *PluginSvc) stageUpload(r io.Reader, size int64) (string, func(), error) {
	if size > installMaxUpload {
		return "", nil, ekiterrors.Newf("上传 zip 超上限（%dMB）", installMaxUpload>>20)
	}
	stagingRoot := filepath.Join(s.expertsDir, "_staging")
	if err := os.MkdirAll(stagingRoot, 0o755); err != nil {
		return "", nil, err
	}
	tmp := filepath.Join(stagingRoot, fmt.Sprintf("upload-%d.zip", time.Now().UnixNano()))
	f, err := os.Create(tmp)
	if err != nil {
		return "", nil, err
	}
	written, err := io.Copy(f, io.LimitReader(r, installMaxUpload+1))
	closeErr := f.Close()
	if err != nil {
		os.Remove(tmp)
		return "", nil, ekiterrors.Wrap(err, "接收上传")
	}
	if closeErr != nil {
		os.Remove(tmp)
		return "", nil, closeErr
	}
	if written > installMaxUpload {
		os.Remove(tmp)
		return "", nil, ekiterrors.Newf("上传 zip 超上限（%dMB）", installMaxUpload>>20)
	}
	if written == 0 {
		os.Remove(tmp)
		return "", nil, ekiterrors.New("上传内容为空")
	}
	return tmp, func() { os.Remove(tmp) }, nil
}
