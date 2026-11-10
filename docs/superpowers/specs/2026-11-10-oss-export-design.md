# 扁鹊开源版设计：tuxbuddy/bianque 双轨持续同步（批次五百五十一）

> 2026-11-10 立项；用户决策链：范围=整仓 community edition；发布地=github.com/tuxbuddy/bianque；
> 许可证=Apache-2.0；主线关系=双轨持续同步（内部 Forgejo 主线不变，脱敏增量经同步器定期进公开仓）。
> 「平台代码不上 GitHub 任何形态」纪律因本批显式开例外：OSS 出口单源=tuxbuddy/bianque，仅经
> oss-sync 工具，禁直推 GitHub——规则修订与工具同批落地。

## 0. 结论速览

- **同步器是一等交付物**：策略单源 `docs/oss-sync-policy.yaml` + 确定性变换工具
  `internal/tooling/ossync`：git archive HEAD → 排除 → 模块路径前缀重写 → 禁词 fail-closed
  扫描 → 管辖面写入公开仓 → 构建门 → 机械模板提交（只 commit 不 push）。
  同步器只做两类内容变换（排除+重写），**保持哑**；残余禁词在源侧净字；漏改由禁词门禁兜底成硬红。
- **泄密面实测**：722 文件命中禁词，其中 ~694 个是模块路径 import 行（前缀重写机械消掉）；
  真实残余 ~15 文件 / ~40 处（rd1/rd2 集群别名与内网叙事，多在测试注释/夹具/seed 提示词）。
- **公开仓两区制**：管辖面（.oss-managed.json manifest 钉住，同步器只动此区）+ 公开侧自有件
  （LICENSE/README/CHANGELOG/.github 等，同步器永不可触碰；源单=内部仓 deploy/oss/，策略排除）。
- **依赖仓全部公开**（GitHub 实测 200：oagentkit / yi-nology×3 / oekit）⇒ 外部可构建前提成立。
- **企业门控零消费方**（HasFeature 无调用点）⇒ 整仓事实上全 community，无企业代码需剥离；
  授权机制（公钥校验、私钥永不入仓）随整仓开源无泄密面。

## 1. 决策记录

- **范围**：整仓 community edition——商业模型已定案社区版 ¥0（PRODUCT_EVOLUTION §2.4–2.5）。
- **发布地**：github.com/tuxbuddy/bianque——tuxbuddy=既定品牌 org；agentkit/harness 组件库公共化
  （原 tuxbuddy 方案）另行立项，与本批正交。
- **许可证**：Apache-2.0——对标盘全 Apache-2.0（k8sgpt/HolmesGPT/kagent/OpenOcta）。
- **主线关系**：双轨持续同步——不做一次性切主线，215 生产链不受影响。

## 2. 拓扑

```
内部主线 git.enjoye.top/enjoydream/bianque（Forgejo）
        │  make oss-sync（手动，每批次落地后跑）
        ▼
oss-sync 同步器（策略单源 docs/oss-sync-policy.yaml；只 commit 不 push）
        ▼
公开仓 github.com/tuxbuddy/bianque（fresh history 首发，Apache-2.0）
        ▲
        │  --verify-only（同一 policy + 同一工具复验）
公开仓 CI 禁词门禁（文件面 + PR/commit 信息面）
```

- 公开仓=管辖面（同步器只动此区）+ 公开侧自有件两区。
- 公开侧自有件的源单在内部仓 `deploy/oss/`（策略 exclude，永不导出），bootstrap 时手工复制进公开仓。

## 3. 泄密面盘点（2026-11-10 实测）
## 3. 泄密面盘点（2026-11-10 实测；同日实施订正）

> **实施订正（净字实跑后）**：初估「真实残余 ~15 文件/~40 处」严重低估——`\b215\b` 叙事形态
> （「215 实弹/215 生产」类生产节点叙事注释）遍及 **~100 文件/数百行**，已按叙事形态机械置换
> （215 实弹→生产实弹 等）源侧净字；夹具内网 IP 真值 10.44.56.107（7+ 处）已换 RFC 5737
> 文档 IP。policy 校准决定：private-ip 规则只拦**观测内网段 10.44.x** + 192.168 + 172.16-31
> （教科书夹具段 10.0.0.x/10.1.1.x 不拦=已知取舍，记录在 policy 注释）；lineageLayout.ts
> 的 `COL_X=[20,215,410]` 是合法代码字面量→allowlist；deploy/ 与 scripts 部署基建（含
> check-deploy-gate/preflight 与 lib/deploy-*）整体排除导出。tools_plane.go 因并行会话
> 在途（3 行 WIP）延后补批（其 rd2 ×3 处）。

