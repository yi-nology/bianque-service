// UserSvc 身份面服务（spec 2026-09-21-identity-isolation-accesslog）：简易登录/受控
// 注册/匿名收编/按天配额/邀请码管理。账户持久化 bq_user，配额 bq_quota_usage（CAS 扣减）。
package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	mw "github.com/oekit/middleware/contrib"
	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/oekit/pkg/timex"

	"git.enjoye.top/enjoydream/bianque/internal/dialect"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
)

// Viewer 请求查看者（身份隔离与配额的唯一依据）：identity 是会话归属键
// （登录=用户名；匿名=`anon:<client_id>`，缺 client_id 回落 `anon:ip:<ip>`）。
// 零值 Viewer = 机器路径（automation/alerts 创建会话），不参与配额与档位钳制。
// ShareSession 是分享 JWT 的 share_session claim（批次一百六十攻击面收敛；空=非
// 分享主体）——canView 据此把分享 token 主体钉在其被授权的那个会话上。
type Viewer struct {
	Identity     string
	Role         string
	IP           string
	ShareSession string
}

func (v Viewer) Anonymous() bool { return v.Role == bianqueauth.RoleAnonymous }

// Admin 是否持有管理面能力（**矩阵派生**，批次四百三十八：此前是角色字面量比较——
// 能力判定与 internal/auth 的能力矩阵各说各话，矩阵因此退化为装饰品）。
// 语义等价性：admin 是唯一持 PermAdminManage 的档位 ⇒ 与旧「role==admin」逐字一致。
func (v Viewer) Admin() bool { return bianqueauth.Can(v.Role, bianqueauth.PermAdminManage) }

// LoggedIn 是否持有平台读面能力（**矩阵派生**，同上）。
//
// viewer（批次二百六十七只读档）是登录身份：读面（团队可见性/凭证列表/配额）
// 与 user 同权，写面由全局写闸拦（run_http viewerWriteBlocked），不在此分叉。
// 语义等价性：admin|user|viewer 恰是 PermPlatformRead 的持档集合。
func (v Viewer) LoggedIn() bool { return bianqueauth.Can(v.Role, bianqueauth.PermPlatformRead) }

// AnonIdentity 匿名身份合成：clientID 空（非浏览器客户端）回落按 IP 锚定——隔离与
// 配额依然成立（同一出口 IP 共享一份额度，XFF 可轮换的对抗面留给登录闸门）。
func AnonIdentity(clientID, ip string) string {
	if clientID != "" {
		return "anon:" + clientID
	}
	return "anon:ip:" + ip
}

// LoginResult 登录/注册响应（DefaultPassword=true 提示前端引导 admin 改密）。
type LoginResult struct {
	Token           string `json:"token"`
	Username        string `json:"username"`
	Role            string `json:"role"`
	DefaultPassword bool   `json:"default_password"`
}

// UserSvc 账户与配额面。全部可选项经 Set 注入（直构单测免装配）。
type UserSvc struct {
	db  *gorm.DB
	ttl time.Duration
	// seedAdminUser/seedAdminPassword 首启播种（用户表空时建 admin）；password 空=
	// 随机生成（安全批 2026-09-22：不再缺省 admin/admin，SeedGenerated/SeedPassword
	// 供启动日志一次性打印）。
	seedAdminUser     string
	seedAdminPassword string
	seedGenerated     bool // 口令为自动生成的随机值
	seededNew         bool // SeedAdmin 实际新建了行
	// loginFails/ipFails 登录失败限频表（loginFails key=用户名\x00IP；ipFails key=IP
	// ——批次一百六十二 IP 级撞库窗）。
	mu          sync.Mutex
	loginFails  map[string]*loginFailState
	ipFails     map[string]*loginFailState
	anonDaily   int // 匿名单身份每日提问限额（0=关）
	anonIPDaily int // 匿名按 IP 每日提问限额（0=关）
	userDaily   int // 登录用户每日提问限额（0=不限）
	regIPDaily  int // 注册端点按 IP 每日尝试上限（0=不限）
	// userTokenBudget 登录用户每日 token 预算（批次八十七；0=不限）：按 creator 当日
	// bq_session 用量汇总判定，超限 429——问答数之外的第二个成本杠杆。
	userTokenBudget int64
	// oidcAutoLink OIDC 同名账号自动绑定（批次九十二；缺省 true——存量账号零迁移上 SSO）。
	oidcAutoLink bool
	// pwdMinLen/pwdMaxLen 口令策略长度档（批次四百四十二；conf auth.password_policy；
	// 0=缺省（8/64）；注册与改密**同源**校验）。
	pwdMinLen, pwdMaxLen int
	// forcePasswordChange 播种账号强制改密（批次四百四十三；conf auth.force_password_change；
	// 缺省 false——开发/演示形态 admin/admin 会被整个挡住 ⇒ 显式开关）。
	forcePasswordChange bool
	// registerDisabled 注册面关闭闸（批次一百六十二攻击面收敛；缺省 false=现行）。
	registerDisabled bool
	// audit 管理操作审计（批次二百六十六；SetAudit 注入，nil=留痕降级 no-op）。
	audit *audit.AuditSvc
	// eraseAttachmentFiles 附件磁盘文件删除闭包（批次二百六十八 SetAttachmentEraser
	// 注入；nil=只删行）。
	eraseAttachmentFiles func(relPaths []string)
	// roleMu/roleCache 角色对账 TTL 缓存（批次二百七十二 即时吊销面）：authn 中间件
	// 每请求对账 DB 角色覆盖 JWT claim，缓存吸收 DB 压力——SetRole 本副本即刻失效，
	// 跨副本收敛 ≤ roleCacheTTL。
	//
	// ⚠️ **两级键（用户名 → claimRole → 条目）**，批次四百三十八：对账结果依赖
	// claimRole（「claim 说匿名 ⇒ 终态匿名」），单键会让不同 claim 共用一条缓存
	// ⇒ 缓存命中绕过全部规则（详见 ResolveRole 注释）。
	roleMu    sync.Mutex
	roleCache map[string]map[string]roleCacheEntry
	// epochCache 令牌代次缓存（键=用户名）：代次是**用户属性**（与 claim 无关）⇒
	// 单独一格，角色对账与代次对账两个 hook 共用同一次 DB 命中。
	epochCache map[string]roleCacheEntry
}

// roleCacheEntry 角色缓存行（**角色 + 令牌代次**同存——同一次 DB 命中同时给出两样，
// 避免两个 hook 各查一次库）。
type roleCacheEntry struct {
	role       string
	epoch      int64
	mustChange bool // 仍持初始口令 ⇒ 强制改密（批次四百四十三）
	at         time.Time
}

// roleCacheTTL 角色对账缓存 TTL（包级变量仅为测试可缩短）。30s=跨副本吊销延迟上限；
// 单副本 SetRole 失效即时。
var roleCacheTTL = 30 * time.Second

// SetAudit 注入审计面（run.go 装配；身份面成败/注册/改密/邀请码此前零留痕）。
func (s *UserSvc) SetAudit(a *audit.AuditSvc) *UserSvc { s.audit = a; return s }

