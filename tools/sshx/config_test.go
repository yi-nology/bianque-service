package sshx

import (
	"os"
	"path/filepath"
	"testing"
)

// withConfigDir 注入 BQ_SSH_CONFIG_DIR 来源（测试不碰真实环境）。
func withConfigDir(t *testing.T, dir string) {
	t.Helper()
	orig := configDirFn
	configDirFn = func() string { return dir }
	t.Cleanup(func() { configDirFn = orig })
}

// withPasswordsDir 注入 BQ_SSH_PASSWORDS_DIR 来源。
func withPasswordsDir(t *testing.T, dir string) {
	t.Helper()
	orig := passwordsDirFn
	passwordsDirFn = func() string { return dir }
	t.Cleanup(func() { passwordsDirFn = orig })
}

// withHome 注入用户 HOME 来源（回退 ~/.ssh/config 用，隔离真实 HOME）。
func withHome(t *testing.T, dir string) {
	t.Helper()
	orig := homeFn
	homeFn = func() (string, error) { return dir, nil }
	t.Cleanup(func() { homeFn = orig })
}

// writeConf 写 fixture 文件（自动建目录）。
func writeConf(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// 移植真相源：ask-ops/common.py:158-170（sources 组装）：BQ_SSH_CONFIG_DIR 非空→
// sorted(glob("*.conf"))；sources 为空才回退 ~/.ssh/config；每次调用重读。
func TestConfigForSources(t *testing.T) {
	t.Run("凭证目录两文件合并、优先于 HOME（同名键先见者胜，paramiko 5.0 lookup 语义）", func(t *testing.T) {
		dir := t.TempDir()
		home := t.TempDir()
		writeConf(t, filepath.Join(dir, "01.conf"), "Host web\n  User u1\n  HostName 10.0.0.1\n")
		writeConf(t, filepath.Join(dir, "02.conf"), "Host web\n  User u2\n  Port 2202\n")
		writeConf(t, filepath.Join(dir, "readme.txt"), "Host web\n  User unoise\n") // 非 *.conf 不参与
		writeConf(t, filepath.Join(home, ".ssh", "config"), "Host web\n  User uhome\n  Port 2299\n")
		withConfigDir(t, dir)
		withHome(t, home)
		got := ConfigFor("web")
		want := HostCfg{Hostname: "10.0.0.1", User: "u1", Port: 2202} // user/hostname 见于 01，port 见于 02；HOME 未解析
		if got != want {
			t.Fatalf("ConfigFor(web) = %+v, want %+v", got, want)
		}
	})
	t.Run("未设凭证目录 → 回退 ~/.ssh/config", func(t *testing.T) {
		home := t.TempDir()
		writeConf(t, filepath.Join(home, ".ssh", "config"), "Host web\n  HostName 10.9.9.9\n  User uhome\n  Port 2222\n")
		withConfigDir(t, "")
		withHome(t, home)
		got := ConfigFor("web")
		want := HostCfg{Hostname: "10.9.9.9", User: "uhome", Port: 2222}
		if got != want {
			t.Fatalf("ConfigFor(web) = %+v, want %+v", got, want)
		}
	})
	t.Run("凭证目录存在但无 *.conf → 仍回退 ~/.ssh/config（仅 sources 为空才回退）", func(t *testing.T) {
		dir := t.TempDir()
		home := t.TempDir()
		writeConf(t, filepath.Join(dir, "notes.txt"), "Host web\n  User unoise\n")
		writeConf(t, filepath.Join(home, ".ssh", "config"), "Host web\n  HostName 10.9.9.9\n")
		withConfigDir(t, dir)
		withHome(t, home)
		got := ConfigFor("web")
		want := HostCfg{Hostname: "10.9.9.9"}
		if got != want {
			t.Fatalf("ConfigFor(web) = %+v, want %+v", got, want)
		}
	})
	t.Run("回退源不存在 → 零值（paramiko 未解析任何源 → {}）", func(t *testing.T) {
		withConfigDir(t, "")
		withHome(t, t.TempDir()) // 无 .ssh/config
		if got := ConfigFor("web"); got != (HostCfg{}) {
			t.Fatalf("ConfigFor(web) = %+v, want 零值", got)
		}
	})
	t.Run("目录内文件不可读 → 整体零值（Python open 异常 → {}）", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root 下 chmod 000 仍可读，无法构造")
		}
		dir := t.TempDir()
		home := t.TempDir()
		writeConf(t, filepath.Join(dir, "a.conf"), "Host web\n  User u1\n")
		if err := os.Chmod(filepath.Join(dir, "a.conf"), 0o000); err != nil {
			t.Fatal(err)
		}
		writeConf(t, filepath.Join(home, ".ssh", "config"), "Host web\n  User uhome\n")
		withConfigDir(t, dir)
		withHome(t, home)
		if got := ConfigFor("web"); got != (HostCfg{}) {
			t.Fatalf("ConfigFor(web) = %+v, want 零值", got)
		}
	})
	t.Run("每次调用重读（不缓存，平台新建凭证即刻可测）", func(t *testing.T) {
		dir := t.TempDir()
		withConfigDir(t, dir)
		withHome(t, t.TempDir())
		conf := filepath.Join(dir, "a.conf")
		writeConf(t, conf, "Host web\n  HostName 10.0.0.1\n")
		if got := ConfigFor("web"); got.Hostname != "10.0.0.1" {
			t.Fatalf("第一次 ConfigFor = %+v, want HostName 10.0.0.1", got)
		}
		writeConf(t, conf, "Host web\n  HostName 10.0.0.2\n")
		if got := ConfigFor("web"); got.Hostname != "10.0.0.2" {
			t.Fatalf("重读 ConfigFor = %+v, want HostName 10.0.0.2", got)
		}
	})
	t.Run("默认接线读真实环境变量（HOME 注入 tempdir，不碰真实 HOME）", func(t *testing.T) {
		dir := t.TempDir()
		home := t.TempDir()
		writeConf(t, filepath.Join(dir, "a.conf"), "Host web\n  User uenv\n")
		t.Setenv("BQ_SSH_CONFIG_DIR", dir)
		t.Setenv("HOME", home)
		got := ConfigFor("web")
		if got.User != "uenv" {
			t.Fatalf("ConfigFor(web) = %+v, want User uenv（默认 configDirFn/homeFn 接线）", got)
		}
	})
}

