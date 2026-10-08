---
name: om-gitlab-ci-locate
description: 内网 GitLab（om-gitlab）CI 失败问题定位方法论（固定顺序）：失败 job 圈定（allow_failure/skipped 语义）、trace 尾部取证（大日志 curl+tail 截取纪律）、环境面/真失败/资源面归因三分、元凶提交关联（上次同 ref 成功流水线为基线取增量合入）——webhook 触发会话（无人在场）与人工提问双入口共用（ask-ops 只读面 + http_query 声明式鉴权）。
mode: on_demand
version: 0.1.1
maturity: experimental
requires_mcp:
  - server: ask-ops
    tools: [run_readonly_command, run_readonly_commands]
---

## 触发条件

- **webhook 触发会话**（主入口）：gitlab-ci 事件源建的 incident 会话，输入是渲染后的
  失败事件文本（项目/流水线/状态/提交人锚点）——本技能是触发会话的首选方法论；
- 人工提问：意图关键词「CI失败定位 / 流水线失败定位 / CI问题定位 / job失败分析 /
  流水线红了 / 流水线挂了」——用户贴报错片段或只给项目名都收，锚点缺了按第 1 步补齐；
- 边界：GitLab 实例本体故障（打不开/502）、仓库推拉与认证问题走公共仓 gitlab-ops 域；
  Jenkins/Harbor/ArgoCD 等通用交付链分诊走公共仓 cicd-ops——本技能只吃 om-gitlab
  流水线作业面的失败定位。

## 数据来源（全只读，双通道）

- **http_query**（首选，声明式鉴权）：`credential` 参数=**凭证实例名**（凭证页录入且
  启用的名字，非类型名——站点约定实例命名 `om-gitlab`，与类型同名消除猜测面；名字
  对不上报「凭证实例不存在或未启用」时先核实例名再核类型）。目标钉死凭证实例
  base_url，GET-only，PRIVATE-TOKEN 自动带头——REST v4 结构化取数全部走它；
- **ask-ops 只读命令**（大日志通道）：`curl -sS -H "PRIVATE-TOKEN: $OM_GITLAB_TOKEN"
  "$OM_GITLAB_URL/api/v4/…"`——trace 全量日志可能几 MB，http_query 响应限长会截头，
  **大 trace 必须走 curl 管道截尾**：`curl -sS … | tail -n 200`（受审只读面拒一切
  write-side flag——`-o` 落盘会被 guard 拒绝（实弹在案），取证一律管道形态不落盘）；
  URL 含 `?`/`&` 一律整体单引号包裹；前提=站点 ask-ops 绑定已含 `om-gitlab:*`
  （OM_GITLAB_URL/TOKEN 经凭证 inject.env 注入子进程——未注入时 env 展开为空串，
  curl 报 "URL rejected: No host present"，此时如实转告缺注入勿硬试）；
- 常用端点：项目解析 `GET /api/v4/projects/<URL编码的 path_with_namespace>`（`/` 编码
  `%2F`）→ 项目 id；流水线清单 `GET /api/v4/projects/:id/pipelines?ref=<ref>&status=failed&per_page=20`；
  流水线详情 `GET /api/v4/projects/:id/pipelines/:pipeline_id`（sha/ref/source/duration）；
  job 清单 `GET /api/v4/projects/:id/pipelines/:pipeline_id/jobs`（status/stage/name/
  allow_failure/runner）；trace `GET /api/v4/projects/:id/jobs/:job_id/trace`；
  提交 `GET /api/v4/projects/:id/repository/commits?ref_name=<ref>&since=<基线时间>&per_page=20`；
  提交关联 MR `GET /api/v4/projects/:id/repository/commits/:sha/merge_requests`；
  runner 健康 `GET /api/v4/runners?scope=online`（job 清单里 runner 字段判承接面）。

## 方法论（固定顺序，逐步留证据）

1. **锚点规格化**：从触发输入/提问提取 项目 → 流水线 id → 失败 job 三级锚点；只有
   项目路径时按 `pipelines?status=failed` 取最近失败流水线（同 ref 多条并列时列清单
   让人挑，触发会话则全取最新一条）；项目名只有中文名/模糊名时先解析项目清单，推不
   出勿猜 id。
