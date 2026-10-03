// 有界捕获缓冲族（策略对照，单源归档）：
//   - syncBuf（execlocal/runsingle）：滚动尾窗——保尾弃头，批执行定界符解析需要
//     最新输出，丢弃量经 Dropped 显式化；
//   - HeadCapBuffer（本文件，自 terminalx 上移 2026-10-03 复用批）：头部封顶——
//     保头弃尾，执行输出通常错误在前/关注开头，截断标记由调用方按自家文案拼装。
//
// 两策略语义相反、各自正当；新工具面按需取用，不再各自手写。
package sshx

import "bytes"

// HeadCapBuffer 带上限的输出缓冲：写满后继续吞字节（恒报告全量写入——io.Writer
// 契约下子进程永不因写失败阻塞），超出部分丢弃并置 truncated。
type HeadCapBuffer struct {
	max       int
	buf       bytes.Buffer
	truncated bool
}

// NewHeadCapBuffer 按单流上界构造。
func NewHeadCapBuffer(max int) *HeadCapBuffer {
	return &HeadCapBuffer{max: max}
}

func (b *HeadCapBuffer) String() string { return b.buf.String() }

// Write 写入至多 max 字节；溢出部分吞掉并置 truncated（继续排空防管道背压阻塞
// 子进程——`yes` 类失控输出数秒即可耗尽内存，对标 ZCode exec/output-collector）。
func (b *HeadCapBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); room > 0 {
		n := len(p)
		if n > room {
			b.buf.Write(p[:room])
			b.truncated = true
		} else {
			b.buf.Write(p)
		}
	} else {
		b.truncated = true
	}
	return len(p), nil
}

// Truncated 是否发生溢出丢弃（截断标记文案归调用方）。
func (b *HeadCapBuffer) Truncated() bool { return b.truncated }
