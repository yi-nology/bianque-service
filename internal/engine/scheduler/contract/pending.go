package contract

import (
	"github.com/yi-nology/agent-harness/pending"
	"github.com/yi-nology/agent-harness/reminder"
)

// 决策挂起态的**契约面**（内核仍是上游轮子 agent-harness/pending——本仓只定词表）。
//
// 为什么词表进契约包：消歧（clarify 簇）、目标（target 簇）、标准化（intent 簇）
// 三处都写挂起态，词表是它们的共同语言——放任何一簇都会让另外两簇反向依赖它。
//
// 纪律：内核（pending 包）不认识这些取值，它只负责编码/解码容器；词表是**宿主资产**。

// PendingState 决策挂起态载体（契约单源：agent-harness/pending 内核）。
type PendingState = pending.State

// EncodePending 挂起态编码（契约单源：agent-harness/pending 内核）。
var EncodePending = pending.Encode

// ParsePendingState 挂起态解码（宽容解码：容错交给内核）。
var ParsePendingState = pending.Parse

// SystemReminder 系统注入提示的防伪包裹（来源声明 + 嵌套伪造标签转义）。
//
// 跨簇共享：编排面（环节指令）与通用顾问面都要用它声明「本段是系统注入」。
var SystemReminder = reminder.Wrap

// pending kinds（决策链词表，宿主资产——内核不认识这些取值）。
const (
	// PendingDisambig 裸消歧关键词：下一轮按消歧分支衔接。
	PendingDisambig = "disambig"
	// PendingTerm 标准化反问待消解。
	PendingTerm = "term"
	// PendingDone 标准化反问已消解：同词条命中期间持续抑制。
	PendingDone = "done"
	// PendingTarget 目标确认反问（Stage 推进）。
	PendingTarget = "target"
)
