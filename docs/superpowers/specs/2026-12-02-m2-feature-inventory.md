# bianque-frontend 现有页面×特性全量盘点（G34，M2 重写开工前置）

> 用途：M2 重写「功能对等清单」底稿——**「保留/合并/废弃」三列待用户逐域裁定**（裁定前 M2a 不开工）。
> 盘点纪律：只读实测（wc/grep），file:line 均实读；建议列=倾向一句话，非裁定。
> 配套：壳落地前置三条见 spec §8.6（G36）；路由映射单表与实体路由方案见 spec §8.6（G37）——M2a 开工前随本清单一并裁定。

# bianque-frontend 现有页面×特性全量盘点（G34，M2 重写开工前置）

只读盘点，行数/文件数均为**非测试文件**实测（wc -l）。锚点核对：会话域(session+timeline)=12,340 行/73 文件（含测试），非测试 44 文件/9,672 行——与已知「66 文件 12,204 行」量级吻合。路由三张手抄表实证：routes.ts:9-35 ROUTES / App.tsx:73-98 VIEW_PANES / SettingsView.tsx:52-70 ASSET_PANES。

### 1. 会话工作台（session 4,315 + timeline 5,357 + workbench 2,627 + charts 861 ≈ 13,160 行，74 文件）
壳=App.tsx(396) 内联会话视图（App.tsx:282-379 三分支：欢迎/加载失败骨架/会话本体）
- **会话壳内联**：会话选中态渲染在 App.tsx 内联而非独立 SessionView（App.tsx:279-371）｜建议: M2 必拆成独立视图｜M2落点: 一期
- **SessionHeader**：状态/标题/case_id/入口/主机+LLM 用量双源取 max（SessionHeader.tsx:1-4）｜建议: 保留｜M2落点: 一期
- **Composer 输入条**：@ant-design/x Sender；终态重开/运行中排队/接管/停止；注入失败保留原文（Composer.tsx:1-8）｜建议: 保留｜M2落点: 一期
- **斜杠命令**：/分诊 /快答 /深诊 /通用 /探索 /解钉 /帮助 白名单面板（Composer.tsx:44-58,314-333）｜建议: 保留｜M2落点: 一期
- **@引用+专家钉扎**：@提及选专家置 pin，/解钉 回落自动路由（Composer.tsx:254-308）｜建议: 保留｜M2落点: 一期
- **对话模式切换器**：五值 conv_mode 动作行选择器（Composer.tsx:64-70,687）｜建议: 保留（见附录①）｜M2落点: 一期
- **执行策略切换器**：confirm/auto/plan/full 四值 policy_mode（Composer.tsx:72-77,696）｜建议: 保留｜M2落点: 一期
- **中断回填**：注入失败/停止后输入与附件不丢（App.tsx:186-190）｜建议: 保留｜M2落点: 一期
- **composer 草稿**：按会话 localStorage 草稿+外部预填（澄清快捷应答）（Composer.tsx:60, composerDraftStore）｜建议: 保留｜M2落点: 二期
- **附件上传**：fileIds 注入+气泡附件芯片鉴权下载（UserMessage.tsx:3）｜建议: 保留｜M2落点: 二期
- **SessionControls**：队列抽屉(移除/立即执行/降级提示)+会话级思考档位+模型下拉（SessionControls.tsx:1-33,113）｜建议: 保留｜M2落点: 一期
- **TargetPendingCard**：目标反问待确认卡，点选项即注入回复（TargetPendingCard.tsx:1-3）｜建议: 保留｜M2落点: 一期
- **TodoProgressPanel**：todo_updated 任务清单进度胶囊（TodoProgressPanel.tsx:1-3）｜建议: 保留｜M2落点: 二期
- **ContextWindowRing+contextComposition**：上下文环+构成堆叠条共用面板（ContextWindowRing.tsx:1-5）｜建议: 保留｜M2落点: 二期
- **SessionElapsedChip**：端到端耗时=执行+审批等待拆解（SessionElapsedChip.tsx:2-5）｜建议: 保留｜M2落点: 三期
- **Welcome 欢迎台**：空态直发+场景建议卡（批次166）（Welcome.tsx:1-4）｜建议: 保留｜M2落点: 一期
- **CreateSessionModal**：高级表单（显式绑定入口：执行策略/专家粘性）（CreateSessionModal.tsx:1-4）｜建议: 保留但收窄｜M2落点: 二期
- **HistoryReportsButton**：历史轮报告抽屉（批次150B）（HistoryReportsButton.tsx:1-3）｜建议: 保留｜M2落点: 三期
- **ShareButton/ShareView**：只读分享链接取建/撤销；#/share/<token> 只读页（ShareButton.tsx:1-4, ShareView.tsx:1-3）｜建议: 保留｜M2落点: 三期
- **BrainView 诊断大脑**：1,394 行矢状面 SVG 9 脑区活跃度+状态外环+通路族谱+scrubber+回放+基线对比（BrainView.tsx:1-3）｜建议: M2 大件单独裁定（可拆投影层保留）｜M2落点: 三期
- **EventTimeline 双视图**：流式时间线(默认)/树形 parent_step_id 拓扑+自动吸底+待审批定位（EventTimeline.tsx:1-2）｜建议: 保留｜M2落点: 一期
- **工具卡注册表**：按工具身份分派 Call/ResultAdorn/ResultBody 三槽位（toolCards/registry.tsx:1-3）｜建议: 保留（ZCode 形态对标已到位）｜M2落点: 一期
- **专项卡组**：use_skill/run_program/cron/sshx 卡（toolCards/cards.tsx）、ApprovalCard（L4 双确认+倒计时+**勾选部分放行 approved_steps** 批736+**委派 delegate** 批C6, ApprovalCard.tsx:3-53）、QuestionCard（ask_user 倒计时）、ReportCard（打字机+质量反馈）、VerdictCard、IntentRouteCard（**路由决策树** tried/hit/miss 折叠）、SpawnCard、AutomationSuggestCard（定时化建议深链）、PlanReportView、ArtifactCard、SpillViewer、NoticeNode｜建议: 全保留（会话核心资产）｜M2落点: 一期/二期
- **观测流组件**：ObservationFeed/SpecialistGroup(并行专家网格)/ThoughtStream(思维流)/LiveOutputStream(真流式)/StepTree(树形递归)/RoundNav(轮次导航 hover 预览)/UserMessage(排队状态标签)｜建议: 保留｜M2落点: 一期/二期
- **Markdown 渲染层**：懒加载 chunk+代码高亮+复制钮+表格横滚（Markdown.tsx:1-3）｜建议: 保留｜M2落点: 一期
- **WorkbenchDock 工作台坞**：对话区停靠面板四 Tab（终端/工作区/改动/轨迹→已升抽屉）+keep-alive（WorkbenchDock.tsx:1-5）｜建议: 保留｜M2落点: 二期
- **WorkbenchRail**：右缘浮动能力栏一步直达（WorkbenchRail.tsx:1-4）｜建议: 保留｜M2落点: 二期
- **终端 Tab**：xterm 渲染层/会话层分离，WS 传输（TerminalTab.tsx:1-4, TerminalView.tsx:1-5）｜建议: 保留｜M2落点: 二期
- **工作区 Tab**：远端文件树(懒加载 ls 组树)+产物区（WorkspaceTab.tsx:1-4, RemoteFileTree.tsx:1-4）｜建议: 保留｜M2落点: 二期
- **改动 Tab**：产物版本 diff+目标机文件 diff，自实现行级 diff（ChangesTab.tsx:1-4, diff/diffLines.ts:1-4）｜建议: 保留｜M2落点: 二期
- **轨迹抽屉**：泳道时间轴+账本|检视三栏+指标条（TrajectoryDrawer.tsx:1-5, trajectory/* 5 文件）｜建议: 保留｜M2落点: 三期
- **charts 图表库**：Line/Bar/Pie/Topology/Timeline/Sparkline 自绘 SVG（charts/ 8 文件 861 行）｜建议: 保留（零依赖资产）｜M2落点: 二期

### 2. 需求（前端 0 组件；wire 类型已落）
- **requirements wire 类型**：M1b 后端已落 `src/types/api/requirements.ts`（98 行，bq-ts-gen 自 requirement.thrift 生成：状态机 workflow×delivery_state+run_state 派生+keyset 分页）；**无 api/ 客户端、无组件、无路由**｜建议: M2 新建域，消费现成类型｜M2落点: 一期（列表）/二期（详情+交付态）

### 3. 审批中心（351 行，1 文件）
- **ApprovalsView**：跨会话审批单集中浏览+行展开复用 ApprovalCard 决策+10s 轮询+跳会话（ApprovalsView.tsx:1-4）｜建议: 保留（卡逻辑单源在 timeline）｜M2落点: 一期

### 4. 总览（1,259 行，15 文件）
- **OverviewView 行动台+洞察台**：快速发起+四 KPI 卡（待审/会话动态/LLM 时延/成本烧速）+趋势卡四指标切 7/14/30 窗口（OverviewView.tsx:1-3）｜建议: 保留｜M2落点: 二期
- **UsageReportCard**：admin 用量报表四段切（总/模型/团队/日）+CSV 导出（UsageReportCard.tsx:1-2）｜建议: 保留｜M2落点: 三期
- **ActivityFeed**：SSE 实时活动流行点击直达（ActivityFeed.tsx:1-2）｜建议: 保留｜M2落点: 二期
- **ResourceGraphCard**：被诊断资源图谱「谁诊断过它」（ResourceGraphCard.tsx:1-3）｜建议: 保留｜M2落点: 三期
- **RouteObserveCard**：路由轨道分布+误路由纠偏信号（RouteObserveCard.tsx:1-2）｜建议: 保留｜M2落点: 三期
- **RegionLoadCard**：24h 脑区负载柱（大脑跨会话层）（RegionLoadCard.tsx:1-2）｜建议: 可并入 BrainView 族｜M2落点: 三期
- **小卡组**：AlertsCard/AssetHealthCard/AuditCollapse/FailureAttributionCard/QualityCard/FollowupCard/SystemStatusLine｜建议: 保留｜M2落点: 三期

### 5. 工作流/chains（workflows 558 + chains 4,106 ≈ 4,664 行，20 文件）
- **WorkflowsView 统一页**：3 Tab（编排链/定时任务 schedules/运行记录 runs）hash 深链+脏守卫（WorkflowsView.tsx:1-3）｜建议: 保留｜M2落点: 二期
- **ChainsView 链列表**：启停/触发徽标/运行/记录/删除+触发弹窗（目标主机必填提示）（ChainsView.tsx:1-3）｜建议: 保留｜M2落点: 二期
- **ChainDagEditor 画布设计器**：1,012 行 DAG+属性面板+YAML 直编双向+撤销重做+**AI 一句话草稿**（批180 内嵌新建态）（ChainDagEditor.tsx:1-4）｜建议: M2 大件单独裁定（可拆 editor/ 与 utils/chainGraph 保留）｜M2落点: 二期
- **editor 拆分件**：PropPanels(773 六类节点面板)/graphEdit(180 结构编辑)/whenOptions(判定域候选)/chainDraft(画布草稿 localStorage 自动保存)｜建议: 保留｜M2落点: 二期
- **ChainCanvas**：只读渲染层（编辑器+运行时拓扑共用）视图变换/运行态叠加（ChainCanvas.tsx:1-3）｜建议: 保留｜M2落点: 二期
- **ChainTopologyDrawer**：链运行拓扑抽屉+迷你轨道灯+节点详情（ChainTopologyDrawer.tsx:1-3）｜建议: 保留｜M2落点: 三期
- **ChainTriggersDrawer**：单链定时+告警路由收拢（视图收拢零后端）（ChainTriggersDrawer.tsx:1-3）｜建议: 保留｜M2落点: 三期
- **ChainEmbedModal**：单链外部嵌入小气泡物料（批454）（ChainEmbedModal.tsx:1-4）｜建议: 保留｜M2落点: 三期
- **utils/chainGraph**：validate(643 客户端预检镜像 Go)/layout(348 DAG 布局)/graphOps(243 纯函数算子)/toolSchema/varKeys（v3 图模型）｜建议: 保留（纯函数可测资产）｜M2落点: 二期
- **WorkflowRunsTab**：跨工作流统一运行视图+定时触发簿记异常拍（WorkflowRunsTab.tsx:1-3）｜建议: 保留｜M2落点: 二期
- **BuiltinFlowsStrip**：引擎内置流只读卡（fault/patrol 防误导）（BuiltinFlowsStrip.tsx:1-2）｜建议: 保留｜M2落点: 三期
- **出厂链模板**：templateGraphSpec 空链模板+专家页「生成操作流程链」预填（ChainDagEditor.tsx:75,95-97）｜建议: 保留｜M2落点: 三期

### 6. 知识（1,192 行，3 文件）
- **KnowledgeView**：文档为中心管理面三态显形（后端形态/语料构成/飞轮治理）+检索（KnowledgeView.tsx:1-3）｜建议: 保留｜M2落点: 二期
- **KnowledgeInsightsView**：检索观测「哪篇真在被用/库外问题」治理信号（KnowledgeInsightsView.tsx:1-3）｜建议: 保留｜M2落点: 三期
- **KnowledgeGroupsView**：知识组去重折叠治理台（KnowledgeGroupsView.tsx:1-3）｜建议: 保留｜M2落点: 三期
- **审核流缺口**：入库/归档无审核工作流（三页均直写）——M2 若做需求域联动需补｜建议: 标记缺口待裁定｜M2落点: 三期

### 7. 专家/技能/插件/MCP/我的插件/记忆（684+766+1,332+491+184+589 ≈ 4,046 行，18 文件）
- **ExpertsView+ExpertCard**：route_group 分组名册+启停确认+重载失败清单+extra_fields 声明式键值（ExpertsView.tsx:1-3）｜建议: 保留｜M2落点: 一期
- **experts/registry**：三层 UI 递进注册表（专属组件优先）｜建议: 保留模式｜M2落点: 二期
- **SkillsView**：名册+注入模式切换写回文件自动重载+全文查看（SkillsView.tsx:1-2）｜建议: 保留（现挂插件市场内嵌 Tab，routes.ts:44 HIDDEN_NAV）｜M2落点: 二期
- **OneShotDrawer**：一句话创建资产（草稿不落盘→人工改→落盘热生效）（OneShotDrawer.tsx:1-4）｜建议: 保留｜M2落点: 三期
- **RunbookDrawer**：会话头「提炼 Runbook」+技能页新建双入口（RunbookDrawer.tsx:1-2）｜建议: 保留｜M2落点: 三期
- **McpView**：server 清单+工具列表+授予关系+运行时启停（conf 硬关语义）（McpView.tsx:1-3）｜建议: 保留｜M2落点: 二期
- **PluginsView 壳**：三 Tab（插件/技能资产/MCP 服务）+重载/装 bundle（PluginsView.tsx:1-3）｜建议: 保留｜M2落点: 二期
- **MarketListView**：已安装|市场分段+搜索+stale 卡升级披露（MarketListView.tsx:1-3）｜建议: 保留｜M2落点: 二期
- **PluginDetailDrawer**：装配图 SVG+组成+对账诊断+用户配置分节（PluginDetailDrawer.tsx:1-2）｜建议: 保留｜M2落点: 三期
- **PluginInstallModal**：zip 上传/服务端路径+强制安装勾选（PluginInstallModal.tsx:1-3）｜建议: 保留｜M2落点: 三期
- **PluginUserConfigSection**：schema 驱动表单+打码往返（PluginUserConfigSection.tsx:1-3）｜建议: 保留｜M2落点: 三期
- **MyAssetScopeView**：「我的插件」用户级启停（只做减法，与资产页开关同 store）（MyAssetScopeView.tsx:1-4）｜建议: 保留｜M2落点: 二期
- **UserAssetScopeDrawer**：admin 按用户勾可用面天花板（UserAssetScopeDrawer.tsx:1-3）｜建议: 保留｜M2落点: 三期
- **MemoryView**：记忆档案治理面（锚点聚合+事实卡表+needs_review 裁决）（MemoryView.tsx:1-2）｜建议: 保留｜M2落点: 三期

### 8. 自动化（2,095 行，6 文件）
- **AutomationsView**：状态筛选+搜索排序+批量管理+卡片健康条（最近5次色点/连败 Tag）+调度 Tag 未来5次预览（AutomationsView.tsx:1-2）｜建议: 保留｜M2落点: 二期
- **AutomationEditView**：1,224 行编辑页（非 Drawer 列表内切换+深链）；句式条 schedule builder+实时人话摘要+下次触发预览+cron 显形校验（AutomationEditView.tsx:1-5）｜建议: 保留（大件可拆）｜M2落点: 二期
- **AutomationRunHistory**：运行历史 5s 静默刷新+补跑标记派生（AutomationRunHistory.tsx:1-2）｜建议: 保留｜M2落点: 三期
- **automationTemplates**：场景模板一键预填（客户端版 catalog）（automationTemplates.ts:1-3）｜建议: 保留｜M2落点: 三期
- **scheduleRule.ts**：schedule_rule TS 纯函数与 Go 同构（Validate/NextAfter/HumanSummary）（scheduleRule.ts:1-3）｜建议: 保留（可测资产）｜M2落点: 二期
- **健康态**：即上健康条+历史 outcome（无独立页）｜建议: 保留｜M2落点: 三期

### 9. IM/事件源/工单源（632+473+284+119+249 ≈ 1,757 行，6 文件）
- **ImView**：lark 真实通道卡片增删改启停（写后 Resync）+回环 fixed 件只读+会话绑定表+**回环调试面**（注入模拟发言/出站回执）（ImView.tsx:1-3）｜建议: 保留｜M2落点: 三期
- **ImChannelFormModal**：四 kind（lark/dingtalk/wecom/qq）+凭证实例引用下拉+团队作用域（ImChannelFormModal.tsx:1-3）｜建议: 保留｜M2落点: 三期
- **WebhooksView+SourceDrawer**：告警路由清单+事件源卡片+secret 重置；候选单源化（专家/链/主机下拉防盲打）（WebhookSourceDrawer.tsx:1-2）｜建议: 保留｜M2落点: 三期
- **WebhookEventsDrawer**：触发留痕抽屉（WebhookEventsDrawer.tsx:1）｜建议: 保留｜M2落点: 三期
- **TicketsView**：Jira 工单源 CRUD/启停+issue↔会话链路留痕（TicketsView.tsx:1-3）｜建议: 保留｜M2落点: 三期（需求域自动入口依赖它）

### 10. 设置（壳 230+panes 1,148+ui/constants ≈ 1,600 行，11 文件）
- **SettingsView 壳**：左菜单三段（个人/平台/资产 ASSET_PANES 17 键）+治理/通知共用 form+脏态粘性保存条（SettingsView.tsx:1-11,52-70）｜建议: 保留（IA 已重排过，三张手抄表之一）｜M2落点: 一期
- **ASSET_PANES 注册表**：资产键→视图映射（SettingsView.tsx:52-70）｜建议: 与 routes/App 两表合并单源｜M2落点: 一期
- **LlmPane**：模型档案+角色分配（fast/deep/judge 热重建）+成本定价+连通性探测+API Key 写-only（LlmPane.tsx:1-4）｜建议: 保留｜M2落点: 二期
- **ModelPolicyCard**：角色→允许档案集编选守门（ModelPolicyCard.tsx:1-2）｜建议: 保留｜M2落点: 二期
- **GovernancePane**：审批超时/工作流执行/语义路由三组卡（批615 重排）（GovernancePane.tsx:1-3）｜建议: 保留（审批治理=需求域治理基座）｜M2落点: 一期
- **NotifyPane**：IM 群机器人推送表单（NotifyPane.tsx:1-3）｜建议: 保留｜M2落点: 三期
- **AppearancePane**：明暗×调色板双维+预览卡（AppearancePane.tsx:1-4；themePalettes.ts 470 行色板）｜建议: 保留｜M2落点: 二期
- **AccountPane**：身份+改密+我的团队直达（AccountPane.tsx:1-3）｜建议: 保留｜M2落点: 一期
- **useSettingsTab**：hash 深链解析+角色钳制+HIDDEN_NAV 别名翻译（useSettingsTab.ts）｜建议: 保留｜M2落点: 一期

### 11. 其他（layout 1,654 + auth 170 + lineage 296 + admin 3,669 + shared 913 ≈ 6,702 行，42 文件）
- **LoginDialog**：登录/受控注册（邀请码闸）双 Tab+OIDC SSO 全页 302+品牌头（LoginDialog.tsx:1-3）｜建议: 保留｜M2落点: 一期
- **匿名引导**：匿名空态品牌升级版（徽章+说明+登录钮，App.tsx:306-332）+匿名只见个人段（routes.ts:8）｜建议: 保留｜M2落点: 一期
- **401 墙**：全局 unauthorized handler 弹登录闩（App.tsx:135-138, api/unauthorized.ts）｜建议: 保留｜M2落点: 一期
- **SessionList 历史栏**：置顶组(批639)>待审批组>时间组+内联过滤+**未读蓝点**(批648)+**团队切片**(批240 `__none__` 私有过滤, SessionList.tsx:131-188)+全视图常驻（SessionList.tsx:1-14）｜建议: 保留｜M2落点: 一期
- **SideNav**：品牌+新会话直发+导航+⇄ rail 开关（SideNav.tsx:1-3）｜建议: 保留｜M2落点: 一期
- **TopBar**：octop PageShell 标题行契约（标题/副标题单源 routes）（TopBar.tsx:1-4）｜建议: 保留｜M2落点: 一期
- **CommandPalette**：⌘K 页面命令+会话跳转，scope 前缀(>/#)+搜索历史 chips（CommandPalette.tsx:1-3）｜建议: 保留｜M2落点: 二期
- **UserMenu+ChangePasswordModal**：侧栏底部身份菜单+改密出口（批443 初始口令治理）（UserMenu.tsx:1-3）｜建议: 保留｜M2落点: 一期
- **LineageDrawer**：血缘子图消费面（专家/技能/MCP 三页入口 used_by/granted_by 反查）（LineageDrawer.tsx:1-3）｜建议: 保留｜M2落点: 三期
- **ExtApiView**：外部接入挂件管理面（可嵌入气泡接入物料复制即用，批454）（ExtApiView.tsx:1-4）｜建议: 保留｜M2落点: 三期
- **UsersView**：含停用账号名册+角色变更守卫+GDPR 导出/级联删除（UsersView.tsx:1-3）｜建议: 保留｜M2落点: 三期
- **TeamsView+TeamDetailDrawer**：admin 全量名册/团队长自治双态+四 Tab 资产联动实列表（TeamsView.tsx:1-3）｜建议: 保留｜M2落点: 三期
- **InvitesView**：邀请码生成/列表/作废（InvitesView.tsx:1）｜建议: 保留｜M2落点: 三期
- **EvalsView**：TSV 粘贴导入→跑批→运行矩阵→两运行对比（EvalsView.tsx:1-2）｜建议: 保留｜M2落点: 三期
- **FeedbackView**：诊断质量反馈读面（补 POST 无 GET 出口，批556C）（FeedbackView.tsx:1-3）｜建议: 保留｜M2落点: 三期
- **AuditLogsView**：管理动作哈希链+链校验按钮（AuditLogsView.tsx:1-3）｜建议: 保留｜M2落点: 三期
- **AccessLogsView**：访问行为五要素+身份/IP/时间窗筛选（AccessLogsView.tsx:1-2）｜建议: 保留｜M2落点: 三期
- **DiagnosticsView**：一键诊断包（零曝光能力按钮化，批447）（DiagnosticsView.tsx:1-4）｜建议: 保留｜M2落点: 三期
- **shared 通用件**：ErrorPanel/ErrorBoundary/StatusTag/MaturityTag/RiskTag/DeltaBadge/ImpactDrawer/CopyButton/BianqueMark 等 17 件 913 行｜建议: 保留｜M2落点: 一期

---

## 附录① 五值对话模式切换器与双模式现状
- **conv_mode 五值**（Composer.tsx:64-70；wire `sessions.ts:42`）：auto 智能分诊（词表+意图分类）/ quick 快答（跳分诊直派问答）/ deep 深诊（绑定链>绑定专家>故障链）/ general 通用（锁只读顾问）/ explore 探索（多域只读体检）。切换器=Composer 动作行弹出单选（Composer.tsx:687），斜杠命令 /分诊/快答/深诊/通用/探索 1:1 映射（Composer.tsx:48-52）。
- **policy_mode 四值**（Composer.tsx:72-77）：confirm 确认 / auto 自动（低风险代批）/ plan 计划（只出方案）/ full 全放（L4 不豁免）。同动作行第二选择器（:696）。
- **第三档位**：SessionControls 另有会话级 thinking auto/on/off + 模型档案下拉（SessionControls.tsx:23-33,113）——「对话模式×执行策略×思考档位」三套档位并存，M2 需裁定是否收敛。

## 附录② 全局 CSS 类名 Top20 大类（styles.css 实测 457 个顶层类选择器；锚点「362」为旧口径，现增长 27%）
traj 58 ｜ dag 57 ｜ report 44 ｜ workbench 40 ｜ ws 35 ｜ chat 29 ｜ side 27 ｜ bq 25 ｜ composer 24 ｜ appearance 21 ｜ terminal 17 ｜ settings 17 ｜ round 17 ｜ context 17 ｜ welcome 16 ｜ user 16 ｜ page 15 ｜ history 15 ｜ changes 15 ｜ ant(覆盖) 14。另有 octop-tokens.css 设计令牌。前四名（traj/dag/report/workbench =199 个）全是 M2 大件专属样式，随组件拆分自然带走。

## 附录③ stores 15 个文件域归属（非测试，合计 4,002 行）
**壳 store（8，耦合旧壳 App.tsx/路由/全局）**：sessionStore 638（会话域唯一 store，SSE 汇流+applyEvent）/ assetNavStore 111（hash 路由单源）/ authStore 106（登录态+401 闩）/ themeStore 113（明暗+色板）/ workbenchStore 340（坞面板开关+keep-alive）/ pageHeaderStore 45（标题行动作槽）/ createSessionStore 19（新建弹窗全局化）/ composerDraftStore 17（输入预填）。
**域 store（7）**：pluginManagementStore 271（插件市场）/ assetScopeStore 135（我的插件两层可用面）/ expertsStore 105（专家名册）/ workflowsStore 92（链+定时任务）/ chainDraftStore 27（链画布草稿深链预填）/ automationDraftStore 18（定时化建议→编辑页预填）/ automationEditDirtyStore 14（编辑脏守卫）。
另：runtime/projections/（brain 861 / conversation 599 / trajectoryModel 424 / mappers 266 / rounds 207 / waterfall 201 等 ≈2,990 行）是会话域纯投影层，M2 重写可整层平移。
