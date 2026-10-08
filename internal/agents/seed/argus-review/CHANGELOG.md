# CHANGELOG — argus-review

## 0.2.3（2026-10-08）

- 专家 agent.yaml 声明 `target_scope: none`（扁鹊批次二百二十五平台语义，对齐
  zentao-mini 0.2.1 / om-gitlab-ci 0.1.3 先例）：工作对象是 Argus PR 审查平台数据
  （argus /mcp API 面），不需要主机/集群诊断目标。215 实弹 sess-1008-4wpn2j9u：
  首轮未钉会话里路由选中本专家仍被「本机/远程主机/K8s」目标反问拦下，6 秒
  succeeded 空转（三个选项对本专家全是无效答案）——配套扁鹊批次二百三十三把
  豁免面从会话钉扩到路由直选（225 只认 sess.PinnedExpert，钉位 updatePinned
  之后才写，包声明单独到位救不了首轮），包声明与平台判定双向收口。

## 0.2.2（2026-10-08）

- 专家 prompt 增**呈现规范**节（人类可读性/结构化展示）：报告按统一报告 schema 的
  结构化字段出图出表——意见 severity 分布/需求判定四态→pie、意见数 top 文件→bar
  （数据一律来自真实采集，缺数不硬凑，部分样本 title 注明口径）；阻断项置顶约定
  不变，全量清单同时以短名进 impact_scopes、数字证据进 evidence[]，conclusion 只留
  定性判断+关键计数不堆千字文；severity 报告级必评（阻断项即 high 起）。

## 0.2.1（2026-10-07）

- 文案对齐 argus CHANGELOG 的**能力组视图**（触发审查/提交前预审/消费结果/巡检/
  问答/侦察/修复/插件面八组）：mcp/argus.yaml 编目按组重排+组注释，pack README
  增人读工具面表。工具集零变化（仍 v3.123.2 十三工具）。

## 0.2.0（2026-10-07）

- 对齐 argus v3.123.2（skill 文档三连更新后的基线）：工具面 10→**13**
  （+`list_tasks` 防重与巡检入口、+`search_code` 工作副本受控正则检索、
  +`review_diff_async` 异步预审落库面）。
- `argus-review-drive`：建任务前 list_tasks 防重（接管在跑任务勿重复建）；
  巡检形态输出口径。
- `argus-finding-triage`：+search_code 核实线索（命中不等于结论）；fix_finding
  分钟级耗时与超时纪律（被掐勿重复发起，改走 get_suggestion+人工）。
- `argus-diff-prescreen`：双形态——同步 review_diff（120KB 阻塞，LLM 单轮
  5-60s+ 超时对策）与异步 review_diff_async（48KB 落库面+get_report 轮询）。
- token 密钥卫生（argus v3.123.2）：credentials help 与专家 prompt 入纪律——
  旧单 token ARGUS_APITOKEN 等价 admin 勿复用进 agent 面；token 勿入库勿贴对话，
  发现泄漏提示轮换。
- 技能版本 0.1.0→0.2.0（内容变更同步升版）。

## 0.1.0（2026-10-07）

- 首版：Argus PR 审查平台对接包（内部 hub 首个 pack）。
- 专家 `imports/argus-review-analyst`（PR 审查分析专家，P3/tooling）+ 三技能：
  `argus-review-drive`（触发审查与结论判读）、`argus-finding-triage`（结构化意见处置）、
  `argus-diff-prescreen`（提交前 diff 预审）。
- `mcp/argus.yaml`：argus 原生 /mcp 十工具事实编目（v3.91.0）+ url 模式定义
  （headers $ENV 注入 Bearer；缺省 enabled:false，装包≠开洞）。
- `credentials/argus.yaml`：base_url + api_token（/reports/health 鉴权探测，
  inject.env ARGUS_URL/ARGUS_API_TOKEN 供 ask-ops HTTP 采集面）。
