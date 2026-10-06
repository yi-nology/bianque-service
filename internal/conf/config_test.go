package conf

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// validConfig 返回一份能通过 validate 的 standalone 基线配置。
func validConfig() *Config {
	c := &Config{}
	c.Mode = "standalone"
	c.Storage.Mode = "sqlite"
	// 显式关鉴权（2026-09-22 安全批：Auth.Enabled 三态，nil=缺省 true 且 standalone
	// 缺 jwt_secret 不再拒启——run.go 随机密钥兜底）
	off := false
	c.Auth.Enabled = &off
	return c
}

// TestValidateStandaloneOK 基线通过。
func TestValidateStandaloneOK(t *testing.T) {
	if err := validConfig().validate(); err != nil {
		t.Fatalf("基线配置应通过: %v", err)
	}
}

// TestValidateRejections 非法组合逐条拒绝（错误信息含关键字段名，便于定位）。
func TestValidateRejections(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*Config)
		wantMsg string
	}{
		{"mode 非法", func(c *Config) { c.Mode = "ha" }, "mode 非法"},
		{"storage.mode 非法", func(c *Config) { c.Storage.Mode = "mysql" }, "storage.mode 非法"},
		{"cluster 鉴权开启缺 jwt_secret", func(c *Config) {
			c.Mode = "cluster"
			c.Storage.Mode = "postgres"
			c.Storage.Postgres.DSN = "postgres://u:p@h/db"
			c.Redis.Addr = "127.0.0.1:6379"
			c.Approval.Secret = "s"
			on := true
			c.Auth.Enabled = &on // standalone 缺密钥已放行（随机兜底），cluster 仍必须共享
		}, "jwt_secret"},
		{"postgres 缺 dsn", func(c *Config) {
			c.Storage.Mode = "postgres"
		}, "dsn"},
		{"cluster 缺 postgres", func(c *Config) {
			c.Mode = "cluster"
			c.Redis.Addr = "127.0.0.1:6379"
			c.Approval.Secret = "s"
		}, "postgres"},
		{"cluster 缺 redis", func(c *Config) {
			c.Mode = "cluster"
			c.Storage.Mode = "postgres"
			c.Storage.Postgres.DSN = "postgres://u:p@h/db"
			c.Approval.Secret = "s"
		}, "redis"},
		{"cluster 缺 approval.secret", func(c *Config) {
			c.Mode = "cluster"
			c.Storage.Mode = "postgres"
			c.Storage.Postgres.DSN = "postgres://u:p@h/db"
			c.Redis.Addr = "127.0.0.1:6379"
		}, "approval.secret"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := validConfig()
			tc.mutate(c)
			err := c.validate()
			if err == nil {
				t.Fatalf("应拒绝")
			}
			if !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("错误应含 %q, got %v", tc.wantMsg, err)
			}
		})
	}
}

