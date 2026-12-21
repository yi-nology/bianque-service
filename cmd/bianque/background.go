// background.go — 后台任务统一面（批次二十七自 main.go 拆出）：每个任务一个具名方法，
// ticker/Subscribe 两大循环骨架收敛为 loopTicker / consumeBus(WithTicker) 三个助手，
// 此前 11 份同构 select 循环不再逐份手写。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/oekit/bootstrap"
	"github.com/oekit/concurrency/loop"
	"github.com/oekit/gormx/tenant"
	"github.com/oekit/logx"
	"github.com/oekit/pkg/contextx"

	"github.com/oagentkit/guardx/logredact"

	"git.enjoye.top/enjoydream/bianque/internal/accesslog"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/effects"
	"git.enjoye.top/enjoydream/bianque/internal/engine/effectgate"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/kbgroup"
	"git.enjoye.top/enjoydream/bianque/internal/leader"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"git.enjoye.top/enjoydream/bianque/internal/service/knowledge"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/watchdog"
	"gorm.io/gorm"
)

// bgDeps 后台任务共享依赖集（装配期一次填充；只读）。
type bgDeps struct {
	cfg          *conf.Config
	db           *gorm.DB
	bus          *eventbus.Bus
	hub          *eventbus.Hub // 按会话键控分发（SSE 单路桥接；event-tail 跨副本补灌）
	log          logx.Logger
	sched        *scheduler.Scheduler
	approvals    *service.ApprovalSvc
	dispatcher   *service.Dispatcher
	autoSvc      *service.AutomationSvc
	reqSvc       *service.RequirementSvc // nil=未装配（需求自动派发触发跳过）
	alerts       *service.AlertSvc       // 告警回写扫描（C1：callback_url 终态回推兜底）
	notify       *service.Notifier       // 审批/自动化/身份违规共用同一无状态通知器
	kbRescan     func()                  // 知识索引全量刷新（local=Rescan 重建；milvus=目录逐文件重 Index，慢）
	kbIndexFiles func(files []string)    // 知识索引增量（milvus=逐文件 Index；local 忽略列表走全量）
	nc           *nats.Conn              // nil = 未启用 NATS 外发
	accessLog    *accesslog.Logger       // nil = 访问日志未启用（指标采样跳过）
	obsCtx       context.Context
	memory       *service.MemorySvc     // nil = 未装配（分层记忆蒸馏关闭；召回/工具面仍可用）
	titleSvc     *service.TitleSvc      // nil = 未装配（会话标题自动生成关闭；批次二百九十七）
	evalSvc      *service.EvalSvc       // nil = 未装配（定期在线评测任务跳过；批次一百八十八 R6c）
	credSvc      *service.CredentialSvc // OAuth2 到期续期 sweep（批次一百九十七 R8；nil=跳过）
	audit        *service.AuditSvc      // 管理操作审计外发/清扫（批次二百六十六；nil=audit 面关闭跳过）
	effects      *effects.Queue         // 统一副作用队列（批次五百二十八；nil=未装配跳过）
	inventory    *service.InventorySvc  // MCP 预热等待闸（2026-12-21：dispatcher 启动前有界等预热）
}

// controlPlaneGate 构造控制面 leader 门。
//
// 配置关闭（scheduler.control_plane_leader=false）→ 恒 leader（存量语义：全副本
// 都跑控制面作业；幂等作业多跑只是浪费，唯在线评测多跑会重复烧 LLM 钱）。
func (d *bgDeps) controlPlaneGate() *leader.Gate {
	if d.cfg.Scheduler.ControlPlaneLeader != nil && !*d.cfg.Scheduler.ControlPlaneLeader {
		return leader.AllowAll()
	}
	return leader.New(d.db, d.sched.Deps().InstanceID, d.sched.Deps().LeaseTTL)
}

