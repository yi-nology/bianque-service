// Package service 曾是业务服务层的稳定门面（类型/函数值别名再导出）。
// 2026-11 拆包门面清零后，对外门面已删除：消费方直引 internal/service/<域>
// 子包（alert/approval/chain/credential/identity/session/…）。
// 本目录仅保留跨域（team/session/credential 等）集成测试。
package service
