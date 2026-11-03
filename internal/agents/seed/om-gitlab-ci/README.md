# om-gitlab-ci —— 内网 GitLab CI 触发诊断与问题定位包（v0.1.0）

把内网 GitLab（om-gitlab）的 CI 失败接进扁鹊：流水线失败**自动触发**诊断会话
（webhook 事件源，钉 om-gitlab-ci-analyst），专家按固定方法论**定位**根因——
失败 job 圈定 → trace 尾部取证 → 环境面/真失败/资源面归因三分 → 元凶提交关联
（上次同 ref 成功流水线为基线取增量合入）。

## 触发链路（零平台代码，复用扁鹊 webhook 事件源平面）

```
GitLab 流水线失败
  │  A 形态：原生 pipeline webhook（零 CI 改动）
  │  B 形态：when:on_failure 兜底 job（头完全可控，同源同形载荷）
  ▼
POST /api/v1/hooks/gitlab-ci          ← 扁鹊摄取端点（鉴权→限频→过滤→模板）
  │  filters: object_kind=pipeline ∧ object_attributes.status=failed
  ▼
incident 会话（expert_slug 钉 om-gitlab-ci-analyst，creator=webhook:gitlab-ci）
  ▼
om-gitlab-ci-locate 方法论（http_query + ask-ops 只读取证）→ 终报
```

整链对扁鹊是**配置**（事件源）+**内容**（本包），不动平台代码；治理链零旁路——
机器身份会话的审批/执行策略与人工会话同语义。

## 构成

```
packs/om-gitlab-ci/
├── pack.yaml                          # 包清单（provides 与实际资产双向对齐）
├── credentials/om-gitlab.yaml         # 凭证类型：base_url + PAT（read_api；/api/v4/user 鉴权探测）
│                                      #   query_auth 声明式鉴权（http_query 自动带 PRIVATE-TOKEN）
├── skills/
│   ├── om-gitlab-ci-locate/           # CI 失败问题定位方法论（触发会话与人工提问双入口）
│   └── om-gitlab-ci-trigger/          # 触发接入与判读（源配方五件套/两形态/没触发排障）
└── om-gitlab-ci-analyst/              # 专家：agent.yaml + prompt.md
```

无 MCP 声明：采集全走 REST v4（http_query 声明式 + ask-ops curl 大日志 tail），
不需要桥。

## 触发接入（两形态二选一，双配=双会话）

### 第一步：装包 + 激活

```bash
# 扁鹊主仓根（CGO_ENABLED=0）：
go run ./cmd/bq-markettool install --url /path/to/bianque-hub-inner --pack om-gitlab-ci --api http://127.0.0.1:8900
# 控制台重载（或重启）生效；专家 imports/om-gitlab-ci-analyst 就位
```

凭证：控制台凭证页建 `om-gitlab` 类型实例，**实例名就叫 `om-gitlab`**（http_query 的
`credential` 参数按实例名解析，非类型名——名字对不上专家报「凭证实例不存在」；站点若
已持有 GitLab PAT 如 gitlab-internal，复用同一 token 值即可——类型按包命名空间隔离，
互不冲突）。装包≠开洞：本包的「开洞」位有两处，都在站点侧——①凭证实例（上）；
②**ask-ops 绑定加 `om-gitlab:*`**（conf `mcp.servers.ask-ops.credentials` 列表追加
`'om-gitlab:*'` 后重启，OM_GITLAB_URL/TOKEN 才会注入 ask-ops 子进程，curl 大 trace
通道才通；不加则专家只剩 http_query 一条通道）。

### 第二步：建 webhook 事件源（控制台 webhook 页，或管理 API 等价物）

```json
{
  "name": "gitlab-ci",
  "entry": "incident",
  "expert_slug": "imports/om-gitlab-ci-analyst",
  "filters": [
    {"path": "object_kind", "op": "eq", "value": "pipeline"},
    {"path": "object_attributes.status", "op": "eq", "value": "failed"}
  ],
  "template": "【GitLab CI 失败自动诊断】webhook 源: gitlab-ci。项目 {{project.path_with_namespace}}（id {{project.id}}）流水线 #{{object_attributes.id}}（ref {{object_attributes.ref}}，sha {{object_attributes.sha}}，source {{object_attributes.source}}）状态 {{object_attributes.status}}（duration {{object_attributes.duration}}s），提交人 {{user.name}}。请按 om-gitlab-ci-locate 方法论定位失败原因并给出修复建议。",
  "rate_per_min": 6
}
```