// startAll 注册全部后台任务（bootstrap 逆序停机约定下，后台协程随 ctx 取消收敛，
// 无需单独 resource）。
func (d *bgDeps) startAll(app *bootstrap.App) {
	// 控制面 leader 门（多副本下只让 leader 跑**全局**控制面作业）。
	//
	// 为什么门在「操作级」而不是「循环级」：后台循环里混着两类作业——
	//   · 全局作业（对同一份库做同一件事）：多副本各跑一份 = 重复清扫/重复外发/
	//     重复在线评测（**直接重复烧 LLM 钱**）→ 套门。
	//   · 每副本作业（服务本副本的连接与事件）：event-tail 的 SSE 补灌桥、
	//     知识归档的事件半边 → **不套门**（套了会让非 leader 副本的 SSE 收不到
	//     他副本事件、其编排的会话永不归档——是制造空洞，不是省资源）。
	// 详见 docs/CONTROL_PLANE_LEADER.md（含逐项分类与台账订正）。
	cpGate := d.controlPlaneGate()
	// scope:replica — 自带 leader 判定（isLeader 注入 Dispatcher，本循环是每副本各起一个分派器）
	app.GoBackground("dispatcher", func(ctx context.Context) {
		// 预热等待闸（2026-12-21 实弹）：pod 启动 46s 后发起的链会话在 n1 报 9 项
		// 「工具未注册」——MCP 池惰性建连未预热完就来会话了。有界等预热完成（≤50s；
		// 预热自身 45s 封顶）再起认领循环，重启后的首场会话工具面完整。
		if d.inventory != nil {
			wctx, cancel := context.WithTimeout(ctx, 50*time.Second)
			d.inventory.WaitWarmup(wctx)
			cancel()
		}
		d.dispatcher.Loop(d.obsCtx)
	})
	// 自动化：定时任务消费（re-arm 后阻塞）+ 到期扫描兜底（补住预约丢失的一切窗口）。
	// 两者多副本可并存：run (automation_id, fire_ts) 唯一约束裁定唯一 winner（spec §4.4）。
	// scope:replica — 天然多副本安全：唯一约束 (automation_id, fire_ts) 裁定唯一 winner
	app.GoBackground("automation-timer", func(ctx context.Context) {
		ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
		// 只静音 Canceled、不静音 DeadlineExceeded（批732 钉死；pkg#650 落地后
		// 2026-12-11 收编即迁：窄变体 contextx.IsCanceled = errors.Is(err,
		// context.Canceled) 逐字，语义零变）：GoBackground 传的是 App 根 ctx
		//（无 deadline，关停时 cancel）⇒ Canceled = 关停收场；而 DeadlineExceeded
		// 在这里只可能来自 backend.Start 内层操作自己的超时 = 真故障，必须留日志
		//（IsCancellation 连它一起吞 = 可观测性回退，仍不用）。
		if err := d.autoSvc.Run(ctx); err != nil && !contextx.IsCanceled(err) {
			d.log.Errorf("自动化定时消费退出: %v", err)
		}
	})
	// FR-11 对话式定时化建议 + FR-12 终态推送：同一订阅者双出口（均只认自动化会话）。
	// scope:replica — 消费本副本 eventbus.Hub（进程内内存结构），他副本事件不归本副本
	app.GoBackground("automation-watch", d.automationWatch)
	// 工具身份违规 IM 推送（spec 2026-09-15-tool-identity-otel-guard-design P4）：
	// 「声明 A 实得 B」即推群；url 未配置时 Notifier.send 内部空操作。
	// 有损总线兜底（同 FR-11/12 通知兜底模式）：实时推送后落 identity_violation_notified
	// 标记事件；周期扫描补推「无标记」的违规事件——丢帧/崩溃窗口不静默漏推。
	// scope:replica — 幂等靠 identity_violation_notified 落库标记
	app.GoBackground("identity-watch", d.identityWatch)
	// 被动配对不变量监视（spec §P3 watchdog）：声明未执行/幽灵结果 → pairing_leak 告警事件
	// （经 sched.Publish 走同一脱敏落库广播路径；只告警不裁决）。
	pairWatch := watchdog.New(d.sched.Publish)
	// scope:replica — 监视本副本 bus 上的配对不变量
	app.GoBackground("pairing-watchdog", func(ctx context.Context) { pairWatch.Run(ctx, d.bus) })
	// scope:replica — 天然多副本安全：到期扫描幂等靠 outcome_notified_at 标记
	app.GoBackground("automation-sweep", func(ctx context.Context) {
		ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
		loopTicker(ctx, time.Minute, func(ctx context.Context) {
			d.autoSvc.SweepDue(ctx)
			// FR-11/12 通知扫描兜底：实时入口建在有损总线上，丢帧在此补推（幂等靠
			// outcome_notified_at）——与预约丢失的 SweepDue 兜底同构。
			d.autoSvc.SweepUnnotifiedOutcomes(ctx, time.Now())
		})
	})
	// 需求自动派发触发（LoopForge 定时任务「LOOP 触发」对齐）：30s 拍扫描到期配置。
	// scope:replica — 天然多副本安全：next_run_at 条件更新认领唯一 winner；派发走
	// RequirementSvc.Dispatch 治理链（建 chain 会话并回链，不绕过任何闸）。
	app.GoBackground("requirement-trigger", func(ctx context.Context) {
		ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（触发配置受众是全库行）
		loopTicker(ctx, 30*time.Second, func(ctx context.Context) {
			if d.reqSvc == nil {
				return
			}
			if err := d.reqSvc.RunTriggersDue(ctx); err != nil {
				d.log.Errorf("需求自动派发扫描失败: %v", err)
			}
		})
	})
	// scope:leader — 连续失败健康扫描是全局副作用（通知+可选停用），多副本各跑一份 =
	// 重复推卡；通知幂等键/熔断 CAS 只是二道防线（批681）。
	app.GoBackground("automation-health", func(ctx context.Context) {
		ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
		loopTicker(ctx, time.Minute, func(ctx context.Context) {
			if !cpGate.IsLeader(ctx) {
				return
			}
			d.autoSvc.SweepHealth(ctx)
		})
	})
	// scope:leader — 到期审批是全库的；多副本各跑一份 = 重复到期收敛 + 重复结果卡
	app.GoBackground("approval-sweep", func(ctx context.Context) {
		ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
		loopTicker(ctx, time.Second, func(ctx context.Context) {
			if !cpGate.IsLeader(ctx) { // 全局作业：多副本各跑一份 = 重复到期收敛与结果卡
				return
			}
			d.approvals.SweepExpired(ctx)
		})
	})
	// 审批创建卡片扫描兜底+未决催办（批次二百一十四）：实时推送 fire-and-forget 有静默
	// 丢失面（send 失败仅日志不重试），审批人漏看时直到超时 deny 才有下一张卡。2min 一扫，
	// 创建满 10min 仍未决的补推一次——每单至多两卡（创建实时 + 此处补推），已决策单只落
	// 标记；url 未配置时 Notifier.send 内部空操作（与 identity-watch 兜底同构）。
	// scope:replica — 幂等靠推送后的落库标记（at-least-once：宁可重推不可标记先行漏推）
	app.GoBackground("approval-notify-sweep", func(ctx context.Context) {
		ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
		loopTicker(ctx, 2*time.Minute, func(ctx context.Context) {
			d.approvals.SweepUnnotifiedRequests(ctx, time.Now())
		})
	})
	// 告警回写扫描（C1）：带 callback_url 的告警在会话终态后回推结果 JSON（有损不阻塞）。
	// 独立 goroutine（2026-10-03 A99 挖出死代码：原与 SweepExpired 同 fn 顺序双
	// loopTicker——第一个无限循环永不返回，本 ticker 从未注册，回推 sweep 自上线
	// 即失效；实时总线入口未接线时回推整体不可达）。
	// scope:leader — 全库扫待回推告警；多副本各推一份 = 重复外部回调
	app.GoBackground("alert-callback-sweep", func(ctx context.Context) {
		ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
		loopTicker(ctx, time.Minute, func(ctx context.Context) {
			if !cpGate.IsLeader(ctx) { // 全局作业：待回推告警是全库的（callback_url<>'' AND notified_at IS NULL），多副本各推一份 = 重复外部回调
				return
			}
			d.alerts.SweepCallbacks(ctx)
		})
	})
	// 未知态副作用周期裁决（批695，runtime adjudicate 的宿主接线）：持久副作用闸
	// 把「结果未知」变成硬阻塞，本任务把它解开——静置窗（5m）外的未知 Key 由裁决器
	// 给结论：只读/幂等动作（RetrySafetySafe）按「未生效」放行重试；变更类一律不猜
	// （skipped，留人工或未来按工具域的专用裁决器）。
	//
	// scope:leader — 全库扫未知态；kernel ResolveUncertain 先到者为准（多副本并发
	// 不重复施加），但各副本都扫只会刷重复日志与空轮，leader 单跑更省。
	app.GoBackground("effect-adjudicate", func(ctx context.Context) {
		ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
		store := repo.NewEffectStore(d.db)
		gate, gerr := effectgate.New(store, nil)
		if gerr != nil {
			d.log.Warnf("未知态裁决装配失败（本任务跳过）: %v", gerr)
			return
		}
		loopTicker(ctx, effectgate.DefaultInterval, func(ctx context.Context) {
			if !cpGate.IsLeader(ctx) {
				return
			}
			st, rerr := gate.ReconcileOnce(ctx)
			if rerr != nil {
				d.log.Warnf("未知态裁决本轮有未决错误: settled=%d skipped=%d deferred=%d failures=%d err=%v",
					st.Settled, st.Skipped, st.Deferred, st.Failures, rerr)
				return
			}
			if st.Scanned > 0 {
				d.log.Infof("未知态裁决: scanned=%d settled=%d skipped=%d deferred=%d",
					st.Scanned, st.Settled, st.Skipped, st.Deferred)
			}
		})
	})
	// OAuth2 凭证到期续期 sweep（批次一百九十七 R8）：5min 一扫，expires_at 落入
	// 10min 临近窗的启用实例 refresh_token 续期；失败恒事件留痕（到期审计）不静默。
	if d.credSvc != nil {
		// scope:leader — 凭证表是全库的；refresh_token 一次性 ⇒ 多副本各刷一份 = 一成一败
		app.GoBackground("credential-oauth-sweep", func(ctx context.Context) {
			ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
			loopTicker(ctx, 5*time.Minute, func(ctx context.Context) {
				if !cpGate.IsLeader(ctx) { // 全局作业：凭证表是全库的；refresh_token 一次性（进程内 oauthMu 互斥跨副本无效）⇒ 多副本各刷一份 = 一成一败
					return
				}
				d.credSvc.SweepOAuthRefresh(ctx)
			})
		})
	}
	// 患者画像 dirty 自动重生成 sweep（批次二百二十）：conf 闸缺省关（烧 LLM 钱的面
	// 显式开），开启时启动 WARN 与 memory_hint 同纪律；每轮限张数，逐行走真实生成链。
	if d.cfg.Memory.SubjectPageAutoRefresh.Enabled && d.memory != nil {
		spa := d.cfg.Memory.SubjectPageAutoRefresh
		interval := spa.IntervalMinutes
		if interval <= 0 {
			interval = 30
		}
		maxPerRound := spa.MaxPerRound
		if maxPerRound <= 0 {
			maxPerRound = 3
		}
		d.log.Warnf("memory.subject_page_auto_refresh 已开启：每 %d 分钟扫置脏画像重生成（每轮至多 %d 张，真实 LLM 面）", interval, maxPerRound)
		// scope:leader — dirty 画像是全库的且每轮真跑 LLM；多副本各跑 = 重复烧钱
		app.GoBackground("memory-page-sweep", func(ctx context.Context) {
			ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
			loopTicker(ctx, time.Duration(interval)*time.Minute, func(ctx context.Context) {
				if !cpGate.IsLeader(ctx) { // 全局作业且**烧 LLM 钱**——dirty 画像是全库的，多副本各跑一份 = 重复生成重复付费
					return
				}
				if n := d.memory.SweepStalePages(ctx, maxPerRound); n > 0 {
					d.log.Infof("画像自动重生成完成: %d 张", n)
				}
			})
		})
	}
	// 定期在线评测（批次一百八十八 R6c，golden 趋势自动化）：interval 到点对配置案例集
	// 发起一轮真实 LLM 评测（逐案回放+路由自动判分，bq_eval_run 留痕带时间戳=趋势源）。
	// 上轮未完跳过不重叠（ListRuns 预检 + StartRun 内 TryLock 双保险）；enabled 缺省关。
	if d.cfg.EvalAuto.Enabled && d.evalSvc != nil {
		// scope:leader — 评测对象是配置案例集；多副本各跑一份 = 重复烧 LLM 配额
		app.GoBackground("eval-auto", func(ctx context.Context) {
			ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
			loopTicker(ctx, d.cfg.EvalAuto.Interval.Std(), func(ctx context.Context) {
				if !cpGate.IsLeader(ctx) { // 全局作业且**烧 LLM 钱**——多副本各跑一份=重复花费
					return
				}
				runs, err := d.evalSvc.ListRuns(ctx, 20)
				if err != nil {
					metrics.ObserveEvalAuto("error")
					d.log.Warnf("定期评测预检失败: %v", err)
					return
				}
				for _, r := range runs {
					if r.SetID == uint64(d.cfg.EvalAuto.SetID) && r.Status == model.EvalRunRunning {
						metrics.ObserveEvalAuto("skip_running")
						d.log.Infof("定期评测跳过：上轮 run=%d 仍在跑", r.ID)
						return
					}
				}
				run, err := d.evalSvc.StartRun(ctx, uint64(d.cfg.EvalAuto.SetID), "auto", "eval:auto")
				if err != nil {
					metrics.ObserveEvalAuto("error")
					d.log.Warnf("定期评测发起失败: %v", err)
					return
				}
				metrics.ObserveEvalAuto("started")
				d.log.Infof("定期评测已发起: run=%d set=%d（真实 LLM 消耗额度）", run.ID, run.SetID)
			})
		})
	}
	// 统一副作用队列（方案 §4.2）：worker 认领 bq_effect 的到期行并执行。
	// scope:replica — 不套 leader 门是有意的：认领是 not_before 上的 CAS（租约），
	// 多副本并发认领只有一个赢，重复执行已被原子性挡掉；而套门会让「非 leader 副本
	// 产生的终态卡」没人送。
	if d.effects != nil {
		app.GoBackground("effects", func(ctx context.Context) { d.effects.Run(ctx) })
	}
	// 跨副本取消监视（P2-1）：轮询 bq_event 的取消控制事件命中本副本句柄——Cancel API
	// 在执行副本信号未命中时发布（202 受理），秒级异步生效；回放对非运行会话 no-op。
	// scope:replica — 只命中本副本的取消句柄（Cancel API 在执行副本信号未命中时发布）
	app.GoBackground("cancel-watcher", func(ctx context.Context) {
		ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
		d.sched.WatchCancelRequests(ctx, time.Second)
	})
	// bq_event 保留清扫（2026-10-03 会话平面审计）：append-only 表无保留策略即无限
	// 膨胀——SSE 回放/审计查询随表龄线性变慢。retention 负数=永保留（旧行为）。
	if d.cfg.Events.RetentionDays >= 0 {
		retention := d.cfg.Events.RetentionDays
		if retention == 0 {
			retention = 30
		}
		// scope:leader — 事件保留清扫是全库范围的
		app.GoBackground("event-prune", func(ctx context.Context) {
			ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
			loopTicker(ctx, 10*time.Minute, func(ctx context.Context) {
				if !cpGate.IsLeader(ctx) { // 全局作业：事件保留清扫是全库范围的
					return
				}
				cut := time.Now().Add(-time.Duration(retention) * 24 * time.Hour)
				if n, err := repo.PruneOldEvents(ctx, d.db, cut, 5000); err != nil {
					d.log.Warnf("事件保留清扫失败: %v", err)
				} else if n > 0 {
					d.log.Infof("事件保留清扫：回收 %d 条（窗口 %d 天）", n, retention)
				}
			})
		})
	}
	// 管理操作审计面（批次二百六十六）：SIEM 外发游标轮询 + 保留期清扫（缺省永保留
	// =不清扫）。外发失败游标不推进（at-least-once，下轮重发；SIEM 按 id 去重）。
	if d.audit != nil {
		if d.cfg.Audit.Forward.WebhookURL != "" || d.cfg.Audit.Forward.SyslogAddr != "" {
			poll := time.Duration(d.cfg.Audit.Forward.PollSeconds) * time.Second
			if poll <= 0 {
				poll = 10 * time.Second
			}
			// scope:leader — SIEM 外发游标是全局的
			app.GoBackground("audit-forward", func(ctx context.Context) {
				ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
				loopTicker(ctx, poll, func(ctx context.Context) {
					if !cpGate.IsLeader(ctx) { // 全局作业：SIEM 外发游标是全局的
						return
					}
					if _, err := d.audit.ForwardOnce(ctx); err != nil {
						d.log.Warnf("审计外发失败（游标不推进，下轮重试）: %v", err)
					}
				})
			})
		}
		if ret := d.audit.RetentionDays(); ret > 0 {
			// scope:leader — 审计保留期清扫是全库范围的
			app.GoBackground("audit-prune", func(ctx context.Context) {
				ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
				loopTicker(ctx, 6*time.Hour, func(ctx context.Context) {
					if !cpGate.IsLeader(ctx) { // 全局作业：审计保留期清扫是全库范围的
						return
					}
					d.audit.Prune(ctx, ret)
				})
			})
		}
	}
	// event-tail 跨副本补灌：尾随器骨架已下沉 goagent-kernel/eventbus.Tailer
	// （kernel#166，批次五百六十九收编）——初始化拍不读存量、读失败游标不动、
	// append-only 幂等推进、scope:replica 不套 leader 门等纪律全在上游契约。
	// 本仓只留存储适配（bq_event → eventbus.Event）与后台装配。
	if d.hub != nil {
		// scope:replica — 每副本的 SSE 补灌桥（Hub 是进程内内存结构）；套门会让非 leader 副本收不到他副本事件——制造空洞
		tailer := eventbus.NewTailer(eventTailStore{db: d.db}, d.hub)
		app.GoBackground("event-tail", func(ctx context.Context) {
			ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
			tailer.Run(ctx)
		})
	}
	// 实例心跳租约（批次一百三十三）：每 15s 一拍 upsert 本副本存活标记——RecoverInterrupted
	// 以此判定他副本存活（心跳新鲜名下 running 会话免检，租约过期快速回收）。启动即拍
	// 一拍（loopTicker 先等后拍）——重启副本尽快重建租约。读侧阈值与间隔的耦合关系见
	// scheduler.LeaseTTL 注释。
	// scope:replica — 本副本存活租约，每副本各打自己的
	app.GoBackground("instance-heartbeat", func(ctx context.Context) {
		ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
		instanceID := d.sched.Deps().InstanceID
		beat := func(ctx context.Context) {
			if err := repo.BeatInstance(ctx, d.db, instanceID, time.Now()); err != nil {
				d.log.Warnf("实例心跳打点失败 instance=%s: %v", instanceID, err)
			}
		}
		beat(ctx)
		loopTicker(ctx, 15*time.Second, beat)
	})
	// 启动孤儿对账（批次二百八十四）：一次性收割「本副本名下+running+最后事件早于进程
	// 启动」的孤儿会话——上一具进程尸体的在途轮不再等 recover_stall 事件静默（缺省 10m）
	// 才定性，发版重启后注入立即可续跑（sess-1010 排队死锁根治面）。失败只告警不阻断
	// 启动：常规恢复循环仍按既有路径兜底。
	// scope:replica — 只回收本副本名下 + running + 最后事件早于进程启动的孤儿
	app.GoBackground("boot-reconcile", func(ctx context.Context) {
		ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
		if err := d.sched.RecoverBootOrphans(ctx); err != nil {
			d.log.Warnf("启动孤儿对账失败（回落常规恢复循环）: %v", err)
		}
	})
	// 中断恢复（实弹缺口）：①approved 未核销的单据重入执行尾段；②running 搁浅（编排进程
	// 死于执行中，重启后无人认领）按心跳租约/事件静默超阈收敛 failed——deny by default，
	// 不自动重跑。条件迁移防多副本双跑；执行中被打断（token 已核销）的不自动重跑。
	// scope:replica — 认领走条件迁移（WaitingApproval→Running），多副本/重入安全
	app.GoBackground("approval-recovery", func(ctx context.Context) {
		ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
		loopTicker(ctx, 15*time.Second, func(ctx context.Context) {
			if err := d.sched.RecoverApproved(ctx); err != nil {
				d.log.Errorf("审批恢复扫描失败: %v", err)
			}
			if err := d.sched.RecoverInterrupted(ctx); err != nil {
				d.log.Errorf("中断会话恢复扫描失败: %v", err)
			}
		})
	})
	if d.cfg.IsFlywheel() {
		d.startKnowledgeFlywheel(app)
	}
	// 分层记忆蒸馏（批次八十）：与 K1 飞轮同事件源姊妹闭环——飞轮归档原文，这里
	// 蒸馏稳定事实。无周期兜底（v1）：蒸馏幂等靠签名去重，崩溃窗口漏一条不损正确性
	//（原文已在 knowledge/cases 可人工/重跑补蒸馏），加 sweep 需「已蒸馏」标记位，
	// 等真实丢帧案例再上。
	if d.memory != nil {
		d.startMemoryDistill(app)
	}
	// 会话标题自动生成（批次二百九十七）：succeeded 终稿 → 辅助 LLM 起 ≤20 字标题
	// （只覆盖创建时自动形态）；失败只记日志（增益面，绝不影响归档/通知主链路）。
	if d.titleSvc != nil {
		d.startSessionTitle(app)
	}
	// NATS 外发（可选）：bq_event 的实时镜像已由发布点同步落库，这里只订阅总线转发——
	// 事件 ID 即 bq_event 自增主键，外部订阅者的顺序与回放一致。
	if d.nc != nil {
		// scope:replica — 订阅本副本 bus 转发（外部订阅者按事件 ID 排序）
		app.GoBackground("nats-mirror", d.natsMirror)
	}
	// E2 指标采集：事件订阅驱动（会话终态/审批生命周期），引擎零侵入。
	// scope:replica — 事件订阅驱动，消费本副本 bus
	app.GoBackground("metrics-writer", d.metricsWriter)
}