// 移植真相源：paramiko SSHConfig.lookup（先见值胜出）+ Host 模式 fnmatch 语义。
func TestConfigForHostPatterns(t *testing.T) {
	setup := func(t *testing.T, conf string) {
		t.Helper()
		dir := t.TempDir()
		writeConf(t, filepath.Join(dir, "a.conf"), conf)
		withConfigDir(t, dir)
		withHome(t, t.TempDir())
	}
	const tiered = "Host 10.0.0.1\n  User uexact\n  Port 2201\n\n" +
		"Host 10.*\n  User uwild\n  Port 2202\n\n" +
		"Host *\n  User uall\n  Port 2203\n"
	t.Run("精确块优先于 * 通配（先匹配先赢）", func(t *testing.T) {
		setup(t, tiered)
		got := ConfigFor("10.0.0.1")
		want := HostCfg{User: "uexact", Port: 2201}
		if got != want {
			t.Fatalf("ConfigFor(10.0.0.1) = %+v, want %+v", got, want)
		}
	})
	t.Run("前缀通配 10.* 命中", func(t *testing.T) {
		setup(t, tiered)
		got := ConfigFor("10.1.2.3")
		want := HostCfg{User: "uwild", Port: 2202}
		if got != want {
			t.Fatalf("ConfigFor(10.1.2.3) = %+v, want %+v", got, want)
		}
	})
	t.Run("catch-all 兜底", func(t *testing.T) {
		setup(t, tiered)
		got := ConfigFor("8.8.8.8")
		want := HostCfg{User: "uall", Port: 2203}
		if got != want {
			t.Fatalf("ConfigFor(8.8.8.8) = %+v, want %+v", got, want)
		}
	})
	t.Run("无 catch-all 且未命中 → 零值", func(t *testing.T) {
		setup(t, "Host 10.*\n  User uwild\n")
		if got := ConfigFor("8.8.8.8"); got != (HostCfg{}) {
			t.Fatalf("ConfigFor(8.8.8.8) = %+v, want 零值", got)
		}
	})
	t.Run("Host 行多模式空格分隔", func(t *testing.T) {
		setup(t, "Host a1 a2 10.*\n  User umulti\n")
		for _, host := range []string{"a1", "a2", "10.9.9.9"} {
			if got := ConfigFor(host); got.User != "umulti" {
				t.Fatalf("ConfigFor(%s) = %+v, want User umulti", host, got)
			}
		}
		if got := ConfigFor("b"); got != (HostCfg{}) {
			t.Fatalf("ConfigFor(b) = %+v, want 零值", got)
		}
	})
}

