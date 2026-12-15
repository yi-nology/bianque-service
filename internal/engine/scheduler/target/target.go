// 目标确认层（意图驱动创建）：人工创建的会话不再强制手选诊断目标（本机 / 远程 Linux
// 主机 / K8s 集群或 Pod）——创建时未显式给目标（Session.TargetPending）且首轮文本也
// 无目标信号时，调度器在路由后、派发前主动反问；回答经 pending_clarify 的 @target:
// 前缀状态机确定性衔接（复用 term 反问的挂起/衔接机制，normalize.go）。
// 优先级契约：显式创建参数 > 文本目标信号（本机词面 / IP / 集群凭证名）> 主动反问 >
// 换话题逃逸（回落创建缺省本机，不与用户拉扯）。
// 业务类型（报障/巡检/问答）不在本层——那由意图路由（classifyFor）从文本决定，
// 创建 entry 从来只是元数据（healthcheck 除外）。
package target

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	clarifykit "github.com/oagentkit/agent/clarify"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// 目标消解子结构（god object 分解 · 第 3 簇：target 14 方法）。
//
// 为什么能整簇搬：本簇 14 个方法对簇外只索取 **2 个**能力（d() 装配 + logf() 留痕），
// 其余 12 条边全是簇内自调用（applyTargetEndpoint / askTargetHost / targetK8sFlow …）——
// 编译器实测得出的簇外依赖全集，非设计臆测。与前两簇的差别：flow 是 42 方法 65 簇内边，
// 本簇小而闭合，故用**内嵌接口**（而非显式 c 字段）——方法体逐字不动即可整体迁出，
// 迁移面与读者认知成本都最低。
//
// 纪律：子结构**不持 *Scheduler**，只持下面的窄接口；接口方法均为包内小写，实现方
// 只能是本包的 Scheduler，外部无法伪造。依赖方向单向（targetResolver → targetCore）。
type Core interface {
	contract.Base
}

// targetResolver 目标消解面（词面信号 → 槽位补齐 → clarify 反问 → 端点写回）。
type TargetResolver struct{ Core }

func New(c Core) *TargetResolver { return &TargetResolver{Core: c} }

// k8sDefaultTargetExpert 集群目标缺省专家（与 session_svc.k8sDefaultExpert 同指；scheduler
// 侧不能上溯 service，此处保留字面量并以路由表注册校验兜底——slug 不存在/被停用即不粘）。
const k8sDefaultTargetExpert = "specialists/k8s-health"

// targetLocalCues 本机词面：命中即按「目标=本机」直接消解，不反问。
var targetLocalCues = []string{"本机", "localhost", "127.0.0.1", "当前机器", "这台机器", "这台主机", "本服务器", "本地机器"}

// targetK8sCues K8s 词面：命中说明诉求落在集群面（pod/命名空间/部署语境）。
var targetK8sCues = []string{"k8s", "kubernetes", "集群", "pod", "命名空间", "namespace"}

// targetHostCues 远程主机词面：初问回答里点名「主机/SSH」等即推进到待主机名态。
var targetHostCues = []string{"远程主机", "linux主机", "linux 主机", "ssh", "主机", "服务器", "机器"}

// targetRemoteQualifiers 远程限定词：与主机词面**共现**时表达「某台非本机机器（未具名）」
// ——「生产服务器磁盘满了」「线上机器负载高」直进待主机名态，不再落本机/远程/集群三选项
// 笼统菜单。单独出现不构成信号（「服务器」可以是本机）。
var targetRemoteQualifiers = []string{"远程", "线上", "生产", "机房", "别的机器", "另一台"}

// targetIPRe 文本目标信号的 IP 抽取（四段十进制；hostRe 字符集天然合法）。
var targetIPRe = regexp.MustCompile(`(?:\d{1,3}\.){3}\d{1,3}`)

// targetHostTokenRe 文本主机名 token 候选：字母开头、字母数字连字符点、以数字结尾
// （运维最常见的机器命名 web-01/node2/app-3.prod）——k8s/s3 等字母数字混排技术词词尾
// 非数字或入 denylist，纯数字 IP 段无字母前缀，天然不误伤。
var targetHostTokenRe = regexp.MustCompile(`[A-Za-z][A-Za-z0-9-]*[0-9](?:\.[A-Za-z0-9-]+)*`)

// targetHostDenylist 词尾带数字的常见非主机名技术词（denylist 兜底启发式误伤）。
var targetHostDenylist = map[string]bool{
	"s3": true, "ec2": true, "e2e": true, "co2": true, "x86": true,
	"v1": true, "v2": true, "v3": true, "v4": true,
	"ipv4": true, "ipv6": true, "utf8": true, "utf-8": true, "gbk": true,
	"md5": true, "sha1": true, "sha256": true, "sha512": true, "base64": true,
	"h264": true, "h265": true, "mp3": true, "mp4": true, "html5": true, "css3": true,
	"http2": true, "http3": true, "oauth2": true, "web2": true, "tls1.2": true, "tls1.3": true,
}

