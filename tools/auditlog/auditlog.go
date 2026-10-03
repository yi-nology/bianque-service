// Package auditlog 工具进程层 JSONL 审计落盘单源（askops/terminalx 此前的两份
// 同构骨架收敛，2026-10-03 复用批）：目录解析 + 追加写。审计是尽力而为面——
// IO 失败只记进程日志不返回错误，绝不绑架工具调用主路径。
//
// 行格式归调用方（两消费方的契约不同，刻意不合并渲染）：terminalx 逐字节对齐
// 原 Python json.dumps(ensure_ascii=False) 形态；askops 走标准编码器。
// 与平台 bq_event 事件流构成两层审计中的工具进程层。
package auditlog

import (
	"log"
	"os"
	"path/filepath"
)

// Dir 落盘目录：env AIOPS_AUDIT_DIR 覆盖；否则 <exe 目录>/logs；exe 路径不可得
// 回退相对 logs/。
func Dir() string {
	if d := os.Getenv("AIOPS_AUDIT_DIR"); d != "" {
		return d
	}
	if exe, err := os.Executable(); err == nil {
		return filepath.Join(filepath.Dir(exe), "logs")
	}
	return "logs"
}

// Append 追加一行到 <dir>/<filename>（自动补换行）。写前递归建目录；任一 IO
// 失败以 label 为前缀记进程日志后静默返回（不中断调用方业务）。
func Append(label, dir, filename, line string) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("%s: mkdir %s: %v", label, dir, err)
		return
	}
	path := filepath.Join(dir, filename)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		log.Printf("%s: open %s: %v", label, path, err)
		return
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(line + "\n"); err != nil {
		log.Printf("%s: write %s: %v", label, path, err)
	}
}
