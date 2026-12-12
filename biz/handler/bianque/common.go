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
	"github.com/cloudwego/hertz/pkg/protocol/consts"
	"github.com/oekit/logx"
	"gorm.io/gorm"

	"github.com/oekit/middleware/hmw"
	"github.com/oekit/pkg/convert"
	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oagentkit/rag"
	"github.com/oagentkit/rag/milvus"

	"git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/errcode"
	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	kbsvc "git.enjoye.top/enjoydream/bianque/internal/service/knowledge"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// Deps handler 依赖；main 启动时经 Init 注入（生成 router 只做路由接线）。
type Deps struct {
	DB            *gorm.DB
	Sessions      *service.SessionSvc
	Approvals     *service.ApprovalSvc
	Hosts         *service.HostSvc
	Experts       *service.ExpertSvc
	Inventory     *service.InventorySvc
	Runbook       *service.RunbookSvc      // 会话提炼（RunbookSvc.Distill → CreateSkill 入库）
	Assets        *service.AssetSvc        // 一句话创建资产（skill/expert/pack/chain 统一草稿口，批次四百六十三）
	Credentials   *service.CredentialSvc   // 凭证平面（spec 2026-09-11 §10）
	Automations   *service.AutomationSvc   // 定时自动化（spec 2026-09-11-automation）
	Chains        *service.ChainSvc        // 诊断链模板（spec 2026-09-18-chain-v2-workflow）
	Overview      *service.OverviewSvc     // 平台总览聚合（控制台仪表盘）
	Alerts        *service.AlertSvc        // 告警 webhook 接入（A2 告警驱动面）
	Settings      *service.SettingsSvc     // 设置页（LLM 配置读写+模型链热换装，spec 2026-09-20-console-settings-page）
	Users         *service.UserSvc         // 身份面（登录/注册/配额/邀请码，spec 2026-09-21-identity-isolation-accesslog）
	Teams         *service.TeamSvc         // 团队域（批次九十四，G2b；CRUD/成员/可见性判定单源）
	Evals         *service.EvalSvc         // 评测在线化（批次九十七，G5；案例集/运行/判分——真实 LLM 额度面）
	Oidc          *auth.OidcClient         // OIDC SSO 客户端（批次九十二；nil/未配置=端点 404、登录页无入口）
	Feedback      *service.FeedbackSvc     // 诊断质量反馈（批次四十七，报告卡一键提交）
	Memory        *service.MemorySvc       // 分层记忆平面（批次八十：事实卡管理/召回/memory_search）
	Brain         *service.BrainSvc        // 诊断大脑横向参照面（批次二百二十三：基线上云/同类对比直方图）
	IM            *service.ImSvc           // IM 入站通道平面（批次八十二：通道状态/绑定/回环）
	TicketSources *service.TicketSourceSvc // 工单双向取单（批次一百零二：取单源 CRUD/启停）
	AlertRoutes   *service.AlertRouteSvc   // 告警路由规则（批次一百一十二 DB 化：守卫/seed/匹配单源）
	Plugins       *service.PluginSvc       // 插件市场运行时（批次五十三：安装/升级/卸载/包级启停+市场浏览）
	// AssetScopes 用户可用面（批次六百二十六）：按用户启停插件（包/专家/MCP/技能）。
	AssetScopes *service.AssetScopeSvc
	// ResourceGraph 被诊断资源知识图谱（批次四百四十八：平台诊断过哪些机器/集群、
	// 每个资源被哪些专家覆盖过）。
	ResourceGraph *service.ResourceGraphSvc
	Files         *service.AttachmentSvc // 会话附件面（批次八十三：上传/下载/绑定，spec COMPETENCE_UPLIFT_SPEC §2）
	Webhooks      *service.WebhookSvc    // 通用 webhook 事件源（批次八十四：接入管道+源 CRUD，spec §3）
	// Requirements 需求域（M1b，spec 2026-12-02-loopforge-full-lifecycle §4.1）：
	// 手动 Web 通道 + 来源三通道自动建档的服务面。
	Requirements *service.RequirementSvc
	// Runners 执行机器登记面（M3-A，spec §5.1/§5A.6）：admin 管理 + 机器心跳。
	Runners *service.RunnerSvc
	// Sandbox per-run 沙箱（M3-B1，spec §5.2）：默认关闭；B2 工具面接线消费。
	Sandbox *service.SandboxSvc
	// RSI RSI 改进任务生命周期（M5-C，spec §7.3）：admin 创建/推进/发布/回滚。
	RSI *service.RSISvc
	// AccessTokens 个人访问密钥（0.14.0）：自助签发/列表/撤销；nil=端点 503。
	AccessTokens *service.AccessTokenSvc
	// Prefs 助手个人偏好（0.20）：新会话缺省值（规则/思考档/策略档）；nil=端点 503。
	Prefs *service.PrefSvc
	// Projects 项目空间（0.23）：工作台切换器 + 会话归属校验。
	Projects  *service.ProjectSvc
	Artifacts *service.ArtifactSvc // 会话产物面（批次八十六：版本化交付物登记/下载，spec §5）
	// Workspace 工作区面（批次四百五十五）：会话目标主机的远端只读文件视图
	// （目录列举 + 文件读取；走 terminal-assistant 的 file_manager）。
	Workspace *service.WorkspaceSvc
	KB        rag.KnowledgeService // 知识检索（K2 控制台知识页；nil=knowledge.dir 未配置/不可用；实现=rag.Local 或 milvus.Store，rag.backend 选择）
	KBDir     string               // knowledge 目录（索引文档计数展示用）
	SpillDir  string               // 溢出存档根目录（批三百零一，控制台取回面；conf mcp.spill_dir 归一化值）
	// KBPlane 知识文档管理面（批次二百三十四，行业对标 Dify/FastGPT 文档管理）：文档
	// CRUD 的文件/向量双面操作缝。nil=旧形态（仅检索面），写端点 503 明示而非静默。
	KBPlane *KBMeta
	// KnowledgeReviews 知识审核流（M5-D）：候选提交/待审列表/批准写回/驳回。
	// nil=审核面未装配（端点 503 明示）；飞轮分流与审核页共用同一 ReviewSvc 形态。
	KnowledgeReviews *kbsvc.ReviewSvc
	OAuth            *mcpclient.OAuthManager // MCP OAuth 授权单（批次五十六 C 回调完成；nil=无 OAuth server）
	// Audit 管理操作审计面（批次二百六十六；nil=audit.enable=false，端点 403 明示）。
	Audit *service.AuditSvc
	// Diag 一键诊断包（批次二百七十五；nil=端点 403 明示）。
	Diag *service.DiagSvc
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
func viewerOf(c *app.RequestContext) service.Viewer {
	ip := clientIP(c)
	identity := c.GetString(auth.OperatorContextKey)
	role := c.GetString(auth.RoleContextKey)
	if identity == "" {
		identity = service.AnonIdentity(strings.TrimSpace(string(c.GetHeader("X-Client-ID"))), ip)
	}
	if role == "" {
		role = auth.RoleAnonymous
	}
	return service.Viewer{Identity: identity, Role: role, IP: ip, ShareSession: c.GetString(auth.ShareSessionContextKey)}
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
		failCoded(ctx, c, errcode.New(errcode.Forbidden, consts.StatusForbidden, "分享链接无权访问该资源"))
		return true
	}
	return false
}