// 移植真相源：ask-ops/common.py:184-193（hostname/user/identityfile[0]/port/proxyjump
// 提取）+ probe_host 的容器端口映射场景（common.py:104-106）。
func TestConfigForExtraction(t *testing.T) {
	setup := func(t *testing.T, conf string) {
		t.Helper()
		dir := t.TempDir()
		writeConf(t, filepath.Join(dir, "a.conf"), conf)
		withConfigDir(t, dir)
		withHome(t, t.TempDir())
	}
	t.Run("别名 + HostName + Port 2222（容器端口映射场景）完整提取", func(t *testing.T) {
		setup(t, "Host ctn\n  HostName 127.0.0.1\n  User root\n  Port 2222\n  IdentityFile /keys/ctn\n")
		got := ConfigFor("ctn")
		want := HostCfg{Hostname: "127.0.0.1", User: "root", KeyFile: "/keys/ctn", Port: 2222}
		if got != want {
			t.Fatalf("ConfigFor(ctn) = %+v, want %+v", got, want)
		}
	})
	t.Run("IdentityFile 多行取第一个", func(t *testing.T) {
		setup(t, "Host k\n  IdentityFile /k/one\n  IdentityFile /k/two\n")
		if got := ConfigFor("k"); got.KeyFile != "/k/one" {
			t.Fatalf("ConfigFor(k).KeyFile = %q, want /k/one", got.KeyFile)
		}
	})
	t.Run("通配块 IdentityFile 不覆盖先见块（identityfile[0] 取首块）", func(t *testing.T) {
		setup(t, "Host k\n  IdentityFile /k/one\n\nHost *\n  IdentityFile /k/catchall\n")
		if got := ConfigFor("k"); got.KeyFile != "/k/one" {
			t.Fatalf("ConfigFor(k).KeyFile = %q, want /k/one", got.KeyFile)
		}
	})
	t.Run("ProxyJump 透传（单层跳板别名 / user@host:port）", func(t *testing.T) {
		setup(t, "Host via\n  ProxyJump viaalias\n\nHost via2\n  ProxyJump jumpuser@10.0.0.254:2222\n")
		if got := ConfigFor("via"); got.ProxyJump != "viaalias" {
			t.Fatalf("ConfigFor(via).ProxyJump = %q, want viaalias", got.ProxyJump)
		}
		if got := ConfigFor("via2"); got.ProxyJump != "jumpuser@10.0.0.254:2222" {
			t.Fatalf("ConfigFor(via2).ProxyJump = %q, want jumpuser@10.0.0.254:2222", got.ProxyJump)
		}
	})
	t.Run("Key=Value 形态与 = 两侧空白（paramiko SETTINGS_REGEX 两种分隔）", func(t *testing.T) {
		setup(t, "Host eq\n  HostName=1.2.3.4\n  User = spaced\n\tPort=2223\n")
		got := ConfigFor("eq")
		want := HostCfg{Hostname: "1.2.3.4", User: "spaced", Port: 2223}
		if got != want {
			t.Fatalf("ConfigFor(eq) = %+v, want %+v", got, want)
		}
	})
	t.Run("键名大小写不敏感", func(t *testing.T) {
		setup(t, "Host CASE\n  HOSTNAME 5.6.7.8\n  hOsTnAmE 5.6.7.9\n  PORT 2224\n")
		got := ConfigFor("CASE")
		want := HostCfg{Hostname: "5.6.7.8", Port: 2224} // 同块同名键先见者胜
		if got != want {
			t.Fatalf("ConfigFor(CASE) = %+v, want %+v", got, want)
		}
	})
	t.Run("注释与未知键忽略（含 Match 开块隔离、ProxyCommand/Include）", func(t *testing.T) {
		setup(t, "# 全行注释\n"+
			"Host ok\n"+
			"  User uok\n"+
			"  ProxyCommand ssh -W %h:%p jumphost\n"+
			"  Include ~/.ssh/conf.d/*\n"+
			"  ProxyKeepAlive yes\n"+
			"\n"+
			"Match all\n"+
			"  User umatch\n"+
			"  HostName 9.9.9.9\n")
		got := ConfigFor("ok")
		want := HostCfg{User: "uok"} // Match 块内容不得并入 ok 块
		if got != want {
			t.Fatalf("ConfigFor(ok) = %+v, want %+v", got, want)
		}
	})
	t.Run("垃圾行忽略不报错（paramiko 会 raise，Go 按规约放宽为跳过）", func(t *testing.T) {
		setup(t, "Host g\n  User ug\n  !!!garbage\n")
		got := ConfigFor("g")
		want := HostCfg{User: "ug"}
		if got != want {
			t.Fatalf("ConfigFor(g) = %+v, want %+v", got, want)
		}
	})
	t.Run("Port 非数字 → 整体零值（Python int() 异常 → {}，全键丢弃）", func(t *testing.T) {
		setup(t, "Host badp\n  HostName 1.1.1.1\n  User u\n  Port notanumber\n")
		if got := ConfigFor("badp"); got != (HostCfg{}) {
			t.Fatalf("ConfigFor(badp) = %+v, want 零值", got)
		}
	})
	t.Run("查 configHostname 默认钩子：命中别名 + ValidateHost 端到端通过", func(t *testing.T) {
		dir := t.TempDir()
		writeConf(t, filepath.Join(dir, "a.conf"), "Host myctn\n  HostName 127.0.0.1\n")
		withConfigDir(t, dir)
		withHome(t, t.TempDir())
		if got := configHostname("myctn"); got != "127.0.0.1" {
			t.Fatalf("configHostname(myctn) = %q, want 127.0.0.1", got)
		}
		if err := ValidateHost("myctn"); err != nil {
			t.Fatalf("ValidateHost(myctn) = %v, want nil（别名回退 127.0.0.1 可解析）", err)
		}
		if got := configHostname("nohit"); got != "" {
			t.Fatalf("configHostname(nohit) = %q, want 空串", got)
		}
	})
}

