# oo-devops 迁 hub 迁移 Runbook（A 案拍板记录 · **已执行 2026-10-05**）

> 2026-10-05 拍板：**A 案（oo-devops 内容迁进 bianque-hub）**，形态取 b（hub 托管源 +
> 可选装，**不进 seed-sync 白名单**——缺省足迹不变，与「装包≠开洞」治理哲学一致，且
> 随时可升级为进白名单全量分发）。**本档为执行后存档**：迁移已完成，管线已退役。

## 执行结果（2026-10-05 实测）

- hub 侧：`packs/oo-devops/`（25 专家/189 技能/7 MCP，287 文件）+ README 改为内容
  唯一编辑点说明（hub main **0e421e3** 已推 GitHub）。
- 平台侧退役（批次一百三十七）：Makefile market-* targets、`cmd/bq-markettool/`
  harvest/convert/convert_match/convert_types/registry/mcp/zip 七文件与 main.go 分发、
  plugin_svc mirrorDir/MarketEntries/zipExists、/api/v1/market/entries 路由+handler+
  IDL、run.go 装配、market/ 目录、e2e P11 市场浏览断言、web 死客户端。**保留**：
  install/seed-sync/a2a-import/pack-expert/sanitize/zip 打包（hub 桥活线；conf-merge
  已于 2026-10-07 兼容清扫批删除）。
- 「source=market」来源词表保留：已装机的 provenance.json 判定不变，215 装机件升级
  路径=从 hub 打 zip 走控制台「安装 bundle」。