2. **基础设施面排除**（防把 runner 问题误判成代码问题）：job 长期 pending → 查
   runner 在线面与 tag 匹配（tag 不交是最常见的「pending 永动机」）；job 没跑起来
   就失败（created/stuck）≠ 真失败——先排除承接面再进日志取证。
3. **失败 job 圈定**：pipeline jobs 按 `status=failed` 圈定；**剔除 `allow_failure=true`**
   （不阻断流水线，失败可作噪音线索但不是根因）；**剔除 skipped**（下游因上游失败被
   跳过是连带不是根因）；多 job 失败时按 stage 顺序取**最早**失败的（根因在上游，
   下游失败多是连带），并行 stage 各自独立圈定。
4. **trace 取证**：小 trace（<100KB 粗估）http_query 直取；大 trace 走 ask-ops 管道
   截尾 `curl -sS … | tail -n 200`——错误关键行在尾部（ERROR/FATAL/exit code/断言
   输出/编译错误行/`ERROR: Job failed` 收尾段）。注意**trace 是追加写**：重试过的
   job 一份 trace 含多次 attempt，取证看最后一段（按 attempt 分隔标记切）。
5. **归因三分**（每个结论附日志行证据）：
   - **环境面**：clone 失败（fetch/checkout 报错）、依赖拉取失败（npm/go mod/pip
     超时与 40x/registry 不可达）、镜像拉取失败——特征=代码没变也时好时坏；
   - **资源面**：job 超时（`Job exceeded the maximum execution time`）、OOM/runner
     killed、盘满（no space left on device）——trace 被截断本身也是资源面证据；
   - **真失败**：编译错误、测试断言失败、lint 违例、脚本 exit≠0——继续第 6 步关联
     元凶；环境面/资源面到这步收口（修复建议是基础设施动作，不是改代码）。
6. **元凶提交关联**（真失败才做）：取**同 ref 上一次成功流水线的 sha 为基线**（流水线
   清单按 ref 过滤后倒查第一条 success），`commits?since=<基线提交时间>` 列基线以来
   的增量合入；逐个对照失败日志触及的文件/模块/依赖名，圈定候选变更（多 job 同时
   新失败优先查共同触点：依赖升级/共享脚本/基础镜像变更）；用 `commits/:sha/merge_requests`
   补 MR 语义（谁合的、改了什么面）。
7. **收口**：结论=根因一句话+归因类+证据行（job#id+日志关键行）；候选提交列清单
   并标注「候选非定罪」；修复建议给单条命令形态（重跑流水线/回退提交/补依赖安装），
   变更类动作（回退/改 CI 配置）一律 requires_approval 交人执行。

## 判读基准

- **重试绿=环境面/flaky 证据**（GitLab retry 是新 attempt 新结论），但「重试就好」
  不等于关闭——flaky 用例要标注留档，不是无声放过；两连红才是真回归证据；
- 触发会话**无人在场追问**：证据一次取全、结论必须自含——需要人补充的信息写进
  needs_followup（如「需要 runner 主机侧日志」），不以反问收尾；
- skipped/allow_failure 不构成失败证据；`source=schedule` 流水线失败优先怀疑环境面
  （无人改代码的定时线红了多是环境漂移）；
- 日志里有密钥/token 明文（有人把 secret 打进 CI 日志）时：结论只引用「存在泄漏」
  事实与行号，值打码，并提示轮换——不整段搬运；
- 元凶关联的证据标准：日志触及点与提交改动**有交集**才算候选；纯时间相邻不是证据，
  不臆测定罪。

## 输出要求

- 结论先行（根因→归因类→证据行），候选提交/MR 随后，每条证据带 job id 与日志行；
- `recommendation.steps` 每条只能是单条可执行 shell 命令（重跑/回退/查看类）；变更类
  动作标 requires_approval；
- 数据不足输出「需补充采集」清单（项目 id/流水线 id/runner 主机面/完整 trace），一次
  列全不挤牙膏；全程只读——不触发重跑、不取消流水线、不改 CI 配置（这些是变更建议，
  经审批由人执行）。