// NewUserSvc 构造（ttl=签发 token 有效期；配额与播种经 Set* 注入）。
func NewUserSvc(db *gorm.DB, ttl time.Duration) *UserSvc {
	return &UserSvc{db: db, ttl: ttl, loginFails: map[string]*loginFailState{}, ipFails: map[string]*loginFailState{},
		roleCache:  map[string]map[string]roleCacheEntry{},
		epochCache: map[string]roleCacheEntry{},
		anonDaily:  0, anonIPDaily: 0, userDaily: 0, regIPDaily: 0, oidcAutoLink: true}
}

// SetOidc 注入 OIDC 账号解析策略（autoLink：同名本地账号自动绑定 sub；缺省开——
// 企业 IdP 场景下存量本地账号零迁移上 SSO；显式关=冲突即拒，账号归口全靠管理员）。
func (s *UserSvc) SetOidc(autoLink bool) *UserSvc { s.oidcAutoLink = autoLink; return s }

// SetRegisterDisabled 注册面关闭闸（批次一百六十二攻击面收敛；conf auth.register_disabled
// /env BQ_AUTH_REGISTER_DISABLED）。关闭后 Register 一律拒绝——部署级 kill switch，
// 邀请码+IP 日限之外的第二个闸。
func (s *UserSvc) SetRegisterDisabled(disabled bool) *UserSvc {
	s.registerDisabled = disabled
	return s
}

// SetSeed 注入 admin 播种口令（password 空=随机生成 16 位口令，经 SeedPassword 取出
// 打印；显式配置 admin 值时登录响应带 default_password 改密标记）。
func (s *UserSvc) SetSeed(user, password string) *UserSvc {
	s.seedAdminUser, s.seedAdminPassword = user, password
	if s.seedAdminUser == "" {
		s.seedAdminUser = "admin"
	}
	if s.seedAdminPassword == "" {
		s.seedAdminPassword = common.RandChars(16)
		s.seedGenerated = true
	}
	return s
}

// SeedGenerated 播种口令是否为自动生成的随机值（启动日志据此一次性打印明文）。
func (s *UserSvc) SeedGenerated() bool { return s.seedGenerated }

// SeedPassword 播种口令（仅启动日志/测试读取；随机播种时这是口令的唯一披露渠道）。
func (s *UserSvc) SeedPassword() string { return s.seedAdminPassword }

// SeededNew 本次启动是否真的新建了管理员行（SeedAdmin 空表分支置位）。
func (s *UserSvc) SeededNew() bool { return s.seededNew }

// SetQuotas 注入每日限额（conf auth.anon_quota/user_quota 语义，0=对应层关闭）。
func (s *UserSvc) SetQuotas(anonDaily, anonIPDaily, userDaily, regIPDaily int) *UserSvc {
	s.anonDaily, s.anonIPDaily, s.userDaily, s.regIPDaily = anonDaily, anonIPDaily, userDaily, regIPDaily
	return s
}

// SetUserTokenBudget 注入登录用户每日 token 预算（批次八十七；0=不限）。
func (s *UserSvc) SetUserTokenBudget(budget int64) *UserSvc {
	s.userTokenBudget = budget
	return s
}

// SeedAdmin 首启播种：用户表为空才建（幂等；并发首启唯一索引兜底，撞上即视为已播种）。
// 实际落库时置 seededNew——启动日志只在真播种时披露随机口令（空表判断与日志分位，
// 否则存量部署会误打一个从未使用的口令）。
func (s *UserSvc) SeedAdmin(ctx context.Context) error {
	n, err := repo.CountUsers(ctx, s.db)
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	s.seededNew = true
	hash, err := bcrypt.GenerateFromPassword([]byte(s.seedAdminPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	err = repo.CreateUser(ctx, s.db, &model.User{
		Username: s.seedAdminUser,
		PwdHash:  string(hash),
		Role:     bianqueauth.RoleAdmin,
		// 初始口令治理（批次四百四十三）：播种口令来自**日志或配置文件**（不是人选的）
		// ⇒ 开启强制改密时标记「必须改密」⇒ 除改密面外一律 403（此前只是前端提示，
		// API 侧不强制）。⚠️ 缺省关（开发形态 admin/admin 会被整个挡住 ⇒ 显式开关）。
		MustChangePassword: s.forcePasswordChange,
		CreatedAt:          time.Now(),
	})
	if err != nil && IsDuplicateErr(err) {
		return nil // 并发首启：对端副本已播种
	}
	return err
}

// dummyPwdHash 不存在用户登录时的空转哈希：与真实校验同代价，抹平时序差（存在性
// 枚举防御——不存在的用户名与存在但口令错的响应时间一致）。
var dummyPwdHash, _ = bcrypt.GenerateFromPassword([]byte("bianque-timing-equalizer"), bcrypt.DefaultCost)

// 登录失败闸门参数：同一 用户名+IP 15 分钟内失败 10 次即锁定；同 IP 跨用户名轮换
// （撞库形态）由 IP 级窗兜底（阈值高于单账号锁，避免 NAT 办公网误伤）（进程内
// 计数——多副本下各副本独立计数，锁定强度按副本数线性稀释，可接受；DB 化留给
// RBAC 批）。
const (
	loginFailMax        = 10
	loginFailLockWindow = 15 * time.Minute
	loginIPFailMax      = 30
)

type loginFailState struct {
	fails       int
	lockedUntil time.Time
}

// Login 用户名密码登录：核验（口令→禁用，时序抹平）→ 失败限频 → 签发带角色 JWT →
// 收编匿名会话 → 刷登录时间。
func (s *UserSvc) Login(ctx context.Context, username, password, clientID, ip string) (*LoginResult, error) {
	key := username + "\x00" + ip
	s.mu.Lock()
	st := s.loginFails[key]
	if st != nil && st.lockedUntil.After(time.Now()) {
		s.mu.Unlock()
		s.recordAuthFail(username, ip, "locked_account_window")
		return nil, quotaErrf("登录失败次数过多，请 15 分钟后再试")
	}
	// IP 级窗（批次一百六十二）：同 IP 轮换用户名的撞库在单账号锁之外的第二道闸。
	ips := s.ipFails[ip]
	if ips != nil && ips.lockedUntil.After(time.Now()) {
		s.mu.Unlock()
		s.recordAuthFail(username, ip, "locked_ip_window")
		return nil, quotaErrf("该地址登录失败次数过多，请 15 分钟后再试")
	}
	s.mu.Unlock()
	u, err := repo.GetUserByUsername(ctx, s.db, username)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		_ = bcrypt.CompareHashAndPassword(dummyPwdHash, []byte(password)) // 空转抹平时序
		s.recordLoginFail(key)
		s.recordIPFail(ip)
		s.recordAuthFail(username, ip, "unknown_user")
		return nil, ekiterrors.NewUnauthorizedError("用户名或密码错误")
	}
	if err != nil {
		return nil, err
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PwdHash), []byte(password)) != nil {
		s.recordLoginFail(key)
		s.recordIPFail(ip)
		s.recordAuthFail(username, ip, "bad_password")
		return nil, ekiterrors.NewUnauthorizedError("用户名或密码错误")
	}
	// 禁用检查放在口令核验之后：停用态不再为无口令者泄露用户名存在性。
	if u.DisabledAt != nil {
		s.recordAuthFail(username, ip, "disabled")
		return nil, ekiterrors.NewForbiddenError("账户已停用")
	}
	s.clearLoginFails(key)
	s.clearIPFails(ip)
	res, lerr := s.finalizeLogin(ctx, u, clientID)
	if lerr == nil {
		s.audit.Record(audit.AuditEntry{Actor: u.Username, Role: u.Role, Action: audit.AuditAuthLogin,
			ResourceType: "user", ResourceID: u.Username, IP: ip})
	}
	return res, lerr
}

