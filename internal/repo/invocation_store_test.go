package repo

// 工具调用账本存储（批691）：内核契约套件 `invocationtest` 直跑本仓实现。
//
// # 为什么跑契约套件而不是只跑自己的用例
//
// 账本契约的判据面（身份不可变/状态机/迁移原子性/会话隔离/序号顺序）是 kernel
// 定的；自己写三两条例句只能证明「我以为的行为」，套件证明「契约要求的行为」。
// 内核后续给契约加判据，这里**不改用例也会红**——这正是接入套件的意义（与
// sidetest/boardtest 同一范式）。
//
// # 并发档的意义
//
// 套件的「并发推进只有一个赢家」在小并发下撞不出来：两个执行者同时推进同一条
// 账目，串行跑永远看不出问题。因此夹具给**多条连接**（共享缓存内存库），让两
// 条推进真的并发落到 SQLite 上——非原子实现（读-判-写三步）会双赢家，红。
//
// SQLite 单写者 ⇒ 写事务经 busyRetry 退避收敛；这不是放宽判据，而是 SQLite 的
// 现实形态（PG 侧行锁天然不撞该错误）。

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/yi-nology/goagent-kernel/invocation"
	"github.com/yi-nology/goagent-kernel/invocation/invocationtest"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// invocationDBCounter 内存库名去重计数（子测试名带中文与斜杠，不能当 DSN 名）。
var invocationDBCounter atomic.Int64

// invocationStoreFixture 独立内存库 + 本仓实现（每个子测试一份，互不污染）。
func invocationStoreFixture(t *testing.T) (*InvocationStore, *gorm.DB) {
	t.Helper()
	dsn := fmt.Sprintf("file:invocation_%d?mode=memory&cache=shared", invocationDBCounter.Add(1))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("开库失败: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("取底层连接失败: %v", err)
	}
	// 多于一条连接：并发档要真的并发（单连接会把「原子性争论」变成串行排队，
	// 套件仍绿但什么都没证明）。
	sqlDB.SetMaxOpenConns(4)
	if err := db.AutoMigrate(&model.Invocation{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	return NewInvocationStore(db), db
}

// TestInvocationStoreContract 宿主实现合规判据（kernel invocation.Store）。
func TestInvocationStoreContract(t *testing.T) {
	invocationtest.Run(t, func(t *testing.T) invocation.Store {
		st, _ := invocationStoreFixture(t)
		return st
	})
}

// TestInvocationStoreIdentityUnique 身份唯一约束在库侧真的生效。
//
// 为什么单列一条：`Plan` 的幂等实现是「INSERT ... ON CONFLICT DO NOTHING」——
// 这条语句**依赖唯一索引**才判得出「同一条账目」。索引若因模型标签写错没建出来，
// Plan 会静默插入第二行（同身份重放不报错 ⇒ 契约套件的幂等用例也发现不了），
// 而 List/恢复面会看到两次调用。这里直接钉「同身份两次落账 ⇒ 库中恰一行」。
func TestInvocationStoreIdentityUnique(t *testing.T) {
	st, db := invocationStoreFixture(t)
	ctx := context.Background()
	e := invocation.Entry{
		SessionID:  "sess-u",
		CallID:     "call-u",
		Tool:       "tool-u",
		ArgsDigest: invocation.Digest([]byte(`{"k":1}`)),
		Args:       []byte(`{"k":1}`),
		State:      invocation.StatePlanned,
	}
	if err := st.Plan(ctx, e); err != nil {
		t.Fatalf("首次落账失败: %v", err)
	}
	if err := st.Plan(ctx, e); err != nil {
		t.Fatalf("同身份重放应幂等: %v", err)
	}
	var n int64
	if err := db.Model(&model.Invocation{}).
		Where("session_id = ? AND call_id = ?", e.SessionID, e.CallID).
		Count(&n).Error; err != nil {
		t.Fatalf("计数失败: %v", err)
	}
	if n != 1 {
		t.Fatalf("同身份两次落账后库中应恰一行，got %d（唯一索引缺失 ⇒ Plan 静默重复插入）", n)
	}
	// 异身份（同 (会话, 调用) 不同参数摘要）必须被判成另一个动作。
	bad := e
	bad.ArgsDigest = invocation.Digest([]byte(`{"k":2}`))
	bad.Args = []byte(`{"k":2}`)
	if err := st.Plan(ctx, bad); err == nil {
		t.Fatal("同 (会话, 调用) 异身份应报 ErrIdentityConflict")
	}
}
