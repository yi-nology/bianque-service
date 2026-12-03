package common

import (
	"time"

	"github.com/oekit/concurrency/scanrotation"
)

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
//
// ⭐ 实现单源 = oekit/concurrency/scanrotation（#339 下沉自本文件，批次五百七十）：
// 语义逐字一致（含「attempted<=0 游标不动」这条静默漏推防线），上游另加方法级并发
// 安全与假时钟注入（WithRotationClock）。本包只留类型别名与构造别名（装配面稳定）；
// 本地 SetBudget 测试缝随之下线——需要小预算的用例改为 NewScanRotation(小预算)。
type ScanRotation = scanrotation.ScanRotation

// NewScanRotation 构造轮转器。budget 是每轮墙钟预算；budget <= 0 时每轮 Begin 用
// 调用方传入的 def 兜底，def 也 <= 0 则该轮不限时（deadline 零值）。
//
// ⚠️ 上游类型的**零值不可用**（时钟函数未初始化）——一律经本构造器创建。
func NewScanRotation(budget time.Duration) *ScanRotation {
	return scanrotation.New(budget)
}
