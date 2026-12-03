package contract

import (
	kdeadline "github.com/yi-nology/goagent-kernel/deadline"
	kfinalize "github.com/yi-nology/goagent-kernel/finalize"
	ksteer "github.com/yi-nology/goagent-kernel/steer"
)

// 会话级取消/超时原因（随会话生命周期流转，收尾段按此分流；与事件发布面无关）。
//
// ErrUserCancelled 用户经取消 API 触发的取消原因（WithCancelCause 区分于进程停机的 ctx 取消——
// 停机不落终态，running/waiting_approval 留给恢复循环按搁浅语义收敛）。
// 值单源 = goagent-kernel/finalize.ErrUserCancelled（kernel#167 下沉，批次五百六十九收编）。
var ErrUserCancelled = kfinalize.ErrUserCancelled

// ErrSteered 用户运行中注入 takeover（接管）：与 ErrUserCancelled 同走 ctx 协作中止，
// 但收尾语义不同——不落 cancelled 终态，而是写环节摘要后回 created 立即续跑
// （spec 2026-09-13-interrupt-insert §4；收尾分流见 HandleTask 尾段两个取消检查点）。
// 值单源 = goagent-kernel/steer.ErrSteered（kernel#168 下沉，批次五百六十九收编）。
var ErrSteered = ksteer.ErrSteered

// ErrSessionDeadline 会话级墙钟超时（scheduler.session_timeout，0=关闭）的原因值：
// WithTimeoutCause 携带，收尾段与 ErrUserCancelled/进程停机三分——超时落 timed_out 终态
// （FR-12 对自动化可见；notifier/automation_svc 既有 timed_out 分支直接复用），
// 进程停机仍不落终态留给恢复循环。等待审批同样计入：生产配置须 ≥ 审批 TTL。
// 值单源 = goagent-kernel/deadline.ErrSessionDeadline（kernel#170 下沉，批次五百六十九
// 收编）：本仓保留别名只为调用点稳定；生产点与判定点全部经它，errors.Is 口径不变。
var ErrSessionDeadline = kdeadline.ErrSessionDeadline
