// common.go — handler 依赖注入（手写文件，hz update 不触碰）。
// 响应信封统一用 ekit mw.SuccessResp/ErrorResp/Fail：main 的 mw.DefaultMiddleware
// 栈已内置 TraceID + ResponseMiddleware（裸 JSON 自动包壳），wire 格式
// {code,data,message,trace_id} 与本项目原手写信封逐字段一致。
package bianque

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/oekit/logx"
	"gorm.io/gorm"

	mw "github.com/oekit/middleware"
	"github.com/oekit/pkg/convert"
	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oagentkit/rag"
	"github.com/oagentkit/rag/milvus"

	"github.com/yi-nology/agent-harness/eventbus"

	"git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	"git.enjoye.top/enjoydream/bianque/internal/service/alert"
	"git.enjoye.top/enjoydream/bianque/internal/service/approval"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
	"git.enjoye.top/enjoydream/bianque/internal/service/automation"
	"git.enjoye.top/enjoydream/bianque/internal/service/chain"
	"git.enjoye.top/enjoydream/bianque/internal/service/content"
	"git.enjoye.top/enjoydream/bianque/internal/service/credential"
	"git.enjoye.top/enjoydream/bianque/internal/service/eval"
	"git.enjoye.top/enjoydream/bianque/internal/service/expert"
	"git.enjoye.top/enjoydream/bianque/internal/service/hostdiag"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"git.enjoye.top/enjoydream/bianque/internal/service/im"
	"git.enjoye.top/enjoydream/bianque/internal/service/inventory"
	"git.enjoye.top/enjoydream/bianque/internal/service/overview"
	"git.enjoye.top/enjoydream/bianque/internal/service/plugin"
	"git.enjoye.top/enjoydream/bianque/internal/service/resourcegraph"
	"git.enjoye.top/enjoydream/bianque/internal/service/runbook"
	"git.enjoye.top/enjoydream/bianque/internal/service/session"
	"git.enjoye.top/enjoydream/bianque/internal/service/settings"
	"git.enjoye.top/enjoydream/bianque/internal/service/ticket"
	"git.enjoye.top/enjoydream/bianque/internal/service/webhook"
)

// Deps handler 依赖；main 启动时经 Init 注入（生成 router 只做路由接线）。
type Deps struct {
	DB            *gorm.DB
	Sessions      *session.SessionSvc
	Approvals     *approval.ApprovalSvc
	Hosts         *hostdiag.HostSvc
	Experts       *expert.ExpertSvc
	Inventory     *inventory.InventorySvc
	Runbook       *runbook.RunbookSvc       // 会话提炼（RunbookSvc.Distill → CreateSkill 入库）
	Credentials   *credential.CredentialSvc // 凭证平面（spec 2026-09-11 §10）
	Automations   *automation.AutomationSvc // 定时自动化（spec 2026-09-11-automation）
	Chains        *chain.ChainSvc           // 诊断链模板（spec 2026-09-18-chain-v2-workflow）
	Overview      *overview.OverviewSvc     // 平台总览聚合（控制台仪表盘）
	Alerts        *alert.AlertSvc           // 告警 webhook 接入（A2 告警驱动面）
	Settings      *settings.SettingsSvc     // 设置页（LLM 配置读写+模型链热换装，spec 2026-09-20-console-settings-page）
	Users         *identity.UserSvc         // 身份面（登录/注册/配额/邀请码，spec 2026-09-21-identity-isolation-accesslog）
	Teams         *identity.TeamSvc         // 团队域（批次九十四，G2b；CRUD/成员/可见性判定单源）
	Evals         *eval.EvalSvc             // 评测在线化（批次九十七，G5；案例集/运行/判分——真实 LLM 额度面）
	Oidc          *auth.OidcClient          // OIDC SSO 客户端（批次九十二；nil/未配置=端点 404、登录页无入口）
	Feedback      *session.FeedbackSvc      // 诊断质量反馈（批次四十七，报告卡一键提交）
	Memory        *content.MemorySvc        // 分层记忆平面（批次八十：事实卡管理/召回/memory_search）
	Brain         *content.BrainSvc         // 诊断大脑横向参照面（批次二百二十三：基线上云/同类对比直方图）
	IM            *im.ImSvc                 // IM 入站通道平面（批次八十二：通道状态/绑定/回环）
	TicketSources *ticket.TicketSourceSvc   // 工单双向取单（批次一百零二：取单源 CRUD/启停）
	AlertRoutes   *alert.AlertRouteSvc      // 告警路由规则（批次一百一十二 DB 化：守卫/seed/匹配单源）
	Plugins       *plugin.PluginSvc         // 插件市场运行时（批次五十三：安装/升级/卸载/包级启停+市场浏览）
	// ResourceGraph 被诊断资源知识图谱（批次四百四十八：平台诊断过哪些机器/集群、
	// 每个资源被哪些专家覆盖过）。
	ResourceGraph *resourcegraph.Svc
	Files         *content.AttachmentSvc // 会话附件面（批次八十三：上传/下载/绑定，spec COMPETENCE_UPLIFT_SPEC §2）
	Webhooks      *webhook.WebhookSvc    // 通用 webhook 事件源（批次八十四：接入管道+源 CRUD，spec §3）
	Artifacts     *content.ArtifactSvc   // 会话产物面（批次八十六：版本化交付物登记/下载，spec §5）
	KB            rag.KnowledgeService   // 知识检索（K2 控制台知识页；nil=knowledge.dir 未配置/不可用；实现=rag.Local 或 milvus.Store，rag.backend 选择）
	KBDir         string                 // knowledge 目录（索引文档计数展示用）
	SpillDir      string                 // 溢出存档根目录（批三百零一，控制台取回面；conf mcp.spill_dir 归一化值）
	// KBPlane 知识文档管理面（批次二百三十四，行业对标 Dify/FastGPT 文档管理）：文档
	// CRUD 的文件/向量双面操作缝。nil=旧形态（仅检索面），写端点 503 明示而非静默。
	KBPlane *KBMeta
	OAuth   *mcpclient.OAuthManager // MCP OAuth 授权单（批次五十六 C 回调完成；nil=无 OAuth server）
	// Audit 管理操作审计面（批次二百六十六；nil=audit.enable=false，端点 403 明示）。
	Audit *audit.AuditSvc
	// Diag 一键诊断包（批次二百七十五；nil=端点 403 明示）。
	Diag *hostdiag.DiagSvc
	Bus  *eventbus.Bus
	Hub  *eventbus.Hub // 按会话键控分发（SSE 单路桥接）：连接只收本会话事件，不再全量订阅过滤；nil=未装配（直构测试，GetSessionEvents 走 503 明示）
	Log  logx.Logger
	// Authn 鉴权器（requireAdmin 分档语义依赖其 Enabled 态；测试直构可为 nil=视同关闭）。
	Authn *auth.Authenticator
	// TrustedProxies 可信反代网段（XFF 采信边界；CIDR 或裸 IP 形态，裸 IP 由上游
	// 归一为单主机网段；nil/空=一律不信任 X-Forwarded-For）。
	TrustedProxies []string
}

