# A5/A7 立项拍板单（2026-09-15）

> 状态：已拍板并实施——A1–A7 全部落地（2026-09-19 登记复核）

> 依据：`docs/superpowers/specs/2026-09-14-aiops-uplift-design.md` §5/§7 + 本日代码现状盘点。
> 本文是决策材料，不是实施 spec——拍板后按「剩余工作」各自出 plan。
> 结论速览：**两案工具面已基本就位（远超 spec「未实施」的记载），剩余工作集中在 bianque 消费侧与验证；
> 建议 A5 一期现在做（约 1 天），A7 排期到有真实 K8s 场景时（2~3 天 + 环境）**。

---

## 0. 一页现状盘点

| | A5 数据源平面 | A7 K8s 捷径 |
|---|---|---|
| 工具面 | ✅ `bianque-tools datasources` server **已实现已登记**：`prom_query` / `am_alerts` / `nms_alerts` 三只读工具，YAML 声明（url+headers+token），`BQ_DATASOURCES_CONFIG` 指向声明文件，零数据源合法（工具如实报未配置），走 serverkit 框架**自带 selfcheck** | ⚠️ k8sgpt 本体是第三方二进制（`k8sgpt serve --mcp`，12 工具），未安装未挂载；**无 selfcheck 子命令**——`/health` 的 mcp-tools 检查项会对它报错，需治理面适配 |
| bianque 挂载 | ⚠️ config-local 注释示例就位（enabled: false），未启用 | ⚠️ 同左（注释示例含 command 形态） |
| 专家/包侧 | ——（enrich 形态待定义，见决策点 3） | ✅ `docs/examples/k8s-pack/` 骨架完整：pack.yaml（requires_credentials: kubeconfig）+ k8s-health 专家（路由/工具白名单/prompt）+ analyzers.yaml 映射 + SKILL.md + README 挂载步骤 |
| 凭证平面 | ⚠️ headers/token 目前是静态 YAML——**未与凭证平面打通**（打通方式见决策点 4） | ✅ `kubeconfig` 类型已内建（staging 物化 `kubeconfig/<name>.yaml` + env 指向，现成可用） |
| 确定性管道 | —— | ⚠️ spec 称「analyzerFirst 直接复用」**偏乐观**：k8sgpt Result → sysprobe Finding 的 schema 映射（analyzer_id/severity/evidence/suggestion）+ patrolFlow 对非 sysprobe 检查源的接线，是一块真实开发，不是零代码 |
| 验证 | ❌ 零验证 | ❌ 零验证（需要 K8s 环境：kind 或真实集群） |

---

## 1. A5 数据源平面：一期范围与剩余工作

**一期范围（spec 已收窄，维持）**：Prometheus / Alertmanager / 夜莺 三种只读源；服务 A2 告警面上下文 enrich（告警进来后查指标佐证）。

剩余工作（按依赖序）：

1. **凭证对接（半天）**——二选一：
   - **推荐：声明文件走凭证 staging 物化**。数据源 YAML 本身就是「敏感配置」：`BQ_DATASOURCES_CONFIG` 指向 `<data>/run/credentials/<instance>/datasources.yaml`，token/headers 由凭证平面 kubeconfig 式 renderer 渲染进该文件（新增 `datasources` 凭证类型或复用 s3 型 secret 字段）。收益：token 密文存储、per-instance 隔离、轮换走既有 cred-rotate。
   - 备选：env 展开（`headers` 支持 `$ENV`）——快但 token 落在进程环境，弱于上者。
2. **enrich 形态定义（半天）**——告警会话的专家怎么拿到查询工具：建一个 `platform/monitoring` 平台专家（挂 prom_query/am_alerts/nms_alerts + search_knowledge）承接 alert 会话派发，或把三工具白名单进 ask-ops。**推荐前者**：职责干净、权限拓扑一条边（ops-scheduler → platform/monitoring）。
3. **配置样例 + 文档（1 小时）**：etc 数据源声明样例（prometheus 段）+ PACK_GUIDE/DEPLOY 补节。
4. **e2e（4~6 条断言）**：挂 datasources（mock 数据源可用 httptest 起本地假 Prometheus）→ 告警会话 enrich 链路 → 工具观测留痕；health selfcheck 对零数据源实例的语义断言（不红）。
5. **风险**：几乎无——工具面只读 GET、预算/掩码由 runner 既有装饰器统一治理；最坏情况=工具报未配置。

