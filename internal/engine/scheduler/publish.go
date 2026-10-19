package scheduler

import "errors"

// 会话级取消/超时原因（随会话生命周期流转，收尾段按此分流；与事件发布面无关，
// 故留在本文件，发布实现已下沉 publisher.go）。
// ErrUserCancelled 用户经取消 API 触发的取消原因（WithCancelCause 区分于进程停机的 ctx 取消——
// 停机不落终态，running/waiting_approval 留给恢复循环按搁浅语义收敛）。
var ErrUserCancelled = errors.New("会话被用户取消")

// ErrSteered 用户运行中注入 takeover（接管）：与 ErrUserCancelled 同走 ctx 协作中止，
// 但收尾语义不同——不落 cancelled 终态，而是写环节摘要后回 created 立即续跑
// （spec 2026-09-13-interrupt-insert §4；收尾分流见 HandleTask 尾段两个取消检查点）。
var ErrSteered = errors.New("会话被用户新输入接管")

// ErrSessionDeadline 会话级墙钟超时（scheduler.session_timeout，0=关闭）的原因值：
// WithTimeoutCause 携带，收尾段与 ErrUserCancelled/进程停机三分——超时落 timed_out 终态
// （FR-12 对自动化可见；notifier/automation_svc 既有 timed_out 分支直接复用），
// 进程停机仍不落终态留给恢复循环。等待审批同样计入：生产配置须 ≥ 审批 TTL。
var ErrSessionDeadline = errors.New("会话超过会话级时限")
