package common

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/egress"
	"git.enjoye.top/enjoydream/bianque/internal/logging"

	"github.com/oekit/concurrency/async"

	"git.enjoye.top/enjoydream/bianque/internal/effects"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/gopkg/bot"
)

// Notifier 审批事件 IM 推送（Phase③ WP-N1）：审批单创建/决策/超时向 webhook 发卡片。
// channel 决定封装格式——企微/钉钉/飞书群机器人 JSON 契约各不相同；octopus 模板网关走 raw 透传
// （模板渲染 Phase④ 接）。url 为空 = 不推送（Phase② 行为）。fire-and-forget：通知失败不阻塞审批主流程，
// 5s 超时（N-1 验收口径：L2+ 审批单 5s 内可见）。
type Notifier struct {
	url            string
	channel        string // wecom|dingtalk|feishu|raw
	baseURL        string // 控制台外网前缀（决策回链）；空则卡片不含链接
	sessionReports bool   // 手工会话终态报告卡（settings 页热更新；缺省随 conf）
	client         *http.Client
	// clientFixture 测试夹具专用客户端：放行回环（httptest 跑在 127.0.0.1，
	// 而拨号守卫按「回环=危险」判）。**守卫仍在**——只是放行面放宽。
	clientFixture *http.Client
	// effects 统一副作用队列（方案 §4.2；nil = 未装配 ⇒ 终态卡回落 fire-and-forget）。
	// 归属声明：**队列行本身就是送达标记**，不另设 delivered_at（两份标记迟早不一致）。
	effects *effects.Queue
	// SkipOutboundGuard 出站守卫旁路（仅单测：httptest 回环服务器是测试夹具而非
	// SSRF 面；生产路径恒过守卫）。
	SkipOutboundGuard bool
}

// NewNotifier 构造；channel 空 = wecom。
func NewNotifier(url, channel, baseURL string) *Notifier {
	if channel == "" {
		channel = "wecom"
	}
	base := func() *http.Client {
		return &http.Client{Timeout: 5 * time.Second, CheckRedirect: NoRedirect}
	}
	return &Notifier{url: url, channel: channel, baseURL: baseURL,
		client:        egress.Callback.MustClient(base()),
		clientFixture: egress.TestFixture().MustClient(base())}
}

// httpClient 取当前守卫口径下的客户端。
//
// SkipOutboundGuard 旁路的是**两层**（写面校验 + 拨号守卫）——拨号层的放行面
// 是烤进 Transport 的，只旁路写面的话拨号层照样把 httptest 的回环地址拒掉，
// 测试会以「推送没到」的形式假红（issue #6 坑 1）。
func (n *Notifier) httpClient() *http.Client {
	if n.SkipOutboundGuard {
		return n.clientFixture
	}
	return n.client
}

// UpdateEndpoint 运行时改推送端点（settings 页热更新；逐次发送读）。URL 变更前调用方
// 应先过 netguard.CheckURL（settings_svc 已校验）；发送侧同样复核（出站守卫双保险）。
func (n *Notifier) UpdateEndpoint(url, channel, baseURL string) {
	if channel == "" {
		// 防御（批次四百七十二）：写面已拒空串/非枚举值（显式空没有业务语义，
		// 「缺省 wecom」归一在 govBase），这里只拦非治理面直调。
		channel = "wecom"
	}
	n.url, n.channel, n.baseURL = url, channel, baseURL
}

// SetSessionReports 手工会话终态报告卡开关（settings 页热更新；发送时仍受 url 空短路）。
func (n *Notifier) SetSessionReports(v bool) { n.sessionReports = v }

// SessionReportsEnabled 当前终态报告卡开关值（watcher 回调逐次读）。
func (n *Notifier) SessionReportsEnabled() bool { return n.sessionReports }