要点：`rate_per_min` 显式给值（webhook 源每事件一会话、无风暴合并，限频是唯一的风暴
闸）；模板只取锚点标量字段（payload 大时勿整包 `{{_raw}}`，渲染结果 >16KB 截断）。

### 第三步（二选一）：GitLab 侧事件生产

**A 形态（推荐）——原生 pipeline webhook，零 CI 改动**：项目/群组 Settings → Webhooks
→ URL=`<扁鹊>/api/v1/hooks/gitlab-ci`、Trigger 勾 **Pipeline events**、secret 填源
secret，并**加自定义头 `X-Webhook-Token: <secret>`**——GitLab 原生把 secret 放
`X-Gitlab-Token` 头，扁鹊认 `X-Webhook-Token`/`Authorization: Bearer`，头名对不上
=401（以站点实例是否提供 webhook 自定义头为准；无此能力走 B 形态）。

**B 形态——CI 兜底 job，头完全可控**：`.gitlab-ci.yml` 追加（伪造与原生同形的载荷，
打同一个源，过滤器与模板零改动通用）：

```yaml
ci-failure-report:
  stage: .post
  when: on_failure
  allow_failure: true          # 上报器永远不再弄红流水线
  image: curlimages/curl:latest
  script:
    - |
      curl -sS -X POST "$BIANQUE_HOOK_URL/api/v1/hooks/gitlab-ci" \
        -H "X-Webhook-Token: $BIANQUE_HOOK_TOKEN" \
        -H "Content-Type: application/json" \
        -d "{\"object_kind\":\"pipeline\",\"project\":{\"id\":$CI_PROJECT_ID,\"path_with_namespace\":\"$CI_PROJECT_PATH\"},\"object_attributes\":{\"id\":$CI_PIPELINE_ID,\"iid\":$CI_PIPELINE_IID,\"status\":\"failed\",\"ref\":\"$CI_COMMIT_REF_NAME\",\"sha\":\"$CI_COMMIT_SHA\"}}"
```

（`$BIANQUE_HOOK_URL`/`$BIANQUE_HOOK_TOKEN` 走项目/群组 CI Variables，masked；CI
变量拿不到「哪个 job 失败」——失败 job 由定位方法论经 API 圈定，别在载荷里硬塞
$CI_JOBID。）

### 验证

```bash
curl -sS -X POST '<扁鹊>/api/v1/hooks/gitlab-ci' \
  -H 'X-Webhook-Token: <secret>' -H 'Content-Type: application/json' \
  -d '{"object_kind":"pipeline","project":{"id":1,"path_with_namespace":"demo/x"},
       "object_attributes":{"id":42,"status":"failed","ref":"main","sha":"deadbeef"}}'
# 期望 {"accepted":true,"session_id":"sess-…"}；控制台出现 gitlab-ci 触发的 incident 会话
```

没触发按 om-gitlab-ci-trigger 技能第 5 步排障（源在不在→鉴权 401→限频 429→过滤
200+accepted=false→模板空锚点→GitLab 侧 Recent deliveries），每段附管理面「最近
触发」留痕证据（保留 7 天）。

## 采集面（专家怎么取数，全只读）

| 通道 | 用途 | 鉴权 |
|---|---|---|
| `http_query`（platform 工具） | REST v4 结构化取数：项目解析/流水线/job 清单/提交/MR/runner 清单 | query_auth 声明式（自动带 PRIVATE-TOKEN，免子进程） |
| ask-ops `run_readonly_command` | 大 trace 取证：`curl + tail` 尾部截取（http_query 响应限长会截头） | `$OM_GITLAB_URL` / `$OM_GITLAB_TOKEN`（凭证 inject.env） |

授权对账：包内专家已带 `tools: [{server: ask-ops}, {server: platform, allow: [http_query]}]`；
站点自装专家须自补同名授权——契约在而授权缺=专家拉起了却取不了数。

## 边界（与公共仓分工）

- GitLab **实例本体**（502/打不开/readiness）、**仓库推拉与认证**（push/clone/gitaly/
  LDAP/token）→ 公共仓 gitlab-ops；
- **通用交付链分诊**（Jenkins 队列/Harbor 制品库/ArgoCD 同步/runner 掉线分诊）→
  公共仓 cicd-ops；
- 本包=本站点 om-gitlab **CI 失败的触发接入 + 问题定位**（job 日志取证深度，含元凶
  提交关联与触发链路），路由词全部复合限定不与上两者抢词。

## 变更面声明（全只读）

本包全只读：专家不触发重跑、不取消流水线、不改 CI 配置、不动 runner——修复动作一律
`requires_approval` 交人执行；凭证类型只建议 read_api scope，写权限不进本包。
