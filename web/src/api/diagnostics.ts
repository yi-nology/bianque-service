// 一键诊断包 API（批次四百四十七，消费 internal/service/hostdiag 的诊断包面；
// admin-only）。
//
// # 为什么把它做成一个「按钮」而不是文档里的一段 curl
//
// 台账 §1.5：诊断包（版本/配置摘要/表行数/迁移账本/审计链/健康/近期错误/24h 会话
// 统计）**早就实现了**，但 README / docs / 控制台**三处零曝光** ⇒ 出故障时运维只能
// 手工拼 curl（要 admin token、要 trace_id、不知道返回结构）⇒ 支持成本最高的
// 时刻，恰恰是最需要它的时刻。
//
// 类型单源：IDL 生成件（types/api/diagnostics.ts，idl/diagnostics.thrift）。
import type { DiagnosticsBundleView } from '../types/api';
import { BASE, get } from './client';

export type { DiagnosticsBundleView } from '../types/api';

/** 拉取一键诊断包（服务端脱敏红线见 internal/service/hostdiag/diag_svc.go）。 */
export function getDiagnosticsBundle(): Promise<DiagnosticsBundleView> {
  return get(`${BASE}/diagnostics/bundle`);
}