// 移植真相源：ask-ops/common.py:194-204（BQ_SSH_PASSWORDS_DIR/<host>，
// 守卫 "/\\" 与 ".." 子串，读失败降级，.strip() 去首尾空白）。
func TestPasswordFor(t *testing.T) {
	t.Run("正常读取：去尾换行", func(t *testing.T) {
		dir := t.TempDir()
		writeConf(t, filepath.Join(dir, "web1"), "s3cret\n")
		withPasswordsDir(t, dir)
		pw, ok := PasswordFor("web1")
		if !ok || pw != "s3cret" {
			t.Fatalf("PasswordFor(web1) = (%q, %v), want (s3cret, true)", pw, ok)
		}
	})
	t.Run("首尾空白均剥离（Python .strip() 语义）", func(t *testing.T) {
		dir := t.TempDir()
		writeConf(t, filepath.Join(dir, "web1"), "\n  s3cret  \n")
		withPasswordsDir(t, dir)
		pw, ok := PasswordFor("web1")
		if !ok || pw != "s3cret" {
			t.Fatalf("PasswordFor(web1) = (%q, %v), want (s3cret, true)", pw, ok)
		}
	})
	t.Run("目录未设/为空 → false", func(t *testing.T) {
		withPasswordsDir(t, "")
		if pw, ok := PasswordFor("web1"); ok {
			t.Fatalf("PasswordFor(web1) = (%q, true), want false", pw)
		}
	})
	t.Run("文件不存在 → false", func(t *testing.T) {
		withPasswordsDir(t, t.TempDir())
		if pw, ok := PasswordFor("missing"); ok {
			t.Fatalf("PasswordFor(missing) = (%q, true), want false", pw)
		}
	})
	t.Run("目标是目录 → false", func(t *testing.T) {
		dir := t.TempDir()
		writeConf(t, filepath.Join(dir, "adir", "keep"), "x")
		withPasswordsDir(t, dir)
		if pw, ok := PasswordFor("adir"); ok {
			t.Fatalf("PasswordFor(adir) = (%q, true), want false", pw)
		}
	})
	t.Run("路径穿越拒绝（Python 守卫 any(c in \"/\\\\\") or \"..\" in host）", func(t *testing.T) {
		dir := t.TempDir()
		withPasswordsDir(t, dir)
		for _, host := range []string{"../etc/passwd", "..", "a/b", `a\b`, "a..b", "abc/../.."} {
			if pw, ok := PasswordFor(host); ok {
				t.Fatalf("PasswordFor(%q) = (%q, true), want false", host, pw)
			}
		}
	})
	t.Run("空 host → false", func(t *testing.T) {
		withPasswordsDir(t, t.TempDir())
		if pw, ok := PasswordFor(""); ok {
			t.Fatalf("PasswordFor(\"\") = (%q, true), want false", pw)
		}
	})
	t.Run("默认接线读真实环境变量", func(t *testing.T) {
		dir := t.TempDir()
		writeConf(t, filepath.Join(dir, "envhost"), "pw-env\n")
		t.Setenv("BQ_SSH_PASSWORDS_DIR", dir)
		pw, ok := PasswordFor("envhost")
		if !ok || pw != "pw-env" {
			t.Fatalf("PasswordFor(envhost) = (%q, %v), want (pw-env, true)", pw, ok)
		}
	})
}