- 722 文件命中禁词（enjoye.top/kylin.me/jihulab/rd1/rd2）；~694 个为模块路径 import 行。
- **真实残余**（剔模块路径后逐文件实测，~40 处）：
  - internal 12 件：runner/tools_plane_variant_test.go(9) / runner_target_render_test.go(9) /
    scheduler/target/target.go(3) / scheduler/target/target_test.go(5) / agents/registry.go(1) /
    runner/tools_plane.go(2) / runner/assemble.go(1) / service/chain/chain_svc.go(1) /
    service/chain/chain_svc_test.go(1) / mcpclient/assemble_test.go(1)
  - web 1 件：web/src/components/session/TargetPendingCard.test.tsx(3)
  - seed 2 件：internal/agents/seed/os-basics/CHANGELOG.md(5) / k8s-health/prompt.md(4) → **改上游 hub**
  - 根上 Makefile(2，性质待核)；README.md 排除导出（公开侧自有件覆盖，无需净字）
  - 内部件排除导出：AGENTS.md / BATCHES.md / bianque-pending.md / bianque-component-dependency-report.md /
    etc 环境件（config-real/cluster-*/a7/uiopt 等） / scripts/deploy-215.sh 等内部部署/评测脚本 /
    deploy/nav + deploy/launchd / CHANGELOG.md（312 处批次叙事，公开侧自建）
- docs/ 白名单外全排除；候选白名单：ARCHITECTURE / CONFIG_REFERENCE / PACK_GUIDE / CREDENTIALS_GUIDE /
  EXTERNAL_INTEGRATION / ALERT_RULES / MCP_REMOTE / ENGINEERING——**终版以禁词扫描为准**
  （候选逐件过扫描，命中件除名或源侧净字后再进）。
- sdk/ 2 tracked 件实施期逐个判（禁词扫描裁决）。

## 4. 策略单源 schema（docs/oss-sync-policy.yaml）

```yaml
public:
  repo: github.com/tuxbuddy/bianque
  commit_template: "sync: import through {{.InternalSHA}} ({{.Date}})"
rewrite:
  - from: git.enjoye.top/enjoydream/bianque
    to: github.com/tuxbuddy/bianque
rewrite_extensions: [.go, .mod, .md, .yaml, .yml, .json, .sh, .txt]
forbidden:
  - name: internal-module-path
    pattern: 'git\.enjoye\.top'
  - name: internal-hosts
    pattern: 'kylin\.me|jihulab'
  - name: cluster-aliases
    pattern: '\brd1\b|\brd2\b'
  - name: legacy-port-215
    pattern: '\b215\b'
    allowlist: []   # 实施期校准：合法数字巧合白名单
  - name: private-ip
    pattern: '(^|[^0-9.])((10\.\d{1,3}\.\d{1,3}\.\d{1,3})|(172\.(1[6-9]|2\d|3[01])\.\d{1,3}\.\d{1,3})|(192\.168\.\d{1,3}\.\d{1,3}))'
  - name: secret-shapes
    pattern: '(?i)(access[_-]?key|secret[_-]?key|password|token)[\"'']?\s*[:=]\s*[\"'']?[A-Za-z0-9/+]{20,}'
    allowlist: []   # 实施期校准
```

- pattern 用 RE2；name 必填（报错定位）；allowlist=路径 glob，命中但在白名单内=放行但**留痕打印**
  （「不报警」与「不留痕」是两件事——AGENTS.md 批次四百二十三同款纪律）。
- policy 文件自身随导出（公开仓 CI 用同一份 policy + --verify-only 复验——两侧同源才叫钉契约）。

## 5. 同步器算法（唯一权威版）

```
 1. 读 policy：解析失败=非零退出（未知键/坏正则即失败——archcheck/strict-conf 同款纪律）
 2. git archive HEAD（--source 仓，缺省=当前仓）→ 内存 tar 流（untracked 自动排除）
 3. exclude（路径/目录 glob）→ include（docs 白名单文件级拉回）
 4. rewrite：rewrite_extensions 集合内的文本件做字节前缀替换
    （漏改兜底=第 5 步扫描 git.enjoye.top 零命中）
 5. 禁词 fail-closed 扫描最终导出树：命中打印 文件:行 + 规则名，非零退出
 6. --verify-only 到此为止（两形态：内部仓=导出产物预检，跑 2–5 不写入；公开仓 CI=对当前仓树
    只跑禁词扫描 + policy 解析复验——无内部源，不验可重复性）
 7. 物化导出树到临时目录
 8. 读公开仓 .oss-managed.json → 删管辖面内已消失路径 → 写入新树 → 重算管辖面
    管辖面 = 本次写入面 ∪ (上次面 ∩ 新树)；manifest 文件自身在管辖面
 9. git status 公开仓：空 diff ⇒ no-op 退出 0（幂等）
10. 构建门 fail-closed：公开树 go build ./... 必须绿才 commit
11. commit（模板生成提交信息，机械零泄密）；不 push（push=用户显式外向动作）
12. 自毁保护：--source 仓 go.mod module == policy.public.repo ⇒ 非零退出拒绝
```

