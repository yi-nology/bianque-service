package bianque

// 快照端点的**成本判据**（P2 硬验收之一）：首屏不该读事件行。
//
// 为什么单独成文件：其它用例证明「快照给了什么」，本文件证明「快照**没读**什么」。
// 设计稿 §10-P2 的硬指标是「首屏 REST 事件数 ≤500」，而事件条数取决于前端翻页策略；
// 真正的地基是——**快照端点读出的数据量与历史规模无关**（session/steps/approvals 都是
// 关系型事实，游标是单列聚合 MAX(id)）。前端因此不需要历史事件回放就能渲染首屏。
//
// **判据量什么**（2026-11-08 实弹修正）：第一版写成「命中 bq_event 的 SQL 条数应为 0」，
// 一跑就红——因为游标 `SELECT MAX(id) FROM bq_event WHERE session_id=?` 的文本里也有
// bq_event。**「发了一条 SQL」与「读了一批事件行」不是同一件事**，那个判据量错了维度，
// 它红起来也证明不了成本问题（假红）。
// 直接度量是 gorm Trace 报告的**返回行数**（`RowsAffected`）：单列聚合经 `Row()` 取
// 不附着行数（-1，不计），行式读取按实际条数计。于是：
//
//   - 上界 **≤1 行**：既容得下「游标改走 `Scan(&n)` 会计 1 行」这种**等价实现**
//     （否则等于给合法重构开假红），又不容任何回放——回放 6000 条历史哪怕只翻一页也是
//     数百行，必红。
//   - **两个历史规模同一上界**：这才是「与历史规模无关」的直接证据。只测一个规模时，
//     「0 行」可能只是恰好没查；两个规模同界才排除掉「跟着历史涨」。
//
// 判据用 SQL 观测而不是计时：计时在 CI 上抖动，返回行数是确定性的。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/glebarez/sqlite"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
)

type eventTableHit struct {
	sql  string
	rows int64
}

// eventRowCounter 统计事件表的**返回行数合计**（其余 SQL 与日志一律丢弃）。
type eventRowCounter struct {
	logger.Interface

	mu   sync.Mutex
	rows int64
	hits []eventTableHit
}

func (c *eventRowCounter) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	sql, rows := fc()
	if !strings.Contains(sql, model.Event{}.TableName()) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hits = append(c.hits, eventTableHit{sql: sql, rows: rows})
	if rows > 0 {
		c.rows += rows
	}
}

func (c *eventRowCounter) state() (int64, []eventTableHit) {
	c.mu.Lock()
	defer c.mu.Unlock()
	hits := make([]eventTableHit, len(c.hits))
	copy(hits, c.hits)
	return c.rows, hits
}

func (c *eventRowCounter) reset() {
	c.mu.Lock()
	c.rows = 0
	c.hits = nil
	c.mu.Unlock()
}

// TestSnapshotReadsNoEventRows 两个历史规模下，快照端点读出的**事件行数上界相同**。
//
// 单列聚合游标的实现变化（`Row()` → `Scan()`）会让计数从 0 变 1，故上界取 1；
// 回放的量级是数百上千行，两者相差三个数量级，不存在「模糊地带」。
func TestSnapshotReadsNoEventRows(t *testing.T) {
	const rowCap = 1
	for _, total := range []int{10, 6000} {
		t.Run(fmt.Sprintf("%d条历史", total), func(t *testing.T) {
			counter := &eventRowCounter{Interface: logger.Discard}
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: counter})
			if err != nil {
				t.Fatalf("open sqlite: %v", err)
			}
			sqlDB, _ := db.DB()
			sqlDB.SetMaxOpenConns(1)
			ctx := context.Background()
			if err := repo.Migrate(ctx, db); err != nil {
				t.Fatalf("migrate: %v", err)
			}

			svc := service.NewSessionSvc(db, scheduler.New(scheduler.Deps{DB: db, Bus: eventbus.New()}), nil)
			old := deps
			t.Cleanup(func() { deps = old })
			deps = Deps{DB: db, Sessions: svc}

			sess, err := svc.Create(ctx, "incident", "长会话快照成本", "h1", "", "", "", "", "alice", identity.Viewer{Identity: "alice"})
			if err != nil {
				t.Fatalf("建会话: %v", err)
			}
			rows := make([]model.Event, 0, total)
			for i := 0; i < total; i++ {
				rows = append(rows, model.Event{
					SessionID: sess.SessionID,
					Type:      "step_started",
					Level:     "info",
					Payload:   repo.MustPayload(nil),
				})
			}
			if err := db.CreateInBatches(&rows, 500).Error; err != nil {
				t.Fatalf("批量落事件: %v", err)
			}
			wantLast := rows[total-1].ID

			h := server.New()
			h.GET("/api/v1/sessions/:session_id/snapshot", GetSessionSnapshot)
			counter.reset()

			w := ut.PerformRequest(h.Engine, http.MethodGet, "/api/v1/sessions/"+sess.SessionID+"/snapshot", nil)
			if w.Code != http.StatusOK {
				t.Fatalf("快照应 200，实得 %d: %s", w.Code, w.Body.String())
			}

			got, hits := counter.state()
			if got > rowCap {
				t.Fatalf("历史 %d 条时快照读了 %d 行事件（上界 %d：只允许单列聚合游标，回放必超）\n命中 SQL:\n%s",
					total, got, rowCap, formatHits(hits))
			}

			// 游标正确 ⇒ 事件表**确实被访问过**。少了这条，「读了 0 行」可能只是压根没算游标。
			var env struct {
				Data struct {
					LastEventID int64 `json:"last_event_id"`
				} `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
				t.Fatalf("解封套: %v", err)
			}
			if env.Data.LastEventID != int64(wantLast) {
				t.Fatalf("游标应为该会话最大事件 id: got=%d want=%d", env.Data.LastEventID, wantLast)
			}

			// 负对照：同一计数器下真去读事件必须被计到——否则「≤1 行」可能只是计数器没接上。
			counter.reset()
			var evs []model.Event
			if err := db.Where("session_id = ?", sess.SessionID).Limit(500).Find(&evs).Error; err != nil {
				t.Fatalf("负对照查询: %v", err)
			}
			if n, _ := counter.state(); n == 0 {
				t.Fatal("负对照未计数：SQL 行数计数器没接上，上面的上界不可信")
			}
		})
	}
}

func formatHits(hits []eventTableHit) string {
	if len(hits) == 0 {
		return "（无）"
	}
	var b strings.Builder
	for _, h := range hits {
		fmt.Fprintf(&b, "  rows=%d %s\n", h.rows, h.sql)
	}
	return b.String()
}
