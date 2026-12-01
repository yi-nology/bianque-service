// Package repo —— creator 行级隔离的存储层强制面（批733）。
//
// 机制 = github.com/oekit/gormx/tenant 的 GORM 回调注入：带 creator 列的表，
// 谓词 `creator = tenant.FromContext(ctx)` 无条件进每个 Query/Update/Delete
// ——新查询漏挂从「安全事故」变「不可能」。此前 ~32 处逐查询手挂
// `creator = ?`（`creator != ""` 才挂）= fail-open，本回调是它的收敛单源。
//
// # 语义映射（bianque 不是多租户，是「行归属者隔离」）
//
//	tenant ID := creator 列值（operator sub / anon:<cid> / 机器前缀身份）
//	admin / 后台治理 / 分享主体 / isolation 关 → tenant.WithoutScope（显式逃生门，
//	每处调用点带理由注释；这是此前「admin 隐式传空 creator 看全部」的显式化）
//	编排 detached ctx（contract.DetachedCtx/FinalizeCtx 与同族散点：用量记账/
//	终报清理/压力基线/凭据解析）→ WithoutScope：编排写目标由 sessionID 显式
//	定位、跨会话治理面——裸 ctx 会落 default 桶把写面静默拦成 0 行（rev48 实弹）
//	by-ID 单行取行（GetSession 等）→ **同样受罩**（批735 实测订正：设计期预判
//	「守卫面须跨用户取行→不设防」，实现里 ctx 照带租户桶 ⇒ 跨用户 by-ID 读返回
//	404「不存在」而非 canView 的 403「他人不可见」。语义自洽且安全更强——不泄露
//	存在性=防枚举增强；admin/share 主体=WithoutScope 不受影响；属主/守卫路径
//	全通。403→404 语义迁移即成事实，前端与文档按 404 口径）
//	Raw/Exec/字符串子查询/JOIN 列限定 → 回调不进（现状手拼条件保留）
//
// # 覆盖表清单（与迁移 0006 对齐）
//
//	native creator 列：bq_session / bq_feedback / bq_artifact_version / bq_attachment /
//	bq_credential / bq_im_binding
//	0006 rename 后：bq_approval / bq_session_share / bq_artifact / bq_eval_set /
//	bq_eval_run / bq_automation
//	明确排除（models 保留 created_by 原名）：Team/InviteCode/AlertRoute/ChainTemplate
//	（admin/目录型，service 守卫管辖）、TicketSource（机器 ticket:<slug> 行，谓词会藏掉
//	集成行）、MemoryAtom/MemoryAlias（CreatedBy=枚举 provenance，永不进谓词）。
//	强制面普查测试钉死这份分类，新表漏分类即红。
//
// # 使能纪律
//
//	EnableCreatorScope 只在**服务进程装配处**调用（run.go，Migrate 之后）——不进
//	repo.Open：CLI 子命令（migrate/rls/rekey/effectctl 等）与独立工具必须裸跑
//	（0006 数据回填、RLS 运维面）。测试在夹具里显式调用。
package repo

import (
	"github.com/oekit/gormx/tenant"
	"gorm.io/gorm"
)

// EnableCreatorScope 在给定 *gorm.DB 上注册 creator 强制谓词回调（每库实例恰好
// 一次，重复注册 fail-loud）。软删谓词显式关（本仓无 gorm 软删，避免未来引入
// DeletedAt 模型时被 tenant 的额外谓词吃掉 Unscoped 语义）。
func EnableCreatorScope(db *gorm.DB) {
	if err := tenant.Register(db,
		tenant.WithColumn("creator"),
		tenant.WithSoftDeletePredicate(false),
	); err != nil {
		// 回调缺失 = 隔离静默失效，必须拒绝半注册状态启动。
		panic("repo: creator 隔离回调注册失败（fail-loud，拒绝半注册启动）: " + err.Error())
	}
}
