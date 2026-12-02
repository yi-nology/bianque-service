// 配置缺省值填充（自 config.go 拆出；applyDefaults 原无文档注释，语义=各段零值回落）。
package conf

import "time"

func applyDefaults(c *Config) {
	if c.Mode == "" {
		c.Mode = "standalone"
	}
	c.Sandbox.applySandboxDefaults()
	if c.Server.Host == "" {
		c.Server.Host = "0.0.0.0"
	}
	if c.Server.Port == 0 {
		c.Server.Port = 8900
	}
	if c.Storage.Mode == "" {
		c.Storage.Mode = "sqlite"
	}
	if c.Storage.SQLite.Path == "" {
		c.Storage.SQLite.Path = "data/bianque.db"
	}
	// 连接池缺省（2026-10-20）：database/sql 的缺省 MaxOpenConns=0（不限）——
	// PG 的 max_connections 默认 100 会被故障链并发打满 → 全站 too many
	// clients（生产就绪阻塞项 Top10 #2，最可能的上线首日事故）。缺省取
	// max_open=10 / max_idle=5：8 副本 × 10 = 80 ≤ PG 100 的 80%，留余量给
	// 运维/监控连接。显式 0 在 validate 里拒载（0=不限，生产禁用）。
	if c.Storage.Pool.MaxOpenConns == nil {
		v := DefaultPoolMaxOpen
		c.Storage.Pool.MaxOpenConns = &v
	}
	if c.Storage.Pool.MaxIdleConns == nil {
		v := DefaultPoolMaxIdle
		c.Storage.Pool.MaxIdleConns = &v
	}
	if c.Storage.Pool.ConnMaxLifetime == 0 {
		c.Storage.Pool.ConnMaxLifetime = Duration(DefaultPoolConnMaxLifetime)
	}
	if c.Experts.Dir == "" {
		c.Experts.Dir = "./experts"
	}
	if c.Credentials.MasterKeyEnv == "" {
		c.Credentials.MasterKeyEnv = "BQ_CREDENTIAL_KEY" // 主密钥 env 缺省名（conf 不反向 import credentials，字面量单源在此）
	}
	if c.LLM.APIKeyEnv == "" {
		c.LLM.APIKeyEnv = "BAILIAN_API_KEY"
	}
	if c.Approval.Timeout == 0 {
		c.Approval.Timeout = Duration(30 * time.Minute)
	}
	if c.Approval.AskUserTimeout == 0 {
		c.Approval.AskUserTimeout = Duration(5 * time.Minute) // ask_user 提问窗（批次二百五十一）
	}
	if c.Approval.FastTrack.Timeout == 0 {
		c.Approval.FastTrack.Timeout = Duration(5 * time.Minute)
	}
	// 缺省值的**唯一写法**在 Config 的归一方法里（policyver 的授权指纹也读它）：
	// 这里只负责就地填值，不复制字面量。
	c.Approval.FastTrack.MaxRisk = c.FastTrackRiskCap()
	c.Approval.DefaultMode = c.ApprovalMode()
	if c.AccessLog.RetentionDays == 0 {
		c.AccessLog.RetentionDays = 30
	}
	// 审计外发缺省（批次二百六十六）：retention_days 不在此补——0=永保留是显式语义，
	// 非未配置；Enable 三态由 AuditOn() 兜底不强写。
	if c.Audit.Forward.PollSeconds == 0 {
		c.Audit.Forward.PollSeconds = 10
	}
	if c.Audit.Forward.BatchSize == 0 {
		c.Audit.Forward.BatchSize = 200
	}
	if c.Audit.Forward.SyslogNetwork == "" {
		c.Audit.Forward.SyslogNetwork = "udp"
	}
	if c.MCP.OutputBudget == 0 {
		c.MCP.OutputBudget = 64 * 1024
	}
	if c.MCP.SpillDir == "" {
		c.MCP.SpillDir = "data/spills"
	}
	if c.MCP.WorkspaceArchiveDir == "" {
		// 缺省**空** = 改动归档能力关闭（不落盘、不报错）——见 conf 注释：
		// 这项能力要显式目录授权，不能靠「配置段存在」隐式激活。
		c.MCP.WorkspaceArchiveDir = ""
	}
	if c.Alert.MergeWindow == 0 {
		c.Alert.MergeWindow = Duration(5 * time.Minute)
	}
	if c.Alert.MergeMax == 0 {
		c.Alert.MergeMax = 10
	}
	if c.Notify.Channel == "" {
		c.Notify.Channel = "wecom"
	}
	if c.Scheduler.MaxDepth == 0 {
		c.Scheduler.MaxDepth = 5
	}
	if c.Scheduler.MaxAutoContinues == nil {
		five := 5
		c.Scheduler.MaxAutoContinues = &five
	}
	if c.Scheduler.ContinuationWallClock == "" {
		c.Scheduler.ContinuationWallClock = "per_turn"
	}
	if c.Scheduler.StepTimeout == 0 {
		c.Scheduler.StepTimeout = Duration(15 * time.Minute)
	}
	// 控制面 leader 门缺省开（三态指针：nil=缺省开，false=全副本都跑=存量语义）。
	if c.Scheduler.ControlPlaneLeader == nil {
		on := true
		c.Scheduler.ControlPlaneLeader = &on
	}
	if c.LLM.Breaker.Trip == 0 {
		c.LLM.Breaker.Trip = 3
	}
	if c.LLM.Breaker.Cooldown == 0 {
		c.LLM.Breaker.Cooldown = Duration(2 * time.Minute)
	}
	if c.Knowledge.Dir == "" {
		c.Knowledge.Dir = "knowledge"
	}
	if c.WebSearch.TopK == 0 {
		c.WebSearch.TopK = 5
	}
	if c.WebSearch.Timeout == 0 {
		c.WebSearch.Timeout = Duration(10 * time.Second)
	}
	if c.Auth.TokenTTL == 0 {
		c.Auth.TokenTTL = Duration(12 * time.Hour)
	}
	if c.Auth.User == "" {
		c.Auth.User = "operator"
	}
	if c.Knowledge.Flywheel == nil {
		t := true
		c.Knowledge.Flywheel = &t
	}
	// 附件面缺省（批次八十三）：总闸缺省开（指针三态同 Flywheel——nil=开，显式 false 保持关）。
	if c.Attachments.Enabled == nil {
		t := true
		c.Attachments.Enabled = &t
	}
	if c.Attachments.MaxFileMB == 0 {
		c.Attachments.MaxFileMB = 10
	}
	if c.Attachments.MaxFilesPerMessage == 0 {
		c.Attachments.MaxFilesPerMessage = 5
	}
	if c.Attachments.InjectMaxKB == 0 {
		c.Attachments.InjectMaxKB = 48
	}
	if c.Attachments.Dir == "" {
		c.Attachments.Dir = "data/attachments"
	}
	if c.Attachments.UnboundRetentionHours == 0 {
		c.Attachments.UnboundRetentionHours = 24
	}
	// 合议层缺省：四链全量（spec 2026-09-15-verdict-judge-design 拍板记录）。
	// Enabled 为指针三态：nil=缺省开（JudgeOn 兜底），yaml 显式 false 保持关闭——
	// 此处不强写，避免覆盖用户显式关闭（e2e A61 回归）。
	// flows 显式空数组=全关（nil 与 [] 的区分靠 yaml 反序列化天然成立）。
	if c.VerdictJudge.Flows == nil {
		c.VerdictJudge.Flows = []string{"fault_chain", "pack_chain", "patrol", "healthcheck"}
	}
	if c.VerdictJudge.MaxArtifacts == 0 {
		c.VerdictJudge.MaxArtifacts = 8
	}
	// 身份守卫缺省（spec 2026-09-15-tool-identity-otel-guard-design 拍板）：
	// 守卫缺省开（Enable 三态，applyDefaults 不强写）；name 错配可自纠→fail_call，
	// checksum 错配内容已污染→abort_step。违规动作词表校验在消费侧（scheduler/runner）。
	if c.IdentityGuard.OnNameMismatch == "" {
		c.IdentityGuard.OnNameMismatch = "fail_call"
	}
	if c.IdentityGuard.OnChecksumMismatch == "" {
		c.IdentityGuard.OnChecksumMismatch = "abort_step"
	}
	if c.OTel.SampleRatio == 0 {
		c.OTel.SampleRatio = 1.0
	}
	if c.OTel.Protocol == "" {
		c.OTel.Protocol = "grpc" // 存量语义（OTLP gRPC）；http=Langfuse/SaaS 形态
	}
	// 定期评测缺省（批次一百八十八 R6c）：interval 缺省 24h（enabled 时才生效——
	// Enabled 缺省关，validate 在 enabled 时校验 set_id）。
	if c.EvalAuto.Interval == 0 {
		c.EvalAuto.Interval = Duration(24 * time.Hour)
	}
	// OTel.Insecure 指针三态：nil 视为 true（内网明文缺省），显式 false 不再被强写回
	//（此前无条件 c.OTel.Insecure = true，yaml 的 insecure 字段是死的）。
}