// automationWatch 会话终态 → 自动化结果通知 + FR-11 对话式定时化建议。
func (d *bgDeps) automationWatch(ctx context.Context) {
	// 批733 豁免：后台=跨用户治理面（终态通知/定时化建议的受众是全库会话）——
	// 裸 ctx 落 default 桶会让 admin/团队会话行读不到（同 automation-sweep）。
	ctx = tenant.WithoutScope(ctx)
	consumeBus(ctx, d.bus, func(ctx context.Context, ev eventbus.Event) {
		if ev.Type != eventbus.EventSessionFinished {
			return
		}
		d.autoSvc.NotifySessionOutcome(ctx, ev.SessionID, ev.Payload)
		if ev.Payload["status"] != model.SessionSucceeded {
			return
		}
		var sess model.Session
		if err := d.db.WithContext(ctx).Where("session_id = ?", ev.SessionID).First(&sess).Error; err != nil {
			return
		}
		d.autoSvc.MaybeSuggestAutomation(ctx, &sess)
	})
}

// identityWatch 工具身份违规实时推送 + 周期兜底补推（无 identity_violation_notified
// 标记的违规事件，24h 窗口）。
// pushIdentityViolation 实时/补推两路共用：**送达才落标记**（批次五百三十二）。
//
// 此前实时路在异步推送后**立即**落标记——webhook 抖动时违规通知永久丢失，而 2min 的补推
// 扫帚恰好被自己废掉（事件已标「已通知」，不再进扫描集）。安全类通知宁重不丢：同步送达
// 判错，失败就留标记等下一轮。抽成自由函数是为了让单测能直接钉住这个决策点（main 包内）。
func pushIdentityViolation(ctx context.Context, db *gorm.DB, notify *service.Notifier,
	sessionID string, payload map[string]any, eventID uint64) error {
	if err := notify.IdentityViolationAlert(sessionID, payload); err != nil {
		return err
	}
	return repo.MarkEventNotified(ctx, db, eventID, time.Now())
}

