// Package extapi — 外部接入面（批次四百四十九）：把扁鹊的**工作流**以「可嵌入的
// 智能客服形态」暴露给别的程序——右下角一个小气泡，点开是右侧对话面板；背后是
// 工作流 API（列工作流 / 跑工作流 / 同工作流二次提问 / 事件流）。
//
// # 为什么是这个形态（缺口盘点）
//
// 仓内已有三块对外形态，但都答不上「嵌入别的程序复用我的工作流」：
//
//   - mcpserver（MCP 工具六件套）：面向 **AI 客户端编排**（模型自己选工具），
//     create_session 只认 incident|patrol|query，**跑不了工作流（链）**，也没有
//     「工作流 → 二次提问」的连续语义；
//   - openaicompat（OpenAI chat 形态）：**无状态**——每次请求新建一次性会话，
//     没有 run 句柄 ⇒ 无法在同一工作流上下文里追问；
//   - acp（stdio 桥）：给 IDE 用的，钉死单个专家、单轮。
//
// 引擎侧的能力其实**早就齐了**（chain.ChainSvc.Run 建 entry=chain 的会话、
// session.SessionSvc.InjectInput 终态续跑/排队/接管三路准入），缺的只是**对外
// 的一层薄壳 + 一个能看见的界面**。本包就是那层壳。
//
// # 治理口径（复刻 mcpserver/openaicompat 同纪律，装包≠开洞）
//
//   - **缺省硬关**：conf ext_api.enabled=false（缺省）时零监听零行为；
//   - **token 必填**：enabled 而 token 空=启动即失败（裸奔=任意内网程序可建会话
//     烧 token）；每请求常量时间比对 Bearer；
//   - **机器身份**：creator=extapi:server（不进配额、不置目标反问）；调用方拿的是
//     平台机器身份，不冒充真人（否则审计与审批分离会串）；
//   - **policy 钉 plan**：外部程序**没有审批面** ⇒ confirm 类工具只出方案不执行
//     （诊断照跑，改动类动作仍须人在控制台批）；
//   - **CORS 缺省不放行**：跨源嵌入须显式登记 allowed_origins（浏览器同源策略，
//     放开=等于把 token 的可达面扩到任意站点）。
//
// # 二次提问的语义（钉死，别当成新会话）
//
// POST /v1/runs/{id}/questions 走的是 **同会话续跑**（InjectInput）：工作流此前
// 采集到的事实、链的节点历史、记忆召回全部留在同一会话里 ⇒ 问的是「**基于这次
// 工作流的结论**」，不是「重新问一遍」。这正是「复用工作流 + 基于工作流二次提问」
// 的落点；新建会话的实现（另起 run）会让上下文全部丢失，不可混用。
package extapi

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-runtime/trace"
	"gorm.io/gorm"
)

// Version API 面版本（挂件与 SDK 对齐用；契约变更时递增）。
const Version = "0.1.0"

// DefaultAddr 缺省监听地址（独立端口非主服务面；mcpserver 8976 / openaicompat
// 8977 旁）。刻意避开 e2e 外层端口带（AGENTS.md：外层 BQ_E2E_PORT 选 8977+，
// 撞车即整轮作废）——本面缺省硬关，但端口仍不与 e2e 带重叠。
const DefaultAddr = "127.0.0.1:8990"

// maxWaitSeconds 同步等待（wait=true）的上限（秒）。0=用缺省 900s。
const maxWaitSeconds = 3600

// defaultWaitSeconds 同步等待缺省上限（秒）：诊断链端到端通常 1-3 分钟，
// 人工审批等待可能更长 ⇒ 15 分钟是「够用又不至于把调用方挂死」的档。
const defaultWaitSeconds = 900

// Config conf ext_api 的服务侧形态。
type Config struct {
	Token          string
	Addr           string
	AllowedOrigins []string
	// Trace Trace 读模型投影器（批713，runtime v0.9.0 trace 包）。nil=诊断端点
	// 503（装配未注入，防御性降级——不猜数据）。
	Trace *trace.Collector
}

