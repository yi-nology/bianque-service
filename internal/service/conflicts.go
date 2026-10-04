package service

// 恢复面冲突分类（批次一百三十三，对标 CubePlex ResumeNoPending/StaleAnswer/InFlight/
// ResumeConflict 四类显式异常）：取消/续跑/队列执行面上的冲突此前一律 409+文案，控制台/
// IM 通道/webhook 消费者只能解析文案分流——文案改一个字就静默失配。本分类给每类冲突
// 一个稳定 biz_code（写入 REST 信封 code 字段），HTTP 状态恒 409（BizError 分离 biz/http）。
// code 相对存量 409 为新增值段，前端只匹配 401/404（web/src/api/client.ts），无破坏面。

import (
	ekiterrors "git.enjoye.top/enjoydream/ekit/pkg/errors"
)

// 恢复面冲突 biz_code 段（4090~4092；HTTP 均 409）。
const (
	// BizConflictNoPending 无待处置对象：会话已终态无可取消、队列条目已消费/移除、
	// 审批单已决策后无可撤销对象——调用方应重取会话详情后重新决策。
	BizConflictNoPending = 4090
	// BizConflictInFlight 他方流程处理中：审批已决策且会话不在本副本编排（cluster 下
	// 信号未命中）——调用方不应立即重试，等编排迁移/恢复循环收敛后再查状态。
	BizConflictInFlight = 4091
	// BizConflictStaleState 目标状态在处理期间已翻动（条件迁移零行/连续两轮判定落空）：
	// 瞬态竞态，重取后按新状态重试原操作即可。
	BizConflictStaleState = 4092
)

// errNoPending / errInFlight / errStaleState 三类冲突的构造单源（HTTP 恒 409）。
func errNoPending(msg string) error {
	return ekiterrors.NewBizErrorWithStatus(BizConflictNoPending, 409, msg)
}

func errInFlight(msg string) error {
	return ekiterrors.NewBizErrorWithStatus(BizConflictInFlight, 409, msg)
}

func errStaleState(msg string) error {
	return ekiterrors.NewBizErrorWithStatus(BizConflictStaleState, 409, msg)
}
