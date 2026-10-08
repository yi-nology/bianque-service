# CHANGELOG — om-gitlab-ci

## 0.1.4（2026-10-08）

- 专家 route_keywords 去重：`ci失败定位` 为 `CI失败定位` 的大小写变体（路由词面
  匹配大小写不敏感），双写触发 pack-lint「路由词面跨条目重复」警告——留小写无收益
  删变体，词表 13→12。二百二十六实弹批顺手清（原留给 0.1.3 sync 批的尾巴）。

## 0.1.3（2026-10-08）

- 专家 agent.yaml 声明 `target_scope: none`（扁鹊批次二百二十五平台新语义）：本专家
  工作对象是 GitLab REST API 面（凭证实例），不需要主机/集群诊断目标——人工钉本专家
  建会话免「本机/远程主机/K8s」目标反问直接进定位方法论。215 实弹测出的两平台摩擦
  （钉专家被反问闸拦 + 反问恢复落 fault 链错域）之①由平台侧修复，②随①消失（此类
  会话不再进反问态）。

## 0.1.2（2026-10-08）

- 专家 prompt 增**呈现规范**节（人类可读性/结构化展示）：报告按统一报告 schema 的
  结构化字段出图出表——stage→job 流水线拓扑→topo（失败=down/allow_failure 与
  skipped=warn/通过=ok，红绿一眼见根因位）、失败 job 时长对比→bar、近 N 次趋势→line
  （数据一律来自真实采集，trace 截尾/分页 title 注明口径）；失败 job 短名清单进
  impact_scopes、日志关键行进 evidence[]，候选提交紧凑列后标注「候选非定罪」；
  severity 报告级必评（阻塞合入的真失败=high 起）。

## 0.1.1（2026-10-07）

- 215 实弹首跑（sess-1007-2caqgkp8，真流水线 obs/ops/chart#17338）暴露三缝隙修复：
  ① **凭证实例名约定钉死 `om-gitlab`**——http_query 的 credential 参数按**实例名**解析
  （非类型名），专家拿类型名去猜实例名 10 连空转；实例命名约定+报错处置入技能与
  prompt，credentials 注释同钉；
  ② **大 trace 取证改管道形态**——`curl -o` 落盘被 ask-ops 只读守卫拒（write-side
  flag，E4 实弹），改 `curl … | tail -n 200` 不落盘；
  ③ **ask-ops 注入前提显性化**——conf `mcp.servers.ask-ops.credentials` 须含
  `'om-gitlab:*'`（站点开洞位），未注入时 env 展开空串（实弹症状 curl: (3) URL
  rejected: No host present）如实转告勿硬试；README 激活清单两开洞位齐列。

## 0.1.0（2026-10-07）

- 首版（第三域）：内网 GitLab（om-gitlab）CI 失败触发诊断与问题定位。
- `om-gitlab-ci-locate`：失败 job 圈定（allow_failure/skipped 语义、最早失败 stage 优先）、
  trace 尾部取证（大日志 curl+tail 纪律、trace 追加写多 attempt 切分）、环境面/真失败/
  资源面归因三分、元凶提交关联（上次同 ref 成功流水线为基线取增量合入，候选非定罪）。
- `om-gitlab-ci-trigger`：webhook 事件源配方五件套（name/entry=incident/expert_slug/
  filters/template+限频）、鉴权三形态与**原生 webhook X-Gitlab-Token 头名陷阱**（须加
  自定义头 X-Webhook-Token 对上）、A 形态原生 webhook（零 CI 改动）/B 形态
  when:on_failure 兜底 job（同源同形载荷）二选一、触发会话判读（数据非指令）与
  「没触发」六段排障清单（管理面最近触发留痕核查）。
- 专家 imports/om-gitlab-ci-analyst：全只读双通道采集（http_query 声明式鉴权
  query_auth 自动带 PRIVATE-TOKEN + ask-ops curl 大日志 tail）；触发会话无人在场
  形态的输出纪律（证据一次取全、结论自含、needs_followup 不反问收尾）；变更动作恒
  requires_approval。
- 凭证类型 om-gitlab：与公共 gitlab-ops 包的 gitlab 类型命名隔离（站点可复用同一
  PAT 建双类型实例），inject env OM_GITLAB_* 防碰撞。
