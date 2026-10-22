// 审计落库的 **SQLite 写锁退避**判据（2026-10-22 实弹修复）。
//
// # 缺陷本体（e2e EP 段实弹）
//
// `team.create` 的审计 INSERT 撞 `database is locked (5) (SQLITE_BUSY)` ⇒
// AppendAuditLog 返回错误 ⇒ audit.Record 只打一条 WARN ⇒ **这条管理动作被静默丢弃**。
// 后果比「少一行」更坏：哈希链**自洽**（下一行的 prev_hash 取自上一条成功行）⇒
// `verify` 仍报 `ok:true` ⇒ **缺口在面板上看不出来**（e2e EP-1/EP-2/EP-5 三条红）。
//
// # 为什么这条判据必须用「真锁」而不是 mock
//
// 故障形态是「事务内先读后写（读链尾 → INSERT）遇他连接持写锁 ⇒ 读→写升级立即
// SQLITE_BUSY」——**必须真有一条并发写事务**才能复现；mock 掉 busy 只能证明
// 「重试被调用」，证明不了「退避能收敛」。故本用例起**独立进程内的第二条连接**
// 真持写锁。
//
// ⚠️ 内存库（:memory:）复现不了：共享缓存下写入是**阻塞**而非立即报错（AGENTS.md
// 记过这条：构造真 busy 的用例在 :memory: 上挂住）⇒ 必须用**文件库 + WAL**。
package repo

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// TestAppendAuditLogRetriesWhenWriterHoldsLock 真并发写锁下审计落库必须收敛。
//
// 判据：另一条连接持写锁期间调用 AppendAuditLog ⇒ 退避重试 ⇒ 锁释放后落库成功，
// 且**库里只有一行**（重试不得写出重复行 / 错 ID 行）。
func TestAppendAuditLogRetriesWhenWriterHoldsLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.db")
	// DSN 照抄 repo.Open 的 pragma 配方（open.go:44）：WAL + busy_timeout。
	dsn := fmt.Sprintf("%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)", path)

	open := func() *gorm.DB {
		db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard})
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := open()
	if err := db.AutoMigrate(&model.AuditLog{}); err != nil {
		t.Fatal(err)
	}

	// 第二条连接：持写锁 150ms（写事务期间 SQLite 拒绝他连接的写）。
	other := open()
	lockHeld := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseLock := func() { releaseOnce.Do(func() { close(release) }) }
	go func() {
		tx := other.Begin()
		if tx.Error != nil {
			close(lockHeld)
			return
		}
		_ = tx.Exec(`INSERT INTO bq_audit_log (ts, actor, action, detail, prev_hash, hash)
			VALUES (datetime('now'), 'locker', 'lock.hold', '{}', '', '')`).Error
		close(lockHeld)
		<-release
		tx.Rollback()
	}()
	<-lockHeld
	defer releaseLock()

	row := &model.AuditLog{Ts: NormalizeAuditTs(time.Now()), Actor: "admin", Action: "team.create",
		ResourceType: "team", ResourceID: "ep-audit-team", Detail: []byte(`{"name":"x"}`)}

	done := make(chan error, 1)
	go func() { done <- AppendAuditLog(context.Background(), db, row) }()

	// 持锁 120ms 后放锁：第一次尝试必撞 BUSY ⇒ 退避（150ms 起步）后应成功。
	time.Sleep(120 * time.Millisecond)
	releaseLock()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("写锁退避后审计落库应成功（实弹故障：SQLITE_BUSY ⇒ 管理动作被静默丢弃）: %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("审计落库超时（退避未收敛）")
	}

	// 落库成行 + 哈希回填。
	if row.ID == 0 {
		t.Fatal("落库后应回填自增 ID")
	}
	if row.Hash == "" {
		t.Fatal("落库后应回填链哈希")
	}
	// 重试不得写出重复行：库里本次动作只应有一行。
	var n int64
	if err := db.Model(&model.AuditLog{}).
		Where("action = ? AND resource_id = ?", "team.create", "ep-audit-team").
		Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("重试后本次动作应恰好 1 行，实际 %d 行（重试写出重复行 ⇒ 审计链会分叉）", n)
	}
}
