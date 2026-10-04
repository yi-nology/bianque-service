# oo-devops 迁 hub 迁移 Runbook（A 案拍板记录 + 执行手册）

> 2026-10-05 拍板：**A 案（oo-devops 内容迁进 bianque-hub）**。B（判被新五包覆盖）
> 排除——量级实证：本地再生 25 专家/189 技能/7 MCP 声明 vs 新五包合计 7 专家/19 技能，
> 差一个量级不构成覆盖。诊断与市场页现状见 memory bianque-plugins-page-redundancy-20261002。

## 现状（2026-10-05 实测）

- 再生链路可用：`make market-convert` 从仓内 `market/mirror`（index+curation 在库）
  再生 `experts/oo-devops`（25 专家/189 技能/7 MCP，2.6MB/287 文件），`pack-lint` 过。
- ⚠ 迁移源=**本机**：`market/mirror/zips|details` 被 gitignore，换机不可再生。
- 管线（harvest/convert/registry + Makefile market-* targets + plugin_svc
  MarketEntries/mirrorDir）**保留中**——它是 oo-devops 唯一再生路径，迁完才删。
- 215 上的装机件=convert 产物（core 装 215，2026-09-22），不在 seed。

## 关键决策点（动手前须用户点头）

**oo-devops 是否随 seed 缺省分发**：hub 包会被 seed-sync ADD 进平台 seed（随二进制
分发给一切部署）——31→25 专家/189 技能的缺省足迹是产品级扩张。备选：
- a) 全量进 seed（现网 215 已 core 装机，行为对齐；包体积 +2.6MB）；
- b) hub 只托管产物 zip 走 `bq-markettool install` 可选装（缺省足迹不变，215 升级路径
  回归 hub 单源）。

## 执行步骤（独立批次，e2e 全量重基线窗口）

1. 本机再生：`make market-convert`（本档撰写时已验证）。
2. 产物迁 hub：`experts/oo-devops` → hub 仓 pack 目录（对齐 os-basics 布局），推
   GitHub main 过 CI（内容资产通道，平台代码不上 GitHub 纪律不涉）。
3. 平台侧：`bq-markettool seed-sync --hub <hub> --apply` → **skills-lock.json 必含
   oo-devops 条目**（批次一百二十七锁时序教训）→ pack-lint → `go build`。
4. 断言重基线：packs_test slug 计数、路由表扩张对 e2e 的扰动面（直达专家全覆盖 A25/
   巡检域裁剪 A62/词表 lint）——全量 e2e 跑绿为准，勿手拽数。
5. 删管线（迁移落地后）：Makefile market-harvest/market-convert/market 三 target +
   `cmd/bq-markettool/{harvest,convert,convert_match,convert_types,registry}.go` +
   plugin_svc MarketEntries/mirrorDir/SetMirrorDir + market 浏览 API + 对应测试。
   **保留**：install/seed-sync/a2aimport/confmerge/zip（hub 桥是活线）。
6. 215 收尾：oo-devops 改由 hub 路径升级（--experts 同步或 install），镜像残留清点
   （`bq-kbclean` 思路同款：先 dry-run 清点再 --apply）。