// recordAuthFail 登录失败留痕（批次二百六十六）：撞库/暴力破解的取证面——只记
// 用户名与原因枚举，绝不记口令。
func (s *UserSvc) recordAuthFail(username, ip, reason string) {
	s.audit.Record(audit.AuditEntry{Actor: username, Action: audit.AuditAuthLoginFailed,
		ResourceType: "user", ResourceID: username, IP: ip,
		Detail: map[string]any{"reason": reason}})
}

// finalizeLogin 登录收编公共尾（批次九十二重构抽取：本地口令/OIDC/注册三态共用）——
// 签发带角色 JWT → 刷登录时刻 → 收编匿名期会话 → 统一响应形态。
func (s *UserSvc) finalizeLogin(ctx context.Context, u *model.User, clientID string) (*LoginResult, error) {
	tok, err := s.mint(u.Username, u.Role, u.TokenEpoch)
	if err != nil {
		return nil, err
	}
	repo.TouchUserLogin(ctx, s.db, u.ID)
	s.claimAnonSessions(ctx, u.Username, clientID)
	return &LoginResult{Token: tok, Username: u.Username, Role: u.Role, DefaultPassword: s.isDefaultPassword(u)}, nil
}

// LoginOidc OIDC 身份登录（批次九十二，G2a）：三级账号解析——①sub 绑定优先（幂等
// 复登）→ ②同名本地账号 autoLink（缺省开，存量账号零迁移上 SSO；已绑他 sub/未开
// autoLink 即拒）→ ③建号（role=user、PwdHash 随机串不可口令登录——SSO 账号无本地
// 口令语义）。disabled 账号同本地语义拒绝。
func (s *UserSvc) LoginOidc(ctx context.Context, sub, username, clientID string) (*LoginResult, error) {
	sub, username = strings.TrimSpace(sub), strings.TrimSpace(username)
	if sub == "" || username == "" {
		return nil, ekiterrors.NewUnauthorizedError("OIDC 身份缺失（sub/username）")
	}
	u, err := repo.GetUserByOidcSub(ctx, s.db, sub)
	switch {
	case err == nil: // ① sub 绑定命中
	case errors.Is(err, gorm.ErrRecordNotFound):
		lu, lerr := repo.GetUserByUsername(ctx, s.db, username)
		switch {
		case lerr == nil: // ② 同名本地账号
			if !s.oidcAutoLink {
				return nil, ekiterrors.NewConflictError(fmt.Sprintf("用户名 %s 已存在且 auto_link 关闭", username))
			}
			if lu.OidcSub != nil {
				return nil, ekiterrors.NewConflictError("同名账号已绑定其他 OIDC 身份")
			}
			if err := repo.BindUserOidcSub(ctx, s.db, lu.ID, sub); err != nil {
				return nil, err
			}
			u = lu
		case errors.Is(lerr, gorm.ErrRecordNotFound): // ③ 建号
			randPwd, rerr := bianqueauth.RandomHex(16)
			if rerr != nil {
				return nil, rerr
			}
			hash, herr := bcrypt.GenerateFromPassword([]byte(randPwd), bcrypt.DefaultCost)
			if herr != nil {
				return nil, herr
			}
			u = &model.User{Username: username, PwdHash: string(hash), Role: bianqueauth.RoleUser,
				OidcSub: &sub, CreatedAt: time.Now()}
			if cerr := repo.CreateUser(ctx, s.db, u); cerr != nil {
				if IsDuplicateErr(cerr) { // 并发首登同名竞态：改走绑定路径复验
					if lu, lerr2 := repo.GetUserByUsername(ctx, s.db, username); lerr2 == nil && lu.OidcSub == nil {
						if berr := repo.BindUserOidcSub(ctx, s.db, lu.ID, sub); berr != nil {
							return nil, berr
						}
						u = lu
					} else {
						return nil, ekiterrors.NewConflictError(fmt.Sprintf("用户名 %s 已存在", username))
					}
				} else {
					return nil, cerr
				}
			}
		default:
			return nil, lerr
		}
	default:
		return nil, err
	}
	if u.DisabledAt != nil {
		return nil, ekiterrors.NewForbiddenError("账户已停用")
	}
	res, lerr := s.finalizeLogin(ctx, u, clientID)
	if lerr == nil {
		s.audit.Record(audit.AuditEntry{Actor: u.Username, Role: u.Role, Action: audit.AuditAuthOidcLogin,
			ResourceType: "user", ResourceID: u.Username})
	}
	return res, lerr
}

// recordLoginFail 登录失败计数（达阈值即锁定一个窗口；持锁重取避免覆盖并发计数）。
func (s *UserSvc) recordLoginFail(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loginFails[key]
	if st == nil {
		st = &loginFailState{}
		s.loginFails[key] = st
	}
	st.fails++
	if st.fails >= loginFailMax {
		st.lockedUntil = time.Now().Add(loginFailLockWindow)
		st.fails = 0
	}
}

func (s *UserSvc) clearLoginFails(key string) {
	s.mu.Lock()
	delete(s.loginFails, key)
	s.mu.Unlock()
}

// recordIPFail IP 级失败计数（批次一百六十二；形态与 recordLoginFail 同——达阈值
// 锁定一窗口后清零重来）。
func (s *UserSvc) recordIPFail(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.ipFails[ip]
	if st == nil {
		st = &loginFailState{}
		s.ipFails[ip] = st
	}
	st.fails++
	if st.fails >= loginIPFailMax {
		st.lockedUntil = time.Now().Add(loginFailLockWindow)
		st.fails = 0
	}
}

func (s *UserSvc) clearIPFails(ip string) {
	s.mu.Lock()
	delete(s.ipFails, ip)
	s.mu.Unlock()
}

// isDefaultPassword 该账户是否仍在用缺省口令 admin（提示改密；按生效值判定——无论
// 缺省播种还是显式配了 admin 值，只要还是众所周知的那一个就提示）。
func (s *UserSvc) isDefaultPassword(u *model.User) bool {
	return s.seedAdminPassword == "admin" && u.Username == s.seedAdminUser &&
		u.Role == bianqueauth.RoleAdmin &&
		bcrypt.CompareHashAndPassword([]byte(u.PwdHash), []byte("admin")) == nil
}