// deps 包级依赖；Init 必须在任何请求到达前调用（main 里先于 router 注册）。
var deps Deps

// KBMeta 知识文档管理面元信息（批次二百三十四）：run.go 从 kbPlane（run_knowledge.go
// 装配产物）透传——handler 层不做装配判断，只消费状态与操作缝。
type KBMeta struct {
	Backend     string         // local|hybrid|milvus|disabled（状态显形）
	Milvus      *milvus.Store  // 向量面（nil=无；删除/新建的向量同步条件执行）
	Local       *rag.Local     // 词料面（TF-IDF；R10 对拍 mode=keyword 路，批三百一十五）
	Rescan      func()         // 全量重扫（local 词料路毫秒级；milvus 全量重索引）
	IndexFiles  func([]string) // 增量索引（milvus 单文件+词料路重建；nil=local 缺省走 Rescan）
	LocalRescan func()         // 词料路单路重建（hybrid 删除面用：只重扫 Local 不碰 milvus 全量重索引）
	EmbedModel  string         // 向量面 embedding 模型（local 形态=空）
	EmbedDim    int            // 向量维度（0=未配）
	FlywheelCap int            // 飞轮同组饱和上限（0=关闭）-- 仅状态展示
}

// Init 注入 handler 依赖。
func Init(d Deps) { deps = d }

// warnf nil 安全日志（测试场景 Log 可缺省）。
func (d Deps) warnf(format string, args ...any) {
	if d.Log != nil {
		d.Log.Warnf(format, args...)
	}
}

func mustJSON(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}
	return data
}

// operatorOf 请求操作者身份（批次二十七收敛 14 处 4 行样板）：鉴权关闭（Phase② 兼容）
// 时无身份可取，统一匿名兜底。
func operatorOf(c *app.RequestContext) string {
	if op := c.GetString(auth.OperatorContextKey); op != "" {
		return op
	}
	return "anonymous"
}

// clientIP 客户端 IP：采信判定与 XFF 解析都委托上游 oekit/pkg/convert.ResolveClientIP
// ——与 net/http 侧同一份实现。此前 biz/handler 与 internal/accesslog 各抄了一份
// 判定逻辑，两份实现漂移的后果是「一处采信 X-Forwarded-For、另一处记直连地址」，
// 即访问日志与风控看到的是两个不同的客户端 IP；收编后两侧共用同一份实现。
//
// 采信规则（上游口径）：仅当 TCP 对端落在 deps.TrustedProxies 清单内才采信代理头；
// XFF 从右向左扫描、取第一个非可信跳（多反代链下中间代理地址不再被当成客户端 IP）；
// XFF 缺失时回退对端地址。缺省不信任代理头：伪造 XFF 可重置匿名 IP 配额
// （2026-09-22 安全批收口）；反代部署须在 conf security.trusted_proxies 声明反代地址。
//
// **不采信 X-Real-IP**：本仓部署在集群内 Higress(Envoy) 网关之后，网关默认不写
// X-Real-IP 但会**原样透传**客户端自带的该头 ⇒ 采信它等于让客户端任意改写自己的
// 客户端 IP（重置匿名 IP 配额 / 改写审计归因）。上游 oekit/pkg v0.26.0 起默认
// 同样不采信（#106），此处不再需要显式传空占位。
func clientIP(c *app.RequestContext) string {
	return convert.ResolveClientIP(
		c.RemoteAddr().String(),
		string(c.GetHeader("X-Forwarded-For")),
		deps.TrustedProxies,
	)
}

