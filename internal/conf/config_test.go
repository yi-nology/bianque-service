package conf

import (
	"strings"
	"testing"
	"time"
)

// validConfig 返回一份能通过 validate 的 standalone 基线配置。
func validConfig() *Config {
	c := &Config{}
	c.Mode = "standalone"
	c.Storage.Mode = "sqlite"
	c.Auth.Enabled = false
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
		{"auth 开启缺 jwt_secret", func(c *Config) { c.Auth.Enabled = true }, "jwt_secret"},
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

// TestValidateClusterOK cluster 合法组合通过（PG+Redis+secret 齐）。
func TestValidateClusterOK(t *testing.T) {
	c := validConfig()
	c.Mode = "cluster"
	c.Storage.Mode = "postgres"
	c.Storage.Postgres.DSN = "postgres://u:p@h/db"
	c.Redis.Addr = "127.0.0.1:6379"
	c.Approval.Secret = "shared-secret"
	if err := c.validate(); err != nil {
		t.Fatalf("cluster 合法配置应通过: %v", err)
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