// Register 受控注册：邀请码 CAS 核销（并发注册仅一人胜）→ 建号 → 签发 → 收编。
// 注册端点自身按 IP 限频（reg-ip:<ip> 键，防脚本批量注册）。
func (s *UserSvc) Register(ctx context.Context, username, password, invite, clientID, ip string) (*LoginResult, error) {
	// 部署级关闭闸（批次一百六十二）：先于一切校验，关闭即拒（不泄露邀请码语义细节）。
	if s.registerDisabled {
		return nil, ekiterrors.NewForbiddenError("注册已关闭（请联系管理员开通账户）")
	}
	if err := validateNewUser(username); err != nil {
		return nil, err
	}
	// 口令策略（批次四百四十二；与改密同源）。
	if err := s.validatePassword(username, password); err != nil {
		return nil, err
	}
	if invite == "" {
		return nil, ekiterrors.NewBadRequestError("邀请码必填（注册受邀请码约束）")
	}
	day := quotaDay()
	if ok, err := repo.ConsumeQuota(ctx, s.db, "reg-ip:"+ip, day, s.regIPDaily); err != nil {
		return nil, err
	} else if !ok {
		return nil, quotaErrf("该 IP 今日注册尝试已达上限（%d 次），请明日再试", s.regIPDaily)
	}
	if _, err := repo.GetUserByUsername(ctx, s.db, username); err == nil {
		return nil, ekiterrors.NewConflictError(fmt.Sprintf("用户名 %s 已存在", username))
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	u := &model.User{Username: username, PwdHash: string(hash), Role: bianqueauth.RoleUser, CreatedAt: time.Now()}
	if err := repo.CreateUser(ctx, s.db, u); err != nil {
		if IsDuplicateErr(err) {
			return nil, ekiterrors.NewConflictError(fmt.Sprintf("用户名 %s 已存在", username))
		}
		return nil, err
	}
	ok, err := repo.ConsumeInvite(ctx, s.db, invite, username)
	if err != nil {
		return nil, err
	}
	if !ok {
		// 码无效/已用/已作废：回滚刚建的号（邀请码是注册的前置闸门，不留无码账户）。
		_ = s.db.WithContext(ctx).Where(&model.User{Username: username}).Delete(&model.User{}).Error
		return nil, ekiterrors.NewBadRequestError("邀请码无效、已使用或已作废")
	}
	finalRes, ferr := s.finalizeLogin(ctx, u, clientID)
	if ferr != nil {
		return nil, ferr
	}
	s.audit.Record(audit.AuditEntry{Actor: username, Role: u.Role, Action: audit.AuditAuthRegister,
		ResourceType: "user", ResourceID: username, IP: ip,
		Detail: map[string]any{"invite_prefix": invitePrefix(invite)}})
	return &LoginResult{Token: finalRes.Token, Username: finalRes.Username, Role: finalRes.Role}, nil
}

// invitePrefix 邀请码打码（审计只记前 6 位——完整码是持有即可注册的 bearer 凭据，
// 原样入链等于在审计面复制一把钥匙）。
func invitePrefix(code string) string {
	if len(code) > 6 {
		return code[:6] + "…"
	}
	return code
}

// ChangePassword 登录用户改密（旧口令核验；admin 改自己的也走此入口）。
// ChangePassword 改密；返回**续发的新 token**（批次四百四十四）。
//
// ⭐ 为什么必须续发：改密会递增令牌代次 ⇒ **调用方自己的 token 也会作废**（这正是
// 「全量吊销」的本意：改密后所有存量登录态失效）⇒ 若不续发，用户改完密码当场被登出
// （**这是引入代次机制带来的行为回归**，不是设计意图）。
// ⇒ 续发一枚带**新代次**的 token：调用方原地续用，其它设备的存量 token 仍作废。
func (s *UserSvc) ChangePassword(ctx context.Context, username, oldPass, newPass string) (string, error) {
	u, err := repo.GetUserByUsername(ctx, s.db, username)
	if err != nil {
		return "", ekiterrors.NewUnauthorizedError("请先登录")
	}
	if bcrypt.CompareHashAndPassword([]byte(u.PwdHash), []byte(oldPass)) != nil {
		return "", ekiterrors.NewUnauthorizedError("旧密码错误")
	}
	// 口令策略（批次四百四十二；与注册**同源**——此前这里是写死的 6 位，与注册的
	// 6 位是两处独立数字 ⇒ 改密比注册宽松的口径漂移）。
	if err := s.validatePassword(username, newPass); err != nil {
		return "", err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPass), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	if err := repo.UpdateUserPassword(ctx, s.db, u.ID, string(hash)); err != nil {
		return "", err
	}
	// 令牌代次递增（批次四百四十三）：**改密 ⇒ 该账号所有存量 token 一次性作废**
	// （企业标准：改密后其它设备必须重新登录；此前其它设备的旧 token 仍可用到
	// TTL 12h —— 真实的吊销缺口）。
	if err := repo.BumpTokenEpoch(ctx, s.db, u.ID); err != nil {
		return "", err
	}
	// 改密完成 ⇒ 解除「必须改密」标志（初始口令治理；批次四百四十三）。
	if err := repo.ClearMustChangePassword(ctx, s.db, u.ID); err != nil {
		return "", err
	}
	// 代次变了 ⇒ 角色对账缓存里的代次作废（否则 30s 内仍按旧代次判定）。
	s.roleMu.Lock()
	delete(s.epochCache, username)
	delete(s.roleCache, username)
	s.roleMu.Unlock()
	s.audit.Record(audit.AuditEntry{Actor: username, Role: u.Role, Action: audit.AuditAuthPasswordChange,
		ResourceType: "user", ResourceID: username})
	// 续发：带**新代次**的 token（代次已递增 ⇒ 旧 token 全部作废，这一枚是新身份）。
	row, err := repo.GetUserByUsername(ctx, s.db, username)
	if err != nil {
		return "", err
	}
	return s.mint(username, row.Role, row.TokenEpoch)
}

// Me 当前 viewer 概要（前端刷新恢复态；匿名附剩余额度）。
type MeInfo struct {
	Identity  string `json:"identity"`
	Role      string `json:"role"`
	Anonymous bool   `json:"anonymous"`
	Remaining int64  `json:"remaining"` // 匿名：今日剩余提问数（取身份层与 IP 层较小值）；非匿名恒 -1（不限）
}

func (s *UserSvc) Me(ctx context.Context, v Viewer) (*MeInfo, error) {
	info := &MeInfo{Identity: v.Identity, Role: v.Role, Anonymous: v.Anonymous(), Remaining: -1}
	if !v.Anonymous() {
		return info, nil
	}
	day := quotaDay()
	rem := int64(1 << 62)
	if s.anonDaily > 0 {
		used, err := repo.UsedToday(ctx, s.db, v.Identity, day)
		if err != nil {
			return nil, err
		}
		if r := int64(s.anonDaily - used); r < rem {
			rem = r
		}
	}
	if s.anonIPDaily > 0 && v.IP != "" {
		used, err := repo.UsedToday(ctx, s.db, "ip:"+v.IP, day)
		if err != nil {
			return nil, err
		}
		if r := int64(s.anonIPDaily - used); r < rem {
			rem = r
		}
	}
	if rem > 0 {
		info.Remaining = rem
	} else {
		info.Remaining = 0
	}
	return info, nil
}

// CheckQuestionQuota 提问扣额（Create/InjectInput 入口调用）：匿名扣身份层+IP 层双键；
// 登录用户在 userDaily>0 时按用户名扣。非匿名且不限档恒通过。
func (s *UserSvc) CheckQuestionQuota(ctx context.Context, v Viewer) error {
	if v.Admin() {
		return nil
	}
	day := quotaDay()
	if v.Anonymous() {
		if ok, err := repo.ConsumeQuota(ctx, s.db, v.Identity, day, s.anonDaily); err != nil {
			return err
		} else if !ok {
			return quotaErrf("今日匿名提问额度已用完（%d 问/天），登录后不限量", s.anonDaily)
		}
		if v.IP != "" {
			if ok, err := repo.ConsumeQuota(ctx, s.db, "ip:"+v.IP, day, s.anonIPDaily); err != nil {
				return err
			} else if !ok {
				return quotaErrf("当前网络今日提问额度已用完（%d 问/天），登录后不限量", s.anonIPDaily)
			}
		}
		return nil
	}
	if s.userDaily <= 0 {
		return s.checkTokenBudget(ctx, v)
	}
	ok, err := repo.ConsumeQuota(ctx, s.db, v.Identity, day, s.userDaily)
	if err != nil {
		return err
	}
	if !ok {
		return quotaErrf("今日提问额度已用完（%d 问/天），请明日再试", s.userDaily)
	}
	return s.checkTokenBudget(ctx, v)
}

// checkTokenBudget 登录用户每日 token 预算（批次八十七）：creator 当日 bq_session
// 用量汇总超限即 429。0=不限；与问答配额串联（任一杠杆触发即拒）。
func (s *UserSvc) checkTokenBudget(ctx context.Context, v Viewer) error {
	if s.userTokenBudget <= 0 || v.Identity == "" {
		return nil
	}
	used, err := repo.SumSessionTokensByCreatorSince(ctx, s.db, v.Identity, QuotaDayStart())
	if err != nil {
		return nil // 预算查询失败不拦提问（fail-open；配额主闸已过）
	}
	if used >= s.userTokenBudget {
		return quotaErrf("今日 token 预算已用完（%d/%d），请明日再试", used, s.userTokenBudget)
	}
	return nil
}

// List 用户名册（批次二百四十九：团队加成员选择器数据源；admin 面——handler 守卫，
// 非特权身份不做用户枚举）。停用账号不回（不可入队）。
// List 活跃账号名册（**停用账号不回**；成员选择器的数据源）。
//
// ⚠️ 与 ListAll 分面（批次四百三十八）：同一个名册端点服务两个**需求相反**的消费面
// ——账号生命周期管理台要**看得见**停用账号（否则无从恢复），而团队加成员选择器
// **不该**列出停用账号（不能把停用账号加进团队）。⇒ 两个方法分面，各按需取用，
// 不让一个语义同时满足两个相反要求。
func (s *UserSvc) List(ctx context.Context) ([]model.User, error) {
	var out []model.User
	err := s.db.WithContext(ctx).Where("disabled_at IS NULL").Order("username ASC").Find(&out).Error
	return out, err
}

// ListAll 全量账号名册（**含停用账号**；账号生命周期管理台的数据源）。
//
// 批次四百三十八：此前停用是**不可达的能力**（执行面齐备、控制面缺失），本方法
// 与 SetEnabled 一同补齐闭环——管理台看得见停用态，才能恢复启用。
//
// ⚠️ **全量拉取，仅用于小规模场景**（成员选择器等）；账号目录（管理台）走 ListPage
// （服务端分页 + 关键字过滤）——万级账号一次性全量返回在内存/传输/渲染三处都撑不住。
func (s *UserSvc) ListAll(ctx context.Context) ([]model.User, error) {
	var out []model.User
	err := s.db.WithContext(ctx).Order("username ASC").Find(&out).Error
	return out, err
}

// UserQuery 账号目录查询条件（批次四百四十二：服务端分页 + 关键字过滤）。
type UserQuery struct {
	// IncludeDisabled 是否含停用账号（管理台=含；成员选择器=不含）。
	IncludeDisabled bool
	// Keyword 用户名模糊匹配（空=不过滤；通配符按字面匹配）。
	Keyword string
	// Page 页码（1 起；≤1 视作首页）。
	Page int
	// PageSize 每页条数（≤0 取缺省 50；超上限钳到 200）。
	PageSize int
}

// ListPage 账号目录（服务端分页 + 关键字过滤）：返回当页行 + 命中总数。
func (s *UserSvc) ListPage(ctx context.Context, q UserQuery) ([]model.User, int64, error) {
	return repo.ListUsersPage(ctx, s.db, q.IncludeDisabled, q.Keyword, q.Page, q.PageSize)
}

// SetEnabled 账号启停（批次四百三十八，企业级账号生命周期闭环）。
//
// ⚠️ **此前该能力只有执行面没有控制面**：`bq_user.disabled_at` 列存在、登录面
// 强制执行（停用账号拒登录）、名册过滤停用账号、SetRole 的降级守卫还按「未停用
// admin」计数——但**全仓无任何写 disabled_at 的路径** ⇒ 停用是一个**不可达的能力**
// （典型的「声明面 ≠ 执行面」镜像形态：执行侧齐备、控制侧缺失）。
//
// 守卫链（与 SetRole 同款纪律）：
//   - 词表/目标存在；
//   - **不可停用自己**（防自锁，转让语义走另一 admin）；
//   - **最后一个未停用 admin 不可停用**（平台失管恢复成本远高于单点风险）；
//   - 写 disabled_at → 清角色对账缓存（即时吊销：本副本下次请求即生效）→ 审计留痕。
//
// 生效时点：停用后该账号的**存量 JWT 即刻作废**（角色对账收敛成 auth.RoleDisabled
// ⇒ 中间件 401），不等 TTL；启用后重新登录即恢复。
func (s *UserSvc) SetEnabled(ctx context.Context, operator, username string, enabled bool) (*model.User, error) {
	u, err := repo.GetUserByUsername(ctx, s.db, username)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ekiterrors.NewNotFoundError(fmt.Sprintf("账号不存在: %s", username))
		}
		return nil, err
	}
	disabled := !enabled
	if disabled && operator == username {
		return nil, ekiterrors.NewBadRequestError("不可停用自己（由另一管理员操作）")
	}
	if disabled && u.Role == bianqueauth.RoleAdmin {
		n, cerr := repo.CountAdmins(ctx, s.db)
		if cerr != nil {
			return nil, cerr
		}
		if n <= 1 {
			return nil, ekiterrors.NewBadRequestError("最后一个管理员不可停用（平台须保留至少一名可用 admin）")
		}
	}
	if err := repo.SetUserDisabled(ctx, s.db, u.ID, disabled); err != nil {
		return nil, err
	}
	// 令牌代次递增（批次四百四十三）：停用/恢复启用都递增 ⇒ **重新启用后旧 token 也不
	// 复活**（否则「停用→启用」会让停用前签发的 token 重新有效——那等于停用没发生过）。
	if err := repo.BumpTokenEpoch(ctx, s.db, u.ID); err != nil {
		return nil, err
	}
	if disabled {
		now := time.Now()
		u.DisabledAt = &now
	} else {
		u.DisabledAt = nil
	}
	// 即时吊销（批272 同款）：清本副本的角色对账缓存 —— 停用后存量 token 下次请求
	// 即被改写成停用档（不等 30s 缓存 TTL）；代次缓存同步清（代次已变）。
	s.roleMu.Lock()
	delete(s.roleCache, username)
	delete(s.epochCache, username)
	s.roleMu.Unlock()
	action := audit.AuditUserEnable
	if disabled {
		action = audit.AuditUserDisable
	}
	s.audit.Record(audit.AuditEntry{Actor: operator, Role: bianqueauth.RoleAdmin, Action: action,
		ResourceType: "user", ResourceID: username,
		Detail: map[string]any{"enabled": enabled}})
	return u, nil
}

