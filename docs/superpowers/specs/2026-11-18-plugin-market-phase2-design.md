# 批598 插件市场二期设计

> 日期：2026-11-18；分支 feat/plugin-market-phase2（worktree ~/my_project/bq-plugin-refactor）；批次 598 已领
> 用户令「1 2 都做」：批597 spec §2.2 的五件二期挂账全做

## 0. 一句话

市场浏览+商店 UI（对标 ZCode PluginStorePage 双视图）+ 依赖闭包/环检测 + userConfig
声明面 + api_version 版本门禁 + _staging 崩溃残留 GC；五件互相独立，各自可验。

## 1. 前提（已核实）

- hub 目录源=hub 仓根 index.json（bq-markettool index-gen 生成，hub CI checkIndex
  对账保真）；hubIndexEntry{Name,Version,APIVersion,Description,Path,Experts,Skills,Changes,Chain}。
- markettool 的 resolveBundle（git clone --depth 1 + 本地路径透传 + 白名单 env）与
  loadHubIndex 均包内私有 → 导出服务面 wrapper。
- service→markettool 依赖方向合法（markettool 不 import service）。
- agents.PackAPIVersion 是严格相等门（packs_load.go:451 reload 判）；装前预检同判据提前拒。
- conf 无 market 段 → 新增 market.hub_url（缺省官方 hub）+ market.ref（可选）。

## 2. A 市场浏览+安装+商店 UI（大头）

**后端**
- markettool 导出：`FetchHubBundle(url, ref) (dir string, cleanup func(), err error)`
  （resolveBundle 同实现改名导出）；`ReadHubIndex(bundle) ([]CatalogEntry, error)`
  （loadHubIndex+条目映射，CatalogEntry=导出版 hubIndexEntry）；
  `PreparePackFromHub(url, ref, name) (stagingDir string, cleanup func(), err error)`
  （clone→索引查包→拷贝 pack 目录→enrichProvenance(base_url/ref/commit)→返回 staging 目录）。
- 服务层新文件 internal/service/plugin/market.go：`MarketList(ctx) ([]MarketEntry, error)`
  （FetchHubBundle+ReadHubIndex，per-request clone 无缓存——管理页低频可接受，零新持久态）
  + `MarketInstall(ctx, name, ref?, operator)` （PreparePackFromHub→复用 PluginSvc.Install
  原子管线+既有披露闸/审计/知识同步）。
- IDL（plugin.thrift）：MarketEntryView 扩字段（name/version/api_version/description/
  path/experts/skills/changes/chain/installed/version_stale）；新 service 方法
  ListMarket [GET /api/v1/market/plugins] + InstallMarketPlugin [POST /api/v1/market/plugins/:name/install]。
- handler：ListMarket（requirePerm PermPluginManage）+ InstallMarketPlugin（同闸）。
- conf：+`market.hub_url`（缺省官方 hub）/`market.ref`；service 经注入取（不 import conf 的装配纪律同 SetReload 形态）。

**前端**
- 插件页「插件」Tab 内加分段控制（已安装 | 市场）双视图（对标 ZCode PluginStorePage store/管理双视图）。
- 市场 store 切片并入 pluginManagementStore：marketEntries/marketLoading/marketRefetch、
  installFromMarket(name)（runOperation 包装新端点，复用操作队列与披露闭环）。
- MarketListView 组件：搜索+卡片网格（名称/版本/描述/experts/skills/changes/chain 徽标/
  已安装徽标/可升级徽标）+详情（复用 Drawer 形态轻版）+安装按钮（触发披露闭环）。
- 已安装视图不动（批597 产物）。

## 3. B 依赖闭包+环检测

- 现状：depends_on 只做存在性检查（missingDependencies，allow_missing_deps 开关）。
- 新增：装/升期闭包解析——depends_skills → 「哪个包 provides 该技能」→ 传递闭包；
  环检测（A 依赖 B 提供的技能、B 依赖 A 提供的技能）；缺提供者/环→拒绝并列出链路。
- 判定面=快照 Metas 的 Provides；插件域单测用 store stub。
- 判据纪律：缺提供者拒绝时文案列「技能→提供包」映射与已装状态；环=列出环链路。

## 4. C 版本门禁

- Install/Upgrade 的 stagePack 之后：staged pack.yaml api_version ≠ agents.PackAPIVersion
  → 拒绝（报错带平台契约版本与包声明值）。与 reload 同判据提前拒（省 staging 成本）。
- 无新诊断码（错误面不走诊断词表，与指纹校验同形态）。

## 5. D 崩溃残留 GC

- boot（SeedCore 同装配点后）：GC experts/_staging 下 mtime 超过 1h 的残留目录
  （崩溃/中断安装的孤儿 staging）；GCTrash 同款形态。不碰 _trash（Rollback/卸载找回语义）。

## 6. E userConfig 声明面

- pack.yaml 可声明 user_config（键/标签/类型 string|bool|number/required/sensitive/default）。
- 服务层：GetUserConfig/SetUserConfig API（落盘 experts 父级 data 侧
  data/plugins/<pack>/config.yaml——**不进包目录**（包目录是内容单源面，写进去会被
  seed-sync/升级覆盖）；sensitive 值脱敏回显）。
- 诊断：required 键缺失 → config_incomplete 诊断码（informational，词表锁测试同步扩张）。
- admin 视图带 user_config_schema + current_config（sensitive 打码）。
- **运行时注入（${cfg:key} 替换进 agent.yaml/prompt）挂账**：触发条件=出现首个真包
  声明 user_config 且需要运行时取值；届时走 loadPack 替换缝（注入面要过审计）。

## 7. 测试与门禁

- 后端：market 两大端点单测（假 hub 本地路径+假 index.json）、闭包矩阵（直链/传递/
  环/缺提供者/多提供者取首个确定性）、版本门禁用例、_staging GC 用例、userConfig
  schema 校验+脱敏回显+config_incomplete 诊断、词表锁测试扩 6 码。
- 前端：store 市场切片用例+MarketListView 用例+双视图切换。
- 门禁：idl-gen/ts-gen 成对；console-build+go build 成对；make web-test；archcheck；
  全量 go test；hz update 手写路由补回（debc8aa5 已钉的坑，改 IDL 必踩）。

## 8. 风险

- 服务器容器无 git → browse/install 端点报清晰错误（「git 不可用，市场页不可浏览/
  安装」），e2e/沙盘走本地路径 hub。215 部署面后续验证（挂账）。
- index.json 无 category → 商店卡不做分类筛选，只做搜索+徽标（YAGNI）。
- per-request clone 无缓存 → 管理页低频可接受；将来慢了再加 TTL 缓存（挂账）。
