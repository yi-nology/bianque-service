// Package workspacearchive 目标主机文件改动归档（批次四百五十五，阶段六）。
//
// # 它是什么
//
// Agent 在目标主机上改写文件**之前**的「改前内容」存档。控制台据此算
// 「这个文件被改成什么样」的差异（另一半是现读的新内容）。
//
// # ⭐ 为什么单独一个包
//
// **写侧**在 terminalx 工具进程里（它在覆盖文件前的那一刻读旧字节），
// **读侧**在扁鹊后端（控制台拉「本会话改了哪些文件」）。两侧必须对**同一份
// 落盘格式**达成一致——各自定义一份 JSON 结构就是经典的漂移源（字段名一改，
// 读侧静默列不出条目）。⇒ 格式由本包单方拥有，两侧都引它。
//
// 本包是**叶子包**（零仓内导入）⇒ 被 internal/service 引用不构成层级反向链
// （与 tools/sshx 同款先例）。
//
// # ⭐ 旧内容不进 LLM 上下文
//
// 旧内容**只落盘**；tool result 逐字不变（stdout/stderr/exit_code 原样）⇒
// ① 不占模型上下文 ② 不触发引擎侧输出预算截断 ③ 对模型无用（它要的是「写成功」）。
//
// # 目录布局
//
// <root>/<session_id>/<ref>.old        改前内容全文（超限则不落）
// <root>/<session_id>/<ref>.meta.json  元信息（路径/主机/会话/时刻/大小/是否超限）
//
// root 来自 env `BQ_WORKSPACE_ARCHIVE_DIR`（装配面注入给工具进程）；
// **缺省 = 该能力关闭**（不落盘、不报错）。
package workspacearchive

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	// EnvRoot 归档根目录的环境变量名（装配面注入给工具进程）。
	EnvRoot = "BQ_WORKSPACE_ARCHIVE_DIR"
	// MaxBytes 单个文件「改前内容」的归档上限；超限只留标记不落全文。
	MaxBytes = 256 * 1024
	// KeepPerSession 单会话保留的归档条数（超出删最旧）——防长会话无界增长。
	KeepPerSession = 50
	// MetaSuffix 元信息文件后缀。
	MetaSuffix = ".meta.json"
	// OldSuffix 改前内容文件后缀。
	OldSuffix = ".old"
)

// Meta 归档条目的元信息（落盘格式的**唯一事实源**）。
type Meta struct {
	// Path 目标主机内的被改路径。
	Path string `json:"path"`
	// Host 目标主机（空=本机）。
	Host string `json:"host"`
	// SessionID 归属会话。
	SessionID string `json:"session_id"`
	// ChangedAt 捕获时刻（unix 秒）。
	ChangedAt int64 `json:"changed_at"`
	// Size 旧内容字节数（超限未落全文时为 0）。
	Size int `json:"size"`
	// Truncated 旧内容超限未落全文（只有标记）。
	Truncated bool `json:"truncated"`
	// Ref 归档引用（读侧填充；不落盘）。
	Ref string `json:"-"`
}

// Root 归档根目录（env 注入；空=能力关闭）。
func Root() string { return strings.TrimSpace(os.Getenv(EnvRoot)) }

// Enabled 归档能力是否开启（root 已配置）。
func Enabled() bool { return Root() != "" }

// SessionDir 某会话的归档目录（root/session_id）。
func SessionDir(root, sessionID string) string {
	if root == "" || sessionID == "" {
		return ""
	}
	return filepath.Join(root, sanitizeSegment(sessionID))
}

// sanitizeSegment 路径片段净化（只留字母数字与 - _ .）——既是安全面（防会话 id
// 带路径分隔符越出归档根），也是可读性。
func sanitizeSegment(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	out := b.String()
	if out == "" || out == "." || out == ".." {
		return "_"
	}
	return out
}