// shareApprovalReadAllowed 分享读者只读豁免判据（批次一百七十六修正一百六十误伤）：
// 分享 JWT（anonymous + share_session claim）可读**其钉住会话**的审批单——分享页
// 时间线渲染审批卡必需（approval_requested 回放会经 store 拉全量视图，一百六十的
// 无条件封锁让分享页审批卡永远拉不到数据）。跨会话审批单与 decide 决策面保持一百六十
// 封锁不变；非分享读者（登录用户/无 claim 匿名）不走此豁免，落各自原有可见性路径。
func shareApprovalReadAllowed(v service.Viewer, approvalSessionID string) bool {
	return v.Anonymous() && v.ShareSession != "" && v.ShareSession == approvalSessionID
}

// sessGuard 会话归属守卫（身份隔离面）：不可见落 **404**（防枚举，批735 口径：
// 跨用户 by-ID 与不存在对外同形，不泄露存在性——会话域入口 WithoutScope 逃生后
// 判定层在此，谓词拦的 404 由守卫合成，文案/BizCode 与 repo.getOr404 同源）；
// not found 等错误照常 Fail。各会话端点在绑定参数后调一行 `if !sessGuard(...) { return }`。
func sessGuard(ctx context.Context, c *app.RequestContext, sessionID string) bool {
	ok, err := deps.Sessions.CanView(ctx, sessionID, viewerOf(c))
	if err != nil {
		failSessionCoded(ctx, c, err) // 404=会话不存在 → SESSION_NOT_FOUND（批A3 点名）
		return false
	}
	if !ok {
		failSessionCoded(ctx, c, repo.NotFoundf("会话 %s 不存在", sessionID))
		return false
	}
	return true
}

