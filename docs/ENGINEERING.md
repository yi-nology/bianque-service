# 扁鹊工程约定（人读版）

> 本篇是**给新来的人读的导览**。纪律的**权威来源**是 [`../AGENTS.md`](../AGENTS.md)
> （900 行实弹教训）——本篇只讲「怎么干活」，AGENTS.md 记「为什么这么干、踩过什么坑」。
> 遇到两者冲突，以 AGENTS.md 为准；本篇过期了就改本篇。
>
> 想按角色找文档 → [README.md](README.md)。

## 一、这系统是什么

扁鹊（bianque）是**智能运维多智能体平台**：用户用自然语言报障，平台把它路由给
对应的运维专家 Agent，产出可执行的诊断与处置方案，**变更类操作一律走人工审批闸**。

三个不可协商的设计取舍（改动前先确认没有违反）：

1. **审批硬闸**：处置类动作必须经审批单（deny-by-default，超时即拒），执行凭据
   一次性核销。改执行链路时不得绕过。
2. **权限即拓扑**：没有工具就查不了——专家能不能用某个工具，由「专家 × 工具 × 目标」
   的授权面决定，不是运行时临时判断。
3. **编排必须是代码**：路由与治理的判定是确定性代码（不是 LLM 自由发挥），
   LLM 只在**专家内部**做分析与推理。

## 二、一次请求的生命周期

```
HTTP /api/v1/sessions            biz/handler/bianque（hz 生成层）+ 手写 handler
   └─> internal/service/session   会话面：创建、入队、轮次编排
        └─> internal/engine/scheduler  编排面（确定性代码）
             ├─ 意图路由     internal/engine/scheduler/intent
             ├─ 专家派发     internal/engine/scheduler/experts
             ├─ 环节执行     internal/engine/scheduler（flow 簇）
             └─ 事件出口     internal/engine/scheduler/publish  → bq_event + SSE
```

产出**只经一条出口**：`bq_event` 表（append-only）+ SSE 广播。
任何新功能要发消息，都走 `publish` 面，不要另开一条出口——出口分叉即漏。

## 三、代码地图

| 目录 | 职责 | 规矩 |
|---|---|---|
| `internal/model` | 纯数据层 | **零内部导入**（含测试文件） |
| `internal/conf` | 配置装载 | 未知键**拒载**（严格模式）；白名单从结构体反射推导 |
| `internal/repo` | 数据访问 | 不得上溯 service / engine |
| `internal/service/<域>` | 业务域（21 个域子包 + 门面） | 域间不互相 import；跨域公共件进 `common` |
| `internal/engine/scheduler` | 编排面 | 见下「编排面的分包纪律」 |
| `internal/agents` / `internal/skills` | 专家与技能资产面 | 领域包声明；**平台治理/执行链 slug 单源在此** |
| `internal/leader` | 控制面 leader 门 | 多副本下只让 leader 跑全局控制面作业 |
| `internal/obs` / `internal/metrics` | 观测与指标面 | 指标名单源在 `internal/metrics` |
| `internal/llm` | 模型层（熔断 / 并发治理 / 观测） | 不得依赖 engine / service / repo |
| `biz/` | HTTP 接入层（hz 生成） | 依赖方向：biz → service；service 不得依赖 biz |
| `web/src/` | 控制台前端 | HTTP 只经 `web/src/api` 客户端；wire 类型是 IDL 生成件，**禁手编** |
| `idl/*.thrift` | 接口声明面 | 改 IDL 必须 `make idl-gen && make ts-gen` **成对跑** |
| `tools/` | 工具面（独立职责域，自带 Makefile） | 加工具 = 六个钉子点（见下） |

### 编排面的分包纪律（`internal/engine/scheduler`）

编排面已从「24k 行单包」拆成**契约包 + 簇子包**：

```
scheduler/
├── contract/    跨簇契约：装配类型（Deps）+ 窄接口 + 共享数据类型 —— 必须 leaf
├── intent/      意图路由        ├── publish/  事件出口        ├── pressure/ 请求压力
├── experts/     专家调度        ├── queue/     输入队列        ├── target/   目标确认
└── (根包)       宿主装配 + facade + 尚未拆出的簇
```

三条纪律：

- **子包不得 import 根包**（根包是门面）——门禁 `scripts/check-scheduler-pkg-boundary.sh`。
- **契约包必须 leaf**（不得 import 任何兄弟子包）——环会绕回来。
- **跨簇能力面用窄接口在契约包声明**，消费者侧声明、宿主适配器实现。
  簇之间互为类型引用时（簇级强连通分量）靠这个破环。

## 四、常见改动要碰的钉子点

