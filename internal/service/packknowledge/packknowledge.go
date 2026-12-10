// Package packknowledge 把包内 knowledge/ 资产物化到全局知识库目录。
//
// 设计：包目录仍是内容唯一源；knowledge.packs/<pack>/ 是派生缓存（RAG 的
// local/milvus 两种后端都只扫 knowledge.dir）。安装/升级/启用 = 原子替换；
// 卸载/禁用 = 删除缓存并返回被删文件清单，供调用方清理向量索引。
package packknowledge

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"
)

// Sync 原子同步 <packDir>/knowledge → <knowledgeDir>/packs/<pack>/。
// 返回相对 knowledgeDir 的文档路径（slash），供 Milvus IndexFiles 增量消费。
func Sync(packDir, knowledgeDir, pack string) ([]string, error) {
	if pack == "" {
		return nil, ekiterrors.New("packknowledge: pack 为空")
	}
	if knowledgeDir == "" {
		return nil, ekiterrors.New("packknowledge: knowledgeDir 为空")
	}
	src := filepath.Join(packDir, "knowledge")
	info, err := os.Stat(src)
	if errors.Is(err, os.ErrNotExist) {
		// 升级后包不再携带 knowledge：清掉旧缓存。
		return Remove(knowledgeDir, pack)
	}
	if err != nil {
		return nil, ekiterrors.Wrapf(err, "packknowledge: 读取 %s", src)
	}
	if !info.IsDir() {
		return nil, ekiterrors.Newf("packknowledge: %s 不是目录", src)
	}
	dst := filepath.Join(knowledgeDir, "packs", pack)
	tmp := fmt.Sprintf("%s.tmp-%d", dst, time.Now().UnixNano())
	_ = os.RemoveAll(tmp)
	if err := copyDir(src, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return nil, err
	}
	if err := os.RemoveAll(dst); err != nil {
		_ = os.RemoveAll(tmp)
		return nil, ekiterrors.Wrapf(err, "packknowledge: 清理旧缓存 %s", dst)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		_ = os.RemoveAll(tmp)
		return nil, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.RemoveAll(tmp)
		return nil, ekiterrors.Wrapf(err, "packknowledge: 激活缓存 %s", dst)
	}
	return listDocs(dst, pack), nil
}

// Remove 删除 <knowledgeDir>/packs/<pack>/，返回删除前相对 knowledgeDir 的文档路径。
func Remove(knowledgeDir, pack string) ([]string, error) {
	if knowledgeDir == "" || pack == "" {
		return nil, nil
	}
	dst := filepath.Join(knowledgeDir, "packs", pack)
	files := listDocs(dst, pack)
	if err := os.RemoveAll(dst); err != nil {
		return nil, ekiterrors.Wrapf(err, "packknowledge: 删除 %s", dst)
	}
	return files, nil
}

// PackOfDoc 知识库相对路径 → 来源包名（layout: packs/<pack>/...）。
//
// 非包语料（cases/ 归档、teams/<slug>/ 分片、根目录手册）返回 ""——这些没有包归属，
// 不参与包级作用域过滤。批 680：用户级包停用/全局停用残留都要靠该键在检索结果上过滤。
func PackOfDoc(rel string) string {
	rel = strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(rel)), "./")
	parts := strings.SplitN(rel, "/", 3)
	if len(parts) < 2 || parts[0] != "packs" || parts[1] == "" {
		return ""
	}
	return parts[1]
}

func listDocs(root, pack string) []string {
	var out []string
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext != ".md" && ext != ".markdown" {
			return nil
		}
		rel, rerr := filepath.Rel(root, path)
		if rerr != nil {
			return nil
		}
		out = append(out, filepath.ToSlash(filepath.Join("packs", pack, rel)))
		return nil
	})
	return out
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(src, path)
		if rerr != nil {
			return rerr
		}
		target := filepath.Join(dst, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil // 包内知识不跟随符号链接（内容单源=普通文件）
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}
