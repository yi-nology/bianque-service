package repo

// 会话聚合数据访问的行为判定（覆盖率补齐批次）：
//
// 钉的是**单列写面与过滤口径**（repo_session_finalize_cas_test.go /
// repo_session_transition_test.go 已覆盖 CAS 与状态机白名单，本文件只补缺口面）：
//  1. 会话级单列直写（conv_mode / custom_instruction / policy_mode / model_profile
//     / team_id / title）——**不得顺带改其他列**（尤其 status）；
//  2. SetSessionPendingAsk 的分支：question 空 = 清除且**只在挂过卡时写**
//     （`pending_question <> ''` 守卫 ⇒ 未挂过卡的会话零写放大）；
//  3. UpdateSessionEndpoint 的 host/cluster 二态互斥写回 + target_pending 位；
//  4. AddSessionUsage 的 gorm.Expr **原子累加**（llm_calls 每次 +1、cost 累加）；
//  5. kubeconfig 候选集：type=kubeconfig ∧ enabled，按 name 升序（反问序号稳定）；
//  6. ListRecentSessionHosts：排除空主机与 localhost，按最近更新去重；
//  7. ListSessionSummaries 的归属口径：owner 非空 ⇒ creator=owner ∨ team_id∈本人队；
//  8. ListChainRunSummaries：entry=chain ∧ pinned_expert=slug（新→旧）；
//  9. FailRunningSteps 只收 running 环节并返回收敛行数；
//  10. CopyChainResume：原会话无锚点 = 无操作（有锚点则整行复制到新会话名下）；
//  11. CountSessionsByTeamToday：今日零点起 ∧ team_id 匹配；
//  12. ListRecentHostExperts：host 空 / limit 非正 ⇒ (nil, nil)；只取 succeeded
//     且 pinned_expert 非空、排除本会话，按 updated_at 降序。