// ApprovalRequested 审批单创建推送（N-1：含风险等级/回退方案/决策链接）。
// ask_user 提问卡分族（批次二百五十六，text_render 消费）：推问题+选项纯文本形态。
func (n *Notifier) ApprovalRequested(a *model.Approval) {
	if n == nil || a == nil {
		return
	}
	// 实时路径**刻意保持 fire-and-forget**：Submit 不该被一个 webhook 的 RTT 拖住。
	// 送达保证由 DeliverApprovalRequested + 补推 sweep 承担（批次五百三十一）。
	md, txt := n.approvalRequestCard(a)
	n.send(md, txt)
}

// DeliverApprovalRequested 同步推送审批创建卡并返回是否送达（方案 §4.2 判据）。
//
// 补推 sweep 据此决定「落已通知标记」还是「留到下轮重试」；副作用队列接入时同样走这条。
// 与 ApprovalRequested 共用 approvalRequestCard——**文案与发送骨架都只有一处**，
// 两条路径的差别只是「要不要等结果」。
func (n *Notifier) DeliverApprovalRequested(a *model.Approval) error {
	if n == nil || a == nil {
		return nil
	}
	md, txt := n.approvalRequestCard(a)
	return n.Deliver(md, txt)
}

// approvalRequestCard 审批创建卡文案（markdown + 纯文本）。
//
// ask_user 分族在此**裁决一次**：同步/异步两条路径各判一次族是漂移的经典形态
// （两处文案不一致 ⇒ 至少一处判不出来，见 AGENTS.md「文本往返传类型」）。
// ask_user 卡载荷单源=AskUserSubmit 钉死的 text_render（问题+编号选项纯文本），
// 深链落会话页（提问无独立决策页形态）；推送即告知、IM 回复不闭环——回答仍走控制台
// （决策权=会话属主或 admin 在服务端收口，IM 通道无身份映射面）。
func (n *Notifier) approvalRequestCard(a *model.Approval) (string, string) {
	if a.RequestType == model.RequestTypeAskUser {
		md := fmt.Sprintf("**扁鹊向你提问**\n>\n%s\n> 回答请在控制台会话内进行；超窗未答专家将按声明假设继续。\n%s",
			askUserTextOf(a), n.sessionLink(a.SessionID))
		return md, plain(md)
	}
	md := fmt.Sprintf("**扁鹊审批单待决策**\n> %s（案例 %s）\n> 类型：%s ｜ 风险：%s\n> 处方：%s\n> 回退：%s\n> 截止：%s\n%s",
		a.ApprovalID, a.CaseID, a.RequestType, riskText(a.RiskLevel), curatedOf(a), rollbackOf(a),
		a.ExpiresAt.Format("15:04:05"), n.decisionLink(a.ApprovalID))
	return md, plain(md)
}

// askUserDecided 提问结局推送（回答/跳过/超窗——专家继续工作的即时对账面）。
//
// 批次五百三十四：结果卡改走可靠面（dispatch）。它与「审批创建卡」的区别正在于此——
// 创建卡有 approval-notify-sweep 补推，**结果卡既无标记也无补推**，`send` 失败就是
// 永久静默：决策人/提问人永远不知道这张单已经收口。队列给的是「重试 + 转死信时
// effect_alert 可见」（批次五百三十），把「静默丢失」换成「有账可查」。
func (n *Notifier) askUserDecided(a *model.Approval, status, by string) error {
	res := map[string]string{
		model.ApprovalApproved:  "已回答",
		model.ApprovalRejected:  "已跳过（专家按假设继续）",
		model.ApprovalExpired:   "超窗未答（专家按假设继续）",
		model.ApprovalCancelled: "已取消",
	}[status]
	if res == "" {
		res = status
	}
	md := fmt.Sprintf("**扁鹊提问已收口**\n> 结果：%s（by %s）\n>\n%s\n%s",
		res, by, askUserTextOf(a), n.sessionLink(a.SessionID))
	return n.dispatch(effects.KindPush, ApprovalDecidedKey(a.ApprovalID), md)
}

