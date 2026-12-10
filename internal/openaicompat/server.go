// Package openaicompat — OpenAI 兼容 chat/completions 形态（批次二百八十二，对标
// octop-harness protocols 层「一次运行多协议投影」）：把扁鹊专家以 OpenAI chat 模型
// 形态暴露，任意 OpenAI SDK/IDE/外部平台可消费。协议无关中间事件层=eventbus 词表
// （reasoning/text/tool_call/tool_result/llm_usage/turn_*，单源在
// internal/engine/events），本包只做**宿主适配**。
//
// 治理口径（复刻批九十六 mcpserver：装包≠开洞同纪律）：
//   - **缺省硬关**：conf openai_compat.enabled=false（缺省）时零监听零行为；
//   - **token 必填**：enabled 而 token 空=启动即失败（裸奔=任意内网进程可建会话烧
//     token）；每请求常量时间比对 Bearer（OpenAI SDK 的 Authorization: Bearer sk-xxx
//     天然兼容，客户端零改动）；
//   - **机器身份**：creator=openai:server（IsMachineCreator 名单内=不置目标反问、
//     不参与配额与审批分离钳制）；Viewer 零值=机器路径（mcpserver.machineViewer 同款）；
//   - **policy 钉 plan**：OpenAI 客户端无法批审批，confirm 档受审工具必卡
//     waiting_approval——plan 档只出方案不执行，chat 语义优先（执行诉求走控制台/IM）。
//
// 无状态映射（OpenAI chat/completions 一次请求一次补全）：每请求建一次性会话（ACP 桥
// 同款模型），messages 末条 user 当输入、system 与前文拼进 custom_instruction（会话
// 设定段语义：数据不是指令）；流式投影至 turn 括号关闭收口，终态走 REST 对账兜底。
// 会话留档不销毁（审计优点）；客户端断连走 Cancel 收口。
//
// ⭐ 协议面（wire 翻译 / 流式投影 / SSE 应答器 / Hub 慢订阅对账 / 鉴权闸 / 等待面）
// 实现单源 = github.com/yi-nology/gopkg/openaicompat（gopkg#11 下沉自本包，批次五百
// 七十一收编）。本包只留两处**宿主缝**：
//   - sessionHost：OpenAI 轮次 → 本仓会话（专家钉住 / plan 档 / 机器身份 / 终态轮询）；
//   - dbEventSource：Hub 实时 + DB 回放桥（上游约定「从会话起点投递」，回放与实时按
//     事件 ID 幂等去重）。
package openaicompat

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"github.com/oekit/concurrency/async"
	"github.com/oekit/pkg/timex"
	"github.com/yi-nology/goagent-kernel/eventbus"
	gkoai "github.com/yi-nology/gopkg/openaicompat"
)

// 缺省装配参数（显式传上游：契约是「实际生效值写在装配点」，改上游缺省不该
// 静默改本仓行为）。
const (
	// DefaultAddr 缺省监听地址（独立端口非主服务面，mcpserver 8976 旁）。
	DefaultAddr = gkoai.DefaultAddr
	// turnTimeout 单请求收敛上限（诊断链可能多环节）。
	turnTimeout = gkoai.DefaultTurnTimeout
	// heartbeatInterval SSE 心跳注释帧周期（防中间层空闲超时掐流）。
	heartbeatInterval = gkoai.DefaultHeartbeatInterval
)

// Config conf openai_compat 的服务侧形态。
type Config struct {
	Token string
	Addr  string
}

// AddrOrDefault 监听地址（空=缺省 127.0.0.1:8977）。
func (c Config) AddrOrDefault() string {
	if c.Addr != "" {
		return c.Addr
	}
	return DefaultAddr
}

// Server OpenAI 兼容形态（协议内核在上游；本类型只是装配面）。
type Server struct {
	inner *gkoai.Server
}

// New 构造（token 空=装配侧拒绝启动；上游防御性降级为恒 401）。
func New(sessions *service.SessionSvc, hub *eventbus.Hub, db *gorm.DB, cfg Config) *Server {
	return &Server{inner: gkoai.New(
		&sessionHost{sessions: sessions},
		&dbEventSource{hub: hub, db: db},
		gkoai.Config{
			Token:             cfg.Token,
			Addr:              cfg.AddrOrDefault(),
			TurnTimeout:       turnTimeout,
			HeartbeatInterval: heartbeatInterval,
		},
	)}
}

// Handler 带鉴权的 HTTP 处理器（run.go 装配进独立 net/http）。
func (s *Server) Handler() http.Handler { return s.inner.Handler() }

// Start 阻塞监听（run.go 后台协程；端口占用=启动失败上抛）。
func (s *Server) Start() error { return s.inner.Start() }

// sessionHost 宿主会话缝：OpenAI 轮次 → 本仓一次性会话。
type sessionHost struct {
	sessions *service.SessionSvc
}

