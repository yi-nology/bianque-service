# argus-review —— Argus PR 审查平台对接包（v0.2.0）

把 [Argus](../../../argus)（PR 自动审查 bot：多 agent 编队 R1 需求解析→R2 变更理解→
R3 完成度判定→R3.5 反思→R4 专家委派→R5 确定性裁决，报告回帖 PR）的审查能力接进
扁鹊：一个领域专家经 argus 原生 `/mcp` 工具面触发审查、判读结论、处置意见，
服务「PR 审查 / 需求复核 / 提交前预审」三类意图。

## 构成

```
packs/argus-review/
├── pack.yaml                      # 包清单（provides 与实际资产双向对齐）
├── credentials/argus.yaml         # 凭证类型：base_url + api_token（/reports/health 鉴权探测）
├── mcp/argus.yaml                 # MCP 契约：十工具事实编目 + url 模式定义（headers $ENV）
├── skills/
│   ├── argus-review-drive/        # 触发审查与结论判读（wait/轮询两形态、终态三分、六阶段完整性）
│   ├── argus-finding-triage/      # 结构化意见处置（fp 短码、get_suggestion、fix_finding、ask_argus）
│   └── argus-diff-prescreen/      # 提交前 diff 预审（review_diff 零副作用）
└── argus-review-analyst/          # 专家：agent.yaml + prompt.md
```

## 激活面（装包≠开洞，三步显性化）

1. **装包**：`bq-markettool install --url <本仓> --pack argus-review --api <扁鹊>`
   （或 `--dest` 直落 experts/ 重载生效）。
2. **MCP 挂载**：包声明缺省 `enabled:false`。站点在 conf `mcp.servers` 加 `argus`
   同名条目（或控制台 MCP 页激活）：
   - `url` 覆盖为本站 argus 地址（包定义缺省 `http://127.0.0.1:8899/mcp`，argus
     `ARGUS_ADDR` 缺省 `:8899`）；
   - token 走 **headers $ENV**：扁鹊进程 env 提供 `ARGUS_API_TOKEN`（ci 档；read 档
     只读、admin 档含误报抑制**禁入 agent 面**）；或在 conf 条目 `headers` 直接写值
     覆盖。url 模式凭证平面不覆盖 HTTP 传输（mcpdecl 红线：url 禁 `credentials:`）。
3. **凭证绑定（可选，供 ask-ops HTTP 采集面）**：控制台凭证页建 `argus` 类型实例
   （base_url + api_token，`/reports/health` 鉴权探测），`inject.env`
   （ARGUS_URL/ARGUS_API_TOKEN）供消费方子进程——不用 ask-ops 采集面可跳过。

## 边界

- 审查对象是**代码变更与需求完成度**，不是运行系统：运行时故障走对应领域包；
- argus 服务本体故障（502/webhook 不回帖/任务卡 pending）归部署面排障，本包只在
  MCP 工具报错时如实转告失败语义；
- `fix_finding` 出的沙箱补丁**永不 push**——应用面永远在人这侧，走审批；
- 误报抑制（`POST /findings/suppress`）需 admin 档 token，不在 agent 工具面。