// askUserTextOf 提问卡文本（text_render 单源优先，异常回落 question，再回落占位
// ——推送尽力而为不阻断主语义；换行保 markdown 引用块缩进）。
func askUserTextOf(a *model.Approval) string {
	var p struct {
		TextRender string `json:"text_render"`
		Question   string `json:"question"`
	}
	_ = json.Unmarshal(a.PlanReport, &p)
	if p.TextRender != "" {
		return "> " + strings.ReplaceAll(p.TextRender, "\n", "\n> ")
	}
	if p.Question != "" {
		return "> " + p.Question
	}
	return "> （提问内容读取失败，请到控制台查看）"
}

// ApprovalDecided 决策/超时推送（N-1：决策后卡片状态更新——以新消息在群内闭环）。
// 分族：ask_user 提问结局走 askUserDecided。
//
// 返回错误 = 未进入可靠面（批次五百三十四，口径同批次五百三十二的 SessionFinished）：
// 入队失败且回落直推也失败时为错，调用方据此留痕。此前这里是 `send` 一把梭——决策
// 已落库、事件已广播，唯独「卡片发不出去」这件事本身不留任何痕迹（日志除外），而
// 结果卡恰恰是决策人唯一的即时对账面。
func (n *Notifier) ApprovalDecided(a *model.Approval, status, by string) error {
	if n == nil || a == nil {
		return nil
	}
	if a.RequestType == model.RequestTypeAskUser {
		return n.askUserDecided(a, status, by)
	}
	md := fmt.Sprintf("**扁鹊审批单已决策**\n> %s（案例 %s）\n> 结果：%s（by %s）\n%s",
		a.ApprovalID, a.CaseID, status, by, n.decisionLink(a.ApprovalID))
	return n.dispatch(effects.KindPush, ApprovalDecidedKey(a.ApprovalID), md)
}

// AutomationOutcome 自动化会话终态推送（FR-12）：自动化触发的会话失败/超时/需人工复核时
// 通知（成功不打扰——巡检报告在控制台与知识库）。sessionLink 为控制台深链（baseURL 空=不带）。
//
// 返回错误 = **未送达**（批次五百三十二）：此前这里 send 一把梭（失败只日志），而调用方
// notifyOutcome 在 hook 返回后**无条件**落 outcome_notified_at ⇒ webhook 抖动窗口内这张卡被
// 标成「已通知」永不补推——与审批卡同一族病：标记必须落在送达之后。同步会占住调用方，
// 而调用方是终态 bus 消费者（每会话一次），代价远小于丢卡。
func (n *Notifier) AutomationOutcome(a *model.Automation, sessionID, status, reason string, needsReview bool, sessionLink string) error {
	if n == nil || a == nil {
		return nil
	}
	head := "自动化会话失败"
	switch {
	case needsReview:
		head = "自动化会话待人工复核"
	case status == model.SessionTimedOut:
		head = "自动化会话超时"
	}
	md := fmt.Sprintf("**扁鹊 %s**\n> %s（%s）\n> 会话：%s ｜ 终态：%s\n> 原因：%s\n%s",
		head, a.Title, a.ID, sessionID, status, reason, n.sessionLink(sessionID))
	return n.Deliver(md, plain(md))
}

// ChainNotify 链模板 notify 节点推送（spec 2026-09-18-chain-v2-workflow §6）：复用审批
// IM 通道；返回 false=**没送到**（未配置/文案空/发送失败），调用侧降级留痕不阻塞链。
//
// 批次五百三十三：此前这里走异步 send、只要「已配置」就返回 true，于是 chain_nodes 的
// 降级路径（notify_skipped 事件 + 节点 degraded）在真实发送失败时**永不触发**——节点报
// 成功而卡片根本没出去，是「把未送达算成成功」。改同步 Deliver 后 false 才真的等于
// 「这次没送到」；代价是故障时该节点最多等 8s，换来失败可见（它本就有 skipped/degraded
// 语义，不阻塞链的其余步骤）。
func (n *Notifier) ChainNotify(chainSlug, text string) bool {
	if n == nil || n.url == "" || strings.TrimSpace(text) == "" {
		return false
	}
	md := fmt.Sprintf("**扁鹊诊断链通知**\n> %s\n> %s", chainSlug, text)
	if err := n.Deliver(md, plain(md)); err != nil {
		logging.For("notifier").Warnf("链通知未送达: chain=%s err=%v", chainSlug, err)
		return false
	}
	return true
}

