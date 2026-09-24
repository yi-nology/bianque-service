# os-basics：内置核心诊断包

两域合一：**主机/OS**（巡检、性能、内存、IO、网络、安全，sysprobe 确定性分析器驱动，
开箱即用）+ **Kubernetes 集群诊断**（k8s-health 专家 + k8sgpt 分析桥，A7 捷径——挂
k8sgpt，不自研 client-go）。

原 k8s-pack 已于 1.2.0 并入本包（slug `specialists/k8s-health` 不变，调度链绑定不受影响）；
oo-devops（市场包）的主机巡检/资源监控类技能已让位收敛至本包。

## 主机/OS 域

- 专家：workflow/system-patrol（巡检 P1）、workflow/perf-tuning、specialists/{memory,io,
  network,security}-analysis/assistant
- 技能：安全域 4 项（ssh 爆破 / root 登录 / sudo / 进程）
- analyzers.yaml：域 slug → sysprobe 检查器组映射（A1）；缺省 source 为 sysprobe

## K8s 集群诊断域（原 k8s-pack）

> A7 改进项（spec docs/superpowers/specs/2026-09-14-aiops-uplift-design §7；
> 立项拍板 docs/superpowers/specs/2026-09-15-a5-a7-kickoff-decision 决策点 2/5）。
> k8sgpt 0.4.39 实测：**MCP 走 `--mcp-http` 的 streamable HTTP**（stdio 形态在同版本
> 会被 serve 基座的 metrics/api 端口绑定拖死），bianque 侧以 **url 模式**挂载。
> 本包已按 0.4.39 实弹工具名终稿（2026-09-15，kind 集群实测）。

### 1. 部署 k8sgpt sidecar（实例级前置）

```bash
brew install k8sgpt            # 或官方二进制
# MCP serve 不需要真 AI 后端（扁鹊侧 LLM 负责 explain）——挂哑后端过启动检查：
k8sgpt auth add --backend localai --model dummy --baseurl http://127.0.0.1:9
k8sgpt auth default -p localai
# sidecar 常驻（launchd/systemd/nohup 均可）；--kubeconfig 指向集群凭证（可指向
# 凭证平面 staging 物化的 kubeconfig 文件）：
k8sgpt serve --mcp -b localai --mcp-http \
  --mcp-port 18089 -p 18080 --metrics-port 18081 \
  --kubeconfig /path/to/kubeconfig
# 就绪探针：POST http://127.0.0.1:18089/mcp（streamable HTTP MCP）
```

端口注意：serve 基座**必然绑定** metrics/api 端口——多实例部署用不同 `-p/--metrics-port/
--mcp-port` 区分，避免互踩。

### 2. 挂载 bianque（etc/config-*.yaml → mcp.servers）

```yaml
mcp:
  servers:
    k8sgpt:
      enabled: true
      url: "http://127.0.0.1:18089/mcp"   # streamable HTTP MCP（无 command）
      timeout: 2m
      # url 模式本就不参与 selfcheck（无 selfcheck 子命令可跑）；command 模式的
      # 第三方二进制才需要显式 selfcheck: false。
```

### 3. 启用与实弹

1. 本包随 seed 落盘（无需安装）；确认 `experts/os-basics/` 名册含 specialists/k8s-health；
2. 凭证页建 `kubeconfig` 凭证实例（staging 物化，sidecar `--kubeconfig` 指向）；
3. 巡检输入带 K8s 症状词（pod重启/crashloop/节点NotReady…）→ trimPatrolDomains 命中
   k8s-health → analyzerFirst 经检查源适配器调 `analyze`（explain=false，纯诊断数据）→
   findings 映射统一信封（flows_k8sgpt.go）→ 仅涉事域解释子步；
4. 单会话路径：创建会话绑定 `specialists/k8s-health`，专家按需调 k8sgpt 工具。

### 4. K8s 域结构

```
os-basics/
├── analyzers.yaml       # 含 k8s-health → groups:[k8s] + source: k8sgpt（检查源适配器入口）
└── k8s-health/          # 巡检域专家（agent.yaml + prompt.md）
    ├── agent.yaml
    └── prompt.md
```

（技能 skills/k8s-node-diagnosis 与主机域技能同目录。）

### 5. 版本与风险

- 工具名以 0.4.39 实测为准：`analyze / cluster-info / get-logs / get-resource /
  list-events / list-namespaces / list-resources / list-filters / add-filters /
  remove-filters / list-integrations / config`（12 个；包白名单只放诊断面子集）。
- k8sgpt 迭代快：analyze 输出 schema 漂移时，映射器（`scheduler/flows_k8sgpt.go`
  + `flows_k8sgpt_test.go` 真实夹具）测试红——升级时先跑映射单测。