改动前先把这张表抄下来逐项改——**漏一个就红**。

### 加一个 MCP 工具

| 钉子点 | 位置 | 漏了会怎样 |
|---|---|---|
| 工具注册 | `tools/servers/<srv>/<srv>.go` 的 `r.Add(...)` | 工具不存在 |
| 描述黄金指纹 | `tools/servers/<srv>/inventory_test.go` | 描述漂移（sha256 逐字比对） |
| manifest 工具数 | `tools/manifest/manifest_test.go` | 数量对不上 |
| selfcheck 工具数 | `tools/selfcheck/selfcheck_test.go` | 同上 |
| 出参 schema 注册表 | `tools/serverkit/registry.go` | 声明与实现漂移（注册即 panic） |
| 契约文档 | `tools/docs/contracts/tool-envelope.md` | 文档落后（无门禁，靠自觉） |

改完跑 `go test ./tools/...`（那几个数量/指纹钉子都在 `tools` 包里，只跑自己那个包的测试会漏）。
描述指纹的正确算法 = `sha256(m.Desc)` 的 hex——**先跑一次测试让它把真值打出来**，别自己猜。

### 加一个 HTTP 端点

1. 改 `idl/<域>.thrift`（声明面）
2. `make idl-gen && make ts-gen`（成对跑；漏了 TS 契约测试直接红）
3. 在 `biz/handler/bianque/` 实现（hz 生成层 + 手写 handler 分家）
4. 前端只经 `web/src/api/` 调，**请求体加 `satisfies Partial<XxxReq>`**（门禁
   `make api-body-types-check`；已带类型标注的调用点**不要**加——那会削弱保护）

### 加一个领域包（专家包）

见 [PACK_GUIDE.md](PACK_GUIDE.md)。要点：包声明的 MCP definition **缺省硬关**
（激活 = conf 覆盖，装包 ≠ 开洞）；`server: platform` 是内置工具保留授予名。

## 五、怎么跑、怎么验

```bash
make run          # 本地起（会注入 BQ_TOOLS_BIN；直接 go run 缺采集工具）
make doctor       # 自检一条命令看全貌（工具面 / 领域包 / 架构门禁 / IDL 漂移 / 配置）
make check        # 提交前门禁聚合（fmt / vet / lint / race / cover / 打包 / 工具 / 架构）
make architecture-check   # 架构治理（policy 可执行）
```

`make check` 是**提交前的唯一判据**。它红了不要绕过——先判断是**真回归**还是
**门禁自身的判据面写错了**（扫描范围 / 豁免正则 / 时间预算）。

## 六、纪律速查（细则见 AGENTS.md）

| 纪律 | 一句话 |
|---|---|
| 依赖方向先行 | 新依赖方向**先改 `docs/architecture-policy.yaml` 再写代码**；例外必须显式登记 + 写拆除条件 |
| 声明必须被执行 | 写了「规则」但没有执行体接上 = 规则不存在（判据面写对、范围扫对） |
| 证据层 ≠ 渲染层 | 落库存原文、报告给截断版；**摘要不能冒充证据** |
| 探活分语义 | 端口通 ≠ 凭证可用；「我测的东西失败了」≠「我没测成」 |
| 静默退化最贵 | 库里的 opt-in 能力不传 = 静默退化成缺省；配置面的静默丢弃比报错更贵 |
| 失败模式不对称 | 多跑（幂等作业）可接受；静默停摆不可接受 → 选 fail-open |
| 外部前提必须成立 | 依赖「外部前提」的方案 = 没有方案；「提交过」≠「修好了」 |
| 门禁的假红也要修 | 门禁时好时坏，人就会开始绕它——那时它比没有门禁更坏 |
| 拆包的别名 | 门面用 `type X = pkg.X`（编译期同一类型）；包装结构体会让跨包类型断言静默失效 |
| 批量改造先量形态 | 别用「统一的新形态」覆盖「已有的更强形态」——那看着更规范、实则保护被削弱 |
| 批次号先领 | 并行会话共用 master，开新批次先在 `BATCHES.md` 领号再提交 |

## 七、并行会话纪律

多会话共用一个 master 时：

- **不碰别人在途的改动**：动手前 `git status` 看归属；不用 `git stash` / `git checkout` /
  `git reset` / `git add -A`；提交用**显式路径**限定。
- **删除文件用可恢复删除**（`mavis-trash`），不用 `rm`。
- 门禁恒红且**与你的改动无关**时，先查门禁自己（扫描范围 / 豁免正则 / 时间预算），
  再判断是不是真回归。
- 两边都在改同一个文件 → **停下来协调**，不要各改各的再合并。
