# market/ — OpenOcta 三注册表本地镜像与离线归化

把 openocta.com 的技能/MCP/数字员工三注册表收割成本地镜像，离线归化为扁鹊原生领域包。
设计契约：`docs/superpowers/specs/2026-09-18-openocta-market-compat-design.md`（v2）。

**铁律**：`mirror/` 是唯一事实源，`curation/` 是唯一人工层，`experts/oo-devops/` 是纯构建产物——
**禁手改**（重生成会覆盖；要改内容改 curation 或 patches，要改映射改工具）。

## 布局

| 路径 | 入库 | 说明 |
|---|---|---|
| `curation/curation.yaml` | ✅ | 人工增强层：缺省/映射/skip/逐条 override |
| `curation/patches/` | ✅ | 内容级补丁（`patches/<id>/body.append.md` 追加正文；`_shared/employee-appendix.md` 员工红线段） |
| `mirror/index.json` | ✅ | 收割快照（条目+指纹+分类；zip 路径引用） |
| `mirror/zips/` | ❌ | 原始 zip 缓存 |
| `mirror/details/` | ❌ | 技能详情正文缓存 |
| `gen/` | ❌ | convert 产物：归化报告（conf 片段流已退役→包声明 definition） |
| `experts/oo-devops/` | ❌（同 experts/ 运行时目录策略） | 归化领域包（技能+专家+provenance.json） |

## 用法

```bash
# 1) 收割（技能=DevOps 子树、员工=全量、MCP=运维向分类；重跑覆盖刷新 + 指纹 diff 报告）
make market-harvest      # 等价: go run ./cmd/bq-markettool harvest -scope devops

# 2) 归化（curation 增强 → 生成包 + 员工 MCP 包声明 definition + 报告）
make market-convert      # 等价: go run ./cmd/bq-markettool convert

# 3) 验收（与 reload 同一校验矩阵，pack-lint 必须全绿）
make pack-lint           # 等价: go run ./cmd/pack-lint -dir experts

# 4) 激活某个员工 MCP server（批次五十三：包声明缺省硬关，站点 conf 显式激活）
#    etc/config-<env>.yaml mcp.servers 加同名条目（enabled: true，可覆盖定义）→ 重启。

# 全链一键（测试→收割→归化→包校验）
make market
```

包声明 definition 文件头部带逐 server 审读注释（`← 引用员工`；`⚠` 占位符值/密钥键名
——放行前必须换真实凭证或改凭证平面 credential_ref）。

更新流：重跑 harvest → `market/gen/harvest-diff.md` 给出新增/变更/下架三栏（指纹对比）→
convert 重生成（确定性，同输入同产物；变更项才变）→ pack-lint → 重启/热重载。

测试：`go test ./cmd/bq-markettool/`——fixture 集成（zip 三件套解析/skillIds 规范化匹配/
casefold 改名/黑名单/片段形态/幂等重生成/手工包保护）+ 纯函数单元（frontmatter 解析/
normKey/conf 片段/foldText）。

## 员工 MCP 关联面

convert 会把每个员工 `mcpServers` 归化为两处（批次五十三起）：
1. 专家 `agent.yaml` 的 `tools: [{server: oo-<key>}]` 授予（`oo-` 前缀保证不与既有 conf 键相撞）；
2. 包声明 `experts/oo-devops/mcp/oo-<key>.yaml` 的 `definition` 段（缺省硬关；
   定义随包版本化，升级不丢）。

激活 = 站点 conf `mcp.servers` 加同名条目（`enabled: true`，可覆盖定义）→ 重启
（conf 覆盖包声明；未激活时专家照常装配，能力降级不挡加载）。旧 conf 片段流
（`gen/mcp-openocta.yaml` + `conf-merge`）已退役：conf-merge 命令保留仅供存量
站点，新工作流禁用。

## 更新流

重跑 harvest（新指纹入 index）→ convert 重生成（同指纹条目产物一致，golden 可 diff）→ pack-lint → 重启/热重载。
OO 市场内容无逐条 license，归化产物保留 `provenance.json` 溯源（来源/指纹/上游时间），对外分发前过法务。
