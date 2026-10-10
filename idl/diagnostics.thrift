// diagnostics.thrift — 一键诊断包域契约（批次二百七十五，企业级 P1 运维支持面）：
// 售后/支持取证单 JSON（版本/配置摘要脱敏/迁移账本/审计链校验/健康/近期错误/24h 统计）。
// bundle 为 JSON 字符串直传（audit payload/用户导出同款先例——形态多样不逐字段建模）。
// 包名=文件名，见 bianque.thrift 头注。

struct DiagnosticsBundleView {
    1: string generated_at (api.json="generated_at")
    2: string bundle       (api.json="bundle")   // 全量诊断 JSON（脱敏红线见 service/diag_svc.go）
}
