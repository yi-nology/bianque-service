# 容器环境采集限制（运维 Agent 必读）

- 容器共享宿主内核：uptime/load/hostname 反映的是宿主机，不是容器自身。
- 无 systemd：journalctl/systemctl 不可用；服务状态改查 /proc/1 与进程列表。
- 非 root 采集：部分 /proc 计数与日志不可读，"采不到"≠"不存在"，如实标注。
- 内存限额：cgroup /sys/fs/cgroup/memory 下的限额才是容器真实上限，free 显示的是宿主。
