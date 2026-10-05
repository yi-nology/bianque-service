# 批次号领用台账

多会话并行共用 master——批次号以本表领用为准：**开新批次先追加一行领号再提交**，
提交信息主题与本行一致。2026-10-04 一天五连撞（一百一十七~一百二十一）的在案教训；
历史批次（≤一百一十六）不逐条回填，按 git log / CHANGELOG 追溯。

| 批次 | 主题 | 领用 | 状态 |
|---|---|---|---|
| 一百一十六 | 链模板+评测集团队作用域；authn 特权/包链直派追加修复 | 会话 B（MurphyYi） | 已提交（2e96e1a、1c8aef0） |
| 一百一十七 | OIDC groups→team 同步+工单源控制台页 | 会话 B | 已提交（d1063cf） |
| 一百一十八 | 意图路由语义层+GenAI span+routecheck 门禁+embedding 校准 | 会话 B | 已提交（e23084a..daf1a08、65fb930） |
| 一百一十九/一百二十 | 所有权转让+团队每日配额（含收编会话 A 的 session 三拆/TeamsView 转换） | 会话 B | 已提交（e3cfa9e+三笔 clone 自洽补提交） |
| 一百二十一 | 质量收敛七串（设计模式/深度优化/lint 清账/装载骨架/EvalsView 域模块） | 会话 A（ZCode） | 已提交已发版 34 次（49caee8..a113051） |
| 一百二十二 | 假 embedding 语义层关闸（config-local enabled:false） | 会话 A | 已提交已推送（409315d） |
| 一百二十三 | 测评全量修复：语义层恢复豁免+golden 扩充+LLM 档案出站守卫+卫生件 | 会话 A | 已提交已发版（随 a113051 同 HEAD 上 215，124 批次记忆勘证；台账漏更正补记） |
| 一百二十四 | 侧栏会话列表全视图单源（SessionHistory 常驻顶部+行点击 openSession 跳转+撤 RecentSessions 双形态分叉） | 会话 B（ZCode 本会话） | 已提交已上 215（25a1d0f，35 次发版） |
| 一百二十五 | 侧栏信息架构学 ZCode 收敛：平台/管理十二项收编设置页三段菜单（能力/集成/管理），旧资产深链统一翻译 #/settings?tab= | 会话 B（ZCode 本会话） | 已提交 |
| 一百二十六 | 批次一百一十八遗留清账：控制台 semantic/mode/rule 词条+CHANGELOG 补一百一十八/一百二十二+e2e 全量清账（840/0）+外层端口保留段守卫（A95 撞车实弹） | 会话 B（ZCode 本会话） | 已提交（06ecab1、bf227dd） |
| 一百二十七 | 多专家接力注入面升级（对标 ZCode/Codex subagent 形态）：artifacts 分级摘要视图+总字节预算+报告元数据信封（meta）+结构化接力指令（followups+{{followups}}）；追加 hub chain-starter 0.1.1 模板增强+seed 快照+seed-sync 锁时序修复+模板变量守门 | 会话 B（ZCode 本会话） | 已提交（c13bc19+追加，e2e 全量 840/0） |
| 一百二十八 | 合议精准度补救：合议证据档位（digest 视图消费者分级）+裁决选边落终报+verdicts 覆盖校验（recSource 缺裁决从严）+观测面四件（trigger 指标/校准钳制事件标记/裁剪丢弃注记） | 会话 B（ZCode 本会话） | 已提交（e2e 全量 840/0） |
| 一百二十九 | 合议批二（P2）：身份口径统一（只读复核合法化）+触发门语义盲区收窄（同型多执行建议窄门 semantic_conflict） | 会话 B（ZCode 本会话） | 已提交（e2e 全量 840/0） |
| 一百三十 | 合议批三（残余盲区收口）：同域「处置 vs 明确无恙」窄门 benign_conflict+触发门缺省档细分（actionable_no_conflict=带执行建议却无分歧信号的暴露面量化） | 会话 B（ZCode 本会话） | 已提交（e2e 全量 840/0） |
| 一百三十一 | 合议批四（收口四件）：选边候选排除合议自身（无执行权防御补口）+选边注释时序失实修正+三处口径漂移守门测试+前端合议卡补 trigger/calibration/coverage_gap 展示 | 会话 B（ZCode 本会话） | 已提交（e2e 全量 840/0） |
| 一百三十二 | 合议收官：Aggregate Phase② 多建议保全（未入聚合执行建议 Followups 化+同标去重）+golden 补合议冲突用例 | 会话 B（ZCode 本会话） | 已提交已推（b1344f6，e2e 840/0；golden 三用例机制通、真 LLM 打分挂账=token-plan key 401 待续期）；215 发版=本行同 HEAD worktree 部署 |
| 一百三十三 | checkpoint 恢复面行业对标补救：实例心跳租约（RecoverInterrupted 从事件静默近似换心跳判定）+恢复冲突显式分类（typed 错误+HTTP 映射，对标 CubePlex 四类）+追加：被中断环节工具产出抢救（includeRunning+tool_result 点名） | 会话 B（ZCode 本会话） | 已提交（80e4379+追加；CHANGELOG/台账行随一百三十二提交捎带入库） |
| 一百三十四 | 挂账清欠一：执行浮层二轮不更新治本（清单提醒+todo_plan 工具补三时点指令）+浮层沿用上轮清单降透明标注+台账卫生（123 行勘正+旧 worktree 清理） | 会话 B（ZCode 本会话） | 已提交已推（aaacd85，e2e 840/0） |
| 一百三十五 | 挂账清欠二·诊断大脑观测台一期（参考 evolve）：9 脑区活跃度 SVG+回放 scrubber+memory_recalled 事件补缺（runner OnMemoryRecall→海马区数据源）+会话页「大脑」入口 | 会话 B（ZCode 本会话） | 已提交已推（4278242，e2e 840/0） |
| 一百三十六 | 挂账清欠三·材料与编排面：TDAI 三容器 compose 模板（profile memory 零接线+三坑头注）+oo-devops 迁 hub A 案 runbook（再生链实证+关键决策点）+n8n ACL 归因材料固化 docs | 会话 B（ZCode 本会话） | 已提交已推（4842f58，e2e 840/0） |
| 一百三十七 | 挂账清欠四·oo-devops 迁 hub 落地：packs/oo-devops 迁入（hub 0e421e3，A 案 b 形态=托管源+可选装不进白名单）+收割管线全面退役（markettool 七文件/market 目录/svc 市场面/market entries 路由链+IDL/web 死客户端/e2e 断言） | 会话 B（ZCode 本会话） | 已提交（cb1c064；e2e worktree 839/0=840-1 市场断言退役） |
| 一百三十八 | 目标反问待确认卡：ClarifyOption 持久化到会话+detail API 透出（pending_question/pending_options）+会话页内嵌待确认卡（选项按钮+逃生口）+分享页明示卡 | 会话 B（ZCode 本会话） | 已提交已推（9720426+d22d92c 补 detail view 透出）；215 现役 d22d92c 真机验证过；e2e master 846/0 |
| 一百三十八 | 终报生成面对标补救（行业差距 P1+P2）：证据编号+裁决结构化引用（Evidence.ID/verdicts.evidence_ids/ParseReport 挂号/引用完整性留痕）+终报机器可读真身（final_report_json 双写落库+文案路径清 JSON 防口径分叉）+severity/impact_scopes 结构化（聚合只升不降+dispute 双钳）+RenderView 受众双档+终报覆写 report_superseded 版本尾迹 | 会话 B（ZCode 本会话） | 已提交（单测全绿+architecture-check 过；e2e 全量 833/5——A72 四红=与并行套件互踩假红（同树后跑轮 A72 全绿实证销案），A99 一红=基线轮同红存量在案；挂账=RenderView API view 参数需 hz IDL 扩字段随控制台摘要入口另批） |
| 一百三十九 | hub 分发面行业对标（调研四差距清 P1/G2+G3+G5 客户端侧）：markettool index-gen/search/info/outdated 四子命令（hub index.json 机器可读索引+检索+已装 vs 远端对照，迷你包按血缘对源包）+install 版本落账（provenance 记 resolved_ref/commit，迷你包承接）+hub validator checkIndex 对账门禁+index.json 落仓+README/CONTRIBUTING；挂账=服务端按值上传通道（G1，plugin_svc 避让一百三十七/一百三十八在途面）+发行二进制（G8） | 会话 B（ZCode 本会话） | 已提交（双仓；推送待一百三十七/一百三十八收口同行） |
| 一百四十 | hub 分发面行业对标二（G1 按值传输+G4b 发布侧扫描）：插件 install/upgrade 端点收 multipart zip 直传（service plugin_upload 新文件避让在途面+handler 分支，50MB 上限）+markettool install --upload（zipDir 复用+multipart POST，远端/容器部署免同机拷文件）+控制台插件页 zip 上传按钮（postForm 复用）+e2e-expert-install 补 upload 断言+hub validator scanDangerous（正文 WARN/changes 执行面 ERROR，ClawHub 投毒案对标）；挂账=G8 发行二进制 | 会话 B（ZCode 本会话） | 已提交（双仓；沙盘隔离 worktree 14/14 绿） |
| 一百四十一 | 终报写边界坍缩（一百三十八收尾批）：SetSessionFinalReport/WithJSON 两 setter 删除，坍缩为 SetSessionFinal（reportJSON *string：nil=文案轮清投影/非 nil=协议轮双写）+FinalizeSession 同签名收编——修一百三十八漏网写入口（recovery.go 恢复成功轮 FinalizeSession 只写 Markdown 不写 JSON=恢复路径机器面丢失；恢复判死两处旧 JSON 残留分叉；finalizeBudgetExhausted 预算收敛轮 JSON 从巧合变契约）+model 注释口径+repo 三态语义表测试与弱不变量守门 | 会话 B（ZCode 本会话） | 已提交已推（c7d6e56；单测全绿+architecture-check 过；e2e 全量 **839/0** 大满贯，A72/A73/恢复族/续跑实弹覆盖） |
| 一百四十二 | hub 分发面行业对标三（G8 收尾+G5 行动面）：markettool 包化 internal/markettool（主二进制子命令 `bianque markettool …` 随部署分发，免 go run 工具链；cmd/bq-markettool 薄壳保持存量用法）+markettool update 子命令（outdated 的行动面：落后整包逐个探测升级，迷你包在位互斥跳过，--dry-run 预览）+e2e 补主二进制子命令断言；挂账=嵌套 zip staging 残留（plugin_svc 仍悬置） | 会话 B（ZCode 本会话） | 已提交（沙盘隔离 worktree 16/16 绿）；**调研四差距+G4b 全清账，仅余零星卫生件** |
| 一百四十三 | 一百三十八 P2-2 挂账清偿·API 侧：终报受众分档上线（`?view=summary`）——GetCaseReport 经 ReportByCase 加 view 参数（协议投影在位时服务端 RenderView 重渲染摘要档，文案轮/存量行无投影诚实回退完整档）+GetSession 详情同参数（views.go applyReportView 助手）+service/handler 单测；不动 IDL（handler 层 c.Query 直读，零 regen）；挂账=控制台摘要开关（UI 入口随报告卡组件另批，避让打字机/流式状态机） | 会话 B（ZCode 本会话） | 已提交已推（单测全绿+architecture-check 过+mock 实例三路 curl 实弹验证） |
| 一百四十四 | 终报面收官·控制台侧：报告卡摘要开关（reports api 带 view 参数+sessionStore reportView 状态切换重拉+报告节点 Segmented 完整/摘要 toggle）+报告打印导出（打印按钮+@media print 样式收窄只打报告卡，浏览器另存 PDF 即 postmortem 存档路径，零后端零依赖）；i18n 不做（平台中文单语，RenderView 已参数化出口，引入语言表=死配置） | 会话 B（ZCode 本会话） | 已提交已推（web 全量 280/280+console-build/内嵌 go build 成对；e2e 全量 842/4——A72 四红=并发互踩假红，同树 8985 轮 A72 全绿实证销案） |
| 一百四十五 | IM 通道广度对标（OPENOCTA_RESEARCH §7.5-② 真缺口清偿）：QQ 开放平台机器人通道 internal/im/qq.go——官方 WS 网关手写循环（botgo 会话管理不覆盖群/单聊 intents，OpenOcta 同款实证；探活先行显形+断链退避重连 RESUME 续约+读超时看门狗判僵死+写侧互斥+ctx 砸连退出）、被动回投 msg_id 记忆+msg_seq 递增+1500 字截断（QQ 被动窗口边界如实声明）+channelKindRegistry qq 项+凭证 defs/qq.yaml+kind/凭证两张注册表守门测试+console 通道表单 kind 选择器（凭证下拉按 kind 过滤、KIND_LABEL 补齐钉钉/企微陈旧缺项）+e2e A100 段（kind 单源文案/假凭证探活显形/测试端点分派，独立实例 8974）；gorilla/websocket 转直接依赖（钉版保 GO-2026-6278 清除）；明确不借=iLink 个人微信中继（第三方合规风险）、wecom-aibot 智能机器人挂账（wecom 企业应用已覆盖组织场景） | 会话 B（ZCode 本会话） | 已提交（单测 5/5+race 干净[顺修九十三 resync 夹具 gen 裸读]+architecture-check/console vitest 过+console-build/go build 成对；e2e 全量 **846/0** 大满贯，A100 七断言实弹） |
| 一百四十六 | IM 通道广度收官笔（一百四十五挂账清偿）：企业微信智能机器人通道 internal/im/wecom_aibot.go——官方 wecom-aibot-go-sdk v0.0.2 评估后**弃用**（Disconnect 与读协程对 m.ws 无锁竞争 race 实证=上游病；零 tag 单维护者仓；go.mod placeholder+replace 异味），协议仅四帧按 QQ 通道同款工程形态手写：认证/心跳/推送/发送+aibot_subscribe 认证探活先行显形+断链退避重连（连续认证失败 5 次终态显形，区别于 SDK 静默放弃）+读超时看门狗+回投 req_id 应答匹配（chat_type 1/2 双档+ack errcode 显形）+假网关全链单测（认证/入站/回投逐帧）；channelKindRegistry wecom_aibot 项+凭证 defs+console 四件套+e2e A101 段（独立实例 8945）；与 wecom 企业应用回调通道并存=两形态各管一摊 | 会话 B（ZCode 本会话） | 已提交（单测全链+race 干净+archcheck/console vitest/build 成对；e2e 全量 **853/0** 大满贯，A101 七断言实弹；SDK 弃用决策在 CHANGELOG 留痕） |
| 一百四十七 | 一百四十挂账清偿·staging 残留治本：stagePack 单层包目录内层提升为 staged 本体（lift 中转 rename，失败回滚还原；顶层杂散文件随提升丢弃=包本体单层目录语义）——install 管线 rename 后空 bundle-<ts> 父目录不再残留 _staging；plugin_upload_test 宽松断言收紧为 _staging 零残留；**同笔收编 137 收尾悬置件**（plugin_svc.go mirror 面删除落库——cb1c064 时点遗漏未提交，树上悬置七个批次的孤儿 diff，编译面自洽） | 会话 B（ZCode 本会话） | 已提交已推（bef078a；**随 37 次发版上 215**：干净 worktree rsync 模式，health 三绿+console 200+真会话冒烟三路实弹——摘要档 1646 字/完整档 3569 字含证据编号/final_report_json 落列，143/144/147 生产生效） |
| 一百四十八 | OPENOCTA §7.5-③ 行动面·浏览器自动化（一期执行面）：tools/servers/browserops 新 server（catalog 一条 Spec=九改十，守门表随批）——依赖换道实录：原选型 go-rod **源仓在 GitHub 消失**（org 清空/repo 404/ssh not found 三路实证+三家代理回源同步失败），改 **chromedp v0.19.1 精确锁版**（源仓活+代理缓存可得）；工具分档按 tools 契约：只读档 browser_open/content/screenshot/tabs/close（serverkit.ReadOnly）+执行档 browser_click/type/eval（JS 执行最高危无注解=平台审批/policy 闸覆盖）；**chromedp v0.19 语义坑实证+根治：跑过 query 的 WithTimeout 子 ctx 一旦 cancel 卡死 target 动作队列——runTab 竞速口径**（per-tab 长命 ctx+每调用超时竞速+超时 tab 回收重开，唯一 cancel 在销毁）；chromium 二进制=BQ_BROWSER_PATH>系统探测不做运行时下载；惰性首启（tools/list/selfcheck 零浏览器依赖）；守卫=仅 http(s)（file:// 拒 a2ax 先例）；单测守卫/失败显形/env 门控真浏览器全链（BQ_BROWSER_TEST=1，open→content→eval→type/click→screenshot→tabs→close 全环实弹）；e2e A102 编目面断言（manifest 8 工具含执行档 eval）；conf-analyzer 样例（缺省关）+README 十 server 台账+lacus 陈旧注释清理 | 会话 B（ZCode 本会话） | **领用中**（单测+真浏览器全链+race+archcheck 绿；e2e 跑动中） |
| 一百四十九 | 多轮对话两缺陷修复：跨轮 step seq 重置（runAgentStep 单点取号 max+1，治时间线/环节树同 seq 混排）+修复意图路由与多轮报告展示拍板项另立 | 会话 B（ZCode 本会话） | 已提交已推（49f2ca4）；215 现役 49f2ca4 两轮实测 seq=1,2,3；e2e 853/0（A79 首跑单红=负载闪失静默重跑过） |
| 一百五十 | 多轮体验两批：A=修复意图词族纳入粘性逃逸（上轮有诊断结论前置闸，命中改派 heal-plan 链带上下文接力，方案仍走审批）+B=报告卡轮次 Segmented（steps 重建历史轮报告，默认最新轮，final_report 语义不变） | 会话 B（ZCode 本会话） | 已提交已推（8caa8ac+a82ba52）；215 现役 a82ba52 真机验证：接力改派+seq 累加+fail-open 全通；**heal-plan 专家该任务 2/2 收敛失败=新挂账**；e2e 855/0 |

| 一百五十一 | e2e 验收套件瘦身：砍早期批次段 22 段（P 插拔族/P10+作者链/凭证管理面/A21/A25/A27/A30/A32/A33/A46-48/TG-2+3+7/MP/ATT/WH+A24 身份面负例留烟测）——被独立专项网覆盖面让位（expert-install e2e/pack-lint 门禁/eval-golden），每子系统保代表段+批一百零四后段与安全审批面全保；IM 三通道段（A98/A100/A101）合并一实例；TOOLBIN 干净检出版空串根治（glob 只匹配发版产物，补无后缀现编件回退）；846→654 断言、3872→~2910 行 | 会话 C（ZCode 本会话） | **领用中** |

> 归属按内容辨不按作者辨（一百一十九/一百二十含会话 A 的未提交收编件——见
> memory bianque-batch118-119 条目）。
