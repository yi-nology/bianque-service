package parsers

import (
	"testing"

	"git.enjoye.top/enjoydream/bianque/tools/result"
)

// 键序 golden：Task 21 直接序列化本包 struct/KV，JSON 键序必须 = Python dict
// 构造序。期望串全部经 python3 实跑取证：
//
//	python3 -c "import sys; sys.path.insert(0,'security-assistant'); \
//	  import _parsers; print(json.dumps(_parsers._parse_xxx(...), \
//	  ensure_ascii=False, separators=(',',':')))"
//
// 与 result.Marshal（ensure_ascii=False 等价）逐字节比对。
func TestGoldenJSONKeyOrder(t *testing.T) {
	statusSample := "● sshd.service - OpenSSH server daemon\n" +
		"     Loaded: loaded (/usr/lib/systemd/system/sshd.service; enabled; vendor preset: enabled)\n" +
		"     Active: active (running) since Mon 2024-06-03 09:00:01 CST; 3 days ago\n" +
		"   Main PID: 1234 (sshd)\n" +
		"      Tasks: 1 (limit: 4915)\n" +
		"     Memory: 5.2M\n"
	freeSample := "               total        used        free      shared  buff/cache   available\n" +
		"Mem:    16266342400  8123456789  1234567890   234567890 6907231721  7423567890\n" +
		"Swap:    4294967296           0  4294967296\n"
	cases := []struct {
		name string
		got  string
		want string
	}{
		{"JournalLine pid 有值", result.Marshal(ParseJournalLine("2024-06-01T12:30:45+0800 myhost sshd[1234]: Accepted password for root")),
			`{"timestamp":"2024-06-01T12:30:45+0800","host":"myhost","program":"sshd","pid":"1234","message":"Accepted password for root"}`},
		{"JournalLine pid null", result.Marshal(ParseJournalLine("2024-06-01 12:30:45 h1 kernel: boot msg")),
			`{"timestamp":"2024-06-01 12:30:45","host":"h1","program":"kernel","pid":null,"message":"boot msg"}`},
		{"ParseLogLines 混合条目（parsed + raw 尾附 source/type）",
			result.Marshal(ParseLogLines("2024-06-01T12:30:45+0800 h sshd[1]: ok ssh here\n\nnoise line\nplain sshd talk\n", "journal", "auth", "SSH")),
			`[{"timestamp":"2024-06-01T12:30:45+0800","host":"h","program":"sshd","pid":"1","message":"ok ssh here","source":"journal","type":"auth"},{"raw":"plain sshd talk","source":"journal","type":"auth"}]`},
		{"SocketConn 键序 + process 转义", result.Marshal(ParseSSLine(`tcp   ESTAB    0    0    192.168.1.5:22    10.0.0.3:51022    users:("sshd",pid=999,fd=3)`)),
			`{"netid":"tcp","state":"ESTAB","recv_q":0,"send_q":0,"local_address":"192.168.1.5","local_port":"22","peer_address":"10.0.0.3","peer_port":"51022","process":"users:(\"sshd\",pid=999,fd=3)"}`},
		{"IPAddressRow 空 addresses → []", result.Marshal(ParseIPBrAddr("docker0 DOWN\n")),
			`[{"interface":"docker0","state":"DOWN","addresses":[]}]`},
		{"DFRow 含空格挂载点", result.Marshal(ParseDF("x\n/dev/sdb1 100G 1G 99G 1% /mnt/my data\n")),
			`[{"filesystem":"/dev/sdb1","size":"100G","used":"1G","available":"99G","use_rate":"1%","mount_point":"/mnt/my data"}]`},
		{"ParseLSBLK 重复键原位覆盖", result.Marshal(ParseLSBLK(`K1="v1" K1="v2" K2="v3"`)),
			`[{"K1":"v2","K2":"v3"}]`},
		{"MountEntry 含空格挂载点", result.Marshal(ParseMount("/dev/sdb1 on /mnt/My Disk type ext4 (rw)\n")),
			`[{"device":"/dev/sdb1","mount_point":"/mnt/My Disk","filesystem":"ext4","options":"rw"}]`},
		{"MountEntry raw 回退", result.Marshal(ParseMount("devfs on /dev (devfs, local, noowners)\n")),
			`[{"raw":"devfs on /dev (devfs, local, noowners)"}]`},
		{"SystemctlUnitRow", result.Marshal(ParseSystemctlList("nginx.service loaded failed failed A description with spaces\n")),
			`[{"unit":"nginx.service","load":"loaded","active":"failed","sub":"failed","description":"A description with spaces"}]`},
		{"SystemctlFileRow", result.Marshal(ParseSystemctlFiles("sshd.service enabled enabled\n")),
			`[{"unit":"sshd.service","state":"enabled","preset":"enabled"}]`},
		{"ParseSystemctlStatus 键序=文档行序", result.Marshal(ParseSystemctlStatus(statusSample)),
			`{"unit_line":"sshd.service - OpenSSH server daemon","loaded":"loaded (/usr/lib/systemd/system/sshd.service; enabled; vendor preset: enabled)","active":"active (running) since Mon 2024-06-03 09:00:01 CST; 3 days ago","main_pid":"1234 (sshd)","tasks":"1 (limit: 4915)","memory":"5.2M"}`},
		{"UnameInfo 缺位补空串", result.Marshal(ParseUname("Linux onlytwo")),
			`{"sysname":"Linux","release":"onlytwo","machine":""}`},
		{"ParseKVPairs 空值键 + 插入序", result.Marshal(ParseKVPairs("Architecture: x86_64\nCPU(s): 8\nByte Order: Little Endian\nno colon line\nEmpty:\n  Spaced Key :   spaced value  \n")),
			`{"Architecture":"x86_64","CPU(s)":"8","Byte Order":"Little Endian","Empty":"","Spaced Key":"spaced value"}`},
		{"FreeInfo 全列", result.Marshal(ParseFree(freeSample)),
			`{"mem":{"total":"16266342400","used":"8123456789","free":"1234567890","shared":"234567890","buff_cache":"6907231721","available":"7423567890"},"swap":{"total":"4294967296","used":"0","free":"4294967296"}}`},
		{"FreeInfo 位置截断", result.Marshal(ParseFree("Mem: 100 50\n")),
			`{"mem":{"total":"100","used":"50"}}`},
		{"FreeInfo 无 mem/swap 行 → {}", result.Marshal(ParseFree("total used free\nheader line\n")), `{}`},
		{"UptimeInfo users=0 保留", result.Marshal(ParseUptime(" 10:00:00 up 1 min,  0 users,  load average: 0.00, 0.01, 0.05")),
			`{"raw":"10:00:00 up 1 min,  0 users,  load average: 0.00, 0.01, 0.05","uptime":"1 min","users":0,"load_average":["0.00","0.01","0.05"]}`},
		{"UptimeInfo 未命中仅 raw", result.Marshal(ParseUptime("no match here\n")), `{"raw":"no match here"}`},
		{"ParsePS 末列含空格", result.Marshal(ParsePS("  PID COMMAND ARGS\n  1234 bash bash -c echo hello world\n", []string{"pid", "comm", "args"})),
			`[{"pid":"1234","comm":"bash","args":"bash -c echo hello world"}]`},
		// HTML 字符全链不转义（KV.MarshalJSON 内层 SetEscapeHTML(false)，与
		// 外层 result.Marshal / Python ensure_ascii=False 原文形态一致）。
		{"ParsePS args 含 HTML 字符（KV 内层不转 \\u003c）", result.Marshal(ParsePS("  PID COMMAND ARGS\n  7 grep grep <pattern> & more\n", []string{"pid", "comm", "args"})),
			`[{"pid":"7","comm":"grep","args":"grep <pattern> & more"}]`},
		{"ParseKVPairs 值含 HTML 字符（KV 内层不转 \\u003c）", result.Marshal(ParseKVPairs("Match: <pattern> & more\n")),
			`{"Match":"<pattern> & more"}`},
		// 批次二补充项（Task 20）：keyword 大小写不敏感过滤全链——命中解析行
		// （syslog 时间戳）与 raw 行共存，pid null 形态钉死。
		{"ParseLogLines keyword 过滤 + syslog 命中 + raw 存活",
			result.Marshal(ParseLogLines("2024-06-01T12:30:45+0800 h sshd[1]: Failed password for root\nJun  2 03:04:05 h cron[7]: run\n2024-06-01 13:00:00 h sshd: failed publickey for admin\n", "journal", "auth", "fail")),
			`[{"timestamp":"2024-06-01T12:30:45+0800","host":"h","program":"sshd","pid":"1","message":"Failed password for root","source":"journal","type":"auth"},{"timestamp":"2024-06-01 13:00:00","host":"h","program":"sshd","pid":null,"message":"failed publickey for admin","source":"journal","type":"auth"}]`},
		{"空输出 → []", result.Marshal(ParseLogLines("", "s", "t", "")), `[]`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.got != c.want {
				t.Fatalf("golden 不符:\n got  %s\n want %s", c.got, c.want)
			}
		})
	}
}
