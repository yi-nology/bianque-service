---
name: k8s-node-diagnosis
description: K8s 节点异常（NotReady/资源压力/调度失败）诊断方法论
mode: on_demand
version: 0.1.0
provides: [k8s-node-diagnosis]
requires_mcp:
  - server: kyaiops-tools
    tools: [kubectl_get, kubectl_describe]
---
## 触发条件

节点 NotReady、Pod Pending/ CrashLoopBackOff、调度失败事件。

## 方法论

1. `kubectl_get nodes` 看 Ready/压力条件；
2. `kubectl_describe` 问题节点/Pod，定位事件链（驱逐/探针失败/亲和冲突）；
3. 资源压力区分 CPU/内存/PID/磁盘四类，逐一排除；
4. 结论必须区分「节点层」与「工作负载层」归因。