// manageGuard 会话管理守卫（破坏面与归属面：删除/分享管理/挂摘团队）：属主或 admin；
// 活跃分享只豁免读（分享可见≠可写）。驾驶面端点（注入/暂停/目标/审批回答等共驾操作）
// 走 driveGuard——同队成员放开（团队共驾一期）。
// 拒绝语义：可见但无管理权 → 403（对方已知会话存在，给出可行动的禁令）；
// 根本不可见 → 404（防枚举，与 sessGuard 同形）。
func manageGuard(ctx context.Context, c *app.RequestContext, sessionID string) bool {
	ok, err := deps.Sessions.CanManage(ctx, sessionID, viewerOf(c))
	if err != nil {
		failSessionCoded(ctx, c, err) // 404=会话不存在 → SESSION_NOT_FOUND（批A3 点名）
		return false
	}
	if !ok {
		if v, verr := deps.Sessions.CanView(ctx, sessionID, viewerOf(c)); verr != nil {
			failSessionCoded(ctx, c, verr)
			return false
		} else if !v {
			failSessionCoded(ctx, c, repo.NotFoundf("会话 %s 不存在", sessionID))
			return false
		}
		failCoded(ctx, c, errcode.New(errcode.Forbidden, consts.StatusForbidden, "无权操作该会话（仅属主或管理员）"))
		return false
	}
	return true
}

// driveGuard 会话驾驶守卫（共驾端点：注入/暂停/续跑/目标/队列/改名/审批回答等）：
// 属主、admin 或同队成员（CanDrive）。破坏面仍走 manageGuard——共驾≠拆船。
// 拒绝语义同 manageGuard：可见 → 403、不可见 → 404（防枚举）。
func driveGuard(ctx context.Context, c *app.RequestContext, sessionID string) bool {
	ok, err := deps.Sessions.CanDrive(ctx, sessionID, viewerOf(c))
	if err != nil {
		failSessionCoded(ctx, c, err)
		return false
	}
	if !ok {
		if v, verr := deps.Sessions.CanView(ctx, sessionID, viewerOf(c)); verr != nil {
			failSessionCoded(ctx, c, verr)
			return false
		} else if !v {
			failSessionCoded(ctx, c, repo.NotFoundf("会话 %s 不存在", sessionID))
			return false
		}
		failCoded(ctx, c, errcode.New(errcode.Forbidden, consts.StatusForbidden, "无权操作该会话（仅属主、团队成员或管理员）"))
		return false
	}
	return true
}

