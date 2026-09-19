package parsers

import (
	"reflect"
	"testing"
)

// TestParseDF split(None, 5) 尾列挂载点、表头跳过、短行跳过。
func TestParseDF(t *testing.T) {
	t.Run("常规 + 含空格挂载点 + 表头/短行跳过", func(t *testing.T) {
		in := "Filesystem Size Used Avail Use% Mounted on\n" +
			"/dev/sda1 50G 20G 30G 40% /\n" +
			"tmpfs 8G 0 8G 0% /dev/shm\n" +
			"/dev/sdb1 100G 1G 99G 1% /mnt/my data\n" +
			"short line\n"
		want := []DFRow{
			{Filesystem: "/dev/sda1", Size: "50G", Used: "20G", Available: "30G", UseRate: "40%", MountPoint: "/"},
			{Filesystem: "tmpfs", Size: "8G", Used: "0", Available: "8G", UseRate: "0%", MountPoint: "/dev/shm"},
			{Filesystem: "/dev/sdb1", Size: "100G", Used: "1G", Available: "99G", UseRate: "1%", MountPoint: "/mnt/my data"},
		}
		got := ParseDF(in)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseDF = %+v, want %+v", got, want)
		}
	})
	t.Run("前导空白的 Filesystem 行不豁免（startswith 判定在原始行，Python 实跑一致）", func(t *testing.T) {
		got := ParseDF(" Filesystem Size Used Avail Use% Mounted on\n")
		want := []DFRow{{Filesystem: "Filesystem", Size: "Size", Used: "Used", Available: "Avail", UseRate: "Use%", MountPoint: "Mounted on"}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseDF = %+v, want %+v", got, want)
		}
	})
	t.Run("空输出 → 空列表", func(t *testing.T) {
		if got := ParseDF(""); len(got) != 0 {
			t.Fatalf("ParseDF = %+v, want 空", got)
		}
	})
}

// TestParseLSBLK KV 正则取键值：\w ASCII 限（MAJ:MIN → 键 MIN）、值内 \\" 保持
// 原文不还原、重复键原位覆盖。
func TestParseLSBLK(t *testing.T) {
	t.Run("常规行（MAJ:MIN 键取 MIN，\\w 不含冒号）", func(t *testing.T) {
		in := `NAME="/dev/sda" SIZE="1000204886016" TYPE="disk" MAJ:MIN="8:0" RM="0" RO="0" MOUNTPOINT=""` + "\n"
		got := ParseLSBLK(in)
		if len(got) != 1 {
			t.Fatalf("ParseLSBLK 行数 = %d, want 1", len(got))
		}
		want := []struct{ k, v string }{
			{"NAME", "/dev/sda"}, {"SIZE", "1000204886016"}, {"TYPE", "disk"},
			{"MIN", "8:0"}, {"RM", "0"}, {"RO", "0"}, {"MOUNTPOINT", ""},
		}
		if got[0].Len() != len(want) {
			t.Fatalf("键数 = %d, want %d", got[0].Len(), len(want))
		}
		for i, kv := range want {
			v, ok := got[0].Get(kv.k)
			if !ok || v != kv.v {
				t.Fatalf("第 %d 键 %q = (%q, %v), want %q", i, kv.k, v, ok, kv.v)
			}
		}
		// 空值键存在（MOUNTPOINT=""）
		if _, ok := got[0].Get("MOUNTPOINT"); !ok {
			t.Fatalf("MOUNTPOINT 空值键应存在")
		}
	})
	t.Run("值内 \\\" 转义保持原文不还原", func(t *testing.T) {
		got := ParseLSBLK(`NAME="sda1" SIZE="1024" TYPE="part" LABEL="a \"quoted\" label"` + "\n")
		v, ok := got[0].Get("LABEL")
		if !ok || v != `a \"quoted\" label` {
			t.Fatalf("LABEL = (%q, %v), want 原文转义", v, ok)
		}
	})
	t.Run("无键值行跳过", func(t *testing.T) {
		if got := ParseLSBLK("\nno kv line\n"); len(got) != 0 {
			t.Fatalf("ParseLSBLK = %+v, want 空", got)
		}
	})
	t.Run("重复键原位覆盖（首现位置保留、值取末次）", func(t *testing.T) {
		got := ParseLSBLK(`K1="v1" K1="v2" K2="v3"`)
		if len(got) != 1 || got[0].Len() != 2 {
			t.Fatalf("ParseLSBLK = %v（行数/键数不符）", got)
		}
		if v, _ := got[0].Get("K1"); v != "v2" {
			t.Fatalf("K1 = %q, want v2", v)
		}
	})
}

// TestParseMount 正常行、含空格挂载点（可解析）、无 type 段回退 raw、strip 生效。
func TestParseMount(t *testing.T) {
	t.Run("常规行 + 不匹配行回退 raw", func(t *testing.T) {
		in := "/dev/sda1 on / type ext4 (rw,relatime)\n" +
			"proc on /proc type proc (rw,nosuid,nodev,noexec,relatime)\n" +
			"devfs on /dev (devfs, local, noowners)\n"
		want := []any{
			MountEntry{Device: "/dev/sda1", MountPoint: "/", Filesystem: "ext4", Options: "rw,relatime"},
			MountEntry{Device: "proc", MountPoint: "/proc", Filesystem: "proc", Options: "rw,nosuid,nodev,noexec,relatime"},
			RawEntry{Raw: "devfs on /dev (devfs, local, noowners)"},
		}
		got := ParseMount(in)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseMount = %+v, want %+v", got, want)
		}
	})
	t.Run("含空格挂载点可解析（懒惰扩展段）", func(t *testing.T) {
		got := ParseMount("/dev/sdb1 on /mnt/My Disk type ext4 (rw)\n")
		want := []any{MountEntry{Device: "/dev/sdb1", MountPoint: "/mnt/My Disk", Filesystem: "ext4", Options: "rw"}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseMount = %+v, want %+v", got, want)
		}
	})
	t.Run("挂载点含单词 type 的回溯切分", func(t *testing.T) {
		got := ParseMount("/dev/sdc1 on /mnt/type x type ext4 (rw)\n")
		want := []any{MountEntry{Device: "/dev/sdc1", MountPoint: "/mnt/type x", Filesystem: "ext4", Options: "rw"}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseMount = %+v, want %+v", got, want)
		}
	})
	t.Run("行首尾空白 strip 后解析（raw 回退同样取 strip 值）", func(t *testing.T) {
		got := ParseMount("   /dev/sda2 on /boot type xfs (rw)   \n")
		want := []any{MountEntry{Device: "/dev/sda2", MountPoint: "/boot", Filesystem: "xfs", Options: "rw"}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseMount = %+v, want %+v", got, want)
		}
	})
	t.Run("空输出 → 空列表", func(t *testing.T) {
		if got := ParseMount("  \n"); len(got) != 0 {
			t.Fatalf("ParseMount = %+v, want 空", got)
		}
	})
}
