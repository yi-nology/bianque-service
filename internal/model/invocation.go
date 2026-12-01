package model

import (
	"strconv"
	"strings"
)

// Invocation 工具调用账本（kernel `invocation.Store` 的落点，批691）。
//
// # 它补的是哪一段
//
// 快照面保证「对话历史不撕裂」，**不**保证「这次工具调用是谁」。进程死在
// 「模型已发出调用、结果还没回填」那一段时，恢复点的历史里没有那次调用 ⇒
// 模型重新生成一次 ⇒ 调用 ID 变了 ⇒ 幂等键跟着变 ⇒ 同一业务动作可能被再
// 施加一遍（kernel invocation 包的头注就是这一段）。
//
// 账本在执行外部工具**之前**把不可变身份（callID + 工具名 + 参数摘要）落到
// 本表，恢复时按账本续跑，**不再问模型要那次调用**。
//
// # 与 bq_effect 的分工（两根轴，别合并）
//
//   - `bq_effect`（model.Effect）= 出站副作用的**队列**（notice/relay/writeback），
//     判「这个副作用至多施加一次」；
//   - `bq_invocation`（本表）= 工具调用的**执行轴账本**，判「这次调用是谁、
//     参数是什么、走到哪一步了」。
//
// 两根轴都消费 callID，但结论不冲突：事件流完整 ≠ 账目已回填。
//
// # 生命周期
//
// 状态词表**不在本表定义**——单源在 kernel `invocation.State`（planned/approved/
// executing/applied/uncertain/rejected/failed/result_recorded）。本表只落它，
// 判据（合法转移、恢复处置）一律引用内核常量，不手抄字面量。
type Invocation struct {
	// Seq 会话内单调序号（**存储侧铸造**：自增列）。List 按它升序 = 调用顺序，
	// 也是恢复时的执行顺序。
	Seq uint64 `gorm:"primaryKey;autoIncrement" json:"seq"`
	// SessionID 账本作用域。bianque 侧 = 「会话#环节」（见 runner 的
	// invocationScope）：同一环节的重试共用一个账本（崩溃/失败续跑面），
	// 跨环节互不可见（防止把旧环节的未收口调用注入新环节的上下文）。
	SessionID string `gorm:"size:191;not null;uniqueIndex:idx_bq_invocation_scope_call,priority:1" json:"session_id"`
	// BaseSessionID 作用域所属的**会话**（由 SessionID 剥掉环节后缀而来；普通索引）。
	//
	// 为什么单列：账本作用域是「会话#环节」（同一环节的重试共用一个账本），
	// 而数据主体删除/运维聚合要按**会话**找行——用 `LIKE 'x#step:%'` 前缀匹配
	// 既吃不到索引也要处理转义。落一列基会话，两个面都变成等值查询。
	BaseSessionID string `gorm:"size:191;not null;default:'';index:idx_bq_invocation_base_session" json:"base_session_id"`
	// CallID 调用 ID（编排侧铸造）。**恢复后必须同 ID**：它是副作用幂等键的
	// 原材料——ID 变了，闸就认不出是同一次动作。
	CallID string `gorm:"size:191;not null;uniqueIndex:idx_bq_invocation_scope_call,priority:2" json:"call_id"`
	// Tool 工具名（注册名）。
	Tool string `gorm:"size:191;not null;default:''" json:"tool"`
	// ArgsDigest 参数摘要（sha256 hex，kernel invocation.Digest 同算法）——
	// 身份的一部分：同 (会话, 调用) 而摘要不同 = 另一个动作（拒绝，不覆盖）。
	ArgsDigest string `gorm:"size:64;not null;default:''" json:"args_digest"`
	// Args 参数原文（模型给出的 JSON 字节）。落账时一并持久化：恢复时据此
	// 执行，不必回头问模型要那次调用。
	//
	// 不加 `type:` 标签：双方言由 dialector 各自映射（SQLite BLOB / PG bytea），
	// 写死任一方言的具体类型都会在另一侧建表失败。
	Args []byte `json:"args,omitempty"`
	// State 账目状态（kernel invocation.State 词表）。
	State string `gorm:"size:24;not null" json:"state"`
	// Result 结果字节（applied 后写入；result_recorded 后仍在账上供复盘与对账）。
	Result []byte `json:"result,omitempty"`
	// Reason 原因说明（uncertain / rejected / failed 时写）。
	Reason string `gorm:"type:text;not null;default:''" json:"reason"`
}

func (Invocation) TableName() string { return "bq_invocation" }

// InvocationScopeSep 账本作用域的环节分隔符（会话 + sep + 环节号）。
const InvocationScopeSep = "#step:"

// InvocationSpawnSep 账本作用域的派生子代理分隔符（批739d）：spawn 子代理与主环
// 并发跑同一父会话，若共用裸会话锚点，kernel 快照序号闸与存储 CAS 会把后到者判
// 「编排进度快照序号回退」拒掉（43 实弹 sess-1201-jsqt7xau dispatch_explore 3 路并发
// 实锤）。子代理锚点 = 会话锚点 + 本分隔符 + spawn_id，天然独立 Loop/独立闸/独立行。
const InvocationSpawnSep = "#spawn:"

// InvocationScope 账本作用域：同一会话的**同一环节**共用一个账本，跨环节互不可见。
//
// 为什么不是会话级：loop 每次运行都是全新内存 checkpoint（历史不跨运行），
// 会话级作用域会让上一环节留下的未收口账目在下一环节的新运行里被「续跑」——
// 把旧工具调用及其结果注入一个全新的上下文。环节级对齐的正是唯一合法的续跑面：
// **同一环节的重试**。
//
// stepID 为 0（无环节归属，直构调用）退化为会话级。
func InvocationScope(sessionID string, stepID uint64) string {
	if stepID == 0 {
		return sessionID
	}
	return sessionID + InvocationScopeSep + strconv.FormatUint(stepID, 10)
}

// InvocationBaseSession 作用域 → 所属会话（InvocationScope/spawn 后缀的逆运算）。
//
// 按**首个 '#'** 截断（批739d）：会话 ID 生成格式不含 '#'（sess-<mmdd>-<rand>），
// 作用域串的一切后缀（#step:N / #spawn:<id>）都接在首个 '#' 之后——按首 '#' 截断对
// #step 与 #spawn 两种后缀都成立，且 GDPR 基会话列（repo_userdata/repo_session 按
// 基会话删行）对 spawn 行不再漏删。此前按 "#step:" LastIndex 截断，spawn 后缀串会
// 原样返回（无 #step: 分隔符）⇒ 基会话错。外部导入/直构的任意串：无 '#' 原样返回。
func InvocationBaseSession(scope string) string {
	if i := strings.IndexByte(scope, '#'); i >= 0 {
		return scope[:i]
	}
	return scope
}
