// Package leader 控制面 leader 门：多副本部署下只让一个副本跑「控制面」后台循环。
//
// # 为什么需要
//
// 集群部署时每个副本都会起全套后台循环（审批到期清扫、事件保留清扫、审计外发、
// 知识飞轮、定期在线评测）。这些作业是**全局的**——对同一份库做同一件事——
// 多副本各跑一份 = 重复清扫、重复外发、重复评测（在线评测还直接烧 LLM 钱）。
//
// 而 SSE 的 event-tail **不是**这类作业：它是**每副本的本地补灌桥**
// （eventbus.Hub 是进程内内存结构，他副本的事件靠本副本 tail DB 再灌进本地 Hub，
// 见 background.go 的 event-tail 段）。把它门控成「只有 leader 跑」会让
// 非 leader 副本的 SSE 客户端**永远收不到他副本产生的事件**——门控清单必须
// 区分「全局作业」与「每副本作业」。
//
// # 选主口径（确定性 · 无协调 · 复用既有心跳表）
//
//	候选集 = 心跳新鲜的实例（now - last_beat <= TTL）∪{本副本}
//	leader = 候选集里 instance_id 字典序最小者
//
// 全部副本独立算出同一个 leader → 不需要互斥锁、不需要新增表、不需要网络协调。
// 复用 bq_instance_heartbeat（批次一百三十三的实例存活租约），**不新增状态面**。
//
// # 失败开放（fail-open）
//
// 心跳表读不到 / 无候选 → 本副本自任 leader。理由：控制面作业是**幂等**的，
// 多跑只是浪费；控制面**静默停摆**不可恢复（审计不外发、事件不清理、评测不跑）——
// 后者更危险。宁可多跑，不可不跑。
//
// # 切主
//
// leader 心跳停更超过 TTL（缺省 60s，与 conf cluster.lease_ttl 同值）→ 下一候选上位。
// 故障转移延迟上界 = TTL + 缓存窗口（见 cacheTTL）。
package leader

import (
	"context"
	"slices"
	"sync"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

const (
	// DefaultTTL 缺省存活判据（与 conf cluster.lease_ttl 缺省同值：
	// 候选集 = 心跳在 TTL 内的实例）。
	DefaultTTL = 60 * time.Second

	// cacheTTL 选主结果缓存窗口。
	//
	// 选主是**低频决策**，但控制面循环每拍问一次（approval-sweep 1s 一拍）——
	// 不缓存就是每拍一次 DB 读。窗口长度相对 TTL 可忽略（切主延迟上界 =
	// TTL + cacheTTL），而 TTL 本身已是 60s 量级。
	cacheTTL = 2 * time.Second
)

// Gate 控制面 leader 门（并发安全）。
type Gate struct {
	db         *gorm.DB
	instanceID string
	ttl        time.Duration

	mu       sync.Mutex
	cachedAt time.Time
	leader   string
	haveRes  bool // false = 读不到心跳表 → 失败开放（自任 leader）
}

// New 构造（ttl<=0 → DefaultTTL）。
func New(db *gorm.DB, instanceID string, ttl time.Duration) *Gate {
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	return &Gate{db: db, instanceID: instanceID, ttl: ttl}
}

// AllowAll 返回一个恒为 leader 的门（配置关闭 leader 门时的存量语义：
// 全副本都跑控制面作业）。
func AllowAll() *Gate { return &Gate{leader: "", haveRes: true, ttl: DefaultTTL} }

// IsLeader 本副本当前是否持有控制面 leader 身份。
func (g *Gate) IsLeader(ctx context.Context) bool {
	leader, ok := g.resolve(ctx)
	if !ok {
		return true // 失败开放：读不到心跳表 → 自任 leader
	}
	return leader == g.instanceID
}

// LeaderID 当前算出的 leader 实例 ID（空串 = 读不到心跳表，调用方按失败开放处理）。
func (g *Gate) LeaderID(ctx context.Context) string {
	leader, _ := g.resolve(ctx)
	return leader
}

// resolve 解析当前 leader（带短缓存）。返回 (leaderID, ok)；ok=false = 无有效候选
// （心跳表读不到或全员心跳过期）→ 失败开放。
func (g *Gate) resolve(ctx context.Context) (string, bool) {
	if g.db == nil {
		return "", false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.cachedAt.IsZero() && time.Since(g.cachedAt) < cacheTTL {
		return g.leader, g.haveRes
	}
	leader, ok := g.compute(ctx)
	g.cachedAt = time.Now()
	g.leader, g.haveRes = leader, ok
	return leader, ok
}

// compute 算 leader：候选集 = 心跳新鲜的实例，取 instance_id 字典序最小者。
//
// 候选集**只含心跳新鲜者**——心跳已过期者出局（否则它会与真 leader 双头：
// 它的心跳停更恰恰说明它与库的连通性出了问题，此时它没有资格抢占控制面）。
// 候选集为空（无行 / 全员过期）→ 失败开放（见包注释）。
//
// 新起的副本在首次心跳落库前不在候选集里：单副本时因候选集为空而失败开放 → 自任
// leader（不空窗）；多副本时由既有 leader 顶着（正确——不该抢）。
func (g *Gate) compute(ctx context.Context) (string, bool) {
	beats, err := repo.ListInstanceBeats(ctx, g.db)
	if err != nil {
		return "", false
	}
	now := time.Now()
	cands := make([]string, 0, len(beats))
	for id, beat := range beats {
		if now.Sub(beat) <= g.ttl {
			cands = append(cands, id)
		}
	}
	if len(cands) == 0 {
		return "", false
	}
	slices.Sort(cands)
	return cands[0], true
}
