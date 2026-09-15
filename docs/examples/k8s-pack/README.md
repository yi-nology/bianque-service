# k8s-pack：K8s 场景扩展包（A7 捷径——挂 k8sgpt，不自研 client-go）

> A7 改进项（spec docs/superpowers/specs/2026-09-14-aiops-uplift-design §7）。
> k8sgpt（CNCF Sandbox）官方支持 `k8sgpt serve --mcp`（12 个分析/诊断工具）——直接挂进
> bianque 的 mcp.servers 治理面即可获得整套 K8s analyzer 能力；本包只做专家面适配。

## 1. 挂载 k8sgpt（实例级，默认关闭）

```yaml
# etc/config-*.yaml → mcp.servers 追加（enabled 显式打开才生效）：
mcp:
  servers:
    k8sgpt:
      enabled: false # 按实例显式启用；启用前确认 k8sgpt 二进制与 kubeconfig 就绪
      command: ["/usr/local/bin/k8sgpt", "serve", "--mcp"]
      timeout: 2m
```

启用后 `k8sgpt` server 自动纳入治理面：自检健康检查、页面启停、审计门（只读 auto 放行）。

## 2. 包骨架

```
k8s-pack/
├── pack.yaml            # api_version/name/version/provides.analyzer_groups=[k8s]
├── analyzers.yaml       # 域 slug → sysprobe/k8sgpt 组映射（本包映射到 k8s 组）
├── k8s-health/          # 巡检域专家（agent.yaml + prompt.md）
│   ├── agent.yaml
│   └── prompt.md
└── skills/
    └── k8s-node-diagnosis/SKILL.md   # 复用 docs/examples/k8s-pack-skeleton 的技能资产
```

`analyzers.yaml`（域 → 组；k8sgpt 分析结果与 sysprobe Finding schema 字段一一映射
analyzer_id/severity/evidence/suggestion，巡检 `analyzerFirst` 路径直接复用）：

```yaml
analyzers:
  - slug: specialists/k8s-health
    groups: [k8s]
```

`pack.yaml`：

```yaml
api_version: 1
name: k8s-pack
version: 0.1.0
description: Kubernetes 诊断参考包（k8sgpt 桥接；采集面挂 k8sgpt serve --mcp）
requires_credentials: [kubeconfig]
```

## 3. 上线顺序

1. 实例安装 k8sgpt 并 `k8sgpt serve --mcp` 手工冒烟；
2. mcp.servers 挂载 enabled=true → 页面确认 server 健康；
3. 放置本包到 `experts/`（api_version 门+校验矩阵全量过）→ reload 热加载；
4. e2e/实弹：`k8sgpt analyze` 类工具经审计门留痕，巡检走 analyzerFirst（findings 驱动）。