// identityWatch 工具身份违规实时推送 + 周期兜底补推（无 identity_violation_notified
// 标记的违规事件，24h 窗口）。
func (d *bgDeps) identityWatch(ctx context.Context) {
	sweep := func() {
		evs, err := repo.ListUnnotifiedIdentityViolations(ctx, d.db, time.Now().Add(-24*time.Hour), 20)
		if err != nil {
			d.log.Errorf("身份违规通知扫描失败: %v", err)
			return
		}
		n := 0
		for _, ev := range evs {
			var payload map[string]any
			_ = json.Unmarshal(ev.Payload, &payload)
			if perr := pushIdentityViolation(ctx, d.db, d.notify, ev.SessionID, payload, ev.ID); perr != nil {
				// 失败即整轮止步（同审批补推）：连不上多半是 webhook 整体不可用，逐个硬等 8s
				// 超时只会把 2min 周期占满，下一轮重试反而更晚。
				d.log.Errorf("身份违规通知未送达（不落标记，下轮重试）: event=%d err=%v", ev.ID, perr)
				break
			}
			n++
		}
		if n > 0 {
			d.log.Warnf("身份违规通知兜底补推 %d 条（总线丢帧/崩溃窗口）", n)
		}
	}
	consumeBusWithTicker(ctx, d.bus, 2*time.Minute, true,
		func(ctx context.Context, ev eventbus.Event) {
			if ev.Type == eventbus.EventToolIdentityViolation {
				if err := pushIdentityViolation(ctx, d.db, d.notify, ev.SessionID, ev.Payload, ev.ID); err != nil {
					// 不落标记 ⇒ 2min 后由补推扫帚重试（这条通道就是为抖动窗口准备的）。
					d.log.Errorf("身份违规通知未送达（实时路，留待补推）: event=%d err=%v", ev.ID, err)
				}
			}
		},
		func(ctx context.Context) { sweep() })
}

