// 目标主机文件改动 · 读侧（批次四百五十五，阶段六）。
//
// 写侧（terminalx 工具进程）把「改前内容」落盘到 <root>/<session_id>/；
// 本文件是**读侧**：控制台按会话列改动、取旧内容，与「现读的新内容」合成 diff。
//
// ⭐ 格式由 `tools/workspacearchive` 单方拥有（写读两侧同引）——避免两侧各定义
// 一份 JSON 结构导致字段漂移后读侧静默列不出条目。
package workspace

import (
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/tools/workspacearchive"
)

// Change 目标主机上的一次文件改动（归档条目）。
type Change struct {
	// Ref 归档引用（文件名，不含扩展名）——读旧内容时回传。
	Ref string
	// Path 目标主机内的被改路径。
	Path string
	// Host 目标主机（空=本机）。
	Host string
	// ChangedAt 捕获时刻（unix 秒）。
	ChangedAt int64
	// Size 改前内容字节数。
	Size int
	// Truncated 改前内容超限未留全文（只留标记 ⇒ 无法算 diff，只能告知）。
	Truncated bool
}

// ListChanges 列出会话的目标主机文件改动（按捕获时刻倒序）。
//
// ⭐ 能力未开启（归档根目录未配置）⇒ 返回空列表（不报错）——控制台据此显示
// 「该能力未开启」而不是「没有改动」（两者含义完全不同）。
func (s *Svc) ListChanges(sessionID string) ([]Change, bool, error) {
	root := s.archiveRootOf()
	if root == "" || sessionID == "" {
		return nil, false, nil
	}
	metas, _, err := workspacearchive.List(root, sessionID)
	if err != nil {
		return nil, true, err
	}
	out := make([]Change, 0, len(metas))
	for _, m := range metas {
		out = append(out, Change{
			Ref:       m.Ref,
			Path:      m.Path,
			Host:      m.Host,
			ChangedAt: m.ChangedAt,
			Size:      m.Size,
			Truncated: m.Truncated,
		})
	}
	return out, true, nil
}

// ReadChange 读某条改动的「改前内容」。
//
// @param ref 归档引用（服务端经 workspacearchive.ValidRef 校验 ⇒ 防目录穿越）
func (s *Svc) ReadChange(sessionID, ref string) (string, Change, error) {
	root := s.archiveRootOf()
	if root == "" {
		return "", Change{}, ekiterrors.New("workspace: 改动归档能力未开启")
	}
	if !workspacearchive.ValidRef(ref) {
		return "", Change{}, ekiterrors.New("workspace: 非法归档引用")
	}
	content, meta, err := workspacearchive.Read(root, sessionID, ref)
	if err != nil {
		return "", Change{}, err
	}
	return string(content), Change{
		Ref:       ref,
		Path:      meta.Path,
		Host:      meta.Host,
		ChangedAt: meta.ChangedAt,
		Size:      meta.Size,
		Truncated: meta.Truncated,
	}, nil
}
