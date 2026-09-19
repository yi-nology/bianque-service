package parsers

import (
	"reflect"
	"testing"
)

// TestParseSystemctlList 表头/尾行跳过、split(None, 4) 描述合并、恰 4 列描述空。
func TestParseSystemctlList(t *testing.T) {
	t.Run("表头/尾行跳过 + 描述含空格 + 恰 4 列", func(t *testing.T) {
		in := "UNIT LOAD ACTIVE SUB DESCRIPTION\n" +
			"sshd.service loaded active running OpenSSH server daemon\n" +
			"nginx.service loaded failed failed A description with spaces\n" +
			"loaded active running four only\n" + // 非 LOAD 前缀（小写），按数据行解析
			"\n" +
			"1 loaded units listed. Pass --all to see loaded but inactive units, too.\n" +
			"one two three\n" // 不足 4 列
		want := []SystemctlUnitRow{
			{Unit: "sshd.service", Load: "loaded", Active: "active", Sub: "running", Description: "OpenSSH server daemon"},
			{Unit: "nginx.service", Load: "loaded", Active: "failed", Sub: "failed", Description: "A description with spaces"},
			{Unit: "loaded", Load: "active", Active: "running", Sub: "four", Description: "only"},
		}
		got := ParseSystemctlList(in)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseSystemctlList = %+v, want %+v", got, want)
		}
	})
	t.Run("恰 4 列描述为空串", func(t *testing.T) {
		got := ParseSystemctlList("a.service loaded active running\n")
		want := []SystemctlUnitRow{{Unit: "a.service", Load: "loaded", Active: "active", Sub: "running", Description: ""}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseSystemctlList = %+v, want %+v", got, want)
		}
	})
	t.Run("空输出 → 空列表", func(t *testing.T) {
		if got := ParseSystemctlList(""); len(got) != 0 {
			t.Fatalf("ParseSystemctlList = %+v, want 空", got)
		}
	})
}

// TestParseSystemctlFiles 表头/尾行跳过、恰 2 列 preset 空。
func TestParseSystemctlFiles(t *testing.T) {
	t.Run("表头/尾行跳过 + 恰 2 列", func(t *testing.T) {
		in := "UNIT FILE STATE PRESET\n" +
			"sshd.service enabled enabled\n" +
			"chronyd.service disabled\n" +
			"\n" +
			"2 unit files listed.\n" +
			"solo\n" // 不足 2 列
		want := []SystemctlFileRow{
			{Unit: "sshd.service", State: "enabled", Preset: "enabled"},
			{Unit: "chronyd.service", State: "disabled", Preset: ""},
		}
		got := ParseSystemctlFiles(in)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseSystemctlFiles = %+v, want %+v", got, want)
		}
	})
	t.Run("空输出 → 空列表", func(t *testing.T) {
		if got := ParseSystemctlFiles(""); len(got) != 0 {
			t.Fatalf("ParseSystemctlFiles = %+v, want 空", got)
		}
	})
}

// TestParseSystemctlStatus ● 行 unit_line（连续 ● 一并去除）、前缀键、文档行序
// 键序、无命中空 KV。
func TestParseSystemctlStatus(t *testing.T) {
	t.Run("常规 status 输出（键序=文档行序，golden 见 JSON 钉）", func(t *testing.T) {
		in := "● sshd.service - OpenSSH server daemon\n" +
			"     Loaded: loaded (/usr/lib/systemd/system/sshd.service; enabled; vendor preset: enabled)\n" +
			"     Active: active (running) since Mon 2024-06-03 09:00:01 CST; 3 days ago\n" +
			"   Main PID: 1234 (sshd)\n" +
			"      Tasks: 1 (limit: 4915)\n" +
			"     Memory: 5.2M\n"
		got := ParseSystemctlStatus(in)
		if got.Len() != 6 {
			t.Fatalf("Len = %d, want 6", got.Len())
		}
		for k, want := range map[string]string{
			"unit_line": "sshd.service - OpenSSH server daemon",
			"loaded":    "loaded (/usr/lib/systemd/system/sshd.service; enabled; vendor preset: enabled)",
			"active":    "active (running) since Mon 2024-06-03 09:00:01 CST; 3 days ago",
			"main_pid":  "1234 (sshd)",
			"tasks":     "1 (limit: 4915)",
			"memory":    "5.2M",
		} {
			if v, ok := got.Get(k); !ok || v != want {
				t.Fatalf("Get(%q) = (%q, %v), want %q", k, v, ok, want)
			}
		}
	})
	t.Run("无命中 → 空 KV", func(t *testing.T) {
		got := ParseSystemctlStatus("no useful lines\n")
		if got.Len() != 0 {
			t.Fatalf("Len = %d, want 0", got.Len())
		}
	})
	t.Run("前缀行选择性命中 + 连续 ● 去除", func(t *testing.T) {
		got := ParseSystemctlStatus("no useful lines\nActive: nothing here")
		if got.Len() != 1 {
			t.Fatalf("Len = %d, want 1", got.Len())
		}
		if v, ok := got.Get("active"); !ok || v != "nothing here" {
			t.Fatalf("Get(active) = (%q, %v), want nothing here", v, ok)
		}
		got2 := ParseSystemctlStatus("●● double.service - x\nLoaded: a:b")
		if v, _ := got2.Get("unit_line"); v != "double.service - x" {
			t.Fatalf("unit_line = %q, want double.service - x", v)
		}
	})
}
