---
name: log-analyzer-diag
description: 日志深度分析诊断 playbook。指导 log-analyzer agent 用 get_logs 采集日志（按级别/时间/服务过滤），进行日志筛选与人工判读、结果融合。
mode: on_demand
version: 1.0.0
maturity: frozen
requires_mcp:
  - server: ask-ops
    tools:
      - get_logs
---

## 数据来源

日志采集统一走 **ask-ops MCP 的 `get_logs` 工具**（非本机 bash）：

```
get_logs(host, service="", level="err", since="1 hour ago")
```

- `host`：目标主机（未指定默认本机 localhost）
- `service`：按服务过滤（如 sshd、nginx）
- `level`：日志级别（err/warning/info 等），默认 err
- `since`：时间范围（如 "1 hour ago"、"today"）
- 返回：journalctl 按级别/时间过滤 + dmesg 错误级 + 按服务查询的结果

> 本 skill 不执行任何 bash 命令；采集全部经 ask-ops MCP 工具完成。

## 日志筛选与判读

| 维度 | 判读要点 |
|------|----------|
| 级别 | 优先看 err/warning；info 仅作上下文佐证 |
| 时间 | 按 `since` 收敛时间窗，异常集中在某时段 = 事件时间线线索 |
| 服务 | 按 `service` 聚焦单服务，跨服务报错 = 依赖链问题 |
| 重复 | 同一错误高频重复 = 持续故障/重试风暴，优先级高 |
| 新增 | 与已知正常基线对比，新增错误 = 变更引入 |

判读流程：
1. 先用 `level="err"` 全量扫错误 → 定位报错服务/子系统
2. 命中服务后按 `service=` 聚焦，取该服务日志明细
3. 结合时间窗重建事件时间线（先出现什么、后出现什么）
4. 人工判读：错误模式 → 根因假设 → 用证据行支撑结论

## 结果融合规则

```
筛选后的日志（按级别/时间/服务收敛） → 根因结论

1. 错误明确 + 证据行充分 → confidence=high
   根因 = 错误模式解读（引用关键日志行）
2. 有错误但证据不足 → confidence=medium
   根因标"基于日志推断"，靠证据行解读
3. 无 err 日志 且 用户坚持有问题 → confidence=low
   建议：扩大时间范围（since 拉长）/换服务/换级别重查（均在 `get_logs` 参数内重试）
```

## 复用约束

不重复解析已在上下文的数据（每次 task 分派 = 全新上下文子会话，不跨子会话 resume，故复用仅限**当前子会话内**）：
- 若本子会话上下文已有同一日志的采集结果，直接复用，勿重复采集
- 仅以下情况才重新采集：
  ① 用户提供新日志范围/服务
  ② 用户要求换级别/时间窗重查
  ③ 需扩大时间范围交叉验证

跨子会话的复用靠 JSON 报告承载（调度器中介），不靠 task resume。

## 约束

- snippet ≤200 字符，只引用关键行
- 不猜测：无异常时如实标注"未检出异常"
- 不执行写操作、不跑 bash、不连外网
