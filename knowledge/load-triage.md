# 高负载排查 SOP（CPU/负载）

## 阈值启发式
- load1 > 核数×1.5 视为紧张；load 持续下降中则观察即可。
- 排查顺序：top 看 CPU 大户 → iostat -x 1 看 %util（IO 等待会推高 load）→ vmstat si/so 看 swap 抖动。

## 常见根因
1. 计算密集进程（编码/编译/挖矿）。
2. IO 等待（iowait 高，load 高但 CPU 空闲）。
3. 容器宿主共享内核：容器内看到的 load 是宿主的（容器环境误判高发点）。

## 注意
- macOS/非 Linux 目标机：free/iostat 等命令不存在，采不到即如实标注，不得推断"无异常"。