## 6. 源侧净字清单（一次性，内部仓+hub 仓）

- runner 2 件（tools_plane_variant_test.go / runner_target_render_test.go，各 9 处）：
  叙事先摘录 BATCHES.md → 注释/夹具改中性词（cluster-a/b）；只改注释与夹具字符串，断言不动；
  改完跑受影响 Go 用例。
- scheduler/target 2 件 + agents/registry.go + runner/assemble.go + mcpclient/assemble_test.go +
  service/chain 2 件：注释/夹具中性化，跑受影响 Go 用例。
- web TargetPendingCard.test.tsx：夹具 rd1/rd2 → cluster-a/b，断言不动；跑受影响前端用例。
- Makefile 2 处：先核性质（grep -n 215 Makefile）——注释改写；若为 deploy-215 目标行→评估目标名中性化。
- seed 2 件 → **改上游 hub**（yi-nology/hub os-basics 同名文件）→ pack-lint →
  `bq-markettool seed-sync --hub <hub> --apply` 回填。
- AGENTS.md 架构治理节加出口例外（三句）：OSS 出口单源=tuxbuddy/bianque、仅经 oss-sync、禁直推 GitHub。

## 7. 公开侧自有件（同步器永不可触碰区；源单=deploy/oss/，策略排除）

- LICENSE（Apache-2.0 全文）
- README.md（公开版重写；quickstart 必须起隔离实例实测走通——PRODUCT_EVOLUTION §1.2 教训）
- CHANGELOG.md（公开侧自建；内部 CHANGELOG 含批次叙事不导出）
- .github/workflows：CI（build+test 抽样+禁词门禁文件面+PR/commit 信息面）+ release（tag→二进制/镜像）
  CI 禁词门禁 = 同一 policy + ossync --verify-only（跨侧契约钉：两侧同一份 policy）
- CONTRIBUTING/SECURITY/CODE_OF_CONDUCT（公开版纪律承接）
- quickstart compose（SQLite 缺省、mock LLM 可选形态）
- 公开仓创建与首次 push = 用户显式外向动作（本批交付 staging 件+工具+门禁，不代创建公开仓）。

## 8. 验收表

| # | 验收项 | 判据 |
|---|---|---|
| A1 | 正向：同步当前 HEAD → 公开树 go build 绿 + manifest 正确 + 二次同步 no-op | 幂等用例钉住 |
| A2 | 反向·禁词：注入 kylin.me → sync 红且指名文件:行；还原复绿；变异：临时删一条 forbidden 规则→门禁漏拦=判据无牙证明 | 变异打在判据读取的量上 |
| A3 | 反向·自毁保护：--source=公开仓自身 → 非零退出拒绝 | fail-closed |
| A4 | 反向·自有件保护：LICENSE/README 等公开侧件在 sync 后字节级不变 | mini 仓夹具钉「manifest 外路径零改动」 |
| A5 | policy 解析失败：未知键/坏正则 ⇒ 非零退出 | WithStrict 级严格解码（conf 收编面同款） |
| A6 | 模块路径漏改兜底：注入含 git.enjoye.top 的导出件 → sync 红 | 「漏改=硬红非静默」用例 |
| A7 | 构建门：公开树 build 红 ⇒ sync 拒绝 commit | fail-closed 用例 |
| A8 | 幂等：二次同步 no-op，无空提交 | 用例钉住 |
| A9 | 公开仓 CI：workflow 与 --verify-only 形态一致 | 静态审查+人工终验（公开仓创建/push=用户动作） |

## 9. Bootstrap 与不做清单

- **Bootstrap 程序**：公开仓创建（GitHub 上 tuxbuddy org 下建 bianque 仓）与首次 push = 用户显式外向动作；
  工具侧交付：deploy/oss/ 下 staging 全套公开侧件（LICENSE/README/CHANGELOG/.github/CONTRIBUTING 等）+
  bootstrap 说明文档（复制步骤 + 首次同步步骤）。
- **不做清单**：不改变 tuxbuddy 组件库方案（agentkit/harness 公共化）立项状态；不切主线；
  e2e 套件不新增段（同步器是仓内工具，单测+实跑验证；e2e 已全沙盘化与本批无关）；
  release 流程只交付 workflow 文件形态，不代发布 v0.1.0——首版本号与发布节奏=用户决策。
