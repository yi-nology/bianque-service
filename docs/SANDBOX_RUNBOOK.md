# 沙箱运行手册（M3-B1）

> 依据：`docs/superpowers/specs/2026-12-02-loopforge-full-lifecycle-design.md` §5.2 / §5A.5 / §5A.6。
> 批次口径：B1 交付「生命周期 + 配置 + 回收」；工具面通道/审批联动在 B2/B3。**缺省关闭**。

## 1. 开关与行为

```yaml
sandbox:
  enabled: false        # 缺省关：执行面走既有路径（本机/远端 SSH），零行为变化
  backend: docker       # docker（本地/单机）| k8s-job（集群原生 Pod/Job）
  image: ""             # 启用态必填；离线环境需预热到私有 registry/本地镜像
  work_dir: ""          # 驻留环境缺省工作目录（空=镜像缺省）
  ttl: 3600s            # 泄漏兜底（下限 60s）；逐调用墙钟预算是另一轴
  docker_endpoint: ""   # 空=宿主缺省 socket；unix:///path 或 http://host:port
  k8s_namespace: ""     # k8s-job 专用命名空间（生产应显式给专用 ns）
  k8s_service_account: "" # RBAC 由集群侧预先准备，本服务只注入名字
```

- 启用但 `image` 为空 / `backend` 非法 / `ttl < 60s` ⇒ **启动即拒**（fail-fast，不半启用）。
- 关闭时构造禁用态服务：`Ensure/Exec` 报 `sandbox: 未启用`，调用方回落既有执行路径。

## 2. 会话语义（上游 containerbackend.Session）

- 一键一会话：`ExecutionID=runKey` 幂等对账（同键活会话命中复用，响应丢失不产生第二份）。
- `Create → Exec* → Destroy`；同会话 Exec 可并发但共享环境（工作目录/依赖延续）。
- 失败判据两层：`error`=基础设施故障（会话没了/通道断）；`Result.OK=false`=调用自身失败。
- TTL 是泄漏兜底不是预算：到点回收；`ReapIdle` 由调用方周期驱动（B2 起随调度拍接入）。

## 3. 部署形态

| backend | 适用 | 宿主前提 |
|---|---|---|
| `docker` | 本地/单机（LoopForge 式） | Docker socket 访问；42 离线需本地镜像 |
| `k8s-job` | 控制面部署于 k8s | 专用 ns + ServiceAccount；Role/RoleBinding 集群侧准备；不碰宿主 Docker socket |

挂载缺省**全拒**（上游 MountPolicy 零值 fail-closed）：沙箱不挂宿主目录，工作区在容器内自建。
需要挂载时必须显式装配白名单（B2 按 runbook 决策）。

## 4. 安全边界（§0.2 裁定 a）

- 沙箱只承担**本地草稿/采集隔离**；远端真机 ops（SSH/kubectl）**不经沙箱**，走宿主侧结构化代理 + 既有审批闸（toolgate/方案提审）。
- 沙箱不承诺调用级「至多一次」：跨进程去重归宿主台账（SideEffect 账本），与上游契约同一边界。
- 镜像面：禁用公网拉取（43 现状），基镜像走私有 registry/离线拼装；资源限额经 `SessionSpec.Budget.MaxMemory` 在创建期兑现。

## 5. 工具面（M3-B2）

沙箱启用后注册 platform 内置工具 **sandbox_exec**（`sandbox.enabled=false` 时不注册——
专家 grant 按名解析自然缺失，不产生「工具在但必失败」的空壳）：

- 入参：`{"args":["bash","-lc","…"], "work_dir":"", "timeout_seconds":120}`（argv 不经 shell）。
- 会话身份只取请求 ctx 的 `com.bianque/session_id`（模型改不了归属）；无会话拒绝。
- 墙钟：缺省 120s、上限 600s（超限钳制）；结果 `{session_id,sandbox_id,ok,exit_code,stdout,stderr,detail}`。
- 两层失败：工具 error=沙箱基础设施故障；`ok=false/exit_code!=0`=命令自身失败。
- **授予默认空**（全站行为零变化）；启用后由专家声明：
  ```yaml
  tools:
  - server: platform
    allow: [sandbox_exec]
  ```
- 审批/审计定性（M3-B3，详见 `POLICY_MODE_MATRIX.md` §8）：平台内置工具**不经**
  OpToolCall 审计门；`sandbox_exec` 的安全依据=封闭执行面（network=none、挂载缺省全拒、
  无宿主凭据）⇒ 沙箱内默认执行成立、写越界在工具能力上不可能。真机/集群 ops 仍走既有
  MCP 工具面 + 审批矩阵，不经本工具。给本工具加真机凭据/放开挂载网络=击穿判据，须重过审批设计。

## 6. 运维检查

- 启动日志确认：`sandbox.enabled` 与实际 backend（禁用态无后端构造）。
- 泄漏兜底核对：`ReapIdle` 周期运行；`Close` 在进程退出时收割全部会话（B2 接入生命周期钩子）。
- 失败面：创建失败上抛（引擎不可达）；销毁失败不静默（对象是泄漏面，下轮 Ensure 重建、旧对象由 TTL 兜底）。
- **管理面（LoopForge「沙箱管理」对齐，admin-only / `sandbox.manage`）**——控制台「设置 → 运行与任务 → 沙箱管理」页消费：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/v1/sandbox/status` | 配置只读呈现（禁用态返回归一缺省）+ 活跃会话清单（按最近使用倒序，idle/expired 同源派生） |
| POST | `/api/v1/sandbox/probe` | 自检：起一次性会话执行 `echo bianque-sandbox-ok` 并销毁（不污染活跃会话清单；禁用态返回 `ok=false` 原因） |
| POST | `/api/v1/sandbox/reap` | 立即回收闲置超 TTL 的会话（返回回收数；部分失败记日志，全部失败按错误响应） |
| POST | `/api/v1/sandbox/sessions/destroy` | 按 `run_key` 销毁会话（幂等） |

  - 页面「运行自检」用于启用前确认镜像/后端可用（禁用态按钮置灰）；「回收闲置会话」与每分钟 reaper 同一 `ReapIdle`；会话表展示 runKey/会话 ID/创建/最近使用/闲置/过期标记并可单条销毁。
  - 页面启用态每 10s 静默刷新（页面隐藏跳过）；失败保留存量视图（不把服务抖动当空态）。

## 7. 测试

`go test ./internal/sandbox`：禁用/配置校验/同键复用/TTL 回收/Exec 透传/幂等销毁/创建失败上抛 + Status 快照（禁用归一/活跃会话排序与过期标记）+ Probe 四态（成功回收/创建失败/命令非零退出/执行错误）。
`go test ./biz/handler/bianque -run 'Sandbox'`：wire 转换（RFC3339/闲置秒/配置字段/空切片）与 `sandbox.manage` 守卫矩阵。
真实引擎语义由上游 `containerbackend` 测试覆盖（本包不重复实现后端）。