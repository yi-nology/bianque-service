// auth.thrift — 身份域契约：简易登录/受控注册/当前身份/改密/邀请码
// （spec 2026-09-21-identity-isolation-accesslog；包名=文件名，见 bianque.thrift 头注）。

struct LoginReq {
    1: string username   (api.body="username")
    2: string password   (api.body="password")
    3: string client_id  (api.body="client_id")  // 匿名期会话收编锚点（前端 localStorage UUID）
}

struct LoginResultView {
    1: string token             (api.json="token")
    2: string username          (api.json="username")
    3: string role              (api.json="role")               // admin|user
    4: bool default_password    (api.json="default_password")   // 播种缺省口令未改（引导改密）
}

struct RegisterReq {
    1: string username   (api.body="username")
    2: string password   (api.body="password")
    3: string invite_code (api.body="invite_code")
    4: string client_id  (api.body="client_id")
}

struct MeView {
    1: string identity   (api.json="identity")
    2: string role       (api.json="role")
    3: bool anonymous    (api.json="anonymous")
    4: i64 remaining     (api.json="remaining")  // 匿名今日剩余提问数；非匿名 -1=不限
}

// OIDC SSO（批次九十二）：status 供登录页渲染入口判据；login/callback 为全页 302 流转
//（匿名端点，state 对账承担 CSRF），handler 直写重定向非 JSON 信封。
struct OidcStatusView {
    1: bool enabled      (api.json="enabled")
}

struct OidcLoginReq {
    1: string client_id  (api.query="client_id")  // 匿名期会话收编锚点透传（回调收口用）
}

struct OidcCallbackReq {
    1: string code       (api.query="code")
    2: string state      (api.query="state")
    3: string error      (api.query="error")      // IdP 侧拒绝/失败透传（展示用）
}

struct ChangePasswordReq {
    1: string old_password (api.body="old_password")
    2: string new_password (api.body="new_password")
}

// ChangePasswordView 改密响应（批次四百四十四）。
//
// ⭐ **带续发 token**：改密会递增令牌代次（⇒ 所有存量登录态作废，含调用方自己那一枚）
// ⇒ 不续发的话用户改完密码当场被登出（**引入代次机制时的行为回归**）⇒ 这里续发一枚
// 带新代次的 token：调用方原地续用，其它设备的存量 token 仍作废。
struct ChangePasswordView {
    1: string token (api.json="token")
}

struct InviteCodeView {
    1: string code       (api.json="code")
    2: string created_by (api.json="created_by")
    3: string used_by    (api.json="used_by")
    4: string used_at    (api.json="used_at")
    5: string revoked_at (api.json="revoked_at")
    6: string created_at (api.json="created_at")
}

struct InviteListView {
    1: list<InviteCodeView> items (api.json="items")
}

struct CreateInviteReq {
    1: string placeholder (api.body="placeholder")  // 无体端点占位（POST 语义）
}

struct RevokeInviteReq {
    1: string code (api.body="code")
}

// UserSummaryView 用户名册行（批次二百四十九：团队加成员选择器数据源；admin 面）。
struct UserSummaryView {
    1: string username (api.json="username")
    2: string role     (api.json="role")
    3: bool disabled     (api.json="disabled")       // 批次四百三十八：账号停用态
    4: string last_login_at (api.json="last_login_at") // 批次四百三十八：最近登录时刻（空=从未登录）
    5: string created_at    (api.json="created_at")    // 批次四百三十八：账号创建时刻
}