// targetHostRe 回答即主机标识的白名单（与 session_svc.hostRe 同式——主机名/IP/SSH 别名
// 字符集；本文件不能上溯 service，同式保留并注明同源纪律）。
var targetHostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]{0,251}[A-Za-z0-9])?$`)

// hitTargetCue 词面命中（复用路由 KeywordHit 的否定/边界守门：「不要查本机」不误消解）。
func hitTargetCue(lower string, cues []string) bool {
	for _, c := range cues {
		if agents.KeywordHit(lower, c) {
			return true
		}
	}
	return false
}

// firstTargetIP 抽取文本中首个合法 IP 段（>223 首段等明显非法值不拦——hostRe 只管字符集，
// 与创建参数同口径；不可达由 ask-ops 探测/工具报错反馈）。
func firstTargetIP(lower string) string {
	return targetIPRe.FindString(lower)
}

// firstTargetHostToken 文本主机名抽取（web-01/node2 类，意图驱动创建的第二层目标信号，
// 兑现「描述里带上主机名可跳过提问」的承诺）。四重防误伤（实弹：A79 测试文本里的
// 「A79」曾被当主机名抢走目标，执行环节 SSH a79 不可达）：
//   - k8s 词面在场不启用（集群语境走集群面，避免「web-01 pod 重启」把节点误当 SSH 目标）；
//   - 带点 token 一律拒（域名/版本号 Kubernetes1.29、tls1.2 语义远多于 FQDN 主机名）；
//   - 形状规则：含连字符且数字结尾（web-01/app-3），或 ≥2 字母开头数字结尾（node2/db1）——
//     单字母+数字（a79/v2/x86）天然排除；
//   - denylist 挡词尾带数字的技术词（ipv4/utf8/sha256/oauth2 等）。
func firstTargetHostToken(raw string) string {
	if hitTargetCue(strings.ToLower(raw), targetK8sCues) {
		return ""
	}
	for _, tok := range targetHostTokenRe.FindAllString(raw, 8) {
		l := strings.ToLower(tok)
		if len(l) < 3 || targetHostDenylist[l] {
			continue
		}
		if strings.Contains(l, ".") {
			continue // 带点=域名/版本语义，主机名抽取不碰
		}
		if !targetHostShape(l) {
			continue
		}
		if targetHostRe.MatchString(tok) {
			return tok
		}
	}
	return ""
}

// targetHostShape 主机名形状启发：含连字符且数字结尾，或 ≥2 字母开头+数字结尾。
func targetHostShape(l string) bool {
	if strings.Contains(l, "-") && l[len(l)-1] >= '0' && l[len(l)-1] <= '9' {
		return true
	}
	i := 0
	for i < len(l) && l[i] >= 'a' && l[i] <= 'z' {
		i++
	}
	return i >= 2 && i < len(l) && digitsOnly(l[i:])
}

// digitsOnly 尾段是否非空纯数字。
func digitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// clusterCred 集群候选（批次三百三十）：凭证名 + 标签摘要提示。name 参与消解语义
// （词面匹配/序号回指），hint 纯展示（反问卡选项的次级文案），二者严格分离。
type clusterCred struct {
	name string
	hint string
}

// clusterHint 凭证 labels JSON（["研发","192.0.2.107","main_v4"]）→ 展示摘要
// （「研发 · 192.0.2.107 · main_v4」）：空/非法 JSON/空数组一律返回空串（选项无
// 次级文案，与旧形态一致）；40 rune 截断防长标签撑爆选项行与 pending_options 列。
func clusterHint(labelsJSON string) string {
	s := strings.TrimSpace(labelsJSON)
	if s == "" {
		return ""
	}
	var labels []string
	if err := json.Unmarshal([]byte(s), &labels); err != nil {
		return ""
	}
	parts := make([]string, 0, len(labels))
	for _, l := range labels {
		if l = strings.TrimSpace(l); l != "" {
			parts = append(parts, l)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	hint := strings.Join(parts, " · ")
	if r := []rune(hint); len(r) > 40 {
		hint = string(r[:39]) + "…"
	}
	return hint
}

// matchTargetCluster 回答点名集群凭证名（启用中的 kubeconfig 实例名做候选词面；
// hint 不参与匹配——展示面不引入消解歧义）。
func matchTargetCluster(lower string, creds []clusterCred) string {
	for _, c := range creds {
		if c.name != "" && agents.KeywordHit(lower, strings.ToLower(c.name)) {
			return c.name
		}
	}
	return ""
}

// targetCreds 启用的 kubeconfig 凭证候选（名称+标签摘要）。查询失败按空处理——反问
// 退化为 本机/主机两选项，不阻断路由。
func (s *TargetResolver) targetCreds(ctx context.Context, db *gorm.DB) []clusterCred {
	rows, err := repo.ListEnabledKubeconfigCreds(ctx, db)
	if err != nil {
		s.Logf("目标确认：集群候选查询失败: %v", err)
		return nil
	}
	creds := make([]clusterCred, 0, len(rows))
	for _, r := range rows {
		creds = append(creds, clusterCred{name: r.Name, hint: clusterHint(r.Labels)})
	}
	return creds
}

// recentHosts 历史会话去重主机（待主机名反问的快捷候选，免手打）。
func (s *TargetResolver) recentHosts(ctx context.Context, db *gorm.DB) []string {
	hosts, err := repo.ListRecentSessionHosts(ctx, db, 5)
	if err != nil {
		s.Logf("目标确认：历史主机查询失败: %v", err)
		return nil
	}
	return hosts
}

// targetAskOptions 初问选项：本机 / 远程主机 / 集群凭证（≤3 个逐一列出可直接点选，
// 多了收拢为一项进入待选集群态；零凭证不给集群项——反问只会在本机/主机间循环）。
func targetAskOptions(creds []clusterCred) []contract.ClarifyOption {
	opts := []contract.ClarifyOption{
		{Label: "本机（bianque 服务所在主机）"},
		{Label: "远程 Linux 主机（SSH）"},
	}
	switch {
	case len(creds) == 0:
	case len(creds) <= 3:
		for _, c := range creds {
			opts = append(opts, contract.ClarifyOption{Label: "K8s 集群「" + c.name + "」", Hint: c.hint})
		}
	default:
		opts = append(opts, contract.ClarifyOption{Label: "K8s 集群 / Pod（选择集群）"})
	}
	return opts
}

// maybeTargetClarify 目标确认反问（意图驱动创建的门面）：会话目标待确认且本轮分类需要
// 真实目标（故障链/巡检/专家直派，排除自答/检索/健康检查）时，先按文本目标信号直接
// 消解（本机词面 > IP > 唯一集群 + K8s 词面 > 点名凭证），无信号才改写为 clarify 反问。
// 返回 true=已改写为反问（maybeTermClarify 同轮让位——一次只问一件事，目标是更基础的
// 分诊维度）。位置契约：与 maybeTermClarify 同位、updatePinned 之前（反问轮不动锚点）。
func (s *TargetResolver) MaybeTargetClarify(ctx context.Context, db *gorm.DB, dec *contract.Decision, sess *model.Session, input, lower string) bool {
	if dec == nil || dec.Action != "" || !sess.TargetPending {
		return false
	}
	switch dec.Target {
	case contract.TargetSelf, contract.TargetWebSearch, contract.TargetHealthcheck, "":
		return false // 概念类/检索/确定性管道不需要诊断目标
	}
	// 免目标确认豁免（批次二百二十五/二百三十三）：CI/外部系统域/网关取数型专家（agent.yaml
	// target_scope: none）的工作对象是凭证实例/API 面，主机/集群锚点对其无意义——目标反问闸
	// （本机/远程主机/K8s 三选一）对其是错域打断（生产实弹 sess-1008-kedd4cnp：钉
	// om-gitlab-ci-analyst 被反问拦下；注入恢复又落入 fault 链错域全套+真审批单）。
	// 二百三十三把豁免面从「会话钉专家」扩到「本轮路由选中的注册专家」：钉位在 updatePinned
	// 之后才写（本闸的位置契约先于它），首轮未钉会话里 LLM 直选的 none-scope 专家不扩即照样
	// 被拦——生产实弹 sess-1008-4wpn2j9u：路由选中 imports/argus-review-analyst 被问「本机/
	// 远程主机/K8s」，三个选项对它全是无效答案，会话 6 秒以「结论=问句」的 succeeded 空转收场。
	// 豁免=清待确认位（host/cluster 保持创建空值）+免反问直派（钉场景覆写为钉的专家，路由场景
	// dec.Target 即落点不改写）；repairCue 改派 heal-plan 的交接不覆写（修复诉求本就出域，目标
	// 闸对 heal-plan 的既有行为维持）。链目标不在 Reg（Chains 另表）天然不进豁免。webhook 机器
	// 身份会话不进本闸（创建面豁免），此判定只影响人工入口。
	pinExempt := s.pinnedNoneScope(sess)
	if (pinExempt || s.NoneScopeTarget(dec.Target)) && dec.Target != "workflow/heal-plan" {
		if err := repo.UpdateSessionEndpoint(ctx, db, sess.SessionID, sess.Host, sess.Cluster, false); err != nil {
			s.Logf("session=%s 目标豁免写回失败: %v", sess.SessionID, err)
		}
		sess.TargetPending = false
		if pin := strings.TrimSpace(sess.PinnedExpert); pinExempt && pin != "" && dec.Target != pin {
			dec.Target = pin
			dec.Source = "pin"
			dec.Reason = "钉专家 " + pin + " 免目标确认直派（target_scope=none）"
		}
		detail := "路由选中专家声明无需主机/集群目标（target_scope=none），免反问直派"
		if pinExempt {
			detail = "钉专家声明无需主机/集群目标（target_scope=none），免反问直派"
		}
		dec.Trace = append(dec.Trace, contract.TraceNode{Layer: "dispatch", Label: "目标确认豁免", Hit: true, Winner: true,
			Detail: detail})
		return false
	}
	if hitTargetCue(lower, targetLocalCues) {
		s.ApplyTargetEndpoint(ctx, db, sess, dec, "localhost", "", "文本命中本机词面，目标=本机")
		return false
	}
	if ip := firstTargetIP(lower); ip != "" {
		s.ApplyTargetEndpoint(ctx, db, sess, dec, ip, "", "文本含 IP "+ip+"，目标=该主机")
		return false
	}
	if h := firstTargetHostToken(lower); h != "" {
		s.ApplyTargetEndpoint(ctx, db, sess, dec, h, "", "文本含主机名 "+h+"，目标=该主机")
		return false
	}
	creds := s.targetCreds(ctx, db)
	if name := matchTargetCluster(lower, creds); name != "" {
		s.ApplyTargetEndpoint(ctx, db, sess, dec, "", name, "文本点名集群凭证「"+name+"」")
		return false
	}
	orig := dec.Target
	wp := "0"
	if dec.WantPlan {
		wp = "1"
	}
	// 远程限定 + 主机词面共现（确定性）：语义明确指向某台未具名的非本机机器——直进
	// 待主机名态，跳过三选项菜单（「生产服务器磁盘满了」问「本机还是远程」是废话）。
	if hitTargetCue(lower, targetHostCues) && hitTargetCue(lower, targetRemoteQualifiers) {
		s.rewriteTargetClarify(dec, s.askTargetHost(ctx, db, orig, wp))
		metrics.ObserveIntentClarify("target_asked")
		return true
	}
	// 意图补全（SlotProbe）：走到这里说明词面/槽位全灭、即将落笼统反问——硬规则/词表
	// 层胜出的路径 LLM 语义面没跑、target_kind 槽缺席（「帮我执行修复，生产机器磁盘
	// 满了」先命中执行硬规则）。反问轮本就是廉价终态轮，补一次槽位探测换问对问题。
	if dec.Slots[contract.SlotTarget].Value == "" && s.Deps().Intent != nil {
		if probe, ok := s.Deps().Intent.SlotProbe(ctx, input); ok {
			for _, name := range []string{contract.SlotTarget, contract.SlotPlan, contract.SlotStandard} {
				if st, has := probe[name]; has {
					if _, exists := dec.Slots[name]; !exists {
						dec.Slots = contract.WithSlot(dec.Slots, name, st)
					}
				}
			}
		}
	}
	// LLM target_kind 槽（与选路同调用顺带提取，或上方探针补齐）：词面抓不住的表述
	//（「生产环境那台机器」）兜底。host=跳过三选项菜单直进待主机名态；local=消解本机。
	// 词面信号已在上方优先消费，槽位只补语义。
	if dec.Slots[contract.SlotTarget].Value == "local" {
		s.ApplyTargetEndpoint(ctx, db, sess, dec, "localhost", "", "LLM 目标槽 local，目标=本机")
		return false
	}
	if dec.Slots[contract.SlotTarget].Value == "host" {
		s.rewriteTargetClarify(dec, s.askTargetHost(ctx, db, orig, wp))
		metrics.ObserveIntentClarify("target_asked")
		return true
	}
	// 集群面推进：K8s 词面（确定性）或 target_kind=k8s 槽（语义）任一在场即走共用
	// flow——唯一凭证直绑 / 多凭证待选 / 零凭证带指引反问。
	if hitTargetCue(lower, targetK8sCues) || dec.Slots[contract.SlotTarget].Value == "k8s" {
		step := s.TargetK8sFlow(ctx, db, dec, sess, creds, orig, wp)
		if step.Resolved {
			return false // 唯一凭证直绑已带 dec 完成（含 k8s-health 补粘/路由覆盖）
		}
		s.rewriteTargetClarify(dec, step)
		metrics.ObserveIntentClarify("target_asked")
		return true
	}
	dec.Action = "clarify"
	dec.Question = "这次要诊断的目标是什么？（本机 / 远程主机 / K8s 集群或 Pod）"
	dec.Clarify = contract.EncodePending(contract.PendingState{Kind: contract.PendingTarget, Stage: "ask", Orig: orig, Plan: wp})
	dec.Options = targetAskOptions(creds)
	dec.Target = contract.TargetSelf
	dec.Priority = "P5"
	dec.Reason = "目标待确认：文本无目标信号，主动反问（原路由 " + orig + "）"
	metrics.ObserveIntentClarify("target_asked")
	return true
}

// rewriteTargetClarify 把 dec 原地改写为目标反问决策（ask/host/cluster 推进态通用形态）。
func (s *TargetResolver) rewriteTargetClarify(dec *contract.Decision, step TargetStep) {
	dec.Action = "clarify"
	dec.Question = step.Question
	dec.Clarify = step.Pending
	dec.Options = step.Options
	dec.Target = contract.TargetSelf
	dec.Priority = "P5"
	dec.Reason = step.Note
}

// targetK8sFlow K8s 语境的集群面推进（maybeTargetClarify 槽位支路与 ask 态消解共用）：
// 唯一启用凭证直绑（无歧义，问了反而多余）；多凭证进待选集群态；零凭证带指引反问
// （此前 ask 态答「集群」在零凭证下会静默逃逸回本机——用户诉求被吞，实弹审查发现）。
func (s *TargetResolver) TargetK8sFlow(ctx context.Context, db *gorm.DB, dec *contract.Decision, sess *model.Session,
	creds []clusterCred, orig, wp string) TargetStep {
	switch {
	case len(creds) == 1:
		s.ApplyTargetEndpoint(ctx, db, sess, dec, "", creds[0].name, "K8s 语境 + 唯一启用集群「"+creds[0].name+"」")
		return TargetStep{Resolved: true, Note: creds[0].name}
	case len(creds) > 1:
		return askTargetCluster(creds, orig, wp)
	default:
		return TargetStep{Ask: true, Pending: contract.EncodePending(contract.PendingState{Kind: contract.PendingTarget, Stage: "ask", Orig: orig, Plan: wp}),
			Question: "K8s 诊断需要先在「配置」页添加 kubeconfig 凭证；或回复 1（本机）/ 2（远程主机）继续",
			Options:  targetAskOptions(creds), Note: "K8s 语境但零集群凭证，带指引反问"}
	}
}

// pinnedNoneScope 钉专家是否声明免目标（agent.yaml target_scope: none，批次二百二十五）。
// 判定与豁免分离：反问闸内豁免会覆写决策（直派钉的专家），迁移守卫只读判定。
// Reg 为空（降级装配/单测）= false 维持现行为。
func (s *TargetResolver) pinnedNoneScope(sess *model.Session) bool {
	pin := strings.TrimSpace(sess.PinnedExpert)
	if pin == "" || s.Deps().Reg == nil {
		return false
	}
	def, ok := s.Deps().Reg.Get(pin)
	return ok && def.TargetScope == agents.TargetScopeNone
}

// noneScopeTarget 本轮路由目标是否声明免目标（target_scope: none，批次二百三十三）：与
// pinnedNoneScope 同判定不同来源——钉位要等 updatePinned（本闸之后）才写，首轮 LLM 直选的
// none-scope 专家只能按 dec.Target 现场查注册表。链目标不在 Reg（Chains 另表）天然 false；
// Reg 为空（降级装配/单测）= false 维持现行为（照旧反问）。
func (s *TargetResolver) NoneScopeTarget(target string) bool {
	if target == "" || s.Deps().Reg == nil {
		return false
	}
	def, ok := s.Deps().Reg.Get(target)
	return ok && def.TargetScope == agents.TargetScopeNone
}

// targetEscapeMistarget 目标反问逃逸轮落点是否错域（批次二百三十七）：被打断的 none-scope
// 诉求（原路由 ps.Orig 声明 target_scope=none）在逃逸轮重分类后，落点若是仍需要主机/集群
// 目标的专家（target_scope 非 none——故障链/巡检类工作对象本就是主机，none-scope 诉求天然
// 够不着）或无工具组装面（report-assistant 类 tooling 组装者，LLM 把「给我个汇报」字面泛化
// 劫走、实际无取数能力），判错域=应恢复 ps.Orig 而非放任错派。落点是其他 none-scope 专家或
// 概念/检索/自答面（contract.TargetSelf/WebSearch/Healthcheck/空）时 false——那是用户真换了话题或
// 兜底自答，不拦。
func (s *TargetResolver) TargetEscapeMistarget(newTarget, orig string) bool {
	if newTarget == "" || newTarget == orig {
		return false // 空/未变=无错域可判（自答面由调用方另一支兜）
	}
	switch newTarget {
	case contract.TargetSelf, contract.TargetWebSearch, contract.TargetHealthcheck:
		return false
	}
	if s.Deps().Reg == nil {
		return false // 降级装配：不判错域（维持逃逸轮现行为）
	}
	def, ok := s.Deps().Reg.Get(newTarget)
	if !ok {
		return false // 链目标/未注册落点：不拦（链语义由 classifyFor 管辖）
	}
	// 错域两形态：①落点是仍需主机/集群目标的专家（target_scope 非 none——故障链/巡检类
	// 工作对象本就是主机，none-scope 诉求天然够不着）；②落点是另一个 none-scope 组装面
	//（report-assistant 类 tooling 组装者，tools 空=无取数能力）而非原专家——只会产缺口
	// 报告。落点是原专家（回归原路由）或词面/LLM 强命中的其他真专家（用户真换了话题）
	// 时不拦。
	if def.TargetScope != agents.TargetScopeNone {
		return true
	}
	e, ok2 := s.Deps().Reg.Routing().BySlug(newTarget)
	return ok2 && e.RouteGroup == contract.RouteGroupTooling && len(def.Tools) == 0
}

// maybeTargetMigrate 多轮目标迁移（意图驱动创建的后续轮延伸）：会话目标已定后，后续
// 轮文本显式点名**另一个**目标（IP/主机名/集群凭证，精度依次可控）时随迁——否则流程
// 仍跑在旧目标上，「再看看 10.0.0.5」被静默无视，错目标比反问更糟。保守闸五重：
// IP/主机名低精度信号仅非首轮生效（首轮显式目标归创建参数/反问门管辖，测试标签等
// 顺带 token 不误迁；首轮唯一例外=集群凭证名点名且本轮派 k8s 集群面专家，批次三百
// 三十九，见 firstTurnClusterMigratable）；本机词面在场不迁（「本机没问题，web-02
// 有问题」的比较句式不误迁）；与当前目标相同不迁；机器身份会话不迁（告警/自动化文本
// 天然含主机词，规则面自会处置）；概念/检索/反问轮不迁。集群迁移复用
// applyTargetEndpoint（补粘/路由覆盖语义同消解）。
func (s *TargetResolver) MaybeTargetMigrate(ctx context.Context, db *gorm.DB, dec *contract.Decision, sess *model.Session, lower, history string) {
	// migrate-skip 留痕（2026-11-13 TG-8 实弹）：多轮迁移是「静默 return」密集面——
	// 本地复现 host 未随迁时，静态推理与单测全过、运行时却没迁，只能逐守卫二分。
	// 每个 skip 分支带 reason 落日志（每轮至多一条，量可忽略）：下次「该迁没迁」
	// 直接 grep migrate-skip 定位，不必再加临时日志重跑。
	skip := func(reason string) {
		// 首轮无历史等正常跳过走 warn 档（43 实弹：首轮每会话一条 ERROR 噪声）。
		s.LogWarn("migrate-skip session=%s %s", sess.SessionID, reason)
	}
	if dec == nil {
		skip("reason=nil-dec")
		return
	}
	if dec.Action != "" || sess.TargetPending || model.IsMachineCreator(sess.Creator) {
		skip("reason=guard action=" + dec.Action)
		return
	}
	firstTurn := history == ""
	// none-scope 钉会话不迁目标（批次二百二十五）：CI/外部系统会话文本天然引用
	// IP/主机名（流水线跑在哪台机器、job 在哪个 runner）——迁了反而给会话安上
	// 假目标锚点，采集面被引去无关主机。
	if s.pinnedNoneScope(sess) {
		skip("reason=pinned-none-scope pin=" + sess.PinnedExpert)
		return
	}
	switch dec.Target {
	case contract.TargetSelf, contract.TargetWebSearch, contract.TargetHealthcheck, "":
		skip("reason=target-excluded target=" + dec.Target)
		return
	}
	if hitTargetCue(lower, targetLocalCues) {
		skip("reason=local-cue")
		return
	}
	newHost, newCluster := "", ""
	if !firstTurn {
		if ip := firstTargetIP(lower); ip != "" {
			newHost = ip
		} else if h := firstTargetHostToken(lower); h != "" {
			newHost = h
		}
	}
	if newHost == "" && (!firstTurn || firstTurnClusterMigratable(dec, sess)) {
		if name := matchTargetCluster(lower, s.targetCreds(ctx, db)); name != "" {
			newCluster = name
		}
	}
	if newHost == "" && newCluster == "" {
		skip(fmt.Sprintf("reason=no-signal firstTurn=%v input=%.60q", firstTurn, lower))
		return
	}
	if newHost != "" {
		if newHost == sess.Host {
			skip("reason=same-host host=" + newHost)
			return
		}
		s.Logf("migrate-applied session=%s host %s -> %s", sess.SessionID, sess.Host, newHost)
		s.ApplyTargetEndpoint(ctx, db, sess, dec, newHost, "", "目标切换：文本点名 "+newHost)
		return
	}
	if newCluster == sess.Cluster {
		skip("reason=same-cluster cluster=" + newCluster)
		return
	}
	s.Logf("migrate-applied session=%s cluster %s -> %s", sess.SessionID, sess.Cluster, newCluster)
	s.ApplyTargetEndpoint(ctx, db, sess, dec, "", newCluster, "目标切换：文本点名集群 "+newCluster)
}

// firstTurnClusterMigratable 首轮集群迁移窄门（批次三百三十九）：首轮创建显式给了
// host → target_pending 不置位、反问门不跑，文本目标消解也不发生——输入点名「cluster-b
// 集群」被静默无视，k8s 面专家拿缺省 kubeconfig 诊断错目标（变体集群实测：
// 实弹：cluster-a 工具面对 cluster-b 诉求 41 次调用后高置信结论「服务不存在」，还向患者画像写了
// 错误记忆原子）。三位一体收口：本轮恰好派 k8s 集群面缺省专家 + 会话已绑 host 未绑
// 集群 + 文本点名启用中的集群凭证名（matchTargetCluster 凭证名词面匹配=高精度信号，
// IP/主机名类低精度 token 首轮仍不迁，创建参数管辖的原拍板不变）。
func firstTurnClusterMigratable(dec *contract.Decision, sess *model.Session) bool {
	return dec.Target == k8sDefaultTargetExpert && sess.Host != "" && sess.Cluster == ""
}

// applyTargetEndpoint 目标消解落库：写回 host/cluster（二态互斥）+ 清待确认位，同步内存
// 会话（编排段与 updatePinned 读内存值）。集群目标仿创建语义：未显式绑专家且 k8s-health
// 可用时补粘（后续轮次粘性直派由 classifyFor 的 Cluster!="" 分支自然接管），并把本轮
// 非巡检路由覆盖为该专家——集群会话的采集/日志/资源诉求全部走 k8sgpt 面（2026-09-21
// k8s 106 实测同款纪律）；巡检保持 patrol（巡检域按 k8sgpt 就绪自动附加集群域）。
func (s *TargetResolver) ApplyTargetEndpoint(ctx context.Context, db *gorm.DB, sess *model.Session, dec *contract.Decision, host, cluster, note string) {
	if err := repo.UpdateSessionEndpoint(ctx, db, sess.SessionID, host, cluster, false); err != nil {
		s.Logf("session=%s 目标写回失败: %v", sess.SessionID, err)
	}
	sess.Host, sess.Cluster, sess.TargetPending = host, cluster, false
	if cluster != "" && strings.TrimSpace(sess.PinnedExpert) == "" && s.pinK8sDefault(ctx, db, sess) &&
		dec != nil && dec.Target != contract.TargetPatrol && dec.Target != k8sDefaultTargetExpert {
		dec.Trace = append(dec.Trace, contract.TraceNode{Layer: "dispatch", Label: "调度调整 → " + k8sDefaultTargetExpert,
			Hit: true, Winner: true, Detail: "目标确认为 K8s 集群「" + cluster + "」，采集/日志/资源诉求走 k8sgpt 面"})
		dec.Target = k8sDefaultTargetExpert
		dec.Source = "target"
		dec.Reason = "K8s 集群目标（" + cluster + "）直派 k8s 健康分析"
	}
	if dec != nil {
		dec.Trace = append(dec.Trace, contract.TraceNode{Layer: "dispatch", Label: "目标确认", Hit: true, Detail: note})
	}
}

// pinK8sDefault 集群目标缺省专家补粘（创建语义镜像）：specialists/k8s-health 已注册、
// 非 stub 且未停用时绑定并返回 true。包未装/被停用 = 无 k8sgpt 面，维持原路由不粘。
func (s *TargetResolver) pinK8sDefault(ctx context.Context, db *gorm.DB, sess *model.Session) bool {
	reg := s.Deps().Reg
	if reg == nil {
		return false
	}
	def, ok := reg.Get(k8sDefaultTargetExpert)
	if !ok || def.Kind == agents.KindStub || !contract.ExpertEnabled(ctx, s.Deps(), k8sDefaultTargetExpert) {
		return false
	}
	if err := repo.SetSessionPinned(ctx, db, sess.SessionID, k8sDefaultTargetExpert); err != nil {
		s.Logf("session=%s 集群缺省专家补粘失败: %v", sess.SessionID, err)
		return false
	}
	sess.PinnedExpert = k8sDefaultTargetExpert
	return true
}

// TargetStep @target: 状态机单步结果：resolved=本轮已消解（endpoint 已写，调用方恢复
// 原决策点）；ask=继续反问（推进/重复状态，pending/question/options 有效）；两者皆否 =
// 答非所问（换话题逃逸：清挂起与待确认位，回落创建缺省本机，不与用户拉扯）。
type TargetStep = contract.TargetStep

// resolveTargetStep 目标反问的回答消解（routeInput 状态机调用）。全状态共通直接信号：
// 本机词面 / IP / 点名集群凭证；ask 态加序数（与初问选项同源重建，序号语义稳定）与
// 「主机/集群」推进词；host 态接受回答即主机标识或历史主机序数；cluster 态接受序数
// （凭证名点已被共通信号覆盖）。orig/wp 原样贯穿推进态挂起值——原决策点丢了，消解后
// 恢复不了被反问中断的路由（与 parseTermAsk 同款契约，隔离实弹抓回）。
func (s *TargetResolver) ResolveTargetStep(ctx context.Context, db *gorm.DB, sess *model.Session,
	state, answer, lower, orig, wp string) TargetStep {
	creds := s.targetCreds(ctx, db)
	if hitTargetCue(lower, targetLocalCues) {
		s.ApplyTargetEndpoint(ctx, db, sess, nil, "localhost", "", "回答命中本机词面，目标=本机")
		return TargetStep{Resolved: true, Note: "本机"}
	}
	if ip := firstTargetIP(lower); ip != "" {
		s.ApplyTargetEndpoint(ctx, db, sess, nil, ip, "", "回答含 IP "+ip+"，目标=该主机")
		return TargetStep{Resolved: true, Note: ip}
	}
	if h := firstTargetHostToken(answer); h != "" {
		s.ApplyTargetEndpoint(ctx, db, sess, nil, h, "", "回答含主机名 "+h+"，目标=该主机")
		return TargetStep{Resolved: true, Note: h}
	}
	if name := matchTargetCluster(lower, creds); name != "" {
		s.ApplyTargetEndpoint(ctx, db, sess, nil, "", name, "回答点名集群凭证「"+name+"」")
		return TargetStep{Resolved: true, Note: name}
	}
	switch state {
	case "ask":
		if n, ok := clarifykit.OrdinalIndex(lower); ok {
			opts := targetAskOptions(creds)
			if n >= 1 && n <= len(opts) {
				return s.applyTargetOption(ctx, db, sess, opts[n-1].Label, creds, orig, wp)
			}
			return TargetStep{} // 序号越界：换话题逃逸
		}
		if hitTargetCue(lower, targetHostCues) {
			return s.askTargetHost(ctx, db, orig, wp)
		}
		if hitTargetCue(lower, targetK8sCues) {
			// 集群面推进走共用 flow：唯一凭证直绑 / 多凭证待选 / 零凭证带指引反问。
			return s.TargetK8sFlow(ctx, db, nil, sess, creds, orig, wp)
		}
	case "host":
		if n, ok := clarifykit.OrdinalIndex(lower); ok {
			hosts := s.recentHosts(ctx, db)
			if n >= 1 && n <= len(hosts) {
				h := hosts[n-1]
				s.ApplyTargetEndpoint(ctx, db, sess, nil, h, "", "历史主机候选「"+h+"」")
				return TargetStep{Resolved: true, Note: h}
			}
			return TargetStep{} // 序号越界：换话题逃逸
		}
		if cand := strings.TrimSpace(answer); len(cand) >= 2 && targetHostRe.MatchString(cand) {
			s.ApplyTargetEndpoint(ctx, db, sess, nil, cand, "", "回答即主机标识 "+cand)
			return TargetStep{Resolved: true, Note: cand}
		}
	case "cluster":
		if n, ok := clarifykit.OrdinalIndex(lower); ok {
			if n >= 1 && n <= len(creds) {
				s.ApplyTargetEndpoint(ctx, db, sess, nil, "", creds[n-1].name, "选择集群凭证「"+creds[n-1].name+"」")
				return TargetStep{Resolved: true, Note: creds[n-1].name}
			}
			return TargetStep{} // 序号越界：换话题逃逸
		}
	}
	return TargetStep{} // 答非所问：换话题逃逸
}

// applyTargetOption 初问选项消解：按选项 label 语义分流——本机/集群直达消解，远程主机
// 推进到待主机名态，集群收拢项推进到待选集群态。
func (s *TargetResolver) applyTargetOption(ctx context.Context, db *gorm.DB, sess *model.Session, label string, creds []clusterCred, orig, wp string) TargetStep {
	switch {
	case strings.HasPrefix(label, "本机"):
		s.ApplyTargetEndpoint(ctx, db, sess, nil, "localhost", "", "选择「本机」")
		return TargetStep{Resolved: true, Note: "本机"}
	case strings.HasPrefix(label, "远程"):
		return s.askTargetHost(ctx, db, orig, wp)
	case strings.HasPrefix(label, "K8s 集群「"):
		name := strings.TrimSuffix(strings.TrimPrefix(label, "K8s 集群「"), "」")
		s.ApplyTargetEndpoint(ctx, db, sess, nil, "", name, "选择集群凭证「"+name+"」")
		return TargetStep{Resolved: true, Note: name}
	default: // 「K8s 集群 / Pod（选择集群）」收拢项
		return askTargetCluster(creds, orig, wp)
	}
}

// askTargetHost 推进到待主机名态：问题带历史主机候选（可点选免手打）；挂起值携带
// 原决策点（orig|wp），消解后恢复被反问中断的路由。
func (s *TargetResolver) askTargetHost(ctx context.Context, db *gorm.DB, orig, wp string) TargetStep {
	hosts := s.recentHosts(ctx, db)
	opts := make([]contract.ClarifyOption, 0, len(hosts))
	hint := ""
	if len(hosts) > 0 {
		hint = "（或回复序号选历史主机）"
		for _, h := range hosts {
			opts = append(opts, contract.ClarifyOption{Label: h})
		}
	}
	return TargetStep{Ask: true, Pending: contract.EncodePending(contract.PendingState{Kind: contract.PendingTarget, Stage: "host", Orig: orig, Plan: wp}),
		Question: "要连接哪台主机？直接回复主机名或 IP" + hint,
		Options:  opts, Note: "目标=远程主机，待主机标识"}
}

// askTargetCluster 推进到待选集群态：选项=启用中的 kubeconfig 凭证（批次三百三十：
// 带凭证标签摘要 hint——「cluster-b · 研发 · 192.0.2.107」形态，选集群不再靠猜名字）。
func askTargetCluster(creds []clusterCred, orig, wp string) TargetStep {
	opts := make([]contract.ClarifyOption, 0, len(creds))
	for _, c := range creds {
		opts = append(opts, contract.ClarifyOption{Label: c.name, Hint: c.hint})
	}
	return TargetStep{Ask: true, Pending: contract.EncodePending(contract.PendingState{Kind: contract.PendingTarget, Stage: "cluster", Orig: orig, Plan: wp}),
		Question: "要诊断哪个集群？回复序号或集群名",
		Options:  opts, Note: "目标=K8s 集群，待选集群"}
}
