package identity

// 唯一冲突判定的**真判据**（批次三百八十 · D1 修复）：
//
// # 为什么需要这条（而不是只有 worker 那条 skip 形态的契约用例）
//
// `TestIsDuplicateErrSQLiteUppercaseContract` 是「**现状 skip、修复后转 PASS**」形态：
// 旧实现下它 `t.Skip` ⇒ **测试仍全绿** ⇒ 对「判据退回旧实现」这个变异**没有牙齿**
// （变异验证实测 `[NO-TEETH]`：把 `IsDuplicateErr` 退回小写文本匹配，测试**仍全绿**）。
//
// skip 形态的用例只能证明「修复生效」，**证明不了「修复是必要的」**——
// 它在坏实现下也是绿的。
//
// 本条是**不 skip 的真判据**：直接断言「结构化唯一冲突 ⇒ 判真」，
// 旧实现（小写文本匹配 ⇒ 判不中大写 UNIQUE）下必红。
//
// # 为什么不用真 SQLite 驱动
//
// `service` 模块的 policy 依赖声明里**没有** sqlite 驱动（`internal/credentials`
// 才连驱动都不许引）⇒ 直接 import 驱动会被架构门禁判红。
// 故用**自造错误**模拟：dialect 的判定面是**鸭子类型**（`Code() int`），
// 零 import 即可构造 ⇒ 真 SQLite / 真 PG 的判定由 dialect 包自己的用例覆盖。

import "testing"

// fakeSQLiteUniqueErr 模拟 SQLite 唯一冲突错误（实现结构化码面）。
type fakeSQLiteUniqueErr struct{ code int }

func (e fakeSQLiteUniqueErr) Error() string {
	return "constraint failed: UNIQUE constraint failed: bq_team_member.team_slug (2067)"
}

func (e fakeSQLiteUniqueErr) Code() int { return e.code }

func TestIsDuplicateErrStructuredSurface(t *testing.T) {
	// 结构化唯一冲突（SQLite 2067）⇒ 判真。
	// 旧实现按小写文本匹配 ⇒ 判不中大写 UNIQUE ⇒ **本条在旧实现下是红的**。
	if !IsDuplicateErr(fakeSQLiteUniqueErr{code: 2067}) {
		t.Fatalf("结构化唯一冲突应判真（旧实现按小写文本匹配 ⇒ 大写 UNIQUE 判不中）")
	}
	// 码不对 ⇒ 假（类型面说「不是」时文本面不翻案）。
	if IsDuplicateErr(fakeSQLiteUniqueErr{code: 1555}) {
		t.Fatalf("码不对时不应判真")
	}
}