// viewerOf 请求查看者（身份隔离面单源）：登录态取 JWT sub+role；匿名以 X-Client-ID
// 锚定（缺头回落按 IP——非浏览器客户端仍受隔离与配额约束）。分享 JWT 的
// share_session claim 同路透传（canView 据此钉会话，批次一百六十）。
func viewerOf(c *app.RequestContext) identity.Viewer {
	ip := clientIP(c)
	opIdentity := c.GetString(auth.OperatorContextKey)
	role := c.GetString(auth.RoleContextKey)
	if opIdentity == "" {
		opIdentity = identity.AnonIdentity(strings.TrimSpace(string(c.GetHeader("X-Client-ID"))), ip)
	}
	if role == "" {
		role = auth.RoleAnonymous
	}
	return identity.Viewer{Identity: opIdentity, Role: role, IP: ip, ShareSession: c.GetString(auth.ShareSessionContextKey)}
}

// blockedShareReader 分享 token 守卫（批次一百六十攻击面收敛）：经 Bearer 验签注入
// 了身份但 role=anonymous 的主体=分享 JWT 一类（share-reader；历史无 role 的 mint
// token 同类）——只配走会话只读面（canView 按 share_session claim 钉会话），不配
// 触碰审批决策/链模板/总览统计/知识/技能/记忆名册等平台面。返回 true=已拒绝
// （handler 须 return）。判据用 OperatorContextKey 而非 Authn.Enabled：authn 关闭
// 且无 token 的受信网络形态（operator 空）不收紧——存量 e2e/内网部署零漂移；带
// 分享 token 打平台面则两种总闸形态下一律拒。
func blockedShareReader(ctx context.Context, c *app.RequestContext) bool {
	if c.GetString(auth.OperatorContextKey) == "" {
		return false
	}
	if viewerOf(c).Anonymous() {
		mw.Fail(ctx, c, ekiterrors.NewForbiddenError("分享链接无权访问该资源"))
		return true
	}
	return false
}

// shareApprovalReadAllowed 分享读者只读豁免判据（批次一百七十六修正一百六十误伤）：
// 分享 JWT（anonymous + share_session claim）可读**其钉住会话**的审批单——分享页
// 时间线渲染审批卡必需（approval_requested 回放会经 store 拉全量视图，一百六十的
// 无条件封锁让分享页审批卡永远拉不到数据）。跨会话审批单与 decide 决策面保持一百六十
// 封锁不变；非分享读者（登录用户/无 claim 匿名）不走此豁免，落各自原有可见性路径。
func shareApprovalReadAllowed(v identity.Viewer, approvalSessionID string) bool {
	return v.Anonymous() && v.ShareSession != "" && v.ShareSession == approvalSessionID
}

// sessGuard 会话归属守卫（身份隔离面）：不可见落 403 并返回 false；not found 等错误
// 照常 Fail。各会话端点在绑定参数后调一行 `if !sessGuard(...) { return }`。
func sessGuard(ctx context.Context, c *app.RequestContext, sessionID string) bool {
	ok, err := deps.Sessions.CanView(ctx, sessionID, viewerOf(c))
	if err != nil {
		mw.Fail(ctx, c, err)
		return false
	}
	if !ok {
		mw.Fail(ctx, c, ekiterrors.NewForbiddenError("无权访问该会话"))
		return false
	}
	return true
}

// manageGuard 会话写操作守卫：属主或 admin；活跃分享只豁免读（分享可见≠可写）。
// 用于注入/取消/删除/目标/分享管理等写端点，堵「知道 session_id 即可写」的旁路。
func manageGuard(ctx context.Context, c *app.RequestContext, sessionID string) bool {
	ok, err := deps.Sessions.CanManage(ctx, sessionID, viewerOf(c))
	if err != nil {
		mw.Fail(ctx, c, err)
		return false
	}
	if !ok {
		mw.Fail(ctx, c, ekiterrors.NewForbiddenError("无权操作该会话（仅属主或管理员）"))
		return false
	}
	return true
}

// bindReq 请求体绑定+校验统一入口（批次二十七收敛 39 处样板）：失败回 400 并返回 false，
// 调用方 `if !bindReq(...) { return }`。msgPrefix 保留存量两种文案（「请求体非法/请求参数非法」）。
func bindReq(c *app.RequestContext, req any, msgPrefix string) bool {
	if err := c.BindAndValidate(req); err != nil {
		mw.ErrorResp(c, 400, msgPrefix+": "+err.Error())
		return false
	}
	return true
}
