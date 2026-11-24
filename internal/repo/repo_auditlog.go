// repo_auditlog 管理操作审计数据访问（批次二百六十六）：哈希链追加、分页查询、
// 链校验扫描、保留期清扫与外发游标。
//
// 链哈希的 canonical 单源已下沉到 github.com/oekit/pkg/auditchain（本仓曾自搓
// 一份同型实现：\x1f 分隔 + sha256 hex + 创世锚 + 首个断点即停）。现由
// auditChain 这一个 *Chain 实例承载字段序定义——写入方（AppendAuditLog）与
// 校验方（VerifyAuditChain）共享同一实例即共享同一 canonical，任何一方私改
// 字段序即全链假断。
//
// 留在本仓的是**存储方言件**：gorm 咨询锁（pg_advisory_xact_lock）/ busyRetry
// / 追加事务 / 批量扫描游标——这些是 PG 与 SQLite 的读写方言，纯计算内核
// auditchain 不做 IO（零存储假设），故方言件留在宿主。
package repo

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/oekit/pkg/auditchain"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// AuditGenesisHash 创世链锚（首行 PrevHash）。值与 auditchain.GenesisHash 逐字
// 相同——存量行的 PrevHash 是旧值，改动即全链假断。
const AuditGenesisHash = auditchain.GenesisHash

// auditChainLockKey PG 事务级咨询锁键（多副本并发追加串行化；sqlite 天然单写者不用）。
// 取值任意固定 int64，仅本表使用——与其他咨询锁用户无键冲突即可。
const auditChainLockKey int64 = 20261010

// auditChain 审计链内核（字段序单源）。零可变状态，可并发使用。
//
// canonical 字段序（**不可改**：改了历史行哈希重算必全断）：
// ID / Ts(纳秒) / Actor / Role / Action / ResourceType / ResourceID / IP /
// Detail / PrevHash，以 \x1f 分隔。Ts 必须先归一（UTC+微秒截断，见
// NormalizeAuditTs）再入链——PG timestamptz 精度上限微秒，纳秒入哈希则读回
// 校验必假断。Detail 用落库原文字节（text 列保序）。
var auditChain = mustAuditChain()

func mustAuditChain() *auditchain.Chain[model.AuditLog] {
	chain, err := auditchain.NewChain(func(row model.AuditLog) []string {
		return []string{
			strconv.FormatUint(row.ID, 10),
			strconv.FormatInt(row.Ts.UnixNano(), 10),
			row.Actor, row.Role, row.Action,
			row.ResourceType, row.ResourceID, row.IP,
			string(row.Detail), row.PrevHash,
		}
	})
	if err != nil {
		// canonical 函数是字面量，不可能为 nil ⇒ 到这里就是构造期缺陷，
		// 直接 panic 让它在启动时炸，而不是让第一条审计行默默用错口径。
		panic("repo: auditChain 构造失败: " + err.Error())
	}
	return chain
}

// AuditCanonical 行哈希的规范化字节串（单源）：委托 auditChain 实例产出。
func AuditCanonical(row *model.AuditLog) string {
	return auditChain.Canonicalize(*row)
}

// AuditHashOf canonical 串 → 链哈希（sha256 hex）。委托 auditchain——
// 值与本仓旧实现逐字相同（sha256 hex），存量链校验不受影响。
func AuditHashOf(canonical string) string {
	return auditchain.Hash(canonical)
}

// NormalizeAuditTs 入链时间归一：UTC + 微秒截断（双方言读回一致性的前提）。
func NormalizeAuditTs(t time.Time) time.Time {
	return auditchain.NormalizeTs(t)
}

