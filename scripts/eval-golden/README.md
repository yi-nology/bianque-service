# 金标准评测（诊断质量基线）

> 治理规矩「让『诊断得对』第一次变得可验证」的落点：e2e 310+ 条全是工程断言，
> 没有一条验证诊断质量——本目录用 23 条金标准工单 + 真实 LLM 跑分补上这一块。

- `cases.tsv`：23 条工单（批次一百三十二追加 3 条 consensus 合议用例后实数）（id/entry/host/input/期望域提示）。覆盖 os-basics 六域、
  巡检链、安全面、8 个 oo-devops 归化员工域、概念类降级路径。
- `cmd/evalgolden`（Go）：起隔离实例（BQ_EVAL_PORT=8946、data-eval/ 独立库），逐条建会话等终态，
  抓最终报告落 `out/<ts>/<id>.md` + `summary.csv`。**真实 LLM，消耗额度**。
- `score.md`：人工打分表（路由/结论/证据三维度各 0–2），归档为 `baseline-<日期>.md`。

## 跑法

```bash
export OPENAI_API_KEY=sk-...              # 缺 key 会静默回退 mock——评测无效，注意总览横幅
export BQ_TOOLS_BIN=.../bianque-tools-darwin-arm64   # 可选；无则工具面降级
go run ./cmd/evalgolden
# 或 make eval-golden
# 定向补跑（批次一百三十二）：-only 子串过滤 id，不重烧全量额度，可与断点续跑叠加
go run ./cmd/evalgolden -only consensus
```

## 纪律

1. 首轮跑完必须归档基线，之后每轮对照基线看回归，不与「上一次印象」比。
2. 单条 0 分必须写明失败原因（路由错/编造证据/越权话术），失败模式进 bianque-pending.md。
3. 工单改动走 cases.tsv diff（改一条要说明为什么），不悄悄换题。
