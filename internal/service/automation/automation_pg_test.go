// PG 多副本竞态判据（M6，spec §10：standalone+容器 PG 真竞争形态）。
//
// 为什么必须 PG：既有双副本用例是 cluster(RedisBackend)+SQLite——SQLite 单写者模型把
// 「并发插入同一唯一键」的真实时序抹平了；PG 才会让第二个 INSERT 真实阻塞到 winner 提交
// 后报 23505，从而走到「插入失败→复查命中行→落败方分流」这条生产路径。
//
// 形态：两个 AutomationSvc 副本各用**独立连接池**指向同一 schema，barrier 同时 HandleFire
// 同一拍。判据：恰一方建会话；run 行唯一；trace 三面同值（run / 会话）。
//
// 环境：BQ_PG_DSN 未设置即跳过（与 internal/dialect 同约定）；
// 一键起一次性容器：scripts/pg-race.sh（或 make pg-race）。
package automation

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/oekit/timertask"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// pgRaceDB 每副本一条独立连接（max 1）并把会话 search_path 固定到本用例 schema：
// SET search_path 是连接级状态，池 >1 会漂移到未设库——锁 1 即单连接语义。
func pgRaceDB(t *testing.T, dsn, schema string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("连 PG 失败: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	if err := db.Exec("SET search_path TO " + schema).Error; err != nil {
		t.Fatalf("设 search_path 失败: %v", err)
	}
	return db
}

// TestPGMultiReplicaSingleFirePerBeat 同拍双副本竞争：恰一方建会话（防双发 PG 实锤）。
func TestPGMultiReplicaSingleFirePerBeat(t *testing.T) {
	dsn := os.Getenv("BQ_PG_DSN")
	if dsn == "" {
		t.Skip("BQ_PG_DSN 未设置，跳过 PG 多副本竞态（scripts/pg-race.sh 一键起容器）")
	}
	schema := fmt.Sprintf("bq_race_%d", time.Now().UnixNano())

	adminDB, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("连 PG 失败: %v", err)
	}
	if err := adminDB.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatalf("建 schema 失败: %v", err)
	}
	t.Cleanup(func() {
		_ = adminDB.Exec("DROP SCHEMA " + schema + " CASCADE").Error
	})

	dbA := pgRaceDB(t, dsn, schema)
	dbB := pgRaceDB(t, dsn, schema)
	if err := dbA.AutoMigrate(&model.Automation{}, &model.AutomationRun{}, &model.Session{}, &model.Event{}); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}

	// 排期锚点 = 本拍（HandleFire 只校验相等，不校验未来）
	fireTS := time.Now().Unix()
	anchor := time.Unix(fireTS, 0)
	auto := &model.Automation{
		ID: "auto-pg-race", Title: "PG 竞态", Enabled: true, TriggerType: "cron",
		CronExpr: "* * * * *", Entry: "patrol", Input: "pg race",
		OverlapPolicy: "parallel", Status: "active", NextRunAt: &anchor,
	}
	if err := dbA.Create(auto).Error; err != nil {
		t.Fatalf("seed 规则: %v", err)
	}

	var created int32
	makeReplica := func(name string, db *gorm.DB) *AutomationSvc {
		svc := NewAutomationSvc(db, nil, nil, nil)
		svc.SetBackend(nil) // HandleFire 不依赖预约后端；续约侧 armTask nil 安全跳过
		svc.sessionCreator = func(ctx context.Context, entry, _, _, _, _, _, creator string) (*model.Session, error) {
			atomic.AddInt32(&created, 1)
			sess := &model.Session{
				SessionID: "sess-" + name, CaseID: "case-" + name, Status: "created",
				Creator: creator, Entry: entry,
			}
			if cerr := db.WithContext(ctx).Create(sess).Error; cerr != nil {
				return nil, cerr
			}
			return sess, nil
		}
		return svc
	}
	replicas := []*AutomationSvc{makeReplica("a", dbA), makeReplica("b", dbB)}

	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, len(replicas))
	for i, svc := range replicas {
		wg.Add(1)
		go func(i int, svc *AutomationSvc) {
			defer wg.Done()
			<-start
			errs[i] = svc.HandleFire(context.Background(), &timertask.Task{
				ID: taskID(auto.ID, fireTS), EndTime: fireTS, Action: fireTaskAction, Param: auto.ID,
			})
		}(i, svc)
	}
	close(start)
	wg.Wait()
	for i, e := range errs {
		if e != nil {
			t.Fatalf("副本 %d HandleFire 失败: %v", i, e)
		}
	}

	if got := atomic.LoadInt32(&created); got != 1 {
		t.Fatalf("同一拍应恰一方建会话（防双发），实际新建 %d 条", got)
	}
	var runs []model.AutomationRun
	if err := dbA.Where("automation_id = ? AND fire_ts = ?", auto.ID, fireTS).Find(&runs).Error; err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("run 行应唯一（uq_auto_fire），实际 %d 行", len(runs))
	}
	run := runs[0]
	if run.Status != model.AutomationRunCreated || run.SessionID == "" {
		t.Fatalf("winner 行应回填 created+会话: %+v", run)
	}
	if len(run.TraceID) != 32 {
		t.Fatalf("PG 路径 trace 应 32 位 hex，实际 %q", run.TraceID)
	}
	if _, err := hex.DecodeString(run.TraceID); err != nil {
		t.Fatalf("trace 非 hex: %q", run.TraceID)
	}
	var sess model.Session
	if err := dbA.Where("session_id = ?", run.SessionID).First(&sess).Error; err != nil {
		t.Fatal(err)
	}
	if sess.TraceID != run.TraceID {
		t.Fatalf("PG 路径 trace 未贯穿：run=%q session=%q", run.TraceID, sess.TraceID)
	}
}
