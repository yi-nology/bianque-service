package repo

// 副作用闸存储（批694）：内核契约套件 `sidetest` 直跑本仓实现（33 条判据）。
//
// 为什么跑套件而不是只跑自己的用例：`sideeffect.Store` 的正确性靠「一次原子操作
// 维持三个判据的联合」（做过没有 / 谁占着 / 第几代令牌），自己写三两条例句只能
// 证明「我以为的行为」；套件把每条真实失效形态固化成子测试（过期接管、假续期、
// 偷令牌冒充、半写意图、未知态硬阻塞、对账占用……），违反哪条就红在哪条。
//
// # 时钟
//
// 套件以 `FakeClock` 注入（`ClockedStore.UseClock`），过期判定必须读它——否则
// 过期场景测的是真实时间，恒不触发，套件退化成一组空断言。本实现满足：
// now() 注入优先，未注入才读存储时钟。
//
// # 并发档
//
// 「一个赢家」类场景靠真并发撞：夹具给**多条连接**（共享缓存内存库），SQLite 的
// 写锁冲突经 busyRetry 整事务重试收敛（重试会重新读取，不会带旧判定重放）。

import (
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/yi-nology/goagent-kernel/sidetest"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// effectDBCounter 内存库名去重计数（子测试名含中文/符号，不能当 DSN 名）。
var effectDBCounter atomic.Int64

// TestEffectStoreContract 宿主实现合规判据（kernel sideeffect.Store）。
func TestEffectStoreContract(t *testing.T) {
	sidetest.Run(t, func(t *testing.T, clock *sidetest.FakeClock) sidetest.ClockedStore {
		t.Helper()
		dsn := fmt.Sprintf("file:effectgate_%d?mode=memory&cache=shared", effectDBCounter.Add(1))
		db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard})
		if err != nil {
			t.Fatalf("开库失败: %v", err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatalf("取底层连接失败: %v", err)
		}
		// 多于一条连接：并发档要真的并发（单连接会把「原子性争论」变成串行排队）。
		sqlDB.SetMaxOpenConns(4)
		t.Cleanup(func() { _ = sqlDB.Close() })
		if err := db.AutoMigrate(&model.EffectAction{}, &model.EffectResource{}); err != nil {
			t.Fatalf("建表失败: %v", err)
		}
		return NewEffectStore(db)
	})
}