// AppendAuditLog 哈希链追加（事务内：PG 咨询锁串行化 → 读链尾 → INSERT 拿自增 ID →
// 算 Hash 回填）。canonical 含 ID，而自增 ID 只有 INSERT 后才可知——故 Create 先行、
// 哈希同事务回填（外部读者永远看不到 hash 空的中间态；「append-only 无 UPDATE」
// 纪律指提交后的行不可改，同事务内的补齐不违背）。
//
// ⚠️ **写锁退避（2026-10-22 实弹）**：本函数在事务内是「先读后写」（读链尾 → INSERT），
// 而 gorm 默认 BEGIN DEFERRED ⇒ 他连接持写锁时**读→写升级**立即 SQLITE_BUSY（不是等
// busy_timeout 的那类）。实弹（e2e EP 段 2026-10-22）：`team.create` 的审计 INSERT
// 撞 `database is locked (5) (SQLITE_BUSY)` ⇒ **管理动作被静默丢弃**（只留一条 WARN）
// ⇒ 审计链漏记一条真实管理动作 ⇒ e2e EP-1/EP-2/EP-5 三条断言红。
// ⇒ 修法：套 busyRetry（仓内既有退避骨架，SQLite 写锁竞态的标准处置，见
// repo_session_input.go:37-51）——不新造 busy 判定（沿用 isBusyErr 的既有口径）。
func AppendAuditLog(ctx context.Context, db *gorm.DB, row *model.AuditLog) error {
	return busyRetry(ctx, db, func(tx *gorm.DB) error {
		// 每次尝试重置自增态：上一次尝试若在 Create 成功后失败（事务已回滚 ⇒ 库中无行），
		// 但 row.ID/row.Hash 已被 GORM 填上 ⇒ 带旧 ID 重试会写出**错 ID 的行**（甚至撞主键）。
		// ⇒ 重置后每次尝试都是一次干净的 append（末次尝试的值即最终值）。
		row.ID = 0
		row.Hash = ""
		if tx.Name() == "postgres" {
			// xact 级咨询锁：事务提交/回滚自动释放；并发副本在此排队，链不分叉。
			if err := tx.Exec(`SELECT pg_advisory_xact_lock(?)`, auditChainLockKey).Error; err != nil {
				return err
			}
		}
		var last model.AuditLog
		err := tx.Order("id DESC").First(&last).Error
		switch err {
		case nil:
			row.PrevHash = last.Hash
		case gorm.ErrRecordNotFound:
			row.PrevHash = AuditGenesisHash
		default:
			return err
		}
		if err := tx.Create(row).Error; err != nil {
			return err
		}
		row.Hash = AuditHashOf(AuditCanonical(row))
		return tx.Model(row).Update("hash", row.Hash).Error
	})
}

// AuditLogFilter 查询过滤（actor/action 前缀、时间窗；均零值=不过滤）。
type AuditLogFilter struct {
	Actor        string
	ActionPrefix string
	From         time.Time
	To           time.Time
	Limit        int
	Offset       int
}

// ListAuditLogs 审计分页查询（新→旧；admin 面）。
func ListAuditLogs(ctx context.Context, db *gorm.DB, f AuditLogFilter) ([]model.AuditLog, error) {
	q := db.WithContext(ctx).Model(&model.AuditLog{})
	if f.Actor != "" {
		q = q.Where("actor = ?", f.Actor)
	}
	if f.ActionPrefix != "" {
		q = q.Where(`action LIKE ? ESCAPE '\'`, escapeLike(f.ActionPrefix)+"%")
	}
	if !f.From.IsZero() {
		q = q.Where("ts >= ?", f.From)
	}
	if !f.To.IsZero() {
		q = q.Where("ts <= ?", f.To)
	}
	if f.Offset > 0 {
		q = q.Offset(f.Offset)
	}
	if f.Limit <= 0 {
		f.Limit = 100
	}
	var out []model.AuditLog
	err := q.Order("id DESC").Limit(f.Limit).Find(&out).Error
	return out, err
}