// SetRole 全局角色变更（批次二百六十七；admin-only 由 handler 守卫）。
// 守卫链：词表（admin|user|viewer，anonymous 不可指派）→ 目标存在 → 不可改自己
// （防自降/自锁，转让语义走另一 admin）→ 最后一个未停用 admin 不可降级（平台失管
// 恢复成本远高于单点风险）。生效时点=下次签发 token（存量 JWT 的 role claim 随
// TTL 自然过期——与平台既有 claim 语义一致，无即时吊销面）。审计留痕 user.role.set。
func (s *UserSvc) SetRole(ctx context.Context, operator, username, role string) (*model.User, error) {
	if !bianqueauth.ValidGlobalRole(role) {
		return nil, ekiterrors.NewBadRequestError("role 非法（admin|user|viewer）: " + role)
	}
	u, err := repo.GetUserByUsername(ctx, s.db, username)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ekiterrors.NewNotFoundError(fmt.Sprintf("账号不存在: %s", username))
		}
		return nil, err
	}
	if operator == username {
		return nil, ekiterrors.NewBadRequestError("不可变更自己的角色（由另一管理员操作）")
	}
	if u.Role == bianqueauth.RoleAdmin && role != bianqueauth.RoleAdmin {
		n, cerr := repo.CountAdmins(ctx, s.db)
		if cerr != nil {
			return nil, cerr
		}
		if n <= 1 {
			return nil, ekiterrors.NewBadRequestError("最后一个管理员不可降级（平台须保留至少一名 admin）")
		}
	}
	if u.Role != role {
		if _, err := repo.SetUserRole(ctx, s.db, u.ID, role); err != nil {
			return nil, err
		}
	}
	u.Role = role
	s.roleMu.Lock()
	delete(s.roleCache, username) // 即时吊销（批272）：本副本下次请求即按新角色对账
	s.roleMu.Unlock()
	s.audit.Record(audit.AuditEntry{Actor: operator, Role: bianqueauth.RoleAdmin, Action: audit.AuditUserRoleSet,
		ResourceType: "user", ResourceID: username,
		Detail: map[string]any{"to": role}})
	return u, nil
}

