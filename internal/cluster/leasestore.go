// Package cluster Phase③ 集群底座（PHASE3_PLAN WP-C1）：
// 选主租约存储（委托上游 pglease）+ 会话认领（worker 拉起语义——leader 轮询待处理会话）。
package cluster

import (
	"database/sql"

	"github.com/oagentkit/queue/pglease"
)

// NewPGLeaseStore worker.LeaseStore 的 PG 实现：委托上游 pglease（queue v0.6.6），
// 表名沿用本仓 bq_lease。
//
// 批次四百八十九收编：本仓曾自持逐行副本（time.Now().Add(ttl) 应用时钟），而上游
// v0.10.29 审计修复已把 expires_at 改为 **DB 时钟**（now()+make_interval——写入与
// 过期判定同钟，防多副本应用时钟漂移等量放大/缩短租约、削弱「失联后 ≤ttl 换主」
// 承诺）。自持副本恰好丢了该修复：NTP 正常时一切完美，副本时钟漂移几秒时租约
// 提前/滞后过期 ⇒ 选主双头或换主延迟，且无任何报错。收编消漂移面 + 消 56 行副本。
// 已提 oagentkit/queue#26：LeaseStore 接口 doc 应声明「expires 须以 DB 时钟为准」。
func NewPGLeaseStore(db *sql.DB) *pglease.PGLeaseStore {
	return pglease.NewPGLeaseStore(db).WithTable("bq_lease")
}
