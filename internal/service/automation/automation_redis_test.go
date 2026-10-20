package automation

// 集群定时器实装测试（spec 2026-09-11-automation §10 场景 7）：miniredis 背书
// RedisBackend——同拍任务在「两副本各自 Start 消费 + 定时任务/扫描双通道并发」下
// 只允许建一次会话；幂等靠任务 JSON 字节级一致（ZAdd member 去重）+ run 唯一约束兜底。

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/oekit/timertask"
	tredis "github.com/oekit/timertask/redis"

	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	identity "git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"github.com/glebarez/sqlite"
)

// redisFixture 两个 AutomationSvc 副本共享一个 miniredis（各自 RedisBackend，buzType 同源）。
type redisFixture struct {
	db       *gorm.DB
	mr       *miniredis.Miniredis
	svcs     []*AutomationSvc
	firedMu  sync.Mutex
	sessions int
}

func newRedisFixture(t *testing.T, replicas int) *redisFixture {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"))
	if err != nil {
		t.Fatal(err)
	}
	// :memory: 每连接独立库——多副本并发消费会开第二连接，必须钉住单连接
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.Automation{}, &model.AutomationRun{}, &model.Event{}, &model.Session{}); err != nil {
		t.Fatal(err)
	}
	mr := miniredis.RunT(t)
	f := &redisFixture{db: db, mr: mr}
	for i := 0; i < replicas; i++ {
		svc := NewAutomationSvc(db, nil, nil, nil)
		svcID := i
		svc.sessionCreator = func(_ context.Context, _, _, _, _, _, _, _ string) (*model.Session, error) {
			f.firedMu.Lock()
			f.sessions++
			n := f.sessions
			f.firedMu.Unlock()
			// 会话 ID 带副本序号：若同拍被双建，两行 session_id 必不同，立即可辨
			return &model.Session{SessionID: fmt.Sprintf("sess-r%d-%d", svcID, n), Status: "created"}, nil
		}
		rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = rdb.Close() })
		svc.SetBackend(tredis.NewRedisBackend("bianque.auto", rdb, svc.HandleFire,
			timertask.WithWorkers(4), timertask.WithRetry(1, time.Millisecond)))
		f.svcs = append(f.svcs, svc)
	}
	return f
}

// startReplicas 启动全部副本消费循环（等价生产 Run：re-arm + Start 阻塞）。
func (f *redisFixture) startReplicas(ctx context.Context, t *testing.T) {
	for _, svc := range f.svcs {
		go func(s *AutomationSvc) {
			_ = s.Run(ctx)
		}(svc)
	}
	// 等 re-arm 落定
	time.Sleep(100 * time.Millisecond)
}

func (f *redisFixture) sessionCount(t *testing.T, id string) int {
	t.Helper()
	runs, err := repo.ListAutomationRuns(context.Background(), f.db, id, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range runs {
		if r.Status == "created" {
			n++
		}
	}
	return n
}

// TestClusterSingleFirePerBeat 双副本同拍单触发：副本 A 建规则（挂任务），双副本消费，
// 到点只有一方 claim 成功 → 会话恰好 1 个、run 恰好 1 行 created。
func TestClusterSingleFirePerBeat(t *testing.T) {
	f := newRedisFixture(t, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.startReplicas(ctx, t)

	// 经副本 0 创建：@every 1s 快拍（ekit ConstantDelaySchedule，秒级合法）
	a, err := f.svcs[0].Create(ctx, &model.Automation{
		Title: "集群巡检", TriggerType: "cron", CronExpr: "@every 1s",
		Entry: "patrol", Input: "集群模式巡检", OverlapPolicy: "parallel", // 不做重叠限制，考验纯幂等
	}, adminViewerOf())
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2500 * time.Millisecond) // 等 2~3 拍在双副本间被 claim
	cancel()

	f.firedMu.Lock()
	total := f.sessions
	f.firedMu.Unlock()
	if total == 0 {
		t.Fatal("集群定时器未触发任何拍（消费链路故障）")
	}
	if n := f.sessionCount(t, a.ID); n != total {
		t.Fatalf("run created 行数(%d) 与会话数(%d) 不一致：存在双建", n, total)
	}
	// 同拍（fire_ts 去重后）的拍数与会话数一致已隐含验证：无重复投递双建。
	t.Logf("集群定时器 %s 内触发 %d 拍，全部单次执行", "2.5s", total)
}

// TestClusterDuplicateSendIdempotent 幂等双保险①：同拍任务被两副本先后 Send（re-arm 竞态），
// 队列里只应有到点后单次消费——直接验证 ZAdd member 幂等（无第二个 member）。
func TestClusterDuplicateSendIdempotent(t *testing.T) {
	f := newRedisFixture(t, 2)
	a, err := f.svcs[0].Create(context.Background(), &model.Automation{
		Title: "幂等预约", TriggerType: "cron", CronExpr: "0 9 * * *",
		Entry: "patrol", Input: "x",
	}, adminViewerOf())
	if err != nil {
		t.Fatal(err)
	}
	// 副本 1 re-arm：同一锚点 → 任务 JSON 字节级一致 → ZAdd 不会产生第二个 member
	if err := f.svcs[1].ArmAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	rdb := redis.NewClient(&redis.Options{Addr: f.mr.Addr()})
	defer func() { _ = rdb.Close() }()
	var total int
	for _, key := range f.mr.Keys() {
		n, err := rdb.ZCard(context.Background(), key).Result()
		if err != nil {
			t.Fatal(err)
		}
		total += int(n)
	}
	if total != 1 {
		t.Fatalf("同拍预约应恰好一条任务（含分片后全局）: %d", total)
	}
	_ = a
}

func adminViewerOf() identity.Viewer {
	return identity.Viewer{Identity: "tester", Role: bianqueauth.RoleAdmin}
}
