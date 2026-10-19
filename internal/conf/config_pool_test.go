package conf

import (
	"strings"
	"testing"
)

// TestStoragePoolDefaults 连接池缺省必须有界：database/sql 的缺省
// MaxOpenConns=0（不限）——PG 的 max_connections 默认 100 会被故障链并发打满
// → 全站 "too many clients"（生产就绪阻塞项 Top10 #2）。
func TestStoragePoolDefaults(t *testing.T) {
	c := &Config{}
	applyDefaults(c)
	if c.Storage.Pool.MaxOpenConns == nil {
		t.Fatal("缺省未填 max_open_conns")
	}
	if got := *c.Storage.Pool.MaxOpenConns; got != DefaultPoolMaxOpen {
		t.Fatalf("max_open_conns 缺省 = %d, want %d", got, DefaultPoolMaxOpen)
	}
	if got := *c.Storage.Pool.MaxIdleConns; got != DefaultPoolMaxIdle {
		t.Fatalf("max_idle_conns 缺省 = %d, want %d", got, DefaultPoolMaxIdle)
	}
	if got := c.Storage.Pool.ConnMaxLifetime.Std().Minutes(); got != 30 {
		t.Fatalf("conn_max_lifetime 缺省 = %v 分钟, want 30", got)
	}
	// 显式配置不得被缺省覆盖
	c2 := &Config{}
	v := 42
	c2.Storage.Pool.MaxOpenConns = &v
	applyDefaults(c2)
	if got := *c2.Storage.Pool.MaxOpenConns; got != 42 {
		t.Fatalf("显式 max_open_conns 被缺省覆盖: %d", got)
	}
}

// TestStoragePoolValidation 连接池校验：0=不限，生产禁用（拒载不静默）。
func TestStoragePoolValidation(t *testing.T) {
	base := func() *Config {
		c := &Config{}
		c.Storage.Mode = "sqlite"
		applyDefaults(c)
		return c
	}
	t.Run("max_open=0 拒载（0=不限）", func(t *testing.T) {
		c := base()
		v := 0
		c.Storage.Pool.MaxOpenConns = &v
		err := c.validate()
		if err == nil {
			t.Fatal("max_open_conns=0 应拒载（不限连接数=首日事故源）")
		}
		// 精确匹配「0=不限」那条分支——**只查子串 "max_open_conns" 会被另一条
		// 分支误过**（idle>open 分支的错误串里也含这个键名，变异时照样绿）。
		if !strings.Contains(err.Error(), "storage.pool.max_open_conns 非法") {
			t.Fatalf("应命中「0=不限」分支的错误文案，得: %v", err)
		}
	})
	t.Run("max_open 负值拒载", func(t *testing.T) {
		c := base()
		v := -1
		c.Storage.Pool.MaxOpenConns = &v
		if err := c.validate(); err == nil {
			t.Fatal("负值应拒载")
		}
	})
	t.Run("idle > open 拒载（空闲连接白占数据库槽位）", func(t *testing.T) {
		c := base()
		open, idle := 5, 9
		c.Storage.Pool.MaxOpenConns = &open
		c.Storage.Pool.MaxIdleConns = &idle
		err := c.validate()
		if err == nil {
			t.Fatal("idle > open 应拒载")
		}
		if !strings.Contains(err.Error(), "max_idle_conns") {
			t.Fatalf("错误应指明键名，得: %v", err)
		}
	})
	t.Run("合法值通过", func(t *testing.T) {
		c := base()
		open, idle := 20, 5
		c.Storage.Pool.MaxOpenConns = &open
		c.Storage.Pool.MaxIdleConns = &idle
		if err := c.validate(); err != nil {
			t.Fatalf("合法值应通过: %v", err)
		}
	})
}