// bindReq 请求体绑定+校验统一入口（批次二十七收敛 39 处样板）：失败回 400 并返回 false，
// 调用方 `if !bindReq(...) { return }`。msgPrefix 保留存量两种文案（「请求体非法/请求参数非法」）。
// 批A3：信封带机器可读 error_code=REQ_INVALID（全服务 47 处 400 的高频单点，bindReq 收敛处）。
func bindReq(c *app.RequestContext, req any, msgPrefix string) bool {
	if err := c.BindAndValidate(req); err != nil {
		codedErrorResp(c, consts.StatusBadRequest, errcode.ReqInvalid, msgPrefix+": "+err.Error(), nil)
		return false
	}
	return true
}

// codedResponse 扩展错误/语义码响应信封（批A2）：与 oekit mw.Response 同构（含顶层 "code"，
// mw.ResponseMiddleware 识别 hasCodeField 不二次包壳），增量携带机器可读 error_code 字段。
type codedResponse struct {
	Code      int          `json:"code"`
	ErrorCode errcode.Code `json:"error_code,omitempty"`
	Data      any          `json:"data"`
	Message   string       `json:"message"`
	TraceID   string       `json:"trace_id"`
}

// failCodedLog 未注入 deps.Log 时的兜底日志器（与 oekit/middleware/fail.go 同款 Delegating 模式）。
var failCodedLog = logx.Delegating("bianque-fail")

func logCodedError(ctx context.Context, msg string, kvs ...any) {
	if deps.Log != nil {
		deps.Log.CtxError(ctx, msg, kvs...)
		return
	}
	failCodedLog.CtxError(ctx, msg, kvs...)
}

// writeCodedErrorResp 写入带机器可读 error_code 的统一错误信封并中断后续处理（c.Abort）。
// 支持 HTTP 状态码与信封业务码（bodyCode）分离，以兼容 oekit BizError 的分离语义
// （如恢复面冲突 4090/4091/4092 恒走 HTTP 409、信封 code 保持业务码）。
func writeCodedErrorResp(c *app.RequestContext, httpStatus, bodyCode int, code errcode.Code, msg string, data any) {
	if httpStatus < 100 || httpStatus >= 600 {
		httpStatus = consts.StatusInternalServerError
	}
	if bodyCode == 0 {
		bodyCode = httpStatus
	}
	c.JSON(httpStatus, codedResponse{
		Code:      bodyCode,
		ErrorCode: code,
		Data:      data,
		Message:   msg,
		TraceID:   hmw.FromRequestContext(c),
	})
	c.Abort()
}

// codedErrorResp 写入带机器可读 error_code 的统一错误信封并中断后续处理（c.Abort）。
// wire 格式：{code: httpStatus, error_code: code, data: data, message: msg, trace_id: ...}。
func codedErrorResp(c *app.RequestContext, httpStatus int, code errcode.Code, msg string, data any) {
	if httpStatus < 100 || httpStatus >= 600 {
		httpStatus = consts.StatusInternalServerError
	}
	writeCodedErrorResp(c, httpStatus, httpStatus, code, msg, data)
}

// CodedErrorResp 跨包错误信封出口（批A3 导出薄封装）：cmd/bianque 装配面的中间件
// （run_http.go viewer 只读闸 / metrics 令牌闸）不在本包，无法用私有小写口——
// 公开包装 writeCodedErrorResp，与 codedErrorResp 同 wire 格式。
func CodedErrorResp(c *app.RequestContext, httpStatus int, code errcode.Code, msg string, data any) {
	writeCodedErrorResp(c, httpStatus, httpStatus, code, msg, data)
}

// codedRespOfStatus 高频通用档错误出口（批A3）：按 HTTP 状态映射首版通用 error_code。
// 映射单源 = errcode 的 codeByHTTP 表——经 FromBizError 公开桥借用（构造对齐码
// BizError 走同一映射），不在本包抄第二张表防漂移。适用于无点名语义的存量
// mw.ErrorResp 站点（400→REQ_INVALID、403→FORBIDDEN、404→NOT_FOUND、409→CONFLICT、
// 502/503→DEPENDENCY_UNAVAILABLE、500→INTERNAL_ERROR、401→UNAUTHORIZED）；
// 点名码站点（SESSION_NOT_FOUND/APPROVAL_FORBIDDEN/APPROVAL_ALREADY_DECIDED/
// STREAM_QUOTA_EXCEEDED 等）须显式 codedErrorResp 指定，不经本口。
func codedRespOfStatus(c *app.RequestContext, httpStatus int, msg string) {
	if ce := errcode.FromBizError(ekiterrors.NewBizErrorWithStatus(httpStatus, httpStatus, msg)); ce != nil {
		codedErrorResp(c, ce.HTTPCode, ce.Code, ce.Message, nil)
		return
	}
	codedErrorResp(c, httpStatus, errcode.InternalError, msg, nil)
}

