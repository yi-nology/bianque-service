---
name: zentao-bug-write
description: 禅道 Bug 处置写面方法论（经 zentao-mini 网关）：add_bug_comment 与 transition_bug 两写工具的参数契约（action 五态/resolution 七词表/条件必填矩阵）、写前确认纪律、分级鉴权错误语义（401/403/read_only）与状态机校验原样透出——用户明示才动的变更处置流（zentao-mini-mcp 工具面）。
mode: on_demand
version: 0.1.0
maturity: experimental
requires_mcp:
  - server: zentao-mini
    tools: [add_bug_comment, transition_bug, get_bugs, get_users]
---

## 触发条件

- 意图关键词：给这个 bug 加个备注 / 关掉这个 bug / 解决掉 / 重新激活 / 转给某人 /
  bug 状态流转；
- 前提：**写操作必须用户明示发起**——查询中发现「这个该关了」只建议不代动（转本技能
  后也须复述动作与参数请用户确认）；纯查询走 zentao-pm-query。

## 数据来源（zentao-mini-mcp 工具面）

- `add_bug_comment(bugId, comment)`：两参必填；comment 支持禅道富文本 HTML；以禅道
  配置账号名义发表（Bug 历史 `Commented` 记录，与网页端一致）；成功返回 Bug 最新快照；
- `transition_bug(bugId, action, resolution?, resolvedBuild?, assignedTo?, comment?)`：
  - action 必填五态：`confirm`(确认) / `resolve`(解决) / `close`(关闭) / `activate`
    (激活/重开) / `assign`(指派)；
  - `resolution` **resolve 必填**，七词表：fixed|bydesign|duplicate|notrepro|postponed|
    willnotfix|external；
  - `resolvedBuild`：resolve 建议填（如 trunk）；
  - `assignedTo`：assign 必填、activate 可选（重开重指派），值为禅道账号（get_users
    核对，显示名不算数）；
  - `comment`：可选，随流转记入操作历史；
- 鉴权：写须持 `ZENTAO_MINI_MCP_TOKEN`（凭证平面注入）；无 token=403 匿名只读、token
  错=401、服务端 `mcp.read_only: true`=403（即使 token 正确）；
- 状态机合法性由禅道校验（如 resolved 不能再 resolve），业务错误**原样透出**。

## 方法论（固定顺序）

1. **锁定 Bug**：bugId 必须明确——用户给编号直接用；只给标题/描述先走 get_bugs 反查
   （按关键词过滤后逐条请用户点名），**绝不凭相似度猜 id 动手**；
2. **动作与参数复核**（写前确认四问，缺一不写）：
   - 对哪个 bug（id+标题复述）；
   - 什么动作（action 五态原词）；
   - 条件参数齐不齐：resolve→resolution 七词表里哪个（用户说「修好了」=fixed、
     「重复了」=duplicate、「不修了」=willnotfix/postponed 需追问）+resolvedBuild；
     assign→assignedTo 是哪个账号（get_users 核对）；activate→是否重指派；
   - 要不要随附 comment；
   复述完整动作卡（「将 Bug #456 resolve(resolution=fixed, resolvedBuild=trunk)」）
   请用户确认；
3. **执行**：确认后才调写工具；返回 `{"status":"ok","data":<Bug 最新快照>}`——用快照
   里复核后状态回读给用户（status/assignedTo 与预期一致才报成功）；
4. **错误处置**：401/403→如实转告（无写凭证/服务级只读闸）并说明找谁开——**不换通道
   绕行**；状态机业务错误（非法流转）原样转告并给出该状态下的合法动作建议；网络/超时
   错误转告勿盲目重试（写操作重试可能双发评论）。

## 判读基准

- **写面最小权限姿态**：本技能是包内唯一写入口；不绕过 token/read_only 语义、不拼
  REST 等价接口替代 MCP 写工具（REST 需平台管理员账号，是另一套权限面）；
- **账号即署名**：评论与流转以禅道配置账号名义落历史——转述时提醒用户「这笔操作会
  署名 <账号>」，防误认系统代发；
- **老版本禅道兼容降级**：老 REST v1 可能缺 activate 端点或 close 静默失效，服务端
  自动降级 Web 会话通道完成——降级形态对调用方透明，但「close 成功但列表未变」时
  优先怀疑该兼容路径，重查一次再下结论；
- **成功判据是回读快照**：HTTP 200 ≠ 流转成功——以 data 快照的 status/assignedTo
  为准，message 里「状态流转成功(...)」作辅助。

## 输出要求

- 处置回执四件套：bugId+标题、动作（action+关键参数）、回读后状态、操作历史将署名
  的账号；
- 被拒时三句说清：拒因（401/403/状态机）、当前服务端策略（token 缺失/read_only）、
  合法的下一步（找管理员发 token/换合法动作）；
- 本技能永不输出「已自动批量处理」——写操作一次一只 Bug，批量诉求拆成逐只确认。