// ResolveRole 全局角色对账（批次二百七十二 即时吊销面；追加一精确化「查无此人」）：
// authn 中间件注入点。语义：DB 行=真相源覆盖 JWT claim（claim 只是签发时刻快照，
// TTL 12h 内 SetRole 不生效的吊销延迟由此消除）；**查无此人精确两档**——在 erased
// 墓名墓碑里（被删除匿名化改名）=收敛 anonymous（删除权闭环，旧 token 即刻失效），
// 不在墓碑（CLI -mint 签发的运维 token 等从未有行身份）=按 claim fail-open（运维面
// 不被误杀——262 A24 形态实弹）；DB 故障同 fail-open。detached 2s 超时+全路径缓存
// （含负结果，CLI token 高频命中零 DB 跳）。
//
// ⚠️ **缓存键必须含 claimRole**（批次四百三十八修复的真实缺陷）：对账结果**依赖
// claimRole**——「claim 说匿名 ⇒ 终态匿名」这条安全规则（2026-10-23 安全评测）
// 只有在 claimRole=anonymous 时才成立。此前缓存按**用户名单键**，⇒ 缓存命中直接
// 返回缓存值、**跳过全部规则** ⇒ 同一账号的「浏览器登录 token（claim=admin）」与
// 「分享 token / CLI -mint token（claim=anonymous）」共用一条缓存 ⇒ 后者会拿到前者
// 的 DB 角色 ⇒ **DB 角色被用来「往上抬」匿名 claim**（恰是那条规则要防的形态）。
// ⇒ 缓存改为「用户名 → claimRole → 条目」两级：语义正确的隔离，SetRole/SetEnabled
// 的失效仍按用户名整档清空。
func (s *UserSvc) ResolveRole(username, claimRole string) string {
	if s == nil || username == "" {
		return claimRole
	}
	s.roleMu.Lock()
	if m, ok := s.roleCache[username]; ok {
		if e, ok2 := m[claimRole]; ok2 && time.Since(e.at) < roleCacheTTL {
			s.roleMu.Unlock()
			return e.role
		}
	}
	s.roleMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	role := claimRole
	var epoch int64
	u, err := repo.GetUserByUsername(ctx, s.db, username)
	disabled := false
	switch {
	case err == nil:
		role = u.Role
		epoch = u.TokenEpoch
		disabled = u.DisabledAt != nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		// 查无此人：墓碑（erased 匿名化）→ anonymous；否则 claim fail-open
		//（CLI -mint 签发的运维 token 从未在用户表落行——262 A24 形态实弹，
		//  改 fail-closed 会把运维面误杀）。
		if names, nerr := repo.ErasedUsers(ctx, s.db); nerr == nil {
			for _, n := range names {
				if n == username {
					role = bianqueauth.RoleAnonymous
					break
				}
			}
		}
	default:
		// DB 故障 fail-open（对账不可得不让抖动全员掉线）——不缓存，下轮重查。
		return claimRole
	}
	// claim 本身就是 anonymous 的（分享 JWT：sub=固定串 share-reader、role=anonymous）
	// **不得被 DB 里的同名账号升格**（2026-10-23 安全评测）：否则恰好存在一个名为
	// share-reader 的 admin 账号时，分享 token 会被升格成 admin。
	// 「claim 说匿名 ⇒ 终态匿名」是安全方向的收敛：DB 角色只用于把 claim 往下压，
	// 不用于把它往上抬（登录流程签发的 token 自带真实角色，不受此条影响）。
	if claimRole == bianqueauth.RoleAnonymous {
		role = bianqueauth.RoleAnonymous
	}
	// 停用账号收敛成停用档（批次四百三十八）：**存量 token 即刻作废**——不等 JWT
	// TTL（12h）。停用档在能力矩阵里无任何能力（矩阵查表恒 false）⇒ 写面/读面/
	// 管理面全拒，且中间件对该档直接 401（auth.Middleware）。
	//
	// ⚠️ 放在「claim 说匿名 ⇒ 终态匿名」**之后**：分享 JWT（role=anonymous）的
	// 主体不是账号行，不该被账号的停用态影响（分享链接是 URL 凭据，不是身份）。
	if disabled && role != bianqueauth.RoleAnonymous {
		role = bianqueauth.RoleDisabled
	}
	s.roleMu.Lock()
	m, ok := s.roleCache[username]
	if !ok {
		m = map[string]roleCacheEntry{}
		s.roleCache[username] = m
	}
	m[claimRole] = roleCacheEntry{role: role, epoch: epoch, at: time.Now()}
	s.epochCache[username] = roleCacheEntry{role: role, epoch: epoch, at: time.Now()}
	s.roleMu.Unlock()
	return role
}