// codedAcceptedResp 200 语义码受理信封（批A3）：请求已受理但未终态（CancelSession
// 跨副本取消——取消控制事件已发布，执行副本异步收尾）。wire
// {code:0, error_code: code, data, message, trace_id}；走 c.JSON 不 Abort（成功语义），
// 顶层 code 字段使 ResponseMiddleware 不二次包壳（批A2 已钉测试）。
func codedAcceptedResp(c *app.RequestContext, code errcode.Code, data any, msg string) {
	c.JSON(consts.StatusOK, codedResponse{Code: 0, ErrorCode: code, Data: data, Message: msg, TraceID: hmw.FromRequestContext(c)})
}

// failSessionCoded 会话端点错误出口（批A3 点名）：服务层 404（会话不存在，
// repo.getOr404 系 BizError）显式重发 SESSION_NOT_FOUND——FromBizError 通用桥的
// 404 只能落 NOT_FOUND，会话面契约要求更精确的机器可读码；其余错误照 failCoded 单源。
// 使用处：sessGuard/manageGuard 守卫（全部会话端点的 404 主路径）+ 守卫后仍按
// session_id 取数的会话域调用（Get/InjectInput/Cancel/Snapshot/Fork 等，竞态窗）。
func failSessionCoded(ctx context.Context, c *app.RequestContext, err error) {
	if repo.IsNotFound(err) {
		failCoded(ctx, c, errcode.New(errcode.SessionNotFound, consts.StatusNotFound, err.Error()))
		return
	}
	failCoded(ctx, c, err)
}

// failCoded 统一错误出口（批A2 信封桥）：依次匹配
//  1. errcode.As(err) → 原样写出 CodedError（含 error_code 与可选 data）
//  2. errcode.FromBizError(err) → 桥接 oekit BizError，按 HTTP 状态映射默认 error_code，
//     并透传分离的 BizCode 至信封 code 字段（与 mw.Fail/writeBizError 同口径）
//  3. 其余未分类错误 → 落日志并回 500 INTERNAL_ERROR（不透传原始内部错误细节）
func failCoded(ctx context.Context, c *app.RequestContext, err error) {
	if err == nil {
		return
	}
	if ce, ok := errcode.As(err); ok {
		if cause := ce.Unwrap(); cause != nil {
			logCodedError(ctx, "coded error cause", "error_code", ce.Code, "http_code", ce.HTTPCode, "msg", ce.Message, "cause", cause)
		}
		codedErrorResp(c, ce.HTTPCode, ce.Code, ce.Message, ce.Data)
		return
	}
	if ce := errcode.FromBizError(err); ce != nil {
		bodyCode := ce.HTTPCode
		if be, ok := ekiterrors.AsBizError(err); ok {
			if be.BizCode != 0 {
				bodyCode = be.BizCode
			}
			if cause := be.Unwrap(); cause != nil {
				logCodedError(ctx, "biz error cause", "biz_code", be.BizCode, "error_code", ce.Code, "msg", be.Message, "cause", cause)
			}
		}
		writeCodedErrorResp(c, ce.HTTPCode, bodyCode, ce.Code, ce.Message, ce.Data)
		return
	}
	logCodedError(ctx, "internal error", logx.ErrKey, err)
	codedErrorResp(c, consts.StatusInternalServerError, errcode.InternalError, "internal server error", nil)
}
