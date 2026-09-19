package scriptx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"git.enjoye.top/enjoydream/bianque/tools/legacypath"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
	"git.enjoye.top/enjoydream/bianque/tools/sshx"
)

// pySrc 读取 Python 真相源并把信封前缀 token 归一：Python 端仍发 KYAIOPS_*，
// Go 侧已通用化为 AIOPS_*，对照时把真相源归一到 Go 侧拼写。
func pySrc(t testing.TB) string {
	return strings.ReplaceAll(string(legacypath.PySource(t, "script-assistant", "tools.py")), "KYAIOPS", "AIOPS")
}

// ---- 测试基建：假 executor 注入（生产实现见 scriptx.go execBatchFn）----

// withExec 把 execBatchFn 换成假执行器：返回预置 outs/err，并记录收到的命令串。
func withExec(t *testing.T, outs []string, err error) *[]string {
	t.Helper()
	got := &[]string{}
	prev := execBatchFn
	execBatchFn = func(_ string, cmds []string) ([]string, error) {
		*got = append([]string(nil), cmds...)
		return outs, err
	}
	t.Cleanup(func() { execBatchFn = prev })
	return got
}

// callTool 直调 handler，返回 content[0].text（JSON 串）。
func callTool(t *testing.T, h server.ToolHandlerFunc, args map[string]any) (string, bool) {
	t.Helper()
	res, err := h(context.Background(), mcp.CallToolRequest{
		Params: mcp.CallToolParams{Arguments: args},
	})
	if err != nil {
		t.Fatalf("handler 返回协议层 error: %v", err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("content 条数 = %d, want 1", len(res.Content))
	}
	tc, ok := res.Content[0].(mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] 类型 %T, want mcp.TextContent", res.Content[0])
	}
	return tc.Text, res.IsError
}

// ---- 路径校验：_validate_read_path（tools.py:21-37）逐规则 + 敏感/允许表逐字 ----

func TestDeniedAndAllowedTablesVerbatim(t *testing.T) {
	// 表内容与 tools.py:8-18 逐字一致（顺序敏感——错误串与命中优先级随序）。
	wantDenied := []string{
		"/.ssh/", "id_rsa", "id_ed25519", "id_dsa", "id_ecdsa", ".aws/", ".kube/",
		".docker/", "/etc/ssh/", "/etc/shadow", "/etc/gshadow", "/etc/passwd",
		"/etc/sudoers", "/.gnupg/", ".netrc", ".pgpass",
		"credential", "credentials", "secret", "private_key", ".pem", ".key",
	}
	wantAllowed := []string{
		".py", ".sh", ".bash", ".zsh", ".yml", ".yaml", ".toml", ".conf", ".cfg",
		".ini", ".json", ".xml", ".md", ".txt", ".log", ".service", ".rules",
		".list", ".sources", ".cnf", ".profile", ".bashrc",
	}
	if !reflect.DeepEqual(readFileDeniedParts, wantDenied) {
		t.Errorf("readFileDeniedParts = %v, want tools.py:13-18 逐字", readFileDeniedParts)
	}
	if !reflect.DeepEqual(readFileAllowedExts, wantAllowed) {
		t.Errorf("readFileAllowedExts = %v, want tools.py:8-12 逐字", readFileAllowedExts)
	}
	// 容量钉点：READ_FILE_CAP = 10 * 1024 * 1024。
	if readFileCap != 10*1024*1024 {
		t.Errorf("readFileCap = %d, want 10485760", readFileCap)
	}
}