// startKnowledgeFlywheel K1 知识飞轮：会话 succeeded 后归档进 knowledge/cases/
// （rag.Rescan 增量索引）；周期兜底补归档（写文件天然幂等）。
func (d *bgDeps) startKnowledgeFlywheel(app *bootstrap.App) {
	if err := os.MkdirAll(d.cfg.Knowledge.Dir+"/cases", 0o755); err != nil {
		d.log.Warnf("知识 cases 目录创建失败: %v", err)
	}
	cpGate := d.controlPlaneGate()
	archMasker := logredact.NewMasker()
	// 知识组饱和去重闸（批次二百二十七）：同用户输入反复诊断各归档一份，生产实测
	// 4441 份仅 259 组、>94% 索引行是重复副本挤占 topK（docs/RAG_ASSESSMENT_20261008.md）
	// ——同组归档超上限即跳过写盘（增量止血，存量压缩走 bq-kbclean --dedupe）。
	// 缺省激活属行为变更，启动 INFO 亮明（AGENTS 显性化纪律；flywheel_group_cap
	// 显式 0 关闭）。
	groupCap := 5
	if d.cfg.Knowledge.FlywheelGroupCap != nil {
		groupCap = *d.cfg.Knowledge.FlywheelGroupCap
	}
	gate := newKnowledgeGroupGate(d.cfg.Knowledge.Dir+"/cases", groupCap)
	if groupCap > 0 {
		d.log.Infof("知识飞轮组去重已启用: cap=%d（同输入归档超限跳过；flywheel_group_cap=0 可关）", groupCap)
	}
	// archive 只写盘返回是否新增；Rescan 由调用方批次收尾统一刷一次——全量重建索引
	// 很贵（整目录重分块/重建 TF-IDF），此前逐条归档逐条 Rescan，sweep 补档 50 条 =
	// 50 次全量重索引，启动兜底轮串行卡顿。
	// 团队落点（批次二百三十九）：挂团会话归档进 teams/<team>/cases/——与检索侧
	// teamScopeKB 的 global∪本队 两层分片闭环（团队诊断经验只回流本队）；未挂团
	// 维持全局 cases/。
	// 审核批准后的索引回调：与 handler.indexKnowledgeDoc 同义（增量优先，回落全量）。
	var indexOne func(string)
	switch {
	case d.kbIndexFiles != nil:
		indexOne = func(rel string) { d.kbIndexFiles([]string{rel}) }
	case d.kbRescan != nil:
		indexOne = func(string) { d.kbRescan() }
	}
	reviews := knowledge.NewReviewSvc(d.db, d.cfg.Knowledge.Dir, indexOne)
	archive := func(sess *model.Session) bool {
		relDir := "cases"
		if sess.TeamID != "" {
			relDir = "teams/" + sess.TeamID + "/cases"
		}
		// 饱和闸：组键取自 Title（写入侧标题=「# 案例 <id>：<Title>」，键语义单源
		// internal/kbgroup）。check 与 take 分离——写盘失败不计数；无组键（空标题）
		// 不设防。sweep 兜底轮会对饱和跳过的会话反复重试：闸内快速否决（缓存计数，
		// 毫秒级）无写放大，可容忍。
		key := kbgroup.KeyFromTitle(sess.Title)
		dir := d.cfg.Knowledge.Dir + "/" + relDir
		if key != "" && !gate.checkDir(dir, key) {
			d.log.Infof("知识飞轮组饱和跳过归档: case=%s cap=%d title=%q", sess.CaseID, groupCap, sess.Title)
			return false
		}
		// 归档副本重新掩码（实弹审计）：FinalReport 是掩码令牌 Restore 后的人读
		// 文本，原样落盘会被 rag 索引并经 search_knowledge 无掩码回灌后续会话——
		// 跨会话回灌面必须维持 A3 掩码边界。
		masked := archMasker.Mask(sess.FinalReport)
		doc := fmt.Sprintf("# 案例 %s：%s\n\n- 会话：%s（入口 %s，主机 %s）\n- 状态：%s\n\n## 处理报告\n\n%s\n",
			sess.CaseID, sess.Title, sess.SessionID, sess.Entry, sess.Host, sess.Status, masked)
		// M5-D 知识审核流：名单内专家/链的归档不直写，转候选队列（批准后才落盘+索引）。
		if d.cfg.KnowledgeReviewRequired(sess.PinnedExpert) {
			rel := relDir + "/" + sess.CaseID + ".md"
			if _, created, err := reviews.Submit(context.Background(), rel, sess.Title, doc, "flywheel"); err != nil {
				d.log.Warnf("知识审核流提交失败: case=%s err=%v", sess.CaseID, err)
				return false
			} else if created {
				d.log.Infof("知识飞轮归档转入审核队列: %s", rel)
			}
			return true
		}
		casePath := dir + "/" + sess.CaseID + ".md"
		if err := os.MkdirAll(dir, 0o755); err != nil {
			d.log.Warnf("知识飞轮归档目录创建失败: dir=%s err=%v", dir, err)
			return false
		}
		// 同目录 tmp+rename 原子写：写盘中断不留半截案例被 rag 索引。
		werr := os.WriteFile(casePath+".tmp", []byte(doc), 0o644)
		if werr == nil {
			werr = os.Rename(casePath+".tmp", casePath)
		}
		if werr != nil {
			d.log.Warnf("知识飞轮归档失败: case=%s err=%v", sess.CaseID, werr)
			return false
		}
		if key != "" {
			gate.takeDir(dir, key)
		}
		d.log.Infof("知识飞轮归档: %s/%s.md", relDir, sess.CaseID)
		return true
	}
	// 归档增量索引（2026-09-28 Milvus 解禁批）：新归档文件列表交给后端——
	// local 忽略列表走 Rescan（全量重建本就批量收尾）；milvus 对新文件逐个
	// Index（单文件幂等，秒级）——此前全目录重扫在 milvus 后端=每归档一条
	// 重索引 500 文件×Flush，数分钟级不可接受。
	rescan := func(n int, files []string) {
		if n <= 0 {
			return
		}
		if d.kbIndexFiles != nil && len(files) > 0 {
			d.kbIndexFiles(files)
			return
		}
		if d.kbRescan != nil {
			d.kbRescan()
		}
	}
	// 周期兜底（同通知兜底模式）：总线丢帧/崩溃窗口内的 succeeded 会话永久漏归档、
	// 无任何信号——扫 succeeded 且归档文件缺失的会话补归档（团队落点按会话 team 现算）。
	sweep := func(ctx context.Context) {
		// 兜底扫描是**全局**作业（扫全库 succeeded 会话补归档）→ 套 leader 门；
		// 事件半边（onEv）是每副本的（只收本副本 bus 的事件）→ 不套门。
		if !cpGate.IsLeader(ctx) {
			return
		}
		var sessions []model.Session
		if err := d.db.WithContext(ctx).
			Where("status = 'succeeded' AND case_id != '' AND final_report != '' AND updated_at >= ?",
				time.Now().Add(-24*time.Hour)).
			Order("updated_at ASC").Limit(50).Find(&sessions).Error; err != nil {
			return
		}
		n := 0
		var files []string
		for i := range sessions {
			relDir := "cases"
			if sessions[i].TeamID != "" {
				relDir = "teams/" + sessions[i].TeamID + "/cases"
			}
			path := d.cfg.Knowledge.Dir + "/" + relDir + "/" + sessions[i].CaseID + ".md"
			if _, err := os.Stat(path); err == nil {
				continue
			}
			if archive(&sessions[i]) {
				n++
				files = append(files, relDir+"/"+sessions[i].CaseID+".md")
			}
		}
		rescan(n, files)
	}
	// scope:mixed — 事件半边=消费本副本 bus（不套门）；兜底扫描半边=扫全库 succeeded 会话（套门）
	app.GoBackground("knowledge-flywheel", func(ctx context.Context) {
		ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
		consumeBusWithTicker(ctx, d.bus, 5*time.Minute, true,
			func(ctx context.Context, ev eventbus.Event) {
				if ev.Type != eventbus.EventSessionFinished {
					return
				}
				if ev.Payload["status"] != model.SessionSucceeded {
					return
				}
				var sess model.Session
				if err := d.db.WithContext(ctx).Where("session_id = ?", ev.SessionID).First(&sess).Error; err != nil ||
					sess.FinalReport == "" || sess.CaseID == "" {
					return
				}
				if archive(&sess) {
					relDir := "cases"
					if sess.TeamID != "" {
						relDir = "teams/" + sess.TeamID + "/cases"
					}
					rescan(1, []string{relDir + "/" + sess.CaseID + ".md"})
				}
			},
			sweep)
	})
}

