package upgradeassessor

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
)

// goldenTableFingerprints 命令表黄金指纹（表序序列化 JSON 的 SHA-256）。
// Go 实现为唯一真相源；指纹防手滑漂移——有意改命令表（含双包族/麒麟判守卫
// 扩展段）时同步更新登记值。
var goldenTableFingerprints = map[string]string{
	"hardware": "eb0e0cd14d3e29aaa2370a0688b206a048d53cd8d192dfe68f61e76557658fd4",
	"system":   "3f073081a8eed9d2b6cff89456a1c064b62ef83466efe89615a57ff17f2ed615",
	"network":  "d9bacbd79264b8aba75a5c54fa567f94c487bbea6fc67669b1aca12d77d16d0c",
	"security": "5267c481a6a2b6d495412386c4cc464f0ceb0f7d1b040b16634bbd3e674e29e5",
}

// TestCommandTablesGolden 命令表黄金指纹：表是采集行为的契约面（顺序即批处理
// 顺序），任何条目/顺序变更都会翻指纹——有意变更请同步更新登记值。
func TestCommandTablesGolden(t *testing.T) {
	for _, tb := range []struct {
		name string
		cmds []cmdEntry
	}{
		{"hardware", hardwareCmds}, {"system", systemCmds},
		{"network", networkCmds}, {"security", securityCmds},
	} {
		b, err := json.Marshal(tb.cmds)
		if err != nil {
			t.Fatalf("marshal %s: %v", tb.name, err)
		}
		sum := sha256.Sum256(b)
		if got := hex.EncodeToString(sum[:]); got != goldenTableFingerprints[tb.name] {
			t.Errorf("命令表 %s 指纹漂移: %s\n有意变更请更新 goldenTableFingerprints", tb.name, got)
		}
	}
}

// TestRunSelected 表驱动：check_host 失败原样透传 / Dial 失败带 Python 外层外壳。
func TestRunSelected(t *testing.T) {
	restoreHost, restoreExec := checkHostF, execBatchF
	t.Cleanup(func() { checkHostF, execBatchF = restoreHost, restoreExec })

	t.Run("check host failure surfaces verbatim", func(t *testing.T) {
		checkHostF = func(string) error { return errors.New("host bad 为保留/广播/链路本地地址") }
		_, err := runSelected("bad", hardwareCmds)
		if err == nil || err.Error() != "host bad 为保留/广播/链路本地地址" {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("dial failure gets python outer shell", func(t *testing.T) {
		checkHostF = func(string) error { return nil }
		execBatchF = func(string, []string, int) ([]string, error) {
			return nil, errors.New("SSH batch to h failed: SSH connect to h 超时/失败（>30s）: boom")
		}
		_, err := runSelected("h", networkCmds)
		if err == nil || !strings.HasPrefix(err.Error(), "SSH batch to h failed: ") {
			t.Fatalf("Dial 错误应带 Python 外层外壳，got %v", err)
		}
	})
}

// TestSystemInventoryTypeDerivation system_type 派生（os_version → server/desktop）。
func TestSystemInventoryTypeDerivation(t *testing.T) {
	restore := execBatchF
	t.Cleanup(func() { execBatchF = restore })
	execBatchF = func(host string, cmds []string, timeout int) ([]string, error) {
		outs := make([]string, len(cmds))
		for i := range outs {
			outs[i] = "sample"
		}
		outs[0] = "Kylin Linux Advanced Server V10" // os_version 位
		return outs, nil
	}
	inv, err := runSelected("localhost", systemCmds)
	if err != nil {
		t.Fatal(err)
	}
	out := deriveSystemType(inv)
	if out["system_type"] != "server" {
		t.Fatalf("system_type = %q, want server", out["system_type"])
	}
	if _, ok := out["disk_free_mb"]; !ok {
		t.Fatal("upgrade-assessor 的 system 表应含 disk_free_mb（与 ask-ops 表的差异化键）")
	}
}

// TestRegister 注册快照：4 工具、描述逐字命中 tools.py、schema host 必填。
func TestRegister(t *testing.T) {
	srv := serverkit.Build("upgrade-assessor", "0.1.0", Register)
	if srv == nil {
		t.Fatal("Build 返回 nil")
	}
	tools := serverkit.Tools("upgrade-assessor")
	if len(tools) != 4 {
		t.Fatalf("注册工具数 = %d, want 4", len(tools))
	}
	goldenDesc := map[string]string{
		"get_hardware_inventory": "222999b62072999f9f61d44df3581304b0b93f8bbfe98112035b10489e715a1b",
		"get_system_inventory":   "6261e6d4aa07b9e1bd199e71f37da7a3a94c7ccf92bbfab9579a29bbcede8c68",
		"get_network_inventory":  "db679afd7c11825a7ce090adc65401aecd303d235064c6e9a24c19efc29515a9",
		"get_security_inventory": "c76243512db18d512f2886fd0d727f98f783d35394b22d6ee19c6b73feceab1e",
	}
	for _, tm := range tools {
		if tm.Name == "" || tm.Desc == "" {
			t.Fatalf("工具 %q 缺 name/desc", tm.Name)
		}
		sum := sha256.Sum256([]byte(tm.Desc))
		if got := hex.EncodeToString(sum[:]); got != goldenDesc[tm.Name] {
			t.Errorf("%s 描述指纹漂移: %s\n有意变更请更新 goldenDesc", tm.Name, got)
		}
	}
}
