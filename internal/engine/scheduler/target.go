// 目标确认层（意图驱动创建）：人工创建的会话不再强制手选诊断目标（本机 / 远程 Linux
// 主机 / K8s 集群或 Pod）——创建时未显式给目标（Session.TargetPending）且首轮文本也
// 无目标信号时，调度器在路由后、派发前主动反问；回答经 pending_clarify 的 @target:
// 前缀状态机确定性衔接（复用 term 反问的挂起/衔接机制，normalize.go）。
// 优先级契约：显式创建参数 > 文本目标信号（本机词面 / IP / 集群凭证名）> 主动反问 >
// 换话题逃逸（回落创建缺省本机，不与用户拉扯）。
// 业务类型（报障/巡检/问答）不在本层——那由意图路由（classifyFor）从文本决定，
// 创建 entry 从来只是元数据（healthcheck 除外）。
package scheduler

import (
	"context"
	"regexp"
	"strings"

	clarifykit "git.enjoye.top/enjoydream/agentkit/clarify"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/metrics"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// targetAskPrefix 目标反问挂起前缀（复用 bq_session.pending_clarify 列）：值=
// "state|origTarget|wantPlan"，state ∈ ask（初问）/ host（待主机标识）/ cluster（待选
// 集群）——origTarget/wantPlan 携带被反问中断的原决策点，消解后恢复（与 parseTermAsk 同构）。
const targetAskPrefix = "@target:"

// k8sDefaultTargetExpert 集群目标缺省专家（与 session_svc.k8sDefaultExpert 同指；scheduler
// 侧不能上溯 service，此处保留字面量并以路由表注册校验兜底——slug 不存在/被停用即不粘）。
const k8sDefaultTargetExpert = "specialists/k8s-health"

// targetLocalCues 本机词面：命中即按「目标=本机」直接消解，不反问。
var targetLocalCues = []string{"本机", "localhost", "127.0.0.1", "当前机器", "这台机器", "这台主机", "本服务器", "本地机器"}

// targetK8sCues K8s 词面：命中说明诉求落在集群面（pod/命名空间/部署语境）。
var targetK8sCues = []string{"k8s", "kubernetes", "集群", "pod", "命名空间", "namespace"}

// targetHostCues 远程主机词面：初问回答里点名「主机/SSH」等即推进到待主机名态。
var targetHostCues = []string{"远程主机", "linux主机", "linux 主机", "ssh", "主机", "服务器", "机器"}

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
// 兑现「描述里带上主机名可跳过提问」的承诺）。约束：k8s 词面在场时不启用（集群语境走
// 集群面，避免「web-01 pod 重启」把节点误当 SSH 目标）；denylist 挡技术词；末组纯数字
// （kubernetes1.29/v1.2 类版本尾巴）排除；字符集过 targetHostRe。
func firstTargetHostToken(raw string) string {
	if hitTargetCue(strings.ToLower(raw), targetK8sCues) {
		return ""
	}
	for _, tok := range targetHostTokenRe.FindAllString(raw, 8) {
		l := strings.ToLower(tok)
		if len(l) < 3 || targetHostDenylist[l] {
			continue
		}
		if i := strings.LastIndex(l, "."); i >= 0 {
			allDigits := true
			for _, r := range l[i+1:] {
				if r < '0' || r > '9' {
					allDigits = false
					break
				}
			}
			if allDigits {
				continue // 版本尾巴（x1.2）：不是主机名
			}
		}
		if targetHostRe.MatchString(tok) {
			return tok
		}
	}
	return ""
}

// matchTargetCluster 回答点名集群凭证名（启用中的 kubeconfig 实例名做候选词面）。
func matchTargetCluster(lower string, creds []string) string {
	for _, c := range creds {
		if c != "" && agents.KeywordHit(lower, strings.ToLower(c)) {
			return c
		}
	}
	return ""
}

// targetCreds 启用的 kubeconfig 凭证名（集群候选）。查询失败按空处理——反问退化为
// 本机/主机两选项，不阻断路由。
func (s *Scheduler) targetCreds(ctx context.Context, db *gorm.DB) []string {
	names, err := repo.ListEnabledKubeconfigNames(ctx, db)
	if err != nil {
		s.logf("目标确认：集群候选查询失败: %v", err)
		return nil
	}
	return names
}

// recentHosts 历史会话去重主机（待主机名反问的快捷候选，免手打）。
func (s *Scheduler) recentHosts(ctx context.Context, db *gorm.DB) []string {
	hosts, err := repo.ListRecentSessionHosts(ctx, db, 5)
	if err != nil {
		s.logf("目标确认：历史主机查询失败: %v", err)
		return nil
	}
	return hosts
}

// targetAskOptions 初问选项：本机 / 远程主机 / 集群凭证（≤3 个逐一列出可直接点选，
// 多了收拢为一项进入待选集群态；零凭证不给集群项——反问只会在本机/主机间循环）。
func targetAskOptions(creds []string) []ClarifyOption {
	opts := []ClarifyOption{
		{Label: "本机（bianque 服务所在主机）"},
		{Label: "远程 Linux 主机（SSH）"},
	}
	switch {
	case len(creds) == 0:
	case len(creds) <= 3:
		for _, c := range creds {
			opts = append(opts, ClarifyOption{Label: "K8s 集群「" + c + "」"})
		}
	default:
		opts = append(opts, ClarifyOption{Label: "K8s 集群 / Pod（选择集群）"})
	}
	return opts
}

// maybeTargetClarify 目标确认反问（意图驱动创建的门面）：会话目标待确认且本轮分类需要
// 真实目标（故障链/巡检/专家直派，排除自答/检索/健康检查）时，先按文本目标信号直接
// 消解（本机词面 > IP > 唯一集群 + K8s 词面 > 点名凭证），无信号才改写为 clarify 反问。
// 返回 true=已改写为反问（maybeTermClarify 同轮让位——一次只问一件事，目标是更基础的
// 分诊维度）。位置契约：与 maybeTermClarify 同位、updatePinned 之前（反问轮不动锚点）。
func (s *Scheduler) maybeTargetClarify(ctx context.Context, db *gorm.DB, dec *Decision, sess *model.Session, lower string) bool {
	if dec == nil || dec.Action != "" || !sess.TargetPending {
		return false
	}
	switch dec.Target {
	case TargetSelf, TargetWebSearch, TargetHealthcheck, "":
		return false // 概念类/检索/确定性管道不需要诊断目标
	}
	if hitTargetCue(lower, targetLocalCues) {
		s.applyTargetEndpoint(ctx, db, sess, dec, "localhost", "", "文本命中本机词面，目标=本机")
		return false
	}
	if ip := firstTargetIP(lower); ip != "" {
		s.applyTargetEndpoint(ctx, db, sess, dec, ip, "", "文本含 IP "+ip+"，目标=该主机")
		return false
	}
	if h := firstTargetHostToken(lower); h != "" {
		s.applyTargetEndpoint(ctx, db, sess, dec, h, "", "文本含主机名 "+h+"，目标=该主机")
		return false
	}
	creds := s.targetCreds(ctx, db)
	if name := matchTargetCluster(lower, creds); name != "" {
		s.applyTargetEndpoint(ctx, db, sess, dec, "", name, "文本点名集群凭证「"+name+"」")
		return false
	}
	if len(creds) == 1 && hitTargetCue(lower, targetK8sCues) {
		// 唯一启用集群 + K8s 语境：无歧义直接绑定（问了反而多余）。
		s.applyTargetEndpoint(ctx, db, sess, dec, "", creds[0], "K8s 语境 + 唯一启用集群「"+creds[0]+"」")
		return false
	}
	orig := dec.Target
	wp := "0"
	if dec.WantPlan {
		wp = "1"
	}
	dec.Action = "clarify"
	dec.Question = "这次要诊断的目标是什么？（本机 / 远程主机 / K8s 集群或 Pod）"
	dec.Clarify = targetAskPrefix + "ask|" + orig + "|" + wp
	dec.Options = targetAskOptions(creds)
	dec.Target = TargetSelf
	dec.Priority = "P5"
	dec.Reason = "目标待确认：文本无目标信号，主动反问（原路由 " + orig + "）"
	metrics.ObserveIntentClarify("target_asked")
	return true
}

// applyTargetEndpoint 目标消解落库：写回 host/cluster（二态互斥）+ 清待确认位，同步内存
// 会话（编排段与 updatePinned 读内存值）。集群目标仿创建语义：未显式绑专家且 k8s-health
// 可用时补粘（后续轮次粘性直派由 classifyFor 的 Cluster!="" 分支自然接管），并把本轮
// 非巡检路由覆盖为该专家——集群会话的采集/日志/资源诉求全部走 k8sgpt 面（2026-09-21
// k8s 106 实测同款纪律）；巡检保持 patrol（巡检域按 k8sgpt 就绪自动附加集群域）。
func (s *Scheduler) applyTargetEndpoint(ctx context.Context, db *gorm.DB, sess *model.Session, dec *Decision, host, cluster, note string) {
	if err := repo.UpdateSessionEndpoint(ctx, db, sess.SessionID, host, cluster, false); err != nil {
		s.logf("session=%s 目标写回失败: %v", sess.SessionID, err)
	}
	sess.Host, sess.Cluster, sess.TargetPending = host, cluster, false
	if cluster != "" && strings.TrimSpace(sess.PinnedExpert) == "" && s.pinK8sDefault(ctx, db, sess) &&
		dec != nil && dec.Target != TargetPatrol && dec.Target != k8sDefaultTargetExpert {
		dec.Trace = append(dec.Trace, TraceNode{Layer: "dispatch", Label: "调度调整 → " + k8sDefaultTargetExpert,
			Hit: true, Winner: true, Detail: "目标确认为 K8s 集群「" + cluster + "」，采集/日志/资源诉求走 k8sgpt 面"})
		dec.Target = k8sDefaultTargetExpert
		dec.Source = "target"
		dec.Reason = "K8s 集群目标（" + cluster + "）直派 k8s 健康分析"
	}
	if dec != nil {
		dec.Trace = append(dec.Trace, TraceNode{Layer: "dispatch", Label: "目标确认", Hit: true, Detail: note})
	}
}

// pinK8sDefault 集群目标缺省专家补粘（创建语义镜像）：specialists/k8s-health 已注册、
// 非 stub 且未停用时绑定并返回 true。包未装/被停用 = 无 k8sgpt 面，维持原路由不粘。
func (s *Scheduler) pinK8sDefault(ctx context.Context, db *gorm.DB, sess *model.Session) bool {
	reg := s.d().Reg
	if reg == nil {
		return false
	}
	def, ok := reg.Get(k8sDefaultTargetExpert)
	if !ok || def.Kind == agents.KindStub || !s.d().Plug.Enabled(k8sDefaultTargetExpert) {
		return false
	}
	if err := repo.SetSessionPinned(ctx, db, sess.SessionID, k8sDefaultTargetExpert); err != nil {
		s.logf("session=%s 集群缺省专家补粘失败: %v", sess.SessionID, err)
		return false
	}
	sess.PinnedExpert = k8sDefaultTargetExpert
	return true
}

// targetStep @target: 状态机单步结果：resolved=本轮已消解（endpoint 已写，调用方恢复
// 原决策点）；ask=继续反问（推进/重复状态，pending/question/options 有效）；两者皆否 =
// 答非所问（换话题逃逸：清挂起与待确认位，回落创建缺省本机，不与用户拉扯）。
type targetStep struct {
	resolved bool
	ask      bool
	pending  string
	question string
	options  []ClarifyOption
	note     string
}

// resolveTargetStep 目标反问的回答消解（routeInput 状态机调用）。全状态共通直接信号：
// 本机词面 / IP / 点名集群凭证；ask 态加序数（与初问选项同源重建，序号语义稳定）与
// 「主机/集群」推进词；host 态接受回答即主机标识或历史主机序数；cluster 态接受序数
// （凭证名点已被共通信号覆盖）。orig/wp 原样贯穿推进态挂起值——原决策点丢了，消解后
// 恢复不了被反问中断的路由（与 parseTermAsk 同款契约，隔离实弹抓回）。
func (s *Scheduler) resolveTargetStep(ctx context.Context, db *gorm.DB, sess *model.Session,
	state, answer, lower, orig, wp string) targetStep {
	creds := s.targetCreds(ctx, db)
	if hitTargetCue(lower, targetLocalCues) {
		s.applyTargetEndpoint(ctx, db, sess, nil, "localhost", "", "回答命中本机词面，目标=本机")
		return targetStep{resolved: true, note: "本机"}
	}
	if ip := firstTargetIP(lower); ip != "" {
		s.applyTargetEndpoint(ctx, db, sess, nil, ip, "", "回答含 IP "+ip+"，目标=该主机")
		return targetStep{resolved: true, note: ip}
	}
	if h := firstTargetHostToken(answer); h != "" {
		s.applyTargetEndpoint(ctx, db, sess, nil, h, "", "回答含主机名 "+h+"，目标=该主机")
		return targetStep{resolved: true, note: h}
	}
	if name := matchTargetCluster(lower, creds); name != "" {
		s.applyTargetEndpoint(ctx, db, sess, nil, "", name, "回答点名集群凭证「"+name+"」")
		return targetStep{resolved: true, note: name}
	}
	switch state {
	case "ask":
		if n, ok := clarifykit.OrdinalIndex(lower); ok {
			opts := targetAskOptions(creds)
			if n >= 1 && n <= len(opts) {
				return s.applyTargetOption(ctx, db, sess, opts[n-1].Label, creds, orig, wp)
			}
			return targetStep{} // 序号越界：换话题逃逸
		}
		if hitTargetCue(lower, targetHostCues) {
			return s.askTargetHost(ctx, db, orig, wp)
		}
		if len(creds) > 1 && hitTargetCue(lower, targetK8sCues) {
			return askTargetCluster(creds, orig, wp)
		}
	case "host":
		if n, ok := clarifykit.OrdinalIndex(lower); ok {
			hosts := s.recentHosts(ctx, db)
			if n >= 1 && n <= len(hosts) {
				h := hosts[n-1]
				s.applyTargetEndpoint(ctx, db, sess, nil, h, "", "历史主机候选「"+h+"」")
				return targetStep{resolved: true, note: h}
			}
			return targetStep{} // 序号越界：换话题逃逸
		}
		if cand := strings.TrimSpace(answer); len(cand) >= 2 && targetHostRe.MatchString(cand) {
			s.applyTargetEndpoint(ctx, db, sess, nil, cand, "", "回答即主机标识 "+cand)
			return targetStep{resolved: true, note: cand}
		}
	case "cluster":
		if n, ok := clarifykit.OrdinalIndex(lower); ok {
			if n >= 1 && n <= len(creds) {
				s.applyTargetEndpoint(ctx, db, sess, nil, "", creds[n-1], "选择集群凭证「"+creds[n-1]+"」")
				return targetStep{resolved: true, note: creds[n-1]}
			}
			return targetStep{} // 序号越界：换话题逃逸
		}
	}
	return targetStep{} // 答非所问：换话题逃逸
}

// applyTargetOption 初问选项消解：按选项 label 语义分流——本机/集群直达消解，远程主机
// 推进到待主机名态，集群收拢项推进到待选集群态。
func (s *Scheduler) applyTargetOption(ctx context.Context, db *gorm.DB, sess *model.Session, label string, creds []string, orig, wp string) targetStep {
	switch {
	case strings.HasPrefix(label, "本机"):
		s.applyTargetEndpoint(ctx, db, sess, nil, "localhost", "", "选择「本机」")
		return targetStep{resolved: true, note: "本机"}
	case strings.HasPrefix(label, "远程"):
		return s.askTargetHost(ctx, db, orig, wp)
	case strings.HasPrefix(label, "K8s 集群「"):
		name := strings.TrimSuffix(strings.TrimPrefix(label, "K8s 集群「"), "」")
		s.applyTargetEndpoint(ctx, db, sess, nil, "", name, "选择集群凭证「"+name+"」")
		return targetStep{resolved: true, note: name}
	default: // 「K8s 集群 / Pod（选择集群）」收拢项
		return askTargetCluster(creds, orig, wp)
	}
}

// askTargetHost 推进到待主机名态：问题带历史主机候选（可点选免手打）；挂起值携带
// 原决策点（orig|wp），消解后恢复被反问中断的路由。
func (s *Scheduler) askTargetHost(ctx context.Context, db *gorm.DB, orig, wp string) targetStep {
	hosts := s.recentHosts(ctx, db)
	opts := make([]ClarifyOption, 0, len(hosts))
	hint := ""
	if len(hosts) > 0 {
		hint = "（或回复序号选历史主机）"
		for _, h := range hosts {
			opts = append(opts, ClarifyOption{Label: h})
		}
	}
	return targetStep{ask: true, pending: targetAskPrefix + "host|" + orig + "|" + wp,
		question: "要连接哪台主机？直接回复主机名或 IP" + hint,
		options:  opts, note: "目标=远程主机，待主机标识"}
}

// askTargetCluster 推进到待选集群态：选项=启用中的 kubeconfig 凭证。
func askTargetCluster(creds []string, orig, wp string) targetStep {
	opts := make([]ClarifyOption, 0, len(creds))
	for _, c := range creds {
		opts = append(opts, ClarifyOption{Label: c})
	}
	return targetStep{ask: true, pending: targetAskPrefix + "cluster|" + orig + "|" + wp,
		question: "要诊断哪个集群？回复序号或集群名",
		options:  opts, note: "目标=K8s 集群，待选集群"}
}

// parseTargetAsk 拆挂起标记 "state|origTarget|wantPlan"（旧格式/跨版本存量挂起态只有
// state 段时按无决策点处理——消解衔接照常，无原路由可恢复则按回答自身分类）。
func parseTargetAsk(v string) (state, origTarget, wantPlan string) {
	parts := strings.SplitN(v, "|", 3)
	state = parts[0]
	if len(parts) > 1 {
		origTarget = parts[1]
	}
	if len(parts) > 2 {
		wantPlan = parts[2]
	}
	return
}
