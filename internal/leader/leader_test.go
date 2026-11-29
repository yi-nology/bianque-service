package leader

import (
	"context"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.InstanceHeartbeat{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db
}

func beat(t *testing.T, db *gorm.DB, id string, at time.Time) {
	t.Helper()
	if err := repo.BeatInstance(context.Background(), db, id, at); err != nil {
		t.Fatalf("心跳打点失败 id=%s: %v", id, err)
	}
}

// 单副本（standalone 形态）：自己就是 leader。
func TestSingleInstanceIsLeader(t *testing.T) {
	db := testDB(t)
	g := New(db, "only", 0)
	if !g.IsLeader(context.Background()) {
		t.Fatal("单副本应自任 leader")
	}
}

// 多副本：字典序最小者当 leader，其余不当。
func TestLowestInstanceIDWins(t *testing.T) {
	db := testDB(t)
	now := time.Now()
	beat(t, db, "b-node", now)
	beat(t, db, "a-node", now)
	beat(t, db, "c-node", now)

	if !New(db, "a-node", 0).IsLeader(context.Background()) {
		t.Fatal("a-node 应为 leader")
	}
	for _, id := range []string{"b-node", "c-node"} {
		if New(db, id, 0).IsLeader(context.Background()) {
			t.Fatalf("%s 不应自任 leader", id)
		}
	}
}

// 心跳过期者出局：leader 掉线后由下一候选上位（切主）。
func TestStaleLeaderIsSkipped(t *testing.T) {
	db := testDB(t)
	now := time.Now()
	beat(t, db, "a-node", now.Add(-2*time.Minute)) // 超过 TTL
	beat(t, db, "b-node", now)

	if !New(db, "b-node", time.Minute).IsLeader(context.Background()) {
		t.Fatal("心跳过期的 a-node 应出局，b-node 上位")
	}
	if New(db, "a-node", time.Minute).IsLeader(context.Background()) {
		t.Fatal("心跳过期的 a-node 不该自任 leader")
	}
}

// 失败开放：心跳表读不到 → 自任 leader（控制面静默停摆比多跑更危险）。
func TestFailOpenWhenTableUnreadable(t *testing.T) {
	// 未迁移心跳表的库 → 读表报错 → 失败开放。
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("打开内存库失败: %v", err)
	}
	g := New(db, "any", 0)
	if !g.IsLeader(context.Background()) {
		t.Fatal("读不到心跳表应失败开放（自任 leader）")
	}
}

// 失败开放：心跳表可读但全员过期 → 仍自任 leader（无存活候选时不能没人干活）。
func TestFailOpenWhenNoLiveCandidate(t *testing.T) {
	db := testDB(t)
	beat(t, db, "a-node", time.Now().Add(-2*time.Hour))
	g := New(db, "b-node", time.Minute)
	if !g.IsLeader(context.Background()) {
		t.Fatal("无存活候选应失败开放")
	}
}

// 新副本在首次心跳落库前不抢 leader（多副本时由既有 leader 顶着）。
func TestNewInstanceDoesNotStealLeadership(t *testing.T) {
	db := testDB(t)
	beat(t, db, "z-node", time.Now()) // 另一个更「小」的存活实例
	g := New(db, "m-node", 0)         // 自己心跳还没落库
	if g.IsLeader(context.Background()) {
		t.Fatal("z-node 存活时应由它当 leader")
	}
}

// AllowAll：配置关闭 leader 门时的存量语义（恒 leader）。
func TestAllowAllIsAlwaysLeader(t *testing.T) {
	if !AllowAll().IsLeader(context.Background()) {
		t.Fatal("AllowAll 应恒为 leader")
	}
}

// 缓存窗口：连续两次查询不重复打 DB（选主是低频决策，控制面循环每拍问一次）。
func TestResolveCachesWithinWindow(t *testing.T) {
	db := testDB(t)
	beat(t, db, "a-node", time.Now())
	g := New(db, "a-node", 0)
	ctx := context.Background()
	first, ok := g.resolve(ctx)
	if !ok || first != "a-node" {
		t.Fatalf("首次解析应得 a-node，得到 (%q,%v)", first, ok)
	}
	// 改表不改结论（缓存窗口内）——窗口过后才生效。
	beat(t, db, "b-node", time.Now())
	got, _ := g.resolve(ctx)
	if got != "a-node" {
		t.Fatalf("缓存窗口内结论应不变，得到 %q", got)
	}
	g.mu.Lock()
	g.cachedAt = time.Now().Add(-2 * cacheTTL) // 强制过期
	g.mu.Unlock()
	got, _ = g.resolve(ctx)
	if got != "a-node" {
		t.Fatalf("a-node 字典序更小，仍应是 leader，得到 %q", got)
	}
}
