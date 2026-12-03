// Package fsutil 文件系统通用原语（批598 从 internal/service/plugin 下沉）：
//
//	插件运行时安装（stagePack）与 bq-markettool CLI（install 的 staging 拷贝）
//	此前的两份同构 WalkDir 拷贝曾于 2026-10-03 收敛到 service.CopyDir 单源——
//	但单源落点选在了 service 门面，markettool 因此反向 import service。批598
//	市场后端要求 service/plugin → markettool（市场目录/安装的服务面），而
//	service 门面再导出 plugin ⇒ 再引回去就是 import cycle。破环手法=把横切的
//	通用件下沉到公共叶层（AGENTS「拆包时把横切的东西下沉到公共层」同款），
//	两侧改引 fsutil，markettool 与 service 之间的反向边随之消失。
package fsutil

import (
	"os"
	"path/filepath"
)

// CopyDir 递归拷贝目录树（单源：插件运行时安装与 bq-markettool install CLI 共用）。
// skip 非 nil 时按文件名跳过（macOS .DS_Store / .git 等垃圾文件）；目录结构原样重建。
func CopyDir(src, dst string, skip func(name string) bool) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if skip != nil && skip(d.Name()) {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}