// AddrOrDefault 监听地址（空=缺省 DefaultAddr）。
func (c Config) AddrOrDefault() string {
	if c.Addr != "" {
		return c.Addr
	}
	return DefaultAddr
}

// Server 外部接入面（会话/链服务经 service 治理链；token 逐请求校验）。
type Server struct {
	sessions *service.SessionSvc
	chains   *service.ChainSvc
	hub      *eventbus.Hub
	db       *gorm.DB
	token    string
	addr     string
	origins  []string
	// traceC Trace 读模型（批713）：诊断端点的数据源；nil=未装配（503）。
	traceC *trace.Collector
	// now 测试缝（耗时计算取值）。
	now func() time.Time
}

// New 构造（token 空=装配侧拒绝启动；此处防御性降级为恒 401）。
func New(sessions *service.SessionSvc, chains *service.ChainSvc, hub *eventbus.Hub,
	db *gorm.DB, cfg Config) *Server {
	return &Server{
		sessions: sessions, chains: chains, hub: hub, db: db,
		token: cfg.Token, addr: cfg.AddrOrDefault(), origins: cfg.AllowedOrigins,
		traceC: cfg.Trace,
		now:    time.Now,
	}
}

// machineViewer 外部调用的机器身份（与 mcpserver.machineViewer 同语义：零 Viewer=
// 机器路径，不参与配额、不受审批分离钳制；creator 前缀 extapi: 留痕）。
func machineViewer() service.Viewer { return service.Viewer{} }

// creator 外部接入面的机器身份前缀（model.CreatorExtAPI + 形态名）。
const creator = model.CreatorExtAPI + "server"