// knowledgeGroupGate 知识组饱和闸（批次二百二十七）：cases/ 目录标题行组键计数。
// 批次二百三十九起按目录分桶计数（全局 cases/ 与 teams/<team>/cases/ 各自饱和，
// 团队经验池不挤占全局闸），进程内缓存惰性逐目录构建、随归档自增——手工删档只让
// 计数虚高（多拦不漏档），重启重建；飞轮单 goroutine 消费（总线+sweep 同协程），
// 锁仅防未来混用。
type knowledgeGroupGate struct {
	cap    int
	mu     sync.Mutex
	counts map[string]int  // key = dir + "\x00" + 组键
	loaded map[string]bool // 已惰性建数的目录
}

func newKnowledgeGroupGate(_ string, cap int) *knowledgeGroupGate {
	return &knowledgeGroupGate{cap: cap, counts: map[string]int{}, loaded: map[string]bool{}}
}

// checkDir 组是否未饱和（cap<=0 恒放行=去重关闭）。
func (g *knowledgeGroupGate) checkDir(dir, key string) bool {
	if g.cap <= 0 {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.loadDirLocked(dir)
	return g.counts[dir+"\x00"+key] < g.cap
}

// takeDir 归档成功后计数自增。
func (g *knowledgeGroupGate) takeDir(dir, key string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.loadDirLocked(dir)
	g.counts[dir+"\x00"+key]++
}

// loadDirLocked 扫目录标题行建组计数（每目录一次；读失败容忍——闸是增益防线不是
// 正确性依赖，建不起来=全放行，行为退回去重前）。
func (g *knowledgeGroupGate) loadDirLocked(dir string) {
	if g.loaded[dir] {
		return
	}
	g.loaded[dir] = true
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	k := dir + "\x00"
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		if key := kbgroup.KeyFromDoc(dir + "/" + e.Name()); key != "" {
			g.counts[k+key]++
		}
	}
}

