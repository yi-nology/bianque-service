package credentials

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestStager(t *testing.T) (*Stager, *Store, string) {
	t.Helper()
	s := testStore(t)
	ctx := context.Background()
	// 跳板 + 目标机（via 链）+ kubeconfig 两条
	if _, err := s.Create(ctx, "ssh", "jump", map[string]string{"address": "10.0.0.2", "username": "u", "private_key": "KJ"}, nil, "global", "", "tester"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, "ssh", "host-01", map[string]string{"address": "10.1.1.39", "username": "ops", "private_key": "KP", "via": "jump"}, nil, "global", "", "tester"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, "kubeconfig", "prod", map[string]string{"kubeconfig": "apiVersion: v1\n"}, nil, "global", "", "tester"); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "run", "credentials")
	st, err := NewStager(loadBuiltin(t), s, root, "inst-a")
	if err != nil {
		t.Fatal(err)
	}
	// staging 目录布局属于上游（root/<instance>/<server>）；测试按同一布局拼路径。
	return st, s, filepath.Join(root, "inst-a")
}

func TestStageSSH(t *testing.T) {
	st, _, instRoot := newTestStager(t)
	out, err := st.Stage(context.Background(), "ask-ops", []string{"ssh:*"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Staged) != 2 { // jump + host-01（via 递归物化）
		t.Fatalf("staged = %v", out.Staged)
	}
	conf, err := os.ReadFile(filepath.Join(instRoot, "ask-ops", "ssh_config.d", "host-01.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(conf), "ProxyJump jump") || !strings.Contains(string(conf), "Host host-01") {
		t.Fatalf("Host 块异常:\n%s", conf)
	}
	key, err := os.ReadFile(filepath.Join(instRoot, "ask-ops", "keys", "host-01.pem"))
	if err != nil || string(key) != "KP" {
		t.Fatalf("私钥未物化: %q %v", key, err)
	}
	// env 注入：目录型跨实例去重为一条
	n := 0
	for _, e := range out.Env {
		if strings.HasPrefix(e, "BQ_SSH_CONFIG_DIR=") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("BQ_SSH_CONFIG_DIR 应去重为一条: %v", out.Env)
	}
	// 文件权限 0600
	fi, _ := os.Stat(filepath.Join(instRoot, "ask-ops", "keys", "host-01.pem"))
	if fi.Mode().Perm() != 0600 {
		t.Fatalf("私钥文件权限 = %v", fi.Mode().Perm())
	}
}

func TestStageKubeconfigMulti(t *testing.T) {
	st, s, _ := newTestStager(t)
	ctx := context.Background()
	if _, err := s.Create(ctx, "kubeconfig", "staging", map[string]string{"kubeconfig": "apiVersion: v1\nkind: Config\n"}, nil, "global", "", "tester"); err != nil {
		t.Fatal(err)
	}
	out, err := st.Stage(ctx, "k8s-mcp", []string{"kubeconfig:*"})
	if err != nil {
		t.Fatal(err)
	}
	kc := ""
	for _, e := range out.Env {
		if strings.HasPrefix(e, "KUBECONFIG=") {
			kc = e
		}
	}
	if strings.Count(kc, ":") != 1 {
		t.Fatalf("KUBECONFIG 应双路径冒号拼接: %q", kc)
	}
}

func TestStageSkipsDisabledAndMissing(t *testing.T) {
	st, s, _ := newTestStager(t)
	ctx := context.Background()
	if _, err := s.SetEnabled(ctx, "jump", false); err != nil {
		t.Fatal(err)
	}
	out, err := st.Stage(ctx, "ask-ops", []string{"ssh:host-01", "ssh:ghost"})
	if err != nil { // 缺失实例是运行数据问题：不报错，跳过留痕
		t.Fatal(err)
	}
	if len(out.Staged) != 0 {
		t.Fatalf("via 链上有禁用实例应整条跳过: %v", out.Staged)
	}
	names := make([]string, 0, len(out.Skipped))
	for _, sk := range out.Skipped {
		names = append(names, sk.Name)
	}
	joined := strings.Join(names, ",")
	if !strings.Contains(joined, "host-01") || !strings.Contains(joined, "ghost") {
		t.Fatalf("skipped 应含两实例: %v", out.Skipped)
	}
}

func TestStagePathConfinement(t *testing.T) {
	st, _, _ := newTestStager(t)
	out, err := st.Stage(context.Background(), "ask-ops", []string{"ssh:*"})
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range out.Files {
		if strings.Contains(rel, "..") {
			t.Fatalf("路径逃逸: %s", rel)
		}
	}
}

func TestStagedServersReverseLookup(t *testing.T) {
	st, _, _ := newTestStager(t)
	ctx := context.Background()
	if _, err := st.Stage(ctx, "ask-ops", []string{"ssh:host-01"}); err != nil {
		t.Fatal(err)
	}
	if got := st.StagedServers("host-01"); len(got) != 1 || got[0] != "ask-ops" {
		t.Fatalf("反查异常: %v", got)
	}
	if got := st.StagedServers("jump"); len(got) != 0 { // 跳板是递归物化，不计入 loaded 请求面
		t.Logf("jump 反查 = %v（递归物化实例不登记为独立请求）", got)
	}
}

func TestUnknownRefTypeFails(t *testing.T) {
	st, _, _ := newTestStager(t)
	if _, err := st.Stage(context.Background(), "ask-ops", []string{"mysql:*"}); err == nil {
		t.Fatal("未声明类型引用应报错（conf fail-fast 运行时兜底）")
	}
}

// TestStagePruneStaleFiles 自挖修复回归：写-后-剪——陈旧文件与 .tmp 残留被剪除，
// 有效文件保留（且不再先 RemoveAll，resync 期间目录始终完整）。
func TestStagePruneStaleFiles(t *testing.T) {
	st, _, instRoot := newTestStager(t)
	ctx := context.Background()
	if _, err := st.Stage(ctx, "ask-ops", []string{"ssh:*"}); err != nil {
		t.Fatal(err)
	}
	// 伪装陈旧产物：上轮遗留的 conf/key 与崩溃残留 .tmp
	serverDir := filepath.Join(instRoot, "ask-ops")
	stale := []string{
		filepath.Join(serverDir, "ssh_config.d", "ghost.conf"),
		filepath.Join(serverDir, "keys", "ghost.pem"),
		filepath.Join(serverDir, "ssh_config.d", "host-01.conf.tmp"),
		filepath.Join(serverDir, "stray.txt"),
	}
	for _, f := range stale {
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("stale"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.Stage(ctx, "ask-ops", []string{"ssh:*"}); err != nil {
		t.Fatal(err)
	}
	for _, f := range stale {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Fatalf("陈旧文件应被剪除: %s", f)
		}
	}
	conf, err := os.ReadFile(filepath.Join(serverDir, "ssh_config.d", "host-01.conf"))
	if err != nil || !strings.Contains(string(conf), "Host host-01") {
		t.Fatalf("有效文件应保留: %v", err)
	}
	key, err := os.ReadFile(filepath.Join(serverDir, "keys", "host-01.pem"))
	if err != nil || string(key) != "KP" {
		t.Fatalf("有效密钥应保留: %v", err)
	}
}