// SessionFinished 手工会话终态报告卡推送（闭环第一公里，2026-09-19）：告警/报障进来 →
// 诊断 → 结论回推 IM——此前终态只有自动化会话有人订阅，手工会话的结论只躺在控制台。
// succeeded 也推（与自动化「成功静默」有意不同）；cancelled 由调用侧静默。
//
// 返回错误 = 未进入可靠面（批次五百三十二）：入队失败且回落直推也失败时为错，调用方据此
// 决定是否落「已通知」标记——否则「标记先行」会把这张卡永久放弃。
func (n *Notifier) SessionFinished(sessionID, title, entry, status, reason string, needsReview bool) error {
	if n == nil {
		return nil
	}
	head := "会话诊断完成"
	switch {
	case needsReview:
		head = "会话待人工复核"
	case status == model.SessionFailed:
		head = "会话诊断失败"
	case status == model.SessionTimedOut:
		head = "会话诊断超时"
	}
	md := fmt.Sprintf("**扁鹊 %s**\n> %s\n> 入口：%s ｜ 终态：%s\n> 原因：%s\n%s",
		head, title, entry, status, reason, n.sessionLink(sessionID))
	// 走统一副作用队列：入队即落库，进程崩在 POST 之前也不会丢卡（方案 §4.2）。
	return n.dispatch(effects.KindPush, SessionFinishedKey(sessionID), md)
}

func (n *Notifier) sessionLink(sessionID string) string {
	if n.baseURL == "" {
		return ""
	}
	return fmt.Sprintf("[去处理](%s/console#session=%s)", n.baseURL, sessionID)
}

// AutomationFailed 自动化触发推送（spec 2026-09-11-automation FR-8）：timertask 重试耗尽
// （建会话持续失败）经 OnFailure 回调进入。
//
// 批次五百三十四曾判定它「不能进队列」：队列幂等键 (kind,key) 重入**不清零 attempts**，
// 而同一自动化「先失败、修好、再失败」是两条不同事实——稳定键会把已死信的行重新激活并
// 立刻再次死信。批次五百三十六把这个前提补上了：key 带**发生序号**（timertask 的 Task.ID，
// 同一拍字节级一致、不同拍不同），于是同一拍重入=幂等一张卡、不同拍=各自独立一条事实。
// 返回错误 = 未进入可靠面（入队失败且回落直推也失败），调用方留痕。
func (n *Notifier) AutomationFailed(a *model.Automation, occurrence, reason string) error {
	if n == nil || a == nil {
		return nil
	}
	if occurrence == "" {
		// timertask 构造期已拒空任务 ID（ErrEmptyTaskID）；这条只防御直调方，且**不能**
		// 退化成「所有失败共用一个键」——那样又回到「再次失败即再次死信」的老问题。
		occurrence = a.ID + ":unknown"
	}
	md := fmt.Sprintf("**扁鹊自动化触发失败**\n> %s（%s）\n> 原因：%s\n> 已进入死信，请检查服务状态后在控制台重试", a.Title, a.ID, reason)
	return n.dispatch(effects.KindPush, AutomationFailedKey(occurrence), md)
}