// ListUsersReq 名册查询参数（批次四百三十八 / 四百四十二）。
//
// ⚠️ **同一个名册端点服务两个需求相反的消费面**：账号生命周期管理台要**看得见**
// 停用账号（否则无从恢复），而团队加成员选择器**不该**列出停用账号（不能把停用
// 账号加进团队）⇒ 用显式开关分面，而不是让一个语义同时满足两个相反要求。
// 缺省（不传）= 只回未停用账号（**既有语义不变**）。
//
// 分页与搜索（批次四百四十二）：账号目录是**企业级规模**面（万级账号）⇒
// 一次性全量返回不可用（内存 + 传输 + 前端渲染三处都撑不住）⇒ 服务端分页 +
// 关键字过滤（按用户名模糊匹配）。page=0 缺省=首页；page_size=0 缺省=50，
// 上限 200（防「一页拉全量」绕过分页）。
struct ListUsersReq {
    1: optional bool include_disabled (api.query="include_disabled") // true=含停用账号（管理台）；缺省=只回未停用
    2: optional string keyword (api.query="keyword")                 // 用户名模糊匹配（空=不过滤）
    3: optional i32 page (api.query="page")                           // 页码（1 起；0=缺省首页）
    4: optional i32 page_size (api.query="page_size")                 // 每页条数（0=缺省 50，上限 200）
}

// ListUsersView 用户名册（批次四百四十二：带 total 供服务端分页）。
struct ListUsersView {
    1: list<UserSummaryView> users (api.json="users")
    2: i64 total (api.json="total") // 命中总数（分页用；不限分页时=返回条数）
}

// SetUserRoleReq 全局角色变更（批次二百六十七；admin-only，守卫链见 service.SetRole：
// 词表/不可改自己/最后一个 admin 不可降级）。生效时点=下次签发 token。
struct SetUserRoleReq {
    1: required string username (api.path="username")
    2: required string role     (api.json="role")   // admin|user|viewer
}

struct SetUserRoleView {
    1: string username (api.json="username")
    2: string role     (api.json="role")
}

// 账号启停（批次四百三十八）：企业级账号生命周期闭环的**控制面**（此前只有执行面：
// disabled_at 列存在且登录面强制执行，却无任何写路径 ⇒ 停用不可达）。
// 语义：enabled=false=停用（存量 token 即刻作废，不等 JWT TTL）；true=恢复启用。
// 守卫链在 service.UserSvc.SetEnabled（不可停用自己 / 最后一个 admin 不可停用）。
struct SetUserEnabledReq {
    1: required string username (api.path="username")
    2: bool enabled    (api.body="enabled")
}

struct SetUserEnabledView {
    1: string username (api.json="username")
    2: bool enabled    (api.json="enabled")
}

// 数据主体权利面（批次二百六十八，GDPR 导出/删除）。bundle/report 为 JSON 字符串
// 直传（audit payload 同款先例）——全量个人数据形态多样，thrift 不逐字段建模。
struct UserDataExportView {
    1: string username (api.json="username")
    2: string bundle   (api.json="bundle")   // 全量个人数据 JSON（归属键/豁免面见 repo/repo_userdata.go）
}

struct UserDataEraseReq {
    1: required string username (api.path="username")
}

struct UserDataEraseView {
    1: string username       (api.json="username")
    2: string anonymized_as  (api.json="anonymized_as")  // user 行匿名化后的占位名
    3: i64 total_rows        (api.json="total_rows")
    4: string report         (api.json="report")         // 表→行数 JSON
}

// 助手个人偏好（0.20 LoopForge「AI 助手设置」对齐）：新会话缺省值 + 消息发送方式单点。
// 规则/思考档/策略档只影响**新建会话**（显式请求压过偏好；策略档仍过 admitSessionPolicy
// 同一道闸，审批分离开启时 auto/full 照旧被钳）；steer_on_send 影响会话内发送行为。
struct UserPrefView {
    1: string custom_rules (api.json="custom_rules")  // ≤4000 字；新会话预填为会话设定
    2: string thinking     (api.json="thinking")      // ''|auto|on|off（空=平台缺省 auto）
    3: string policy_mode  (api.json="policy_mode")   // ''|confirm|auto|plan|full（空=平台缺省 confirm）
    4: bool steer_on_send  (api.json="steer_on_send") // 生成中发送消息：true=立即发送（引导/接管），false=排队（缺省）
}

struct UpdateUserPrefReq {
    1: string custom_rules (api.json="custom_rules")
    2: string thinking     (api.json="thinking")
    3: string policy_mode  (api.json="policy_mode")
    4: bool steer_on_send  (api.json="steer_on_send")
}

struct UpdateUserPrefView {
    1: UserPrefView pref (api.json="pref")
}
