package events_test

import (
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/events"
)

// 词表重复 = 前端 EventKind 联合里出现重复成员（TS 允许但语义脏），
// 且 All() 的长度不再等于类型数——生成物会静默多一行。
func TestAllNoDuplicates(t *testing.T) {
	seen := map[string]bool{}
	for _, k := range events.All() {
		if seen[k] {
			t.Fatalf("事件类型重复登记：%q", k)
		}
		seen[k] = true
	}
}

// 词表条目必须是 lower_snake_case 的事件类型（不是 info/warn/error 这类档位常量）。
func TestAllShapeIsSnakeCase(t *testing.T) {
	for _, k := range events.All() {
		if k == "" || k != strings.ToLower(k) || strings.ContainsAny(k, " -") {
			t.Fatalf("事件类型不是 lower_snake_case：%q", k)
		}
		switch k {
		case "info", "warn", "error":
			t.Fatalf("档位常量误入事件词表：%q", k)
		}
	}
}

// 返回副本：调用方改返回值不得污染词表（生成器与测试都调 All()）。
func TestAllReturnsCopy(t *testing.T) {
	got := events.All()
	if len(got) == 0 {
		t.Fatal("词表为空")
	}
	got[0] = "tampered"
	if events.All()[0] == "tampered" {
		t.Fatal("All() 返回了内部切片，调用方可改到词表")
	}
}