// AutomationHealth 定时任务连续失败健康告警（批681，spec 2026-11-25-automation-health-ux-design §4）：
// 缺省只告警；autoPaused=true 时文案追加「已自动暂停」。走 effects 可靠队列（同键幂等）。
// 返回错误 = 未进入可靠面，调用方留痕并留待下轮按同档重推。
func (n *Notifier) AutomationHealth(a *model.Automation, streak, threshold int, autoPaused bool, lastReason, consoleBase string) error {
	if n == nil || a == nil {
		return nil
	}
	link := ""
	if consoleBase != "" {
		link = fmt.Sprintf("\n> [查看运行历史](%s/console#/workflows?tab=schedules&edit=%s)", consoleBase, a.ID)
	}
	pausedLine := ""
	if autoPaused {
		pausedLine = "\n> **已自动暂停**：修复后到控制台「重启」（清失败留痕）"
	}
	md := fmt.Sprintf("**扁鹊定时任务连续失败**\n> %s（%s）\n> 连续 %d 次失败（阈值 %d）：%s%s%s",
		a.Title, a.ID, streak, threshold, lastReason, pausedLine, link)
	return n.dispatch(effects.KindPush, AutomationHealthKey(fmt.Sprintf("%s:%d", a.ID, streak)), md)
}

// IdentityViolationAlert 工具身份守卫违规推送（spec 2026-09-15-tool-identity-otel-guard-design P4）：
// 「声明 A 实得 B」即推群（payload 键与 tool_identity_violation 事件同源）。
//
// 返回错误 = 未送达（批次五百三十二）：实时路此前在异步推送后**立即**落标记，webhook 抖动时
// 违规通知永久丢失，且把 2min 的补推扫帚自己废掉了（事件已标「已通知」）。安全类通知宁重不丢，
// 故改为同步送达 + 送达才标记。
func (n *Notifier) IdentityViolationAlert(sessionID string, payload map[string]any) error {
	if n == nil {
		return nil
	}
	str := func(k string) string { v, _ := payload[k].(string); return v }
	md := fmt.Sprintf("**扁鹊工具身份违规**\n> violation：%s ｜ agent：%s\n> 声明加载：%s → 实际返回：%s（checksum %s）\n> 会话：%s\n%s",
		str("violation"), str("agent"), str("requested"), str("resolved"), str("checksum"), sessionID, n.sessionLink(sessionID))
	return n.Deliver(md, plain(md))
}

func (n *Notifier) decisionLink(approvalID string) string {
	if n.baseURL == "" {
		return ""
	}
	return fmt.Sprintf("[去决策](%s/console#approval=%s)", n.baseURL, approvalID)
}

// NotifyPayloadBuilders channel→payload 组装策略表：机器人 JSON 契约各异，
// 新渠道/模板网关只应加一行（发送骨架：出站守卫/超时/排空保持单点）。
//
// 三个平台渠道的线格式单源 = gopkg/bot（gopkg#1 下沉自本文件，批次五百七十二收编；
// 上游按「企微 markdown / 钉钉 markdown（最小形态，不含 at）/ 飞书 text」钉住字节，
// 且空内容构造期拒绝）。**raw 是本地扩展**（octopus 网关透传，上游无对应渠道）。
var NotifyPayloadBuilders = map[string]func(md, text string) ([]byte, error){
	"wecom": func(md, _ string) ([]byte, error) { // 企业微信群机器人
		return bot.WecomMarkdownPayload(md)
	},
	"dingtalk": func(md, _ string) ([]byte, error) { // 钉钉群机器人
		return bot.DingtalkMarkdownPayload("扁鹊审批", md)
	},
	"feishu": func(_, text string) ([]byte, error) { // 飞书自定义机器人（text 简版）
		return bot.FeishuTextPayload(text)
	},
	"raw": func(md, text string) ([]byte, error) { // octopus 网关透传（Phase④ 模板渲染）
		return json.Marshal(map[string]any{"title": "扁鹊审批", "markdown": md, "text": text})
	},
}