import (
	"testing"
	"time"

	"github.com/yi-nology/goagent-kernel/contract"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// seedSessionRow 落一条会话行。
func seedSessionRow(t *testing.T, db *gorm.DB, id, creator, status string, updatedAt time.Time) *model.Session {
	t.Helper()
	s := &model.Session{
		SessionID: id, CaseID: "case-" + id, Creator: creator, Status: status,
		Entry: "incident", Title: "标题 " + id,
	}
	if err := db.Create(s).Error; err != nil {
		t.Fatalf("落会话失败: %v", err)
	}
	if !updatedAt.IsZero() {
		// ⚠️ 必须用 **UpdateColumn** 而不是 `Update`：`model.Session.UpdatedAt` 带
		// gorm 的 `autoUpdateTime` ⇒ `Update` 会把**显式写入的值覆盖成当前时间**，
		// 于是「按 updated_at 排相对顺序」的用例全部失效（各行 updated_at 变成插入
		// 时刻 ⇒ 排序不定 ⇒ **flaky**，实测 `go test -count=20` 必红：
		// 「应按最近更新降序: [10.0.0.2 10.0.0.1]」）。
		// `UpdateColumn` 跳过 hooks 与自动时间戳 ⇒ 显式值真正落库 ⇒ 顺序确定。
		if err := db.Model(&model.Session{}).Where("session_id = ?", id).UpdateColumn("updated_at", updatedAt).Error; err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// 判据 1：会话级单列直写不得顺带改其他列。
func TestSessionSingleColumnWriters(t *testing.T) {
	db, ctx := repoFixture(t)
	seedSessionRow(t, db, "s1", "alice", model.SessionRunning, time.Time{})

	if err := SetSessionConvMode(ctx, db, "s1", "deep"); err != nil {
		t.Fatal(err)
	}
	if err := SetSessionCustomInstruction(ctx, db, "s1", "用中文回答"); err != nil {
		t.Fatal(err)
	}
	if err := SetSessionPolicyMode(ctx, db, "s1", "auto"); err != nil {
		t.Fatal(err)
	}
	if err := SetSessionModelProfile(ctx, db, "s1", "gpt-5"); err != nil {
		t.Fatal(err)
	}
	if err := SetSessionTeamID(ctx, db, "s1", "team-1"); err != nil {
		t.Fatal(err)
	}
	if err := UpdateSessionTitle(ctx, db, "s1", "新标题"); err != nil {
		t.Fatal(err)
	}
	if err := SetSessionPinned(ctx, db, "s1", "k8sgpt"); err != nil {
		t.Fatal(err)
	}
	if err := SetSessionPendingClarify(ctx, db, "s1", "k8s"); err != nil {
		t.Fatal(err)
	}

	got, err := GetSession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got.ConvMode != "deep" || got.CustomInstruction != "用中文回答" ||
		got.PolicyMode != "auto" || got.ModelProfile != "gpt-5" ||
		got.TeamID != "team-1" || got.Title != "新标题" ||
		got.PinnedExpert != "k8sgpt" || got.PendingClarify != "k8s" {
		t.Fatalf("各单列应如实落库: %+v", got)
	}
	// 单列写不得顺带动终态
	if got.Status != model.SessionRunning {
		t.Fatalf("单列写不得改终态: %s", got.Status)
	}
}

// 判据 2：SetSessionPendingAsk 的分支——空 question = 清除且只在挂过卡时写。
func TestSetSessionPendingAskBranches(t *testing.T) {
	db, ctx := repoFixture(t)
	seedSessionRow(t, db, "s1", "alice", model.SessionRunning, time.Time{})

	// 挂卡
	if err := SetSessionPendingAsk(ctx, db, "s1", "目标是哪台机器？", `[{"label":"本机","target":"localhost"}]`); err != nil {
		t.Fatal(err)
	}
	got, err := GetSession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got.PendingQuestion != "目标是哪台机器？" || got.PendingOptions == "" {
		t.Fatalf("问题与选项应落库: %+v", got)
	}
	// 清除
	if err := SetSessionPendingAsk(ctx, db, "s1", "", ""); err != nil {
		t.Fatal(err)
	}
	got, err = GetSession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got.PendingQuestion != "" || got.PendingOptions != "" {
		t.Fatalf("清除后应为空: %+v", got)
	}
}

// 判据 3：UpdateSessionEndpoint 的二态互斥写回 + 待确认位。
func TestUpdateSessionEndpointWritesHostClusterAndPending(t *testing.T) {
	db, ctx := repoFixture(t)
	seedSessionRow(t, db, "s1", "alice", model.SessionRunning, time.Time{})

	if err := UpdateSessionEndpoint(ctx, db, "s1", "10.0.0.1", "", false); err != nil {
		t.Fatal(err)
	}
	got, err := GetSession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Host != "10.0.0.1" || got.Cluster != "" || got.TargetPending {
		t.Fatalf("主机端点应写回且互斥: %+v", got)
	}
	// 切集群面
	if err := UpdateSessionEndpoint(ctx, db, "s1", "", "106", false); err != nil {
		t.Fatal(err)
	}
	got, err = GetSession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Host != "" || got.Cluster != "106" {
		t.Fatalf("集群端点应写回且互斥: %+v", got)
	}
}

// 判据 4：AddSessionUsage 的原子累加。
func TestAddSessionUsageAccumulates(t *testing.T) {
	db, ctx := repoFixture(t)
	seedSessionRow(t, db, "s1", "alice", model.SessionRunning, time.Time{})

	if err := AddSessionUsage(ctx, db, "s1", 100, 40, 0.25); err != nil {
		t.Fatal(err)
	}
	if err := AddSessionUsage(ctx, db, "s1", 50, 20, 0.75); err != nil {
		t.Fatal(err)
	}
	got, err := GetSession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got.PromptTokens != 150 || got.CompletionTokens != 60 {
		t.Fatalf("token 应累加: p=%d c=%d", got.PromptTokens, got.CompletionTokens)
	}
	if got.LLMCalls != 2 {
		t.Fatalf("llm_calls 每次应 +1: %d", got.LLMCalls)
	}
	if got.CostUSD != 1.0 {
		t.Fatalf("成本应累加: %v", got.CostUSD)
	}
}

// 判据 5：kubeconfig 候选集（type ∧ enabled，name 升序）。
func TestEnabledKubeconfigCandidates(t *testing.T) {
	db, ctx := repoFixture(t)
	mk := func(name, typ string, enabled bool) {
		if err := db.Create(&model.Credential{Name: name, Type: typ, Enabled: enabled}).Error; err != nil {
			t.Fatal(err)
		}
	}
	mk("z-cluster", "kubeconfig", true)
	mk("a-cluster", "kubeconfig", true)
	mk("off-cluster", "kubeconfig", false)
	mk("ssh-host", "ssh", true)

	names, err := ListEnabledKubeconfigNames(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 || names[0] != "a-cluster" || names[1] != "z-cluster" {
		t.Fatalf("应只取启用的 kubeconfig 且按 name 升序: %v", names)
	}
	creds, err := ListEnabledKubeconfigCreds(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(creds) != 2 || creds[0].Name != "a-cluster" {
		t.Fatalf("候选投影应与名称集同序同源: %+v", creds)
	}
}

// 判据 6：历史主机去重候选（排除空与 localhost，按最近更新降序）。
func TestListRecentSessionHostsDedupes(t *testing.T) {
	db, ctx := repoFixture(t)
	base := time.Now()
	seedSessionRow(t, db, "s1", "alice", model.SessionSucceeded, base.Add(-time.Hour))
	seedSessionRow(t, db, "s2", "alice", model.SessionSucceeded, base.Add(-2*time.Hour))
	seedSessionRow(t, db, "s3", "alice", model.SessionSucceeded, base)
	seedSessionRow(t, db, "s-local", "alice", model.SessionSucceeded, base)
	for id, host := range map[string]string{
		"s1": "10.0.0.1", "s2": "10.0.0.2", "s3": "10.0.0.1", "s-local": "localhost",
	} {
		if err := db.Model(&model.Session{}).Where("session_id = ?", id).UpdateColumn("host", host).Error; err != nil {
			t.Fatal(err)
		}
	}
	hosts, err := ListRecentSessionHosts(ctx, db, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 2 {
		t.Fatalf("应去重且排除 localhost: %v", hosts)
	}
	if hosts[0] != "10.0.0.1" {
		t.Fatalf("应按最近更新降序: %v", hosts)
	}
	lim, err := ListRecentSessionHosts(ctx, db, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(lim) != 1 {
		t.Fatalf("limit 应生效: %v", lim)
	}
}

// 判据 7：会话摘要的归属口径。
func TestListSessionSummariesScope(t *testing.T) {
	db, ctx := repoFixture(t)
	seedSessionRow(t, db, "s-alice", "alice", model.SessionSucceeded, time.Time{})
	seedSessionRow(t, db, "s-bob", "bob", model.SessionSucceeded, time.Time{})
	seedSessionRow(t, db, "s-team", "carol", model.SessionSucceeded, time.Time{})
	if err := db.Model(&model.Session{}).Where("session_id = ?", "s-team").UpdateColumn("team_id", "team-1").Error; err != nil {
		t.Fatal(err)
	}

	// owner 非空 + 无团队 ⇒ 只取本人
	mine, err := ListSessionSummaries(ctx, db, 50, "alice", "alice", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(mine) != 1 || mine[0].SessionID != "s-alice" {
		t.Fatalf("应只取本人会话: %+v", mine)
	}
	// owner 非空 + 有团队 ⇒ 本人 + 本队共享
	withTeam, err := ListSessionSummaries(ctx, db, 50, "alice", "alice", []string{"team-1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(withTeam) != 2 {
		t.Fatalf("应含本人 + 本队会话: %+v", withTeam)
	}
	// owner 空 ⇒ 全量
	all, err := ListSessionSummaries(ctx, db, 50, "", "alice", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("owner 空应全量: %d", len(all))
	}
}

// 判据 8：链运行摘要（entry=chain ∧ pinned_expert）。
func TestListChainRunSummaries(t *testing.T) {
	db, ctx := repoFixture(t)
	seedSessionRow(t, db, "s-c1", "alice", model.SessionSucceeded, time.Time{})
	seedSessionRow(t, db, "s-c2", "alice", model.SessionSucceeded, time.Time{})
	seedSessionRow(t, db, "s-plain", "alice", model.SessionSucceeded, time.Time{})
	for id, entry := range map[string]string{
		"s-c1": "chain", "s-c2": "chain", "s-plain": "incident",
	} {
		if err := db.Model(&model.Session{}).Where("session_id = ?", id).
			Updates(map[string]any{"entry": entry, "pinned_expert": "workflow/custom/a"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	runs, err := ListChainRunSummaries(ctx, db, "workflow/custom/a", "", "", 50, 0, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 {
		t.Fatalf("应只取 entry=chain 且 slug 匹配者: %+v", runs)
	}
	for _, r := range runs {
		if r.PinnedExpert != "workflow/custom/a" {
			t.Fatalf("slug 过滤越界: %+v", r)
		}
	}
	// 空 slug = 不过滤 slug（仍只取 entry=chain）
	all, err := ListChainRunSummaries(ctx, db, "", "", "", 50, 0, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 {
		t.Fatalf("空 slug 应只按 entry 过滤: %+v", all)
	}
}

// 判据 9：SettleOrphanSteps 收 created + running 两类滞留环节并返回收敛行数。
//
// 口径从「只收 running」放宽到「created + running」（批次五百四十五）：两类残留同源
// ——`created → running` 的启动迁移丢了留下 created 行，`running → 终态` 的收口
// 迁移丢了留下 running 行；只收 running 会让 created 残留永久滞留。
func TestSettleOrphanStepsConvergesCreatedAndRunning(t *testing.T) {
	db, ctx := repoFixture(t)
	seedSessionRow(t, db, "s1", "alice", model.SessionFailed, time.Time{})
	for _, st := range []string{"created", "running", "running", "succeeded", "failed"} {
		if err := db.Create(&model.CaseStep{SessionID: "s1", CaseID: "c", Status: st}).Error; err != nil {
			t.Fatal(err)
		}
	}
	n, err := SettleOrphanSteps(ctx, db, "s1", "会话收敛")
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("应收 3 条滞留环节（1 created + 2 running）: %d", n)
	}
	var stillLive int64
	if err := db.Model(&model.CaseStep{}).
		Where("session_id = ? AND status IN ?", "s1", []string{"created", "running"}).Count(&stillLive).Error; err != nil {
		t.Fatal(err)
	}
	if stillLive != 0 {
		t.Fatalf("不应残留 created/running 环节: %d", stillLive)
	}
	// 已收口的环节不得被改写（原本 succeeded 的那一条必须仍是 succeeded）。
	var succeeded int64
	if err := db.Model(&model.CaseStep{}).
		Where("session_id = ? AND status = ?", "s1", "succeeded").Count(&succeeded).Error; err != nil {
		t.Fatal(err)
	}
	if succeeded != 1 {
		t.Fatalf("原本 succeeded 的环节不应被改写: %d", succeeded)
	}
	// 再次收敛 ⇒ 零行（幂等）。
	n, err = SettleOrphanSteps(ctx, db, "s1", "再收敛")
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("重复收敛应零行: %d", n)
	}
}

// 判据 10：CopyChainResume —— 原会话无锚点 = 无操作；有锚点则整行复制。
func TestCopyChainResumeCopiesOrNoops(t *testing.T) {
	db, ctx := repoFixture(t)
	// 原会话无锚点 ⇒ 无操作，不报错
	if err := CopyChainResume(ctx, db, "s-src", "s-dst"); err != nil {
		t.Fatalf("无锚点应无操作: %v", err)
	}
	dst, err := GetChainResume(ctx, db, "s-dst")
	if err != nil {
		t.Fatal(err)
	}
	if dst != nil {
		t.Fatalf("无锚点不应复制出锚点: %+v", dst)
	}
	// 有锚点 ⇒ 复制
	src := &model.ChainResume{SessionID: "s-src", ChainSlug: "workflow/custom/a", InputSHA: "sha-1"}
	SetChainResumeNodes(src, []ChainResumeNode{{Path: "2", Ref: "k8sgpt", Report: "r"}})
	if err := SaveChainResume(ctx, db, src); err != nil {
		t.Fatal(err)
	}
	if err := CopyChainResume(ctx, db, "s-src", "s-dst"); err != nil {
		t.Fatal(err)
	}
	copied, err := GetChainResume(ctx, db, "s-dst")
	if err != nil {
		t.Fatal(err)
	}
	if copied == nil {
		t.Fatal("锚点应被复制")
	}
	if copied.ChainSlug != "workflow/custom/a" || copied.InputSHA != "sha-1" {
		t.Fatalf("复制应原样带过: %+v", copied)
	}
	if len(ChainResumeNodes(copied)) != 1 {
		t.Fatalf("节点进度应原样带过: %+v", copied)
	}
}

// 判据 11：当日挂团会话计数（今日零点起 ∧ team_id 匹配）。
//
// ⚠️ 本用例**不区分**窗口起点的正确形态（这是有意的，见下）：
// 生产实现用 `time.Now().Local().Truncate(24*time.Hour)` 当「本地零点」，而 Truncate
// 落在**绝对时间**（Go zero time = 公元 1 年 UTC 零点）⇒ 结果是**最近一个 UTC 午夜**
// 按本地时区表达。UTC+8 下窗口起点实为**当地 08:00**（非 00:00），UTC+5:30 下为 05:30。
// 本用例种的两条记录创建于「now」与「昨天」，两种实现下计数相同 ⇒ 不钉死错误语义。
// 缺陷已上报（见交付报告）；生产侧改为 `time.Date(y,m,d,0,0,0,0,time.Local)` 后，
// 建议在此补一条「当地 00:30 创建的会话应计入」的判据把它钉住。
func TestCountSessionsByTeamToday(t *testing.T) {
	db, ctx := repoFixture(t)
	now := time.Now()
	seedSessionRow(t, db, "s-today", "alice", model.SessionSucceeded, now)
	seedSessionRow(t, db, "s-old", "alice", model.SessionSucceeded, now)
	if err := db.Model(&model.Session{}).Where("session_id = ?", "s-today").UpdateColumn("team_id", "team-1").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Session{}).Where("session_id = ?", "s-old").UpdateColumn("team_id", "team-1").Error; err != nil {
		t.Fatal(err)
	}
	// 把 s-old 的创建时间挪到昨天
	yesterday := now.Add(-24 * time.Hour)
	if err := db.Model(&model.Session{}).Where("session_id = ?", "s-old").UpdateColumn("created_at", yesterday).Error; err != nil {
		t.Fatal(err)
	}
	n, err := CountSessionsByTeamToday(ctx, db, "team-1")
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("应只计今日零点后的挂团会话: %d", n)
	}
	other, err := CountSessionsByTeamToday(ctx, db, "team-2")
	if err != nil {
		t.Fatal(err)
	}
	if other != 0 {
		t.Fatalf("换队应为零: %d", other)
	}
}

// 判据 12：同主机近期终态会话的粘性专家。
func TestListRecentHostExperts(t *testing.T) {
	db, ctx := repoFixture(t)
	// 空主机 / 非正 limit ⇒ (nil, nil)
	got, err := ListRecentHostExperts(ctx, db, "", "s-cur", 10)
	if err != nil || got != nil {
		t.Fatalf("空主机应返 (nil, nil): %v %v", got, err)
	}
	got, err = ListRecentHostExperts(ctx, db, "h1", "s-cur", 0)
	if err != nil || got != nil {
		t.Fatalf("非正 limit 应返 (nil, nil): %v %v", got, err)
	}

	seedSessionRow(t, db, "s-cur", "alice", model.SessionSucceeded, time.Now())
	seedSessionRow(t, db, "s-1", "alice", model.SessionSucceeded, time.Now())
	seedSessionRow(t, db, "s-2", "alice", model.SessionFailed, time.Now())
	seedSessionRow(t, db, "s-3", "alice", model.SessionSucceeded, time.Now())
	updates := map[string]map[string]any{
		"s-cur": {"host": "h1", "pinned_expert": "k8sgpt"},
		"s-1":   {"host": "h1", "pinned_expert": "k8sgpt"},
		"s-2":   {"host": "h1", "pinned_expert": "argus"},
		"s-3":   {"host": "h1", "pinned_expert": ""},
	}
	for id, cols := range updates {
		if err := db.Model(&model.Session{}).Where("session_id = ?", id).Updates(cols).Error; err != nil {
			t.Fatal(err)
		}
	}
	experts, err := ListRecentHostExperts(ctx, db, "h1", "s-cur", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(experts) != 1 || experts[0] != "k8sgpt" {
		t.Fatalf("应只取 succeeded ∧ pinned 非空 ∧ 非本会话: %v", experts)
	}
}

// 判据：夹具写入的 updated_at 必须**逐字落库**（不被 GORM 的 autoUpdateTime 覆盖）。
//
// 为什么这条要单独钉：`model.Session.UpdatedAt` 带 `autoUpdateTime` ⇒
// 任何 `Update(...)`（哪怕写的是别的列）都会把 updated_at 覆盖成当前时间。
// 于是「按 updated_at 排相对顺序」的判据全部失效——顺序退化成**插入/更新时刻**，
// 而更新时刻受秒级精度与调度影响 ⇒ 用例 **flaky**（实测 `go test -count=20` 必红：
// 「应按最近更新降序: [10.0.0.2 10.0.0.1]」）。
//
// 本条用**相对断言**（显式值是 3 小时前 ⇒ 若被覆盖成 now 就不满足），
// 避开 SQLite 时间存储精度差异，且**确定性**（不依赖运行时刻）。
func TestSeedSessionRowUpdatedAtIsExact(t *testing.T) {
	db, _ := repoFixture(t)
	base := time.Now().Add(-3 * time.Hour)
	seedSessionRow(t, db, "s-exact", "alice", model.SessionSucceeded, base)
	var got model.Session
	if err := db.Where("session_id = ?", "s-exact").First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if !got.UpdatedAt.Before(time.Now().Add(-time.Hour)) {
		t.Fatalf("显式 updated_at 应逐字落库（未被 autoUpdateTime 覆盖），实际 %v", got.UpdatedAt)
	}
}

// 判据（批六四四）：列表身份位 expert_slug = 最后一个带 agent_slug 的环节（id 序），
// 空 agent_slug 环节（如意图/收尾类）不截胡；无环节会话回落空串（前端回退 host 位）。
func TestListSessionSummariesExpertSlug(t *testing.T) {
	db, ctx := repoFixture(t)
	seedSessionRow(t, db, "s-exp", "alice", model.SessionSucceeded, time.Time{})
	seedSessionRow(t, db, "s-none", "alice", model.SessionSucceeded, time.Time{})
	seedStep(t, db, "s-exp", "specialists/memory-analysis", contract.StatusSucceeded, 1)
	seedStep(t, db, "s-exp", "", contract.StatusSucceeded, 2) // 空 slug 环节不截胡
	seedStep(t, db, "s-exp", "workflow/system-patrol", contract.StatusSucceeded, 3)

	sums, err := ListSessionSummaries(ctx, db, 50, "alice", "alice", nil)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]string{}
	for _, s := range sums {
		byID[s.SessionID] = s.ExpertSlug
	}
	if got := byID["s-exp"]; got != "workflow/system-patrol" {
		t.Fatalf("expert_slug 应取最后带 slug 环节（workflow/system-patrol），got %q", got)
	}
	if got := byID["s-none"]; got != "" {
		t.Fatalf("无环节会话 expert_slug 应为空，got %q", got)
	}
}

// 判据（批六四八未读标记）：Unread=终态 && 游标缺席或游标早于最后内容写；运行中
// 恒 false；viewer 空（匿名面）恒 false；MarkSessionRead 幂等 upsert 后转已读。
func TestListSessionSummariesUnread(t *testing.T) {
	db, ctx := repoFixture(t)
	seedSessionRow(t, db, "s-done", "alice", model.SessionSucceeded, time.Now().Add(-2*time.Hour))
	seedSessionRow(t, db, "s-live", "alice", model.SessionRunning, time.Now().Add(-time.Hour))
	seedSessionRow(t, db, "s-fresh", "alice", model.SessionSucceeded, time.Now())

	// 初始：两个终态全未读（无游标），运行中不挂
	sums, err := ListSessionSummaries(ctx, db, 50, "", "alice", nil)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]bool{}
	for _, s := range sums {
		byID[s.SessionID] = s.Unread
	}
	if !byID["s-done"] || !byID["s-fresh"] {
		t.Fatalf("终态会话应未读: %+v", byID)
	}
	if byID["s-live"] {
		t.Fatalf("运行中会话不应挂未读: %+v", byID)
	}

	// 打开 s-done（游标=现在）→ 已读；s-fresh 的 updated_at（刚写的种子值）晚于游标的
	// 可能性被排除（游标更晚）→ 已读
	if err := MarkSessionRead(ctx, db, "alice", "s-done"); err != nil {
		t.Fatal(err)
	}
	sums, err = ListSessionSummaries(ctx, db, 50, "", "alice", nil)
	if err != nil {
		t.Fatal(err)
	}
	byID = map[string]bool{}
	for _, s := range sums {
		byID[s.SessionID] = s.Unread
	}
	if byID["s-done"] {
		t.Fatal("打开后应转已读")
	}

	// 内容再写（updated_at 前跳晚于游标）→ 重新未读（报告更新等回看语义）
	if err := db.Model(&model.Session{}).Where("session_id = ?", "s-done").
		Update("updated_at", time.Now()).Error; err != nil {
		t.Fatal(err)
	}
	sums, err = ListSessionSummaries(ctx, db, 50, "", "alice", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sums {
		if s.SessionID == "s-done" && !s.Unread {
			t.Fatal("游标后内容再写应重新未读")
		}
	}

	// viewer 空（匿名/鉴权关）：恒不挂未读
	sums, err = ListSessionSummaries(ctx, db, 50, "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sums {
		if s.Unread {
			t.Fatalf("匿名面不应挂未读: %+v", s)
		}
	}

	// 游标 per-user：bob 的视角里 s-done 仍未读（alice 的游标不串）
	sums, err = ListSessionSummaries(ctx, db, 50, "", "bob", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sums {
		if s.SessionID == "s-done" && !s.Unread {
			t.Fatal("他人游标不应替 bob 消未读")
		}
	}
}

// 判据 4b（#29）：未配价调用单独计数（tokens/calls 照常累加，cost_usd 不动）。
func TestAddSessionUnpricedUsageCountsGap(t *testing.T) {
	db, ctx := repoFixture(t)
	seedSessionRow(t, db, "s1", "alice", model.SessionRunning, time.Time{})

	if err := AddSessionUnpricedUsage(ctx, db, "s1", 100, 40); err != nil {
		t.Fatal(err)
	}
	if err := AddSessionUnpricedUsage(ctx, db, "s1", 10, 5); err != nil {
		t.Fatal(err)
	}
	got, err := GetSession(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if got.LLMCalls != 2 || got.PromptTokens != 110 || got.CompletionTokens != 45 {
		t.Fatalf("用量应照常累加: calls=%d p=%d c=%d", got.LLMCalls, got.PromptTokens, got.CompletionTokens)
	}
	if got.CostUSD != 0 {
		t.Fatalf("未配价不应产生金额: %v", got.CostUSD)
	}
	if got.CostUnpricedCalls != 2 {
		t.Fatalf("未配价计数应 +2: %d", got.CostUnpricedCalls)
	}
}