// startMemoryDistill 分层记忆蒸馏（批次八十）：succeeded 终稿 → LLM 提取候选 →
// 纯规则晋升（service.Distill 单源；mock 模式内部自跳过）。失败只记日志——蒸馏
// 是增益面，绝不影响归档/通知主链路。
func (d *bgDeps) startMemoryDistill(app *bootstrap.App) {
	// scope:replica — 消费本副本 bus 的会话终态事件
	app.GoBackground("memory-distill", func(ctx context.Context) {
		ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
		consumeBus(ctx, d.bus, func(ctx context.Context, ev eventbus.Event) {
			if ev.Type != eventbus.EventSessionFinished {
				return
			}
			if ev.Payload["status"] != model.SessionSucceeded {
				return
			}
			var sess model.Session
			if err := d.db.WithContext(ctx).Where("session_id = ?", ev.SessionID).First(&sess).Error; err != nil {
				return
			}
			if err := d.memory.Distill(ctx, &sess); err != nil {
				d.log.Warnf("记忆蒸馏失败: session=%s err=%v", ev.SessionID, err)
			}
		})
	})
}

// natsMirror bq_event 实时镜像到 NATS（系统级事件走独立 subject 面——`bianque.session.`
// 尾点空 token 是畸形 subject，NATS 服务端会直接断连，实弹审计 Critical）。
func (d *bgDeps) natsMirror(ctx context.Context) {
	consumeBus(ctx, d.bus, func(ctx context.Context, ev eventbus.Event) {
		subject := fmt.Sprintf("bianque.session.%s", ev.SessionID)
		if ev.SessionID == "" {
			subject = fmt.Sprintf("bianque.system.%s", ev.Type)
		}
		if data, err := json.Marshal(map[string]any{
			"id": ev.ID, "type": ev.Type, "level": ev.Level,
			"case_id": ev.CaseID, "payload": ev.Payload, "occurred_at": ev.OccurredAt,
		}); err == nil {
			if perr := d.nc.Publish(subject, data); perr != nil {
				d.log.Warnf("NATS 事件外发失败: subject=%s err=%v", subject, perr)
			}
		}
	})
}

// metricsWriter 指标采集：意图路由（含决策质量面——LLM/词表分歧、词表仲裁、澄清衔接，
// trace[].target 让分歧统计成为数据驱动而不解析 label 文案）/会话终态/审批生命周期 +
// 慢订阅丢帧可观测。
func (d *bgDeps) metricsWriter(ctx context.Context) {
	consumeBusWithTicker(ctx, d.bus, 30*time.Second, false,
		func(ctx context.Context, ev eventbus.Event) { d.observeEvent(ctx, ev) },
		func(ctx context.Context) {
			metrics.SetBusDropped(d.bus.Dropped())
			if d.hub != nil {
				metrics.SetHubDropped(d.hub.Dropped())
			}
			metrics.SetEventsDropped(d.sched.EventsDropped())
			if d.accessLog != nil {
				metrics.SetAccessLogDropped(d.accessLog.Dropped(), d.accessLog.FlushFailed())
			}
		})
}