// TestValidateClusterOK cluster 合法组合通过（PG+Redis+secret+凭证主密钥齐）。
func TestValidateClusterOK(t *testing.T) {
	t.Setenv("BQ_CREDENTIAL_KEY", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	c := validConfig()
	c.Mode = "cluster"
	c.Storage.Mode = "postgres"
	c.Storage.Postgres.DSN = "postgres://u:p@h/db"
	c.Redis.Addr = "127.0.0.1:6379"
	c.Approval.Secret = "shared-secret"
	on, secret := true, "cluster-jwt-secret"
	c.Auth.Enabled, c.Auth.JWTSecret = &on, secret
	if err := c.validate(); err != nil {
		t.Fatalf("cluster 合法配置应通过: %v", err)
	}
	// standalone 缺 jwt_secret 放行（随机兜底，见 run.go）
	c2 := validConfig()
	c2.Auth.Enabled = &on
	if err := c2.validate(); err != nil {
		t.Fatalf("standalone 鉴权开启缺密钥应放行（随机兜底）: %v", err)
	}
}

// TestValidateClusterRequiresMasterKey cluster 缺凭证主密钥必须拒绝启动：bq_credential
// 全副本共享而主密钥缺省落各主机本地文件，静默分叉会让跨副本凭证「解密失败」。
func TestValidateClusterRequiresMasterKey(t *testing.T) {
	t.Setenv("BQ_CREDENTIAL_KEY", "")
	c := validConfig()
	c.Mode = "cluster"
	c.Storage.Mode = "postgres"
	c.Storage.Postgres.DSN = "postgres://u:p@h/db"
	c.Redis.Addr = "127.0.0.1:6379"
	c.Approval.Secret = "shared-secret"
	if err := c.validate(); err == nil {
		t.Fatal("cluster 缺凭证主密钥应拒绝启动")
	}
}

// TestApplyEnvOverrides 敏感项环境覆盖优先于 yaml 值。
func TestApplyEnvOverrides(t *testing.T) {
	t.Setenv("BQ_APPROVAL_SECRET", "env-secret")
	t.Setenv("BQ_PG_DSN", "postgres://env:env@h/db")
	t.Setenv("BQ_JWT_SECRET", "env-jwt")
	t.Setenv("BQ_NATS_URL", "nats://env:4222")
	t.Setenv("BQ_SERVER_PORT", "19000")

	c := &Config{}
	c.Approval.Timeout = Duration(time.Minute)
	c.Storage.Postgres.DSN = "postgres://yaml:yaml@h/db"
	c.Auth.JWTSecret = "yaml-jwt"
	c.NATS.URL = "nats://yaml:4222"
	c.Server.Port = 8900
	applyEnvOverrides(c)

	if c.Approval.Secret != "env-secret" {
		t.Fatalf("approval.secret 应被 env 覆盖, got %q", c.Approval.Secret)
	}
	if c.Storage.Postgres.DSN != "postgres://env:env@h/db" {
		t.Fatalf("pg dsn 应被 env 覆盖, got %q", c.Storage.Postgres.DSN)
	}
	if c.Auth.JWTSecret != "env-jwt" {
		t.Fatalf("jwt_secret 应被 env 覆盖, got %q", c.Auth.JWTSecret)
	}
	if c.NATS.URL != "nats://env:4222" {
		t.Fatalf("nats url 应被 env 覆盖, got %q", c.NATS.URL)
	}
	if c.Server.Port != 19000 {
		t.Fatalf("server.port 应被 BQ_SERVER_PORT 覆盖, got %d", c.Server.Port)
	}

	// env 未设置时保留 yaml 值
	t.Setenv("BQ_APPROVAL_SECRET", "")
	c2 := &Config{}
	applyEnvOverrides(c2)
	if c2.Approval.Secret != "" {
		t.Fatalf("env 空值不应覆盖, got %q", c2.Approval.Secret)
	}
}

func TestVerdictJudgeDefaults(t *testing.T) {
	cfg := &Config{}
	applyDefaults(cfg)
	if !cfg.VerdictJudge.JudgeOn() {
		t.Fatal("合议层缺省应开启（2026-09-15 拍板）")
	}
	want := []string{"fault_chain", "pack_chain", "patrol", "healthcheck"}
	if !slices.Equal(cfg.VerdictJudge.Flows, want) {
		t.Fatalf("flows 缺省应四链全开, got %v", cfg.VerdictJudge.Flows)
	}
	if cfg.VerdictJudge.MaxArtifacts != 8 {
		t.Fatalf("max_artifacts 缺省应为 8, got %d", cfg.VerdictJudge.MaxArtifacts)
	}
}

// TestVerdictJudgeExplicitOff 用户显式 enabled=false 必须生效（e2e A61 回归钉死）：
// Enabled 为指针三态，applyDefaults 不得把显式 false 强写回 true。
func TestVerdictJudgeExplicitOff(t *testing.T) {
	f := false
	cfg := &Config{VerdictJudge: VerdictJudgeConfig{Enabled: &f}}
	applyDefaults(cfg)
	if cfg.VerdictJudge.JudgeOn() {
		t.Fatal("显式 enabled=false 经 applyDefaults 后必须保持关闭")
	}
	if !slices.Equal(cfg.VerdictJudge.Flows, []string{"fault_chain", "pack_chain", "patrol", "healthcheck"}) {
		t.Fatalf("总开关关闭不应影响 flows 缺省补齐, got %v", cfg.VerdictJudge.Flows)
	}
}

// TestIdentityGuardDefaults 身份守卫缺省值（spec 2026-09-15-tool-identity-otel-guard-design 拍板）：
// 守卫缺省开、name→fail_call、checksum→abort_step；显式 enable=false 必须保持关闭。
func TestIdentityGuardDefaults(t *testing.T) {
	cfg := validConfig()
	applyDefaults(cfg)
	if !cfg.GuardOn() {
		t.Fatal("守卫缺省应开启")
	}
	if cfg.IdentityGuard.OnNameMismatch != "fail_call" || cfg.IdentityGuard.OnChecksumMismatch != "abort_step" {
		t.Fatalf("违规分级缺省不符: %+v", cfg.IdentityGuard)
	}

	f := false
	off := validConfig()
	off.IdentityGuard.Enable = &f
	applyDefaults(off)
	if off.GuardOn() {
		t.Fatal("显式 enable=false 必须保持关闭")
	}
	if off.OTel.SampleRatio != 1.0 {
		t.Fatalf("OTel sample_ratio 缺省应为 1.0, got %v", off.OTel.SampleRatio)
	}
}

// TestIdentitySurfaceDefaults 身份面缺省值与显式覆盖（spec 2026-09-21-identity-isolation-accesslog）：
// 隔离缺省开/显式可关；匿名配额缺省 5/30、显式 0=关；user 配额缺省不限；注册限频缺省 5。
func TestIdentitySurfaceDefaults(t *testing.T) {
	cfg := validConfig()
	applyDefaults(cfg)
	if !cfg.IsolationEnabled() {
		t.Fatal("隔离缺省应开启")
	}
	if cfg.AnonDailyQuota() != 5 || cfg.AnonIPQuota() != 30 {
		t.Fatalf("匿名配额缺省应 5/30, got %d/%d", cfg.AnonDailyQuota(), cfg.AnonIPQuota())
	}
	if cfg.UserDailyQuota() != 0 {
		t.Fatalf("user 配额缺省应不限, got %d", cfg.UserDailyQuota())
	}
	if cfg.RegIPDailyQuota() != 5 {
		t.Fatalf("注册限频缺省应 5, got %d", cfg.RegIPDailyQuota())
	}
	if !cfg.AccessLogOn() || cfg.AccessLog.RetentionDays != 30 {
		t.Fatalf("行为日志缺省应开/保留 30 天: %v %d", cfg.AccessLogOn(), cfg.AccessLog.RetentionDays)
	}

	// 显式三态覆盖：隔离关、配额 0=关、env 覆盖 admin 播种。
	f := false
	zero := 0
	cfg2 := validConfig()
	cfg2.Auth.Isolation = &f
	cfg2.Auth.AnonQuota.DailyQuestions = &zero
	cfg2.Auth.UserQuota.Daily = &zero
	if cfg2.IsolationEnabled() {
		t.Fatal("显式 isolation=false 必须保持关闭")
	}
	if cfg2.AnonDailyQuota() != 0 {
		t.Fatal("显式 daily_questions=0 必须保持关闭")
	}

	t.Setenv("BQ_ADMIN_USER", "boss")
	t.Setenv("BQ_ADMIN_PASSWORD", "secret123")
	t.Setenv("BQ_AUTH_ISOLATION", "false")
	c3 := &Config{}
	applyEnvOverrides(c3)
	if c3.Auth.AdminUser != "boss" || c3.Auth.AdminPassword != "secret123" {
		t.Fatalf("admin 播种 env 覆盖失效: %q/%q", c3.Auth.AdminUser, c3.Auth.AdminPassword)
	}
	if c3.IsolationEnabled() {
		t.Fatal("BQ_AUTH_ISOLATION=false 应关闭隔离")
	}
}

// expandOTelHeaders 环境引用展开（批次一百八十八 R6b）：空展开剔除+WARN、非 $ 值原样。
func TestExpandOTelHeaders(t *testing.T) {
	t.Setenv("BQ_TEST_LF_BASIC", "pk:sk-test")
	c := &Config{}
	c.OTel.Headers = map[string]string{
		"Authorization": "Basic ${BQ_TEST_LF_BASIC}",
		"X-Empty":       "$BQ_TEST_UNSET_VAR_XYZ",
		"X-Literal":     "plain-value",
	}
	expandOTelHeaders(c)
	if got := c.OTel.Headers["Authorization"]; got != "Basic pk:sk-test" {
		t.Fatalf("引用未展开: %q", got)
	}
	if _, ok := c.OTel.Headers["X-Empty"]; ok {
		t.Fatal("空展开头应被剔除")
	}
	if c.OTel.Headers["X-Literal"] != "plain-value" {
		t.Fatal("字面值不应改动")
	}
}
