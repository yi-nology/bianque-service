package memstore

import "testing"

// TestMemoryRecallEcho 防回声判定（蒸馏器消费；批720 B 面自 runner 随迁——
// 头文本与判定函数都归 memstore 后，判定用例跟着单源走）。
func TestMemoryRecallEcho(t *testing.T) {
	if !MemoryRecallEcho("报告……\n" + MemoryRecallHeader + "\n- 历史事实") {
		t.Fatal("含段头应判回声")
	}
	if MemoryRecallEcho("报告……\n## 患者档案（别的语境）") {
		t.Fatal("不含段头不应判回声")
	}
}