// MustChangePassword 强制改密判定（批次四百四十三：初始口令治理；鉴权侧注入点）。
//
// 语义：账号行仍带 must_change_password 标志 ⇒ 除改密面外的 API 一律 403
// （「提示用户改密」≠「强制用户改密」）。
//
// 三档边界：查无此人 ⇒ 假（fail-open，与 ResolveRole/IsTokenRevoked 同款口径）；
// DB 故障 ⇒ 假（对账不可得不让抖动全员掉线）；匿名档主体不参与（分享 token 不是身份）。
func (s *UserSvc) MustChangePassword(username string) bool {
	if username == "" {
		return false
	}
	s.roleMu.Lock()
	if e, ok := s.epochCache[username]; ok && time.Since(e.at) < roleCacheTTL {
		s.roleMu.Unlock()
		return e.mustChange
	}
	s.roleMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	u, err := repo.GetUserByUsername(ctx, s.db, username)
	if err != nil {
		return false // 查无此人 / DB 故障 ⇒ 不拦（fail-open）
	}
	s.roleMu.Lock()
	s.epochCache[username] = roleCacheEntry{
		role: u.Role, epoch: u.TokenEpoch, mustChange: u.MustChangePassword, at: time.Now(),
	}
	s.roleMu.Unlock()
	return u.MustChangePassword
}

// IsTokenRevoked 令牌作废判定（批次四百四十三：全量吊销面；鉴权侧注入点）。
//
// 语义：claim 代次 ≠ DB 行的代次 ⇒ 该 token 已作废——改密 / 停用 / 恢复启用等**安全
// 事件**发生时递增代次 ⇒ 该账号**所有**存量 JWT 一次性作废（不等 TTL 到期；企业
// 标准：改密后其它设备必须重新登录）。
//
// 三档边界：
//   - claim 是**匿名档**（分享 token / CLI mint）⇒ 不作废（不是身份凭据；否则恰好
//     存在同名账号会把分享链接误杀）；
//   - 用户**查无此人**（从未落行）⇒ 不作废（fail-open：CLI mint 的运维 token 从未
//     有行身份，改 fail-closed 会把运维面误杀——与 ResolveRole 同款口径）；
//   - **DB 故障** ⇒ 不作废（对账不可得不让抖动全员掉线——与 ResolveRole 同款）。
func (s *UserSvc) IsTokenRevoked(username, claimRole string, claimEpoch int64) bool {
	if username == "" || claimRole == bianqueauth.RoleAnonymous {
		return false
	}
	s.roleMu.Lock()
	if e, ok := s.epochCache[username]; ok && time.Since(e.at) < roleCacheTTL {
		s.roleMu.Unlock()
		return e.epoch != claimEpoch
	}
	s.roleMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	u, err := repo.GetUserByUsername(ctx, s.db, username)
	if err != nil {
		return false // 查无此人 / DB 故障 ⇒ 不作废（fail-open）
	}
	s.roleMu.Lock()
	s.epochCache[username] = roleCacheEntry{role: u.Role, epoch: u.TokenEpoch, at: time.Now()}
	s.roleMu.Unlock()
	return u.TokenEpoch != claimEpoch
}

// ── 数据主体权利面（批次二百六十八，GDPR 导出/删除）──

// SetAttachmentEraser 注入附件磁盘文件删除闭包（run.go 从 attachments.dir 装配；
// nil=只删行不删文件——行删除已断归属，文件残留由 unbound 清扫与备份策略兜底）。
func (s *UserSvc) SetAttachmentEraser(fn func(relPaths []string)) *UserSvc {
	s.eraseAttachmentFiles = fn
	return s
}

// ExportUserData 数据主体导出（subject access）：admin 或本人。bundle 为全量个人
// 数据 JSON（归属键与豁免面单源见 repo/repo_userdata.go 头注）。审计留痕 user.export
// （导出本身是敏感操作——全量个人数据离开平台边界必须可追责）。
func (s *UserSvc) ExportUserData(ctx context.Context, v Viewer, username string) ([]byte, error) {
	if !v.Admin() && v.Identity != username {
		return nil, ekiterrors.NewForbiddenError("仅管理员或本人可导出该用户数据")
	}
	bundle, err := repo.ExportUserData(ctx, s.db, username)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ekiterrors.NewNotFoundError(fmt.Sprintf("账号不存在: %s", username))
		}
		return nil, err
	}
	raw, err := json.Marshal(bundle)
	if err != nil {
		return nil, err
	}
	s.audit.Record(audit.AuditEntry{Actor: v.Identity, Role: v.Role, Action: audit.AuditUserExport,
		ResourceType: "user", ResourceID: username, IP: v.IP,
		Detail: map[string]any{"bundle_bytes": len(raw)}})
	return raw, nil
}

// EraseUserData 数据主体删除（right to erasure；admin-only 双防线：handler
// requireAdmin + 本层 v.Admin()）。豁免面（audit_log/approval 决策记录不删）与
// 匿名化保留语义见 repo/repo_userdata.go 头注。守卫：目标存在；最后一个未停用
// admin 不可删（平台失管）；先审计留痕后动手（删除动作本身不可随数据一起消失）。
func (s *UserSvc) EraseUserData(ctx context.Context, v Viewer, username string) (repo.EraseReport, string, error) {
	if !v.Admin() {
		return nil, "", ekiterrors.NewForbiddenError("仅管理员可执行用户数据删除")
	}
	target, err := repo.GetUserByUsername(ctx, s.db, username)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, "", ekiterrors.NewNotFoundError(fmt.Sprintf("账号不存在: %s", username))
		}
		return nil, "", err
	}
	if target.Role == bianqueauth.RoleAdmin {
		n, cerr := repo.CountAdmins(ctx, s.db)
		if cerr != nil {
			return nil, "", cerr
		}
		if n <= 1 {
			return nil, "", ekiterrors.NewBadRequestError("最后一个管理员不可删除（平台须保留至少一名 admin）")
		}
	}
	// 附件磁盘文件先取路径后删行（行删了路径就查不到了）；文件删除 best-effort。
	paths, perr := repo.AttachmentPathsByCreator(ctx, s.db, username)
	if perr != nil {
		return nil, "", perr
	}
	s.audit.Record(audit.AuditEntry{Actor: v.Identity, Role: v.Role, Action: audit.AuditUserErase,
		ResourceType: "user", ResourceID: username, IP: v.IP,
		Detail: map[string]any{"attachment_files": len(paths)}})
	rep, anonymized, err := repo.EraseUserData(ctx, s.db, username)
	if err != nil {
		return nil, "", err
	}
	s.roleMu.Lock()
	delete(s.roleCache, username) // 即时吊销（追加一）：旧 token 下轮请求即收敛 anonymous
	s.roleMu.Unlock()
	if s.eraseAttachmentFiles != nil && len(paths) > 0 {
		s.eraseAttachmentFiles(paths)
	}
	return rep, anonymized, nil
}

// ── 邀请码管理（admin 面）──

// CreateInvite 生成邀请码（admin-only 由 handler 层守卫）。
func (s *UserSvc) CreateInvite(ctx context.Context, createdBy string) (*model.InviteCode, error) {
	code := common.RandChars(16)
	if err := repo.CreateInvite(ctx, s.db, code, createdBy); err != nil {
		return nil, err
	}
	s.audit.Record(audit.AuditEntry{Actor: createdBy, Action: audit.AuditUserInviteCreate,
		ResourceType: "invite", ResourceID: invitePrefix(code)})
	return &model.InviteCode{Code: code, CreatedBy: createdBy, CreatedAt: time.Now()}, nil
}

// ListInvites 最近 limit 条邀请码。
func (s *UserSvc) ListInvites(ctx context.Context, limit int) ([]model.InviteCode, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return repo.ListInvites(ctx, s.db, limit)
}

