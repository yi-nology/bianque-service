package parsers

import (
	"reflect"
	"testing"
)

// TestParseUname 缺位补空串（Python 字段恒在）。
func TestParseUname(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want UnameInfo
	}{
		{"Linux 三段", "Linux 6.6.0-1.x86_64 x86_64\n", UnameInfo{Sysname: "Linux", Release: "6.6.0-1.x86_64", Machine: "x86_64"}},
		{"Darwin", "Darwin 23.5.0 arm64", UnameInfo{Sysname: "Darwin", Release: "23.5.0", Machine: "arm64"}},
		{"空输出全空", "", UnameInfo{}},
		{"两段缺 machine", "Linux onlytwo", UnameInfo{Sysname: "Linux", Release: "onlytwo", Machine: ""}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ParseUname(c.in); got != c.want {
				t.Fatalf("ParseUname(%q) = %+v, want %+v", c.in, got, c.want)
			}
		})
	}
}

// TestParseKVPairs 首个冒号切分、两侧 strip、无冒号行跳过、空值键保留、
// 重复键原位覆盖。
func TestParseKVPairs(t *testing.T) {
	t.Run("常规 + 空值键 + 无冒号行 + 两侧 strip", func(t *testing.T) {
		got := ParseKVPairs("Architecture: x86_64\nCPU(s): 8\nByte Order: Little Endian\nno colon line\nEmpty:\n  Spaced Key :   spaced value  \n")
		if got.Len() != 5 {
			t.Fatalf("Len = %d, want 5", got.Len())
		}
		for k, want := range map[string]string{
			"Architecture": "x86_64", "CPU(s)": "8", "Byte Order": "Little Endian", "Empty": "", "Spaced Key": "spaced value",
		} {
			if v, ok := got.Get(k); !ok || v != want {
				t.Fatalf("Get(%q) = (%q, %v), want %q", k, v, ok, want)
			}
		}
	})
	t.Run("重复键原位覆盖", func(t *testing.T) {
		got := ParseKVPairs("K: v1\nK: v2\n")
		if got.Len() != 1 {
			t.Fatalf("Len = %d, want 1", got.Len())
		}
		if v, _ := got.Get("K"); v != "v2" {
			t.Fatalf("K = %q, want v2", v)
		}
	})
	t.Run("冒号紧邻（无空格）", func(t *testing.T) {
		got := ParseKVPairs("K:v")
		if v, _ := got.Get("K"); v != "v" {
			t.Fatalf("K = %q, want v", v)
		}
	})
	t.Run("空输出 → 空 KV", func(t *testing.T) {
		if got := ParseKVPairs(""); got.Len() != 0 {
			t.Fatalf("Len = %d, want 0", got.Len())
		}
	})
}

// TestParseFree 位置截断（少于 6 列时缺位键不出现）、非 mem/swap 行跳过、
// 值保持字符串。
func TestParseFree(t *testing.T) {
	t.Run("常规 free -b（值字符串、mem/swap 全列）", func(t *testing.T) {
		in := "               total        used        free      shared  buff/cache   available\n" +
			"Mem:    16266342400  8123456789  1234567890   234567890 6907231721  7423567890\n" +
			"Swap:    4294967296           0  4294967296\n"
		got := ParseFree(in)
		want := &FreeInfo{
			Mem:  &MemStats{Total: "16266342400", Used: "8123456789", Free: "1234567890", Shared: "234567890", BuffCache: "6907231721", Available: "7423567890"},
			Swap: &MemStats{Total: "4294967296", Used: "0", Free: "4294967296"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseFree = %+v, want %+v", got, want)
		}
	})
	t.Run("位置截断（仅 2 列 → total/used）", func(t *testing.T) {
		got := ParseFree("Mem: 100 50\n")
		want := &FreeInfo{Mem: &MemStats{Total: "100", Used: "50"}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseFree = %+v, want %+v", got, want)
		}
	})
	t.Run("无 mem/swap 行 → 全 nil（JSON {}）", func(t *testing.T) {
		got := ParseFree("total used free\nheader line\n")
		if !reflect.DeepEqual(got, &FreeInfo{}) {
			t.Fatalf("ParseFree = %+v, want &FreeInfo{}", got)
		}
	})
	t.Run("空输出 → 全 nil", func(t *testing.T) {
		if !reflect.DeepEqual(ParseFree(""), &FreeInfo{}) {
			t.Fatalf("ParseFree(\"\") = %+v, want &FreeInfo{}", ParseFree(""))
		}
	})
}

// TestParseUptime 正则命中（uptime/users/load_average）与未命中（仅 raw）、
// users=0 保留、单复数 user(s)。
func TestParseUptime(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want *UptimeInfo
	}{
		{"单数 user + 时段", " 14:32:01 up  2:07,  1 user,  load average: 0.52, 0.58, 0.59\n",
			&UptimeInfo{Raw: "14:32:01 up  2:07,  1 user,  load average: 0.52, 0.58, 0.59", Uptime: strPtr("2:07"), Users: intPtr(1), LoadAverage: []string{"0.52", "0.58", "0.59"}}},
		{"复数 users + 天+时段", " 14:32:01 up 3 days,  2:07,  3 users,  load average: 1.10, 0.90, 0.75",
			&UptimeInfo{Raw: "14:32:01 up 3 days,  2:07,  3 users,  load average: 1.10, 0.90, 0.75", Uptime: strPtr("3 days,  2:07"), Users: intPtr(3), LoadAverage: []string{"1.10", "0.90", "0.75"}}},
		{"users=0 保留键", " 10:00:00 up 1 min,  0 users,  load average: 0.00, 0.01, 0.05",
			&UptimeInfo{Raw: "10:00:00 up 1 min,  0 users,  load average: 0.00, 0.01, 0.05", Uptime: strPtr("1 min"), Users: intPtr(0), LoadAverage: []string{"0.00", "0.01", "0.05"}}},
		{"整数负载无空格", "  up 5 min, 2 users, load average: 1,2,3 ",
			&UptimeInfo{Raw: "up 5 min, 2 users, load average: 1,2,3", Uptime: strPtr("5 min"), Users: intPtr(2), LoadAverage: []string{"1", "2", "3"}}},
		{"未命中仅 raw", "no match here\n", &UptimeInfo{Raw: "no match here"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ParseUptime(c.in)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("ParseUptime(%q) = %+v, want %+v", c.in, got, c.want)
			}
		})
	}
}