## 2. A7 K8s 捷径：剩余工作与真实成本

1. **环境前置（半天，可外包给目标环境）**：k8sgpt 二进制安装 + 可用 K8s 集群（**建议 kind**——kubeconfig 凭证直接指向，不碰生产）。
2. **selfcheck 治理适配（半天）**：三选一——(a) bianque-tools 加 `k8sgpt` 包装子命令（治理面统一，但多一层进程）；(b) `mcp.servers` 条目加 `selfcheck: false` 声明，/health 对它跳过 mcp-tools 检查、降级靠 tools/list 懒探测；(c) bianque-tools selfcheck 支持探针外部二进制版本号（`k8sgpt version`）。**推荐 (b)**：改动最小、语义如实。
3. **findings 映射层（1 天）**——spec 低估的部分：k8sgpt `analyze` 输出 → Finding schema（analyzer_id/severity/evidence/suggestion）的映射器 + patrolFlow analyzerFirst 对「非 sysprobe 检查源」的接线（现在 hardcode sysprobe `run_analyzers`）。建议形态：映射器放 **k8s-pack 自带 analyzers.yaml + 一个 bridging 工具**（如经 scriptx/内建 tool 做 JSON 变换），或 bianque 侧 flows 增加「检查源适配器」——**拍板点 5**。
4. **k8s-pack 安装与词表（半天）**：包拷入 experts/、pack-lint 过跨包冲突矩阵、symptoms 对齐 term_map（K8s 域词表可能需要少量新增）。
5. **e2e/实弹（半天）**：kind 集群注入故障（删 pod 触发 crashloop）→ 巡检 analyzerFirst 出 findings → 解释子步。

**真实成本：2~3 天 + 一个 kind 环境**——不是 spec P3 表里的「捷径」体量，但也不大；主要风险是 k8sgpt 版本迭代快（Result schema 漂移），映射层要有版本断言。

## 3. 决策点清单（打勾即拍板）

| # | 决策点 | 选项 | 建议 |
|---|---|---|---|
| 1 | A5 是否立项一期 | 做 / 缓 | **做**——剩余工作量约 1 天，告警 enrich 直接提升 A2 的实战价值 |
| 2 | A7 是否立项 | 做(kind) / 缓到真实 K8s 场景 / 只做挂载不做映射层 | **缓到真实 K8s 场景**——骨架和挂载形态都是现成的，等场景来了 2~3 天收口；没有集群时做了也无法验收 |
| 3 | A5 enrich 形态 | 新建 platform/monitoring 专家 / 并入 ask-ops | 新建专家（权限拓扑单边，职责干净） |
| 4 | A5 凭证对接 | 声明文件走 staging 物化 / env 展开 | staging 物化（密文存储+轮换免费） |
| 5 | A7 findings 映射层落点 | bianque flows 检查源适配器 / k8s-pack 自带桥接工具 | 届时再拍（若 A7 立项）——倾向适配器（映射逻辑随 bianque 发版，不随包） |
| 6 | OpsAgent 两个并入点子（RAG 默认注入 / 多目标批量） | 并入 A5 一期 / 继续挂起 | 继续挂起——与三源只读一期无关，别扩范围 |

## 4. 回归底线（拍板后实施时遵守）

- A5：未配置数据源的实例，工具调用如实报「未配置」（不报错不挂起）；/health mcp-tools 对 datasources 的 selfcheck 语义与 kbx 对齐（无配置=如实提示，不判死）。
- A5：三工具只读 GET 恒成立；任何 POST/写路径不做。
- A7：不引 client-go；k8sgpt 经 `serve --mcp` 挂载，schema 漂移在映射层断言版本。
- 共用：两案一切新边（dispatch_allow/工具白名单）走既有启动校验矩阵，配错=测试红。
