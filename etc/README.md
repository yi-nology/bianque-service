# `etc/` 配置说明

`bianque -env <name>` 读的是 `etc/config-<name>.yaml`。**配置文件是强制的**
（读不到即拒启，见 `internal/conf.LoadFrom`）——「最小配置」指的是内容最少，
不是「可以不配」。

- 全部配置键与默认值 → **[`docs/CONFIG_REFERENCE.md`](../docs/CONFIG_REFERENCE.md)**
  （自动生成，与 `internal/conf` 结构体同源；改配置面后 `make config-ref` 重生成）
- 想让第一次诊断有真证据 → 用 `config-standalone-minimal.yaml` 里注释掉的
  「加回工具面」段

## 起步用

| 文件 | 用途 |
|---|---|
| `config-standalone-minimal.yaml` | **推荐起点**：standalone + SQLite + 零外部依赖，约 15 行。拷贝改名即可用（`cp etc/config-standalone-minimal.yaml etc/config-<你的名字>.yaml`） |

## 本地开发 / 演示

| 文件 | 用途 |
|---|---|
| `config-local.yaml` | **默认档**（`-env local`）：standalone + SQLite，6 个 MCP server 全开（采集/安全/终端/脚本/数据源/巡检分析器），含知识库与检索的示例段。开发与演示用这份 |
| `config-local-notify.yaml` | local + IM 通知推送（webhook）段开启——验证「审批结果推回 IM」用 |
| `config-k8s.yaml` | local + K8s 场景（kubeconfig / k8sgpt 检查源） |

## 集群 / 多副本

| 文件 | 用途 |
|---|---|
| `config-cluster.yaml` | **cluster 档**：PostgreSQL + Redis + 双副本。多副本下的控制面作业单例化见 [`docs/CONTROL_PLANE_LEADER.md`](../docs/CONTROL_PLANE_LEADER.md) |
| `config-cluster-a.yaml` / `config-cluster-b.yaml` | 双副本的 A/B 两侧（各自独立端口与数据目录，用于双副本语义验证） |
| `config-cluster-x7.yaml` / `config-cluster-y7.yaml` | 双副本实弹的临时变体（x7/y7 档位：端口、数据目录、experts 目录隔离） |

## e2e / 沙盘专用（不是给人用的配置）

| 文件 | 用途 |
|---|---|
| `config-auth.yaml` | e2e 鉴权用例环境（`auth.enabled=true`，独立端口与 SQLite） |
| `config-nomcp.yaml` | e2e A30 用：MCP 池完全未装配（`servers` 置空）——验证「已批准方案但工具不可用」的降级语义 |
| `config-analyzer.yaml` | 巡检分析器（`sysprobe`）专项沙盘 |
| `config-uiopt.yaml` | 控制台 UI 优化项的沙盘 |
| `config-a7.yaml` | A7 实弹沙盘（k8sgpt 检查源适配器验证；独立端口/数据目录/experts，不碰用户实例） |
| `config-real.yaml` | A5/A7 真实模式沙盘（密钥经环境注入，不入库） |

## 写新配置的纪律

1. **未知键会被拒载**（顶层配置严格模式：拼错的键启动即失败，而不是静默丢弃）。
   合法键清单见 `docs/CONFIG_REFERENCE.md`。
2. **MCP 的 command/env 一律写 `${VAR}` 环境引用**（conf 加载期展开）——
   密钥不落配置文件；展开为空的 enabled server 会在启动日志告警并剔除。
3. **本机工具面二进制只经 `BQ_TOOLS_BIN` 一处声明**（`make run` 会自动注入）。