// Handler 带鉴权的 HTTP 处理器（run.go 装配进独立 net/http）。
//
// 路由：
//
//	GET  /                     演示页（挂件外观 + 嵌入片段）
//	GET  /widget.js            可嵌入挂件脚本（公开：页面要先拿到脚本再谈 token）
//	GET  /v1/meta              探活（版本）
//	GET  /v1/workflows         工作流清单
//	POST /v1/workflows/{slug}/runs  启动一次工作流运行
//	GET  /v1/runs/{id}         运行态快照
//	GET  /v1/runs/{id}/report  定稿报告
//	GET  /v1/runs/{id}/events  事件流（SSE，带游标 after）
//	POST /v1/runs/{id}/questions 在同一工作流会话上二次提问
//	GET  /v1/runs/{id}/trace    会话执行 Trace（八问诊断读模型，批713）
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/meta", s.handleMeta)
	mux.HandleFunc("GET /v1/workflows", s.handleWorkflows)
	// 工作流标识（slug）**含斜杠**（workflow/custom/xxx）⇒ 放进 URL 路径段要么
	// %2F 编码、要么根本匹配不上（Go 路由通配符只吃一段）⇒ 主入口是「工作流放请求体」
	// 的 POST /v1/runs；路径形态作为 REST 形状的别名保留（调用方需 %2F 编码）。
	mux.HandleFunc("POST /v1/runs", s.handleCreateRun)
	mux.HandleFunc("POST /v1/workflows/{slug}/runs", s.handleCreateRun)
	mux.HandleFunc("GET /v1/runs/{id}", s.handleRun)
	mux.HandleFunc("GET /v1/runs/{id}/report", s.handleReport)
	mux.HandleFunc("GET /v1/runs/{id}/events", s.handleEvents)
	mux.HandleFunc("POST /v1/runs/{id}/questions", s.handleQuestion)
	mux.HandleFunc("GET /v1/runs/{id}/trace", s.handleTrace)
	mux.HandleFunc("GET /widget.js", s.handleWidgetJS)
	mux.HandleFunc("GET /widget.css", s.handleWidgetCSS)
	mux.HandleFunc("GET /", s.handleDemo)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.applyCORS(w, r)
		// 预检不带 Authorization ⇒ 不能拿鉴权拦预检（否则跨源嵌入必挂）。
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if !publicPath(r.URL.Path) && !s.authorized(r) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="bianque-ext"`)
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// publicPath 免鉴权路径（静态件：挂件脚本/样式与演示页——页面必须先加载脚本，
// 才有地方填 token；数据面一律要鉴权）。
//
// ⭐ 单一来源在 assets 目录（见 assetsRouteOf）：**路由注册与白名单都从它派生**
// ⇒ 「加了静态件却忘了登记免鉴权」这类静默失效不可能发生。
// 此前 `/widget.css` 只注册了路由、没进白名单 ⇒ 挂件的样式表是 `<link>` 加载的
// （不带 Authorization 头）⇒ 401 ⇒ **挂件在外部页上无样式地裸奔**；
// 而当时的用例只钉了 `/widget.js` 与 `/`，漏掉了这一条（见 TestAssetsHavePublicRoutes）。
func publicPath(path string) bool {
	return slices.Contains(publicAssetPaths(), path)
}

// authorized 常量时间比对 Bearer token（时序侧信道防护，同 mcpserver 面）。
func (s *Server) authorized(r *http.Request) bool {
	if s.token == "" {
		return false
	}
	auth := r.Header.Get("Authorization")
	bearer, ok := strings.CutPrefix(auth, "Bearer ")
	if !ok || bearer == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(bearer), []byte(s.token)) == 1
}

// applyCORS 跨源嵌入放行（缺省**不放行**：allowed_origins 空=只同源可用）。
//
// 显式登记来源才发头：挂件脚本通常与 API 同源（脚本从本服务取），跨源嵌入
// （宿主程序在别的域/端口）才需要登记——放开=等于把 token 的可达面扩到那些源。
func (s *Server) applyCORS(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if origin == "" || len(s.origins) == 0 {
		return
	}
	allow := ""
	for _, o := range s.origins {
		o = strings.TrimSpace(o)
		if o == "" {
			continue
		}
		if o == "*" {
			allow = "*"
			break
		}
		if strings.EqualFold(o, origin) {
			allow = origin
			break
		}
	}
	if allow == "" {
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", allow)
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
	w.Header().Set("Access-Control-Max-Age", "600")
}

// Start 阻塞监听（run.go 后台协程；端口占用=启动失败上抛）。
func (s *Server) Start() error {
	srv := &http.Server{
		Addr:              s.addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	return srv.ListenAndServe()
}

// ── 共用小工具 ──

// writeJSON JSON 响应（错误体统一 {"error": "..."}）。
func writeJSON(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

// writeErr 错误响应（业务错误按 HTTP 码映射，其余 500）。
func writeErr(w http.ResponseWriter, err error) {
	writeJSON(w, httpStatusOf(err), map[string]string{"error": err.Error()})
}

// httpStatusOf 业务错误 → HTTP 码（ekiterrors.BizError 自带 HTTPCode）。
func httpStatusOf(err error) int {
	var be *ekiterrors.BizError
	if errors.As(err, &be) && be.HTTPCode > 0 {
		return be.HTTPCode
	}
	return http.StatusInternalServerError
}

// decodeJSON 读 JSON 请求体（限 1MB）。
func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return ekiterrors.NewBadRequestError("请求体不是合法 JSON: " + err.Error())
	}
	return nil
}

// waitSeconds 归一同步等待上限（秒）：0=缺省，超上限=钳到上限。
func waitSeconds(v int) time.Duration {
	if v <= 0 {
		v = defaultWaitSeconds
	}
	if v > maxWaitSeconds {
		v = maxWaitSeconds
	}
	return time.Duration(v) * time.Second
}

// machineCreator 机器身份 creator（extapi:server）。
func machineCreator() string { return creator }