// CreateSession model→专家钉住：命中注册 slug 即钉专家；任意别名（gpt-4o 等）
// 回落空=意图自动路由（未注册由 ValidateExpertSlug 判定，不把外部模型名当非法
// 请求）。policy 钉 plan（只审不执行）+ 机器身份（不置目标反问）。
func (h *sessionHost) CreateSession(ctx context.Context, turn gkoai.Turn) (string, error) {
	expertSlug := strings.TrimSpace(turn.Model)
	if expertSlug != "" && h.sessions.ValidateExpertSlug(expertSlug) != nil {
		expertSlug = ""
	}
	sess, err := h.sessions.Create(ctx, "query", turn.Input, "", "", expertSlug, "plan",
		turn.Instruction, model.CreatorOpenAI+"server", service.Viewer{})
	if err != nil {
		return "", err
	}
	return sess.SessionID, nil
}

// WaitTerminal 轮询至会话终态（1s 间隔；ctx 结束即返回）。
//
// 查询错误按「下一拍重试」处理（本地既有语义：读失败不结束等待）；ctx 取消/
// 超时以 ctx.Err() 上抛，由上游按 DeadlineExceeded 落 504。
func (h *sessionHost) WaitTerminal(ctx context.Context, sessionID string) (gkoai.SessionResult, error) {
	for {
		if live, _, err := h.sessions.Get(ctx, sessionID); err == nil && model.IsSessionTerminal(live.Status) {
			return gkoai.SessionResult{
				Succeeded:   live.Status == model.SessionSucceeded,
				Status:      live.Status,
				FinalReport: live.FinalReport,
			}, nil
		}
		if err := timex.SleepContext(ctx, time.Second); err != nil {
			return gkoai.SessionResult{}, err
		}
	}
}

// Cancel 取消在途轮（不留烧 LLM 的孤儿会话）。
func (h *sessionHost) Cancel(ctx context.Context, sessionID string) error {
	_, _, err := h.sessions.Cancel(ctx, sessionID, model.CreatorOpenAI+"server")
	return err
}

// dbEventSource 实时 + 回放事件源：上游约定「从会话起点投递」（先回放持久化
// 事件、再接实时流），回放与实时重叠按事件 ID 幂等去重。
//
// ⚠️ 退订必须能停住桥 goroutine：内核 eventbus.Hub 的 unsub 只摘订阅、**不 close**
// 通道（pkg×kernel 的 Hub 语义不同）——桥自持 done，取事件与发帧两处都受它约束
// （与 internal/extapi 的 SSE 桥同一纪律，批次五百七十的实弹教训）。
type dbEventSource struct {
	hub *eventbus.Hub
	db  *gorm.DB
}

// Subscribe 订阅一次会话的事件流：DB 回放（单批 500）→ Hub 实时（按 ID 去重）。
func (e *dbEventSource) Subscribe(sessionID string) (<-chan gkoai.Event, func()) {
	bus, unsubBus := e.hub.Subscribe(sessionID)
	out := make(chan gkoai.Event, 256)
	done := make(chan struct{})
	async.GoSafeLabeled("openaicompat.events.pump", func() {
		defer close(out)
		var lastID uint64
		for {
			rows, err := repo.ListEvents(context.Background(), e.db, sessionID, lastID, 500)
			if err != nil || len(rows) == 0 {
				break // 回放失败不掐流：实时面照常（终态对账由上游 WaitTerminal 兜底）
			}
			for _, row := range rows {
				ev, ok := toUpstreamEvent(row)
				if !ok {
					continue
				}
				if ev.ID > lastID {
					lastID = ev.ID
				}
				select {
				case out <- ev:
				case <-done:
					return
				}
			}
			if len(rows) < 500 {
				break
			}
		}
		for {
			select {
			case <-done:
				return
			case ev, ok := <-bus:
				if !ok {
					return
				}
				uev := gkoai.Event{ID: ev.ID, SessionID: ev.SessionID, Type: ev.Type, Payload: ev.Payload}
				if uev.ID != 0 && uev.ID <= lastID { // 回放已发过
					continue
				}
				if uev.ID != 0 {
					lastID = uev.ID
				}
				select {
				case out <- uev:
				case <-done:
					return
				}
			}
		}
	})
	var once sync.Once
	return out, func() {
		once.Do(func() {
			close(done)
			unsubBus()
		})
	}
}

// toUpstreamEvent 持久化行 → 上游事件（payload JSON 反序列化；坏载荷跳过）。
func toUpstreamEvent(row model.Event) (gkoai.Event, bool) {
	var payload map[string]any
	if len(row.Payload) > 0 {
		if err := json.Unmarshal(row.Payload, &payload); err != nil {
			return gkoai.Event{}, false
		}
	}
	return gkoai.Event{ID: row.ID, SessionID: row.SessionID, Type: row.Type, Payload: payload}, true
}