// intentTargetKind 把路由目标收敛到**有界**词表（批次五百八十三）。
//
// 为什么不在 label 里放 slug：专家目录是会随部署增长的资产，kernel
// metrics.ForbiddenLabels 明确把 agent_slug 列为禁区（取值数随目录增长、定不出
// 上界 ⇒ 指标时序数按目录规模膨胀且后端先爆）。逐专家明细在 `intent_routed`
// 事件面（控制台路由卡渲染决策树，可任意维度查），指标面只需要「直答 / 派专家」
// 这个粗分——**self 占比骤降**就是「路由面开始乱派专家」的信号。
//
// 三值封闭：self=直答（未派专家）、agent=派给某个专家、none=payload 缺 target
// （存量/异常事件；与 track 的「空值不计数」不同——这里计数能暴露上游漏字段）。
func intentTargetKind(target string) string {
	switch target {
	case "":
		return "none"
	case "self":
		return "self"
	default:
		return "agent"
	}
}

func (d *bgDeps) observeEvent(ctx context.Context, ev eventbus.Event) {
	switch ev.Type {
	case eventbus.EventIntentRouted:
		source, _ := ev.Payload["source"].(string)
		priority, _ := ev.Payload["priority"].(string)
		target, _ := ev.Payload["target"].(string)
		metrics.ObserveIntent(source, priority, intentTargetKind(target))
		// 轨道分布面（批次二百四十一）：track 缺失=批 196 部署前存量事件，不计数。
		track, _ := ev.Payload["track"].(string)
		metrics.ObserveIntentTrack(track)
		// 决策质量观测：LLM/词表分歧、词表仲裁、澄清衔接。
		if _, asked := ev.Payload["clarify"]; asked {
			metrics.ObserveIntentClarify("asked")
		}
		if source == "clarify" {
			metrics.ObserveIntentClarify("resolved")
		}
		// 语义面有两张脸：LLM 分类与决策模型（System One）快路径——**两者都参与
		// 同一套词表仲裁**，故分歧观测面必须同时认它们（只认 llm 会让决策面上
		// 的分歧静默不计数，指标看起来"没有分歧"，实则没看）。
		if source == "llm" || source == "decision" {
			if trace, ok := ev.Payload["trace"].([]scheduler.TraceNode); ok {
				for _, n := range trace {
					if n.Layer == "keyword" && n.Hit && !n.Winner && n.Target != "" && n.Target != target {
						metrics.ObserveIntentDisagreement(target, n.Target)
					}
				}
			}
		}
		if _, arb := ev.Payload["arbitrated"]; arb {
			// from = 被推翻的 LLM 分类落点（trace llm 节点携带），to = 仲裁落点（payload.target）。
			if trace, ok := ev.Payload["trace"].([]scheduler.TraceNode); ok {
				for _, n := range trace {
					if (n.Layer == "llm" || n.Layer == "decision") && n.Target != "" {
						metrics.ObserveIntentArbitration(n.Target, target)
						break
					}
				}
			}
		}
	case eventbus.EventSessionFinished:
		status, _ := ev.Payload["status"].(string)
		entry := "unknown"
		var sess model.Session
		if err := d.db.WithContext(ctx).Select("entry").Where("session_id = ?", ev.SessionID).First(&sess).Error; err == nil {
			entry = sess.Entry
		}
		metrics.ObserveSession(entry, status)
	case eventbus.EventApprovalRequested:
		metrics.ObserveApproval("requested", "")
	case eventbus.EventApprovalDecided:
		status, _ := ev.Payload["status"].(string)
		metrics.ObserveApproval("decided", status)
	case eventbus.EventApprovalExpired:
		metrics.ObserveApproval("expired", "expired")
	}
}

// loopTicker 周期任务循环（ctx 取消即退出；错误处理由调用方闭包自理）。
// 骨架单源 = oekit/concurrency/loop：panic 收编（GoSafeLabeled）与停机排水
// 由上游承担；FirstDelay=interval 保持「首个 interval 后首跑」的既有节奏。
func loopTicker(ctx context.Context, interval time.Duration, fn func(ctx context.Context)) {
	loop.Run(ctx, loop.Config{Interval: interval, FirstDelay: interval, Name: "bianque.ticker"}, fn).Wait()
}

// consumeBus 总线订阅消费循环。Bus 取消订阅从不 close channel，range ch 会拖满停机
// drain 超时（实弹审计；同 nats-mirror/knowledge-flywheel）——select ctx.Done 是唯一
// 正确退出式。
func consumeBus(ctx context.Context, bus *eventbus.Bus, fn func(ctx context.Context, ev eventbus.Event)) {
	ch, stop := bus.Subscribe(ctx)
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-ch:
			fn(ctx, ev)
		}
	}
}

// consumeBusWithTicker 消费循环 + 周期兜底扫（通知兜底/归档兜底/丢帧计数同构收口）。
// sweepFirst=true 时启动即先扫一轮，补住进程重启窗口（与存量语义一致）。
func consumeBusWithTicker(ctx context.Context, bus *eventbus.Bus, interval time.Duration, sweepFirst bool,
	onEv func(ctx context.Context, ev eventbus.Event), onTick func(ctx context.Context)) {
	if sweepFirst {
		onTick(ctx)
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	ch, stop := bus.Subscribe(ctx)
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			onTick(ctx)
		case ev := <-ch:
			onEv(ctx, ev)
		}
	}
}

// startSessionTitle 会话标题自动生成（批次二百九十七，dsh session-title provider 对标）：
// succeeded 终稿 → TitleSvc.Generate（异步 best-effort；mock/预算耗尽/用户改名自跳过）。
func (d *bgDeps) startSessionTitle(app *bootstrap.App) {
	// scope:replica — 消费本副本 bus 的会话终态事件
	app.GoBackground("session-title", func(ctx context.Context) {
		ctx = tenant.WithoutScope(ctx) // 批733豁免：后台=跨用户治理面（sweep/恢复/自动化的受众是全库行）
		consumeBus(ctx, d.bus, func(ctx context.Context, ev eventbus.Event) {
			if ev.Type != eventbus.EventSessionFinished {
				return
			}
			if ev.Payload["status"] != model.SessionSucceeded {
				return
			}
			var sess model.Session
			if err := d.db.WithContext(ctx).Where("session_id = ?", ev.SessionID).First(&sess).Error; err != nil {
				return
			}
			if err := d.titleSvc.Generate(ctx, &sess); err != nil {
				d.log.Warnf("会话标题生成失败: session=%s err=%v", ev.SessionID, err)
			}
		})
	})
}