// Write 落盘一条「改前内容」归档。
//
// @param content 改前内容（空=无旧内容，不归档——新建文件没有 diff 面）
// @param tooBig  改前内容超限（只留标记，不落全文）
// @return ref 归档引用（文件名，不含扩展名）；空=未归档
func Write(root, sessionID, host, path string, content []byte, tooBig bool) string {
	dir := SessionDir(root, sessionID)
	if dir == "" || (len(content) == 0 && !tooBig) {
		return ""
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ""
	}
	now := time.Now()
	ref := fmt.Sprintf("%d-%d", now.UnixNano(), now.Unix()%100000)
	meta := Meta{
		Path:      path,
		Host:      host,
		SessionID: sessionID,
		ChangedAt: now.Unix(),
		Size:      len(content),
		Truncated: tooBig,
	}
	full := content
	if tooBig {
		full = nil // 超限：只留标记，不落全文
	}
	if full != nil {
		if err := os.WriteFile(filepath.Join(dir, ref+OldSuffix), full, 0o600); err != nil {
			return ""
		}
	}
	metaBytes, err := json.Marshal(meta)
	if err != nil {
		return ""
	}
	if err := os.WriteFile(filepath.Join(dir, ref+MetaSuffix), metaBytes, 0o600); err != nil {
		return ""
	}
	prune(dir)
	return ref
}

// prune 单会话归档条数护栏：超出按最旧删除（best-effort）。
func prune(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type item struct {
		name string
		mod  time.Time
	}
	var metas []item
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), MetaSuffix) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		metas = append(metas, item{name: e.Name(), mod: info.ModTime()})
	}
	if len(metas) <= KeepPerSession {
		return
	}
	sort.Slice(metas, func(i, j int) bool { return metas[i].mod.Before(metas[j].mod) })
	for _, m := range metas[:len(metas)-KeepPerSession] {
		base := strings.TrimSuffix(m.name, MetaSuffix)
		_ = os.Remove(filepath.Join(dir, m.name))
		_ = os.Remove(filepath.Join(dir, base+OldSuffix))
	}
}

// ValidRef 归档引用合法性（必须是纯文件名：不含路径分隔符、不含 `..`）。
// ⭐ 安全面：ref 来自客户端（控制台）⇒ 未经校验就是目录穿越。
func ValidRef(ref string) bool {
	if ref == "" || len(ref) > 128 {
		return false
	}
	if strings.ContainsAny(ref, `/\`) || strings.Contains(ref, "..") {
		return false
	}
	for _, r := range ref {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}

// List 列出会话的归档条目（按捕获时刻倒序）。
func List(root, sessionID string) ([]Meta, string, error) {
	dir := SessionDir(root, sessionID)
	if dir == "" {
		return nil, "", nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, dir, nil
		}
		return nil, dir, err
	}
	var out []Meta
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), MetaSuffix) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var m Meta
		if err := json.Unmarshal(b, &m); err != nil {
			continue // 坏元信息：跳过（不静默当成「无改动」——列表里少一条）
		}
		m.Ref = strings.TrimSuffix(e.Name(), MetaSuffix)
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ChangedAt > out[j].ChangedAt })
	return out, dir, nil
}

// Read 读某条归档的改前内容（ref 须经 ValidRef 校验）。
func Read(root, sessionID, ref string) ([]byte, Meta, error) {
	if !ValidRef(ref) {
		return nil, Meta{}, fmt.Errorf("workspacearchive: 非法归档引用")
	}
	dir := SessionDir(root, sessionID)
	if dir == "" {
		return nil, Meta{}, fmt.Errorf("workspacearchive: 归档未启用")
	}
	var m Meta
	if b, err := os.ReadFile(filepath.Join(dir, ref+MetaSuffix)); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	content, err := os.ReadFile(filepath.Join(dir, ref+OldSuffix))
	if err != nil {
		return nil, m, err
	}
	return content, m, nil
}