// Deliver 同步发送（队列执行器入口，方案 §4.2）：返回错误供重试判定。
//
// 与 send 的分工：send = fire-and-forget（存量调用点沿用，失败只留日志）；
// Deliver = 同步且错误可判（队列据此决定「退避重来」还是「转死信」）。两者共用
// 同一份载荷组装与出站守卫——**发送骨架仍然只有一处**。
func (n *Notifier) Deliver(md, text string) error {
	if n == nil || n.url == "" {
		return nil
	}
	build := NotifyPayloadBuilders[n.channel]
	if build == nil {
		build = NotifyPayloadBuilders["raw"]
	}
	data, err := build(md, text)
	if err != nil {
		return ekiterrors.Wrap(err, "载荷组装失败")
	}
	// 出站守卫（SSRF）：settings 写面已校验，发送侧复核（热更新与落库之间可能有竞态窗口）。
	if !n.SkipOutboundGuard {
		if err := egress.Callback.Check(n.url); err != nil {
			return ekiterrors.Wrap(err, "被出站守卫拒绝")
		}
	}
	resp, err := n.httpClient().Post(n.url, "application/json", bytes.NewReader(data))
	if err != nil {
		return ekiterrors.Wrap(err, "POST 失败")
	}
	_, _ = io.Copy(io.Discard, resp.Body) // 排空 body：底层连接才能复用
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ekiterrors.Newf("非 2xx: status=%d", resp.StatusCode)
	}
	return nil
}

// send 组装 channel 对应的机器人 JSON 并异步 POST（未知渠道回落 raw 透传）。
// 失败只留日志、不重试——需要「重试直到送达」的场景走 Deliver + 副作用队列。
func (n *Notifier) send(md, text string) {
	if n == nil || n.url == "" {
		return
	}
	async.GoSafe(func() {
		// fire-and-forget：推送 panic 不允许炸掉审批主流程（GoSafe 收编+全局 panic
		// 钩子留痕，批三百四十三；此前裸 recover 静默吞掉，panic 无从留痕）。
		if err := n.Deliver(md, text); err != nil {
			// 失败留痕（实弹审计）：审批人等一张永远不会到的卡而平台零痕迹是最坏的
			// 静默形态。
			logging.For("notifier").Warnf("IM 推送失败: err=%v", err)
		}
	})
}

func riskText(level int) string {
	if level >= 4 {
		return fmt.Sprintf("L%d 高危", level)
	}
	if level >= 3 {
		return fmt.Sprintf("L%d 中危", level)
	}
	return fmt.Sprintf("L%d 低危", level)
}

// curatedOf 从方案快照提取处方出处（批次九十五二阶段：编目变更块 slug vs 未编目
// 自由处方——审批人一眼分辨命令本体来自受审编目还是模型自由生成）。
func curatedOf(a *model.Approval) string {
	var plan struct {
		Recommendation *struct {
			ChangeRef string `json:"change_ref"`
		} `json:"recommendation"`
	}
	if err := json.Unmarshal(a.PlanReport, &plan); err != nil || plan.Recommendation == nil {
		return "未编目（自由处方）"
	}
	if plan.Recommendation.ChangeRef == "" {
		return "未编目（自由处方）"
	}
	return "编目 " + plan.Recommendation.ChangeRef
}

// rollbackOf 从方案快照提取回退方案（N-1 卡片要求）。
func rollbackOf(a *model.Approval) string {
	var plan struct {
		Rollback      string   `json:"rollback"`
		RollbackSteps []string `json:"rollback_steps"`
	}
	if err := json.Unmarshal(a.PlanReport, &plan); err != nil {
		return "见方案详情"
	}
	if plan.Rollback != "" {
		return plan.Rollback
	}
	if len(plan.RollbackSteps) > 0 {
		return strings.Join(plan.RollbackSteps, "；")
	}
	return "见方案详情"
}

// plain markdown → 纯文本（飞书 text / raw text 用）：剥标记符号、压空行。
func plain(md string) string {
	var b strings.Builder
	var prev rune
	for _, c := range md {
		switch c {
		case '*', '>', '#', '`':
			continue
		case '\n':
			if prev == '\n' {
				continue
			}
		}
		b.WriteRune(c)
		prev = c
	}
	return b.String()
}
