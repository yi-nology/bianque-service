# CHANGELOG

## 1.1.0 (2026-09-24)

- 包源归位 internal/agents/seed/k8s-pack（此前仅存运行时目录，fresh 环境不可复现）。
- 三包去重定界：本包为 K8s 集群诊断唯一入口；oo-devops k8s 双员工合并为 k8s-employee 单点兜底。

## 1.0.0 (2026-09-22)

- 统一包格式；k8s-health 域专家 + k8sgpt 分析桥接 + 节点诊断技能；需 kubeconfig 凭证。