// RevokeInvite 作废邀请码（幂等；operator 审计归因，批次二百六十六）。
func (s *UserSvc) RevokeInvite(ctx context.Context, code, operator string) error {
	_, err := repo.RevokeInvite(ctx, s.db, code)
	if err != nil {
		return err
	}
	s.audit.Record(audit.AuditEntry{Actor: operator, Action: audit.AuditUserInviteRevoke,
		ResourceType: "invite", ResourceID: invitePrefix(code)})
	return nil
}

// ── 内部件 ──

// mint 签发带角色 JWT（走 ekit 全局态，auth.New 已无条件初始化）。
// mint 签发 token（**写入令牌代次** claim——批次四百四十三：全量吊销面）。
//
// ⚠️ claim 缺省=0（存量 token 无此 claim）⇒ 首次升级不误杀；DB 代次为 0 时相等
// ⇒ 有效。递增后（改密/停用）claim 0 ≠ DB N ⇒ 全部存量 token 作废。
func (s *UserSvc) mint(username, role string, epoch int64) (string, error) {
	return mw.JWTGenerateToken(jwt.MapClaims{"sub": username, "role": role, "epoch": epoch})
}

// claimAnonSessions 匿名会话收编：登录/注册成功时把该浏览器匿名期创建的会话归属
// 迁到用户名下（UPDATE creator 'anon:<cid>' → username）。幂等；cid 空=无从收编。
func (s *UserSvc) claimAnonSessions(ctx context.Context, username, clientID string) {
	if clientID == "" {
		return
	}
	s.db.WithContext(ctx).Model(&model.Session{}).
		Where("creator = ?", AnonIdentity(clientID, "")).
		Update("creator", username)
}

// validateNewUser 注册入参校验：用户名 3-32 字符（字母数字._-）。
// ⚠️ **口令不在这里判**（批次四百四十二）：口令走 `validatePassword`（实例方法，
// 读 conf 策略）——此前口令校验在**注册**与**改密**两处各写死 6 位（两个数、两套
// 口径），且注册那条与策略无关 ⇒ 改密比注册宽松 ⇒ 两条路径漂移。
func validateNewUser(username string) error {
	username = strings.TrimSpace(username)
	if len(username) < 3 || len(username) > 32 {
		return ekiterrors.NewBadRequestError("用户名须 3-32 个字符")
	}
	for _, r := range username {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-'
		if !ok {
			return ekiterrors.NewBadRequestError("用户名仅允许字母/数字/._-")
		}
	}
	return nil
}

// 口令策略档位（批次四百四十二：企业级账号治理；conf auth.password_policy 可配）。
const (
	// defaultPwdMinLength 缺省最小长度（conf 未配时取此）。
	defaultPwdMinLength = 8
	// defaultPwdMaxLength 缺省最大长度（conf 未配时取此）。
	defaultPwdMaxLength = 64
	// bcryptMaxLen **bcrypt 的硬上限**：口令超过 72 **字节**的部分**不参与校验**
	// （golang.org/x/crypto/bcrypt 的既有行为）⇒ 超长口令会让「两个不同的口令等价」
	// ⇒ 策略必须封顶（这是 bcrypt 语义的事实，不是我们的选择）。
	bcryptMaxLen = 72
)

// SetForcePasswordChange 注入「播种账号强制改密」开关（conf auth.force_password_change）。
//
// 开启后：播种的 admin 除改密面外一律 403，直到改密（播种口令来自日志/配置 ⇒ 必须换）。
func (s *UserSvc) SetForcePasswordChange(v bool) *UserSvc {
	s.forcePasswordChange = v
	return s
}

// SetPasswordPolicy 注入口令策略（conf auth.password_policy：min/max 长度）。
// min<=0 ⇒ 缺省 8；max<=0 ⇒ 缺省 64；**max 硬封顶 72**（bcrypt 语义上限）。
func (s *UserSvc) SetPasswordPolicy(minLen, maxLen int) *UserSvc {
	if minLen <= 0 {
		minLen = defaultPwdMinLength
	}
	if maxLen <= 0 {
		maxLen = defaultPwdMaxLength
	}
	if maxLen > bcryptMaxLen {
		maxLen = bcryptMaxLen
	}
	if minLen > maxLen {
		minLen = maxLen
	}
	s.pwdMinLen, s.pwdMaxLen = minLen, maxLen
	return s
}

// validatePassword 口令策略校验（**注册与改密同源**——批次四百四十二）。
//
// 三条：
//  1. 长度 ≥ min（缺省 8，可配）；
//  2. 长度 ≤ max（缺省 64，可配；**硬封顶 72 字节**=bcrypt 语义上限）——超长口令
//     超出部分不参与校验 ⇒ 必须显式拒，而不是让用户以为「更长的更安全」；
//  3. **口令不得包含用户名**（大小写不敏感）——挡「adminadmin」这类一眼可猜的口令。
func (s *UserSvc) validatePassword(username, password string) error {
	minLen, maxLen := s.pwdMinLen, s.pwdMaxLen
	if minLen <= 0 {
		minLen = defaultPwdMinLength
	}
	if maxLen <= 0 {
		maxLen = defaultPwdMaxLength
	}
	if maxLen > bcryptMaxLen {
		maxLen = bcryptMaxLen
	}
	if len(password) < minLen {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("密码至少 %d 位", minLen))
	}
	if len(password) > maxLen {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("密码过长（上限 %d 位）", maxLen))
	}
	if len(password) > bcryptMaxLen {
		return ekiterrors.NewBadRequestError("密码过长（bcrypt 只校验前 72 字节，超出部分不参与校验）")
	}
	if username != "" && strings.Contains(strings.ToLower(password), strings.ToLower(username)) {
		return ekiterrors.NewBadRequestError("密码不得包含用户名")
	}
	return nil
}

// quotaDay 配额计数的自然日键（本地时区 YYYYMMDD；跨零点自然重置）。
func quotaDay() string { return time.Now().Format("20060102") }

// QuotaDayStart 当日零点（token 预算的汇总起点，与 quotaDay 同一自然日语义）。
//
// 实现交给上游 `oekit/pkg/timex.BeginningOfDay`（批次三百八十九）：自然日边界
// 的口径单源在上游，本仓另写一份 `time.Date(...)` 就是同一口径的第二副本。
func QuotaDayStart() time.Time {
	return timex.BeginningOfDay(time.Now())
}

// quotaErrf 429 业务错误（ekit 信封；NewBizErrorWithStatus(biz, http, msg)）。
func quotaErrf(format string, args ...any) error {
	return ekiterrors.NewBizErrorWithStatus(429, 429, fmt.Sprintf(format, args...))
}

// IsDuplicateErr 唯一索引冲突判定。
//
// **方言差异已下沉到 internal/dialect**（批次三百八十 · D1 修复）：本仓默认驱动是
// SQLite，其唯一冲突文案是**大写** `UNIQUE`（"constraint failed: UNIQUE constraint
// failed: … (2067)"），而 PG 是**小写** `duplicate` ⇒ 旧实现按小写匹配，
// 在 **SQLite（本仓默认驱动）上一律判不中** ⇒ 重复入队 / 并发注册 / 并发首启播种
// 抛裸库错误（500）而不是 409。
//
// 判定面单源在 `dialect.IsUniqueViolation`（**类型面优先** + 大小写不敏感兜底）。
func IsDuplicateErr(err error) bool {
	return dialect.IsUniqueViolation(err)
}
