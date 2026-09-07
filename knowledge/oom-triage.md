# OOM 判读规则（内存 OOM 排查）

## 判定标准
- journalctl -k | grep -i "killed process" 出现 OOM Killer 记录即确认发生过 OOM。
- 判断"是否正在发生"：MemAvailable 低于总内存 10% 且持续，为高风险。
- Swap 已用 >50% 视为内存压力信号（需结合负载趋势）。

## 排查步骤
1. `journalctl -k --since "24 hours ago" | grep -i oom` 确认历史事件。
2. `free -h` 与 `ps aux --sort=-%mem | head -10` 定位内存大户。
3. 检查 /proc/meminfo 的 CommitLimit 与 Committed_AS 判断超卖。

## 麒麟口径
- V10 SP1 内核 4.19 的 memcg OOM 与 cgroup v1/v2 语义有差异，容器场景优先看 cgroup OOM。
- 采集受限（非 root）时如实标注，不得推断"无异常"。
