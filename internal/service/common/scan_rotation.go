package common

import "time"

// ScanRotation 周期扫描的「墙钟预算 + 轮转起点」（批次五百三十三 / 五百三十五）。
//
// 用之前先分清「目的地有几处」——这是两种相反的写法：
//   - **单一目的地**（审批补推、身份违规补推、链通知都只有一个 webhook）：连不上=整体
//     不可用，正确写法是**失败即整轮止步**——逐个硬等 8s 只会把周期占满，下一轮反而更晚。
//   - **每行自带目的地**（告警回推各有 callback_url、自动化通知逐行补推）：止步会让一个
//     坏行永久饿死它后面的所有行，于是要「预算用尽即让出本轮 + 下轮从停下的位置接着转」。
//
// 本类型只承载后者那两条不变量。「什么算错、要不要 continue」仍留给调用方——只有它知道
// 哪些错误是行级的、哪些是整体不可用。
type ScanRotation struct {
	budget time.Duration
	cursor int
}

// SetBudget 覆盖本轮预算（<=0 时用 Begin 传入的缺省值）；测试接缝，生产不设。
func (r *ScanRotation) SetBudget(d time.Duration) { r.budget = d }

// Begin 本轮起点与截止时刻。n<=0 时返回零起点 + 已过期的 deadline（调用方本应在此之前
// 就返回；这里不 panic 也不除零）。
func (r *ScanRotation) Begin(n int, def time.Duration) (start int, deadline time.Time) {
	b := r.budget
	if b <= 0 {
		b = def
	}
	if n <= 0 {
		return 0, time.Now()
	}
	return r.cursor % n, time.Now().Add(b)
}

// Advance 记账本轮实际处理条数并推导下一轮起点。
//
// attempted<=0 时游标不动：「一条都没试过」与「试完一轮」不是同一件事——按 0 推进会让
// 本轮没轮到的行在下一轮被当成「已处理」跳过（这正是「静默漏推」的写法）。
func (r *ScanRotation) Advance(start, attempted, n int) {
	if n <= 0 || attempted <= 0 {
		return
	}
	r.cursor = (start + attempted) % n
}

// Cursor 当前游标（诊断与单测读取）。
func (r *ScanRotation) Cursor() int { return r.cursor }