func TestValidateReadPath(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want string // "" = 允许
	}{
		{"空串", "", "路径为空"},
		{"纯空白", "   \t ", "路径为空"},
		{"非字符串 int", 42, "路径为空"},
		{"非字符串 nil", nil, "路径为空"},
		{"非字符串 bool", true, "路径为空"},
		{"SSH 私钥", "/home/u/.ssh/id_rsa", "路径 /home/u/.ssh/id_rsa 为敏感文件，已拒绝读取"},
		{"sshd 配置目录", "/etc/ssh/sshd_config", "路径 /etc/ssh/sshd_config 为敏感文件，已拒绝读取"},
		{"shadow", "/etc/shadow", "路径 /etc/shadow 为敏感文件，已拒绝读取"},
		{"shadow- 子串命中", "/etc/shadow-", "路径 /etc/shadow- 为敏感文件，已拒绝读取"},
		{"aws 凭证", "/var/db/.aws/credentials", "路径 /var/db/.aws/credentials 为敏感文件，已拒绝读取"},
		{"文件名含 secret（扩展名合法也先拒）", "/home/u/secret.txt",
			"路径 /home/u/secret.txt 为敏感文件，已拒绝读取"},
		{"private_key", "/srv/myprivate_key_old", "路径 /srv/myprivate_key_old 为敏感文件，已拒绝读取"},
		{".key", "/etc/nginx/cert.key", "路径 /etc/nginx/cert.key 为敏感文件，已拒绝读取"},
		{"大小写归一后命中", "UPPER/ID_RSA", "路径 UPPER/ID_RSA 为敏感文件，已拒绝读取"},
		{"gnupg", "/home/u/.gnupg/pubring.kbx", "路径 /home/u/.gnupg/pubring.kbx 为敏感文件，已拒绝读取"},
		{"无扩展名允许（/etc/hosts）", "/etc/hosts", ""},
		{"相对无扩展名", "notes", ""},
		{"允许扩展名 .sh", "/tmp/run.sh", ""},
		{"前后空白先 strip", "  /tmp/run.sh  ", ""},
		{"扩展名大小写归一 .MD", "/home/u/notes.MD", ""},
		{"隐藏文件 .bashrc 允许", "/home/u/.bashrc", ""},
		{"隐藏文件无扩展名语义（.gitconfig）", "/home/u/.gitconfig", ""},
		{"隐藏文件无扩展名语义（.ssh_config）", "/home/u/.ssh_config", ""},
		{"纯点前缀隐藏文件", ".bashrc", ""},
		{"非法扩展名 .exe", "/home/u/app.exe",
			"路径 /home/u/app.exe 扩展名 .exe 不在允许列表（脚本/配置文件）内"},
		{"多段扩展名取最后", "/etc/hosts.deny",
			"路径 /etc/hosts.deny 扩展名 .deny 不在允许列表（脚本/配置文件）内"},
		{"目录分隔后的点不算扩展名", "/a/b.c/d", ""},
		{"敏感判定先于扩展名（错误串带 strip 后路径）", "  /etc/shadow  ",
			"路径 /etc/shadow 为敏感文件，已拒绝读取"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := validateReadPath(tc.in); got != tc.want {
				t.Fatalf("validateReadPath(%#v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// ---- os.path.splitext 等价（splitExt）：隐藏文件前导点语义 ----

func TestSplitExt(t *testing.T) {
	cases := []struct{ in, want string }{
		{".bashrc", ""},
		{"/a/.bashrc", ""},
		{"/a/.gitconfig", ""},
		{"..bashrc", ""},
		{"a..b", ".b"},
		{"/etc/hosts", ""},
		{"/etc/hosts.deny", ".deny"},
		{"/a/b.c/d", ""},
		{"", ""},
		{"a.txt", ".txt"},
		{"/a/b.tar.gz", ".gz"},
	}
	for _, tc := range cases {
		if got := splitExt(tc.in); got != tc.want {
			t.Errorf("splitExt(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// ---- _parse_file_out 三分支 golden（tools.py:58-77）----

func TestParseFileOut(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want string // 期望 JSON（键序 = Python dict 插入序）
	}{
		{"空输出 → unexpected output", "",
			`{"path":"a.txt","error":"unexpected output"}`},
		{"FILE_ERROR 带换行", "AIOPS_FILE_ERROR:no such file\n",
			`{"path":"a.txt","error":"a.txt: no such file"}`},
		{"FILE_ERROR reason 前后空白 strip", "AIOPS_FILE_ERROR:  permission denied  \n",
			`{"path":"a.txt","error":"a.txt: permission denied"}`},
		{"FILE_ERROR 无换行", "AIOPS_FILE_ERROR:denied",
			`{"path":"a.txt","error":"a.txt: denied"}`},
		{"FILE_ERROR 空 reason", "AIOPS_FILE_ERROR:",
			`{"path":"a.txt","error":"a.txt: "}`},
		{"SIZE + 内容多行", "AIOPS_SIZE:123\nhello\nworld\n",
			`{"path":"a.txt","size":123,"truncated":false,"content":"hello\nworld\n"}`},
		{"SIZE 零 + 无内容", "AIOPS_SIZE:0\n",
			`{"path":"a.txt","size":0,"truncated":false,"content":""}`},
		{"SIZE 无换行（partition 无分隔）", "AIOPS_SIZE:7",
			`{"path":"a.txt","size":7,"truncated":false,"content":""}`},
		{"SIZE 空白环绕数字", "AIOPS_SIZE: 42 \nx",
			`{"path":"a.txt","size":42,"truncated":false,"content":"x"}`},
		{"SIZE 恰等于 CAP → 不截断", "AIOPS_SIZE:10485760\nx",
			`{"path":"a.txt","size":10485760,"truncated":false,"content":"x"}`},
		{"SIZE 超过 CAP → truncated", "AIOPS_SIZE:10485761\nx",
			`{"path":"a.txt","size":10485761,"truncated":true,"content":"x"}`},
		{"SIZE 非数字 → unexpected output", "AIOPS_SIZE:abc\n",
			`{"path":"a.txt","error":"unexpected output"}`},
		{"未知首行 → unexpected output", "garbage\nx",
			`{"path":"a.txt","error":"unexpected output"}`},
		{"裸换行首行空 → unexpected output", "\nx",
			`{"path":"a.txt","error":"unexpected output"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := marshalStr(parseFileOut("a.txt", tc.out)); got != tc.want {
				t.Fatalf("parseFileOut = %s, want %s", got, tc.want)
			}
		})
	}
}

// ---- _read_file_cmd golden（tools.py:40-55，逐字节）----

func TestReadFileCmd(t *testing.T) {
	got := readFileCmd(shellQuote("/etc/hosts file"))
	want := "f='/etc/hosts file'\n" +
		"if [ ! -e \"$f\" ]; then printf 'AIOPS_FILE_ERROR:no such file\\n'\n" +
		"elif [ ! -f \"$f\" ] || [ -d \"$f\" ]; then printf 'AIOPS_FILE_ERROR:not a regular file\\n'\n" +
		"elif [ ! -r \"$f\" ]; then printf 'AIOPS_FILE_ERROR:permission denied\\n'\n" +
		"else\n" +
		"  sz=$(stat -c %s \"$f\" 2>/dev/null || stat -f %z \"$f\" 2>/dev/null || echo 0)\n" +
		"  printf 'AIOPS_SIZE:%s\\n' \"$sz\"\n" +
		"  head -c 10485760 \"$f\"\n" +
		"fi"
	if got != want {
		t.Fatalf("readFileCmd:\n got  %q\n want %q", got, want)
	}
	// 逐字 tripwire：模板主体必须子串命中 tools.py 原文（命中段避开 Python
	// 源码中的 \" 转义与行尾 \n 字面量——那些在源文件里写作 \"、\\n）。
	src := pySrc(t)
	for _, seg := range []string{
		"printf 'AIOPS_FILE_ERROR:no such file",
		"printf 'AIOPS_FILE_ERROR:not a regular file",
		"printf 'AIOPS_FILE_ERROR:permission denied",
		"sz=$(stat -c %s ",
		"stat -f %z ",
		"printf 'AIOPS_SIZE:%s",
		"head -c 10485760 ",
	} {
		if !strings.Contains(src, seg) {
			t.Errorf("tripwire 段未在 tools.py 命中: %q", seg)
		}
	}
}

// ---- first-hit 解析（tools.py:117-136）：逐行 strip、首个合法成员命中 ----

func TestFirstHit(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		fb   string
		ok   []string
		want string
	}{
		{"dnf 优先", "dnf\nyum\n", "unknown", []string{"dnf", "yum"}, "dnf"},
		{"非成员行跳过（is-active 输出）", "active\nfirewalld\n", "unknown",
			[]string{"firewalld", "iptables", "nftables"}, "firewalld"},
		{"空输出兜底", "", "unknown", []string{"dnf", "yum"}, "unknown"},
		{"纯换行兜底", "\n\n", "none", []string{"docker", "podman"}, "none"},
		{"行内空白 strip", "  yum  \n", "unknown", []string{"dnf", "yum"}, "yum"},
		{"iptables 首个命中", "inactive\niptables\nnftables\n", "unknown",
			[]string{"firewalld", "iptables", "nftables"}, "iptables"},
		{"runtime 命中 docker", "docker\npodman\n", "none",
			[]string{"docker", "podman", "nerdctl"}, "docker"},
		{"runtime 命中 podman", "podman\nnerdctl\n", "none",
			[]string{"docker", "podman", "nerdctl"}, "podman"},
		{"无命中兜底 none", "dnf\n", "none", []string{"docker", "podman"}, "none"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := firstHit(tc.raw, tc.fb, tc.ok...); got != tc.want {
				t.Fatalf("firstHit(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

// ---- get_system_env：17 命令逐字 + 返回键序 = Python dict 插入序 ----

func TestSystemEnvCmdsVerbatim(t *testing.T) {
	text := pySrc(t)
	wantKeys := []string{
		"os_release", "kernel", "arch", "hostname", "pm_detect", "selinux_mode",
		"block_devices", "disk_usage", "net_ifaces", "net_routes", "fw_backend",
		"fw_state", "running_services", "memory", "cron_jobs", "container_runtime",
		"containers",
	}
	if len(envCmds) != 17 {
		t.Fatalf("envCmds 数 = %d, want 17", len(envCmds))
	}
	for i, e := range envCmds {
		if e.Key != wantKeys[i] {
			t.Errorf("envCmds[%d].Key = %q, want %q（Python cmds 元组序）", i, e.Key, wantKeys[i])
		}
		if !strings.Contains(text, e.Cmd) {
			t.Errorf("envCmds[%d].Cmd 未在 tools.py 逐字命中: %q", i, e.Cmd)
		}
	}
}

func TestSystemEnvHandler(t *testing.T) {
	outs := []string{
		"Kylin Linux Advanced Server V10 (Sword)\n",     // os_release
		"5.10.0-60.18.0.50.oe2203.x86_64\n",             // kernel
		"x86_64\n",                                      // arch
		"kylin-host\n",                                  // hostname
		"dnf\nyum\n",                                    // pm_detect → dnf
		"Enforcing\n",                                   // selinux_mode
		"NAME   SIZE TYPE\nsda  100G disk\n",            // block_devices
		"Filesystem Size Used\n/dev/sda1 50G 20G\n",     // disk_usage
		"2: eth0 inet 192.168.1.10/24\n",                // net_ifaces
		"default via 192.168.1.1 dev eth0\n",            // net_routes
		"active\nfirewalld\n",                           // fw_backend → firewalld
		"public\n  target: default\n",                   // fw_state
		"sshd.service loaded active running\n",          // running_services
		"total        used        free\nMem:  15G 8G\n", // memory
		"0 3 * * * backup\n--- /etc/cron.d/ ---\n",      // cron_jobs
		"docker\n",                      // container_runtime → docker
		"web nginx:latest Up 2 hours\n", // containers
	}
	t.Run("键序 = Python dict 插入序 + first-hit 折叠", func(t *testing.T) {
		got := withExec(t, outs, nil)
		text, isErr := callTool(t, systemEnvHandler(), map[string]any{"host": "localhost"})
		if isErr {
			t.Fatal("isError 应为 false")
		}
		want := `{"os":{"release":"Kylin Linux Advanced Server V10 (Sword)",` +
			`"kernel":"5.10.0-60.18.0.50.oe2203.x86_64","arch":"x86_64","hostname":"kylin-host"},` +
			`"package_manager":"dnf","selinux_mode":"Enforcing",` +
			`"disk":{"block_devices":"NAME   SIZE TYPE\nsda  100G disk","usage":"Filesystem Size Used\n/dev/sda1 50G 20G"},` +
			`"network":{"interfaces":"2: eth0 inet 192.168.1.10/24","routes":"default via 192.168.1.1 dev eth0",` +
			`"firewall_backend":"firewalld","firewall_state":"public\n  target: default"},` +
			`"services":{"running":"sshd.service loaded active running"},` +
			`"memory":"total        used        free\nMem:  15G 8G",` +
			`"cron":"0 3 * * * backup\n--- /etc/cron.d/ ---",` +
			`"containers":{"runtime":"docker","instances":"web nginx:latest Up 2 hours"}}`
		if text != want {
			t.Fatalf("got:\n  %s\nwant:\n  %s", text, want)
		}
		if len(*got) != 17 {
			t.Fatalf("executor 收到 %d 条命令, want 17", len(*got))
		}
	})

	t.Run("解析失败兜底 unknown/unknown/none", func(t *testing.T) {
		empty := make([]string, 17)
		withExec(t, empty, nil)
		text, _ := callTool(t, systemEnvHandler(), map[string]any{"host": "localhost"})
		for _, frag := range []string{
			`"package_manager":"unknown"`, `"firewall_backend":"unknown"`, `"runtime":"none"`,
		} {
			if !strings.Contains(text, frag) {
				t.Errorf("兜底缺失 %s in %s", frag, text)
			}
		}
	})

	t.Run("批量执行失败 → 裸 error dict", func(t *testing.T) {
		withExec(t, nil, errors.New("SSH batch to localhost failed: boom"))
		text, isErr := callTool(t, systemEnvHandler(), map[string]any{"host": "localhost"})
		if isErr {
			t.Fatal("业务错误不走 isError")
		}
		if text != `{"error":"SSH batch to localhost failed: boom"}` {
			t.Fatalf("got %s", text)
		}
	})

	t.Run("check_host 失败透传且不触达 executor", func(t *testing.T) {
		got := withExec(t, nil, nil)
		text, _ := callTool(t, systemEnvHandler(), map[string]any{"host": "0.0.0.0"})
		if text != `{"error":"host 0.0.0.0 为保留/广播/链路本地地址"}` {
			t.Fatalf("got %s", text)
		}
		if len(*got) != 0 {
			t.Fatalf("executor 不应被调用: %v", *got)
		}
	})

	t.Run("缺 host → schema 校验错误（isError）", func(t *testing.T) {
		withExec(t, nil, nil)
		_, isErr := callTool(t, systemEnvHandler(), map[string]any{})
		if !isErr {
			t.Fatal("缺 host 应 isError=true")
		}
	})
}

// ---- read_files handler（tools.py:168-200）----

func TestReadFilesHandler(t *testing.T) {
	t.Run("paths 缺失 → paths 为空", func(t *testing.T) {
		got := withExec(t, nil, nil)
		text, isErr := callTool(t, readFilesHandler(), map[string]any{"host": "localhost"})
		if isErr {
			t.Fatal("业务错误不走 isError")
		}
		if text != `{"error":"paths 为空"}` {
			t.Fatalf("got %s", text)
		}
		if len(*got) != 0 {
			t.Fatalf("executor 不应被调用: %v", *got)
		}
	})

	t.Run("paths 空列表 → paths 为空", func(t *testing.T) {
		withExec(t, nil, nil)
		text, _ := callTool(t, readFilesHandler(),
			map[string]any{"host": "localhost", "paths": []any{}})
		if text != `{"error":"paths 为空"}` {
			t.Fatalf("got %s", text)
		}
	})

	t.Run("paths 非列表 → paths 为空", func(t *testing.T) {
		withExec(t, nil, nil)
		text, _ := callTool(t, readFilesHandler(),
			map[string]any{"host": "localhost", "paths": "/etc/hosts"})
		if text != `{"error":"paths 为空"}` {
			t.Fatalf("got %s", text)
		}
	})

	t.Run("混合路径：成功/敏感拒绝/文件错误/unexpected，files 按入参序", func(t *testing.T) {
		// outs 顺序 = 执行命令顺序（合法路径序）：/etc/hosts、/tmp/run.sh；
		// /nonexistent 无第三条输出 → 兜底空串 → unexpected output。
		got := withExec(t,
			[]string{"AIOPS_SIZE:6\nhello\n", "AIOPS_FILE_ERROR:no such file\n"}, nil)
		text, isErr := callTool(t, readFilesHandler(), map[string]any{
			"host":  "localhost",
			"paths": []any{"/etc/hosts", "  /etc/shadow  ", "/tmp/run.sh", "/nonexistent"},
		})
		if isErr {
			t.Fatal("isError 应为 false")
		}
		want := `{"files":[` +
			`{"path":"/etc/hosts","size":6,"truncated":false,"content":"hello\n"},` +
			`{"path":"  /etc/shadow  ","error":"路径 /etc/shadow 为敏感文件，已拒绝读取"},` +
			`{"path":"/tmp/run.sh","error":"/tmp/run.sh: no such file"},` +
			`{"path":"/nonexistent","error":"unexpected output"}]}`
		if text != want {
			t.Fatalf("got:\n  %s\nwant:\n  %s", text, want)
		}
		// 执行合法路径三条（shadow 被校验层拦截），strip 后 shlex.quote；outs
		// 仅两条 → /nonexistent 兜底空串 → unexpected output。
		wantCmds := []string{
			readFileCmd(shellQuote("/etc/hosts")),
			readFileCmd(shellQuote("/tmp/run.sh")),
			readFileCmd(shellQuote("/nonexistent")),
		}
		if !reflect.DeepEqual(*got, wantCmds) {
			t.Fatalf("executor 收到 %v, want %v", *got, wantCmds)
		}
	})

	t.Run("非字符串路径 → str(p) 路径 + 路径为空", func(t *testing.T) {
		got := withExec(t, []string{"AIOPS_SIZE:1\nx"}, nil)
		text, _ := callTool(t, readFilesHandler(), map[string]any{
			"host": "localhost", "paths": []any{"/etc/hosts", 5, true, nil},
		})
		want := `{"files":[` +
			`{"path":"/etc/hosts","size":1,"truncated":false,"content":"x"},` +
			`{"path":"5","error":"路径为空"},` +
			`{"path":"True","error":"路径为空"},` +
			`{"path":"None","error":"路径为空"}]}`
		if text != want {
			t.Fatalf("got:\n  %s\nwant:\n  %s", text, want)
		}
		if !reflect.DeepEqual(*got, []string{readFileCmd(shellQuote("/etc/hosts"))}) {
			t.Fatalf("executor 收到 %v", *got)
		}
	})

	t.Run("全部路径被拒 → 不触达 executor", func(t *testing.T) {
		got := withExec(t, nil, nil)
		text, _ := callTool(t, readFilesHandler(), map[string]any{
			"host": "localhost", "paths": []any{"/etc/shadow", "/etc/passwd"},
		})
		want := `{"files":[` +
			`{"path":"/etc/shadow","error":"路径 /etc/shadow 为敏感文件，已拒绝读取"},` +
			`{"path":"/etc/passwd","error":"路径 /etc/passwd 为敏感文件，已拒绝读取"}]}`
		if text != want {
			t.Fatalf("got %s", text)
		}
		if len(*got) != 0 {
			t.Fatalf("executor 不应被调用: %v", *got)
		}
	})

	t.Run("批量执行失败 → 裸 error dict", func(t *testing.T) {
		withExec(t, nil, errors.New("SSH batch to localhost failed: boom"))
		text, _ := callTool(t, readFilesHandler(), map[string]any{
			"host": "localhost", "paths": []any{"/etc/hosts"},
		})
		if text != `{"error":"SSH batch to localhost failed: boom"}` {
			t.Fatalf("got %s", text)
		}
	})

	t.Run("check_host 失败优先于 paths 校验", func(t *testing.T) {
		got := withExec(t, nil, nil)
		text, _ := callTool(t, readFilesHandler(), map[string]any{"host": "999.1.1.1"})
		if text == "" || !strings.Contains(text, "无法解析") {
			t.Fatalf("got %s", text)
		}
		if len(*got) != 0 {
			t.Fatalf("executor 不应被调用: %v", *got)
		}
	})
}

// ---- 执行层：随机定界符（script-assistant/common.py:215-218）与 Dial 外壳 ----

func TestRandomDelimiter(t *testing.T) {
	for i := 0; i < 8; i++ {
		d, err := randomDelimiter()
		if err != nil {
			t.Fatalf("randomDelimiter: %v", err)
		}
		if !strings.HasPrefix(d, sshx.BatchDelim) {
			t.Fatalf("delimiter %q 缺前缀 %q", d, sshx.BatchDelim)
		}
		suffix := strings.TrimPrefix(d, sshx.BatchDelim)
		if len(suffix) != 32 {
			t.Fatalf("delimiter 后缀长度 = %d, want 32 (token_hex(16))", len(suffix))
		}
		for _, c := range suffix {
			if !strings.ContainsRune("0123456789abcdef", c) {
				t.Fatalf("delimiter 后缀非 hex: %q", suffix)
			}
		}
	}
	// 两次调用不复用同一值（随机语义）。
	a, _ := randomDelimiter()
	b, _ := randomDelimiter()
	if a == b {
		t.Fatal("两次 randomDelimiter 结果相同，随机语义失效")
	}
}

func TestExecBatchDialErrorWrapped(t *testing.T) {
	prevLocal, prevDial := isLocalFn, dialFn
	isLocalFn = func(string) bool { return false }
	dialFn = func(host string, timeout int) (*sshx.Conn, error) {
		return nil, fmt.Errorf("SSH connect to %s 超时/失败（>%ds）: boom",
			host, min(timeout+5, 30))
	}
	t.Cleanup(func() { isLocalFn, dialFn = prevLocal, prevDial })

	const want = "SSH batch to remote-host failed: " +
		"SSH connect to remote-host 超时/失败（>30s）: boom"
	if _, err := execBatch("remote-host", []string{"cmd"}); err == nil || err.Error() != want {
		t.Fatalf("execBatch err = %v, want %s", err, want)
	}
}

// ---- Register：两工具注册序/描述逐字/schema required；manifest 消费同一注册面 ----

func TestRegister(t *testing.T) {
	const name = "script-assistant@register-test"
	srv := serverkit.Build(name, "0.1.0", Register)
	metas := serverkit.Tools(name)
	wantNames := []string{"get_system_env", "read_files"}
	if len(metas) != len(wantNames) {
		t.Fatalf("注册 %d 个工具, want %d", len(metas), len(wantNames))
	}
	text := pySrc(t)
	for i, m := range metas {
		if m.Name != wantNames[i] {
			t.Errorf("metas[%d].Name = %q, want %q", i, m.Name, wantNames[i])
		}
		if strings.TrimSpace(m.Desc) == "" {
			t.Errorf("%s 描述为空", wantNames[i])
			continue
		}
		// 描述逐字 tripwire：desc 首行必须 = tools.py 对应 docstring 首行原文
		// （docstring 续行在源码中带缩进，只对首行做子串命中——manifest 的
		// desc 字段同为描述首行，口径一致）。
		first := m.Desc
		if j := strings.IndexByte(first, '\n'); j >= 0 {
			first = first[:j]
		}
		if !strings.Contains(text, first) {
			t.Errorf("%s 描述首行未在 tools.py 逐字命中:\n  %s", wantNames[i], first)
		}
	}
	// schema required（parity 对齐面）：get_system_env=[host]，read_files=[host,paths]。
	resp := srv.HandleMessage(context.Background(),
		json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal tools/list: %v", err)
	}
	var lm struct {
		Result struct {
			Tools []struct {
				Name        string `json:"name"`
				InputSchema struct {
					Required []string `json:"required"`
				} `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(b, &lm); err != nil {
		t.Fatalf("unmarshal tools/list %s: %v", b, err)
	}
	if len(lm.Result.Tools) != 2 {
		t.Fatalf("tools/list %d 个工具, want 2", len(lm.Result.Tools))
	}
	for i, tl := range lm.Result.Tools {
		if tl.Name != wantNames[i] {
			t.Errorf("tools/list[%d] = %q, want %q", i, tl.Name, wantNames[i])
		}
		wantReq := []string{"host"}
		if i == 1 {
			wantReq = []string{"host", "paths"}
		}
		got := append([]string(nil), tl.InputSchema.Required...)
		if !reflect.DeepEqual(got, wantReq) {
			t.Errorf("%s required = %v, want %v", tl.Name, got, wantReq)
		}
	}

	// manifest 单源互检已上移 manifest 包测试（catalog 组合根：server 测试不反向引用 manifest）。
}