// AuditVerifyResult 链校验结论（首个断点即停——后续行 PrevHash 全部对不上，多报无益）。
type AuditVerifyResult struct {
	OK            bool   `json:"ok"`
	Checked       int64  `json:"checked"`
	FirstBrokenID uint64 `json:"first_broken_id,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

// VerifyAuditChain 从链头（或 fromID 之后）逐行重算哈希并核对前后链接。
// 锚定语义三档：
//   - fromID==0 且 anchorGenesis：首行必须衔接创世锚（未开保留清扫的部署=完整证明）；
//   - fromID==0 且 !anchorGenesis：首行只查自洽不查前链（保留清扫截断链头的部署，
//     头行截断本身不可由本地链证明——防截断靠外发 SIEM 侧对账，注释见 DeleteAuditLogsBefore）；
//   - fromID>0：锚行存在则首行衔接锚行哈希，锚行已删则首行只查自洽。
//
// 批量扫描防大表一次性载入；首个断点即停（后续行 PrevHash 全对不上，多报无益）。
func VerifyAuditChain(ctx context.Context, db *gorm.DB, fromID uint64, anchorGenesis bool) (AuditVerifyResult, error) {
	const batch = 500
	res := AuditVerifyResult{OK: true}
	prevHash := ""
	checkLink := anchorGenesis && fromID == 0
	if fromID > 0 {
		var anchor model.AuditLog
		err := db.WithContext(ctx).Where("id = ?", fromID).First(&anchor).Error
		switch err {
		case nil:
			prevHash = anchor.Hash
			checkLink = true
		case gorm.ErrRecordNotFound:
			checkLink = false
		default:
			return res, err
		}
	}
	cursor := fromID
	for {
		var rows []model.AuditLog
		q := db.WithContext(ctx).Where("id > ?", cursor).Order("id ASC").Limit(batch)
		if err := q.Find(&rows).Error; err != nil {
			return res, err
		}
		if len(rows) == 0 {
			return res, nil
		}
		for i := range rows {
			row := &rows[i]
			res.Checked++
			if got := AuditHashOf(AuditCanonical(row)); got != row.Hash {
				res.OK = false
				res.FirstBrokenID = row.ID
				res.Reason = "行哈希不匹配（内容被改或写入损坏）"
				return res, nil
			}
			if checkLink {
				expectPrev := prevHash
				if expectPrev == "" {
					expectPrev = AuditGenesisHash
				}
				if row.PrevHash != expectPrev {
					res.OK = false
					res.FirstBrokenID = row.ID
					res.Reason = fmt.Sprintf("链衔接断裂（应指向前行 %s，实为 %s）",
						shortHash(expectPrev), shortHash(row.PrevHash))
					return res, nil
				}
			}
			checkLink = true
			prevHash = row.Hash
			cursor = row.ID
		}
	}
}

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

// ListAuditLogsAfter 外发取批（ID 升序，游标之后）。
func ListAuditLogsAfter(ctx context.Context, db *gorm.DB, afterID uint64, limit int) ([]model.AuditLog, error) {
	if limit <= 0 {
		limit = 200
	}
	var out []model.AuditLog
	err := db.WithContext(ctx).Where("id > ?", afterID).Order("id ASC").Limit(limit).Find(&out).Error
	return out, err
}

// MaxAuditID 链尾 ID（空表 0）。
func MaxAuditID(ctx context.Context, db *gorm.DB) (uint64, error) {
	var row model.AuditLog
	err := db.WithContext(ctx).Order("id DESC").First(&row).Error
	if err == gorm.ErrRecordNotFound {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return row.ID, nil
}

// DeleteAuditLogsBefore 保留期清扫（缺省永保留，仅显式配置 retention_days>0 时调用）。
// 注意：清扫会截断链头——Verify 对余链仍自洽（首行 PrevHash 指向已删行，校验时
// fromID=0 走创世锚会判断裂）。语义上长期审计不建议清扫；清扫部署应以外发 SIEM
// 为长期留存面，本地链校验从最早存活行起（调用方传 fromID=最早行-1 的语义由
// handler 侧文档说明）。
func DeleteAuditLogsBefore(ctx context.Context, db *gorm.DB, t time.Time) (int64, error) {
	res := db.WithContext(ctx).Where("ts < ?", t).Delete(&model.AuditLog{})
	return res.RowsAffected, res.Error
}
