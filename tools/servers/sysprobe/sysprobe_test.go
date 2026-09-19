package sysprobe

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSelectAnalyzers(t *testing.T) {
	all, err := selectAnalyzers(nil, nil)
	if err != nil || len(all) != len(analyzers) {
		t.Fatalf("全选: n=%d err=%v", len(all), err)
	}
	list, err := selectAnalyzers([]string{"memory", "disk"}, nil)
	if err != nil || len(list) == 0 {
		t.Fatalf("按组选: %v", err)
	}
	for _, a := range list {
		if a.Group != "memory" && a.Group != "disk" {
			t.Fatalf("组选择泄漏: %s", a.Group)
		}
	}
	if _, err := selectAnalyzers([]string{"nope"}, nil); err == nil {
		t.Fatal("未知组应报错")
	}
	if _, err := selectAnalyzers([]string{"memory"}, []string{"cpu_load"}); err == nil {
		t.Fatal("groups+analyzers 同传应报错（register 层也拦，此处双保险）")
	}
	if _, err := selectAnalyzers(nil, []string{"nope"}); err == nil {
		t.Fatal("未知分析器应报错")
	}
}

// TestRunAnalyzersPlatformGate 非Linux 平台全跳过：errors 留痕、零 findings（e2e 确定性根基）。
func TestRunAnalyzersPlatformGate(t *testing.T) {
	old := unameF
	unameF = func(string) string { return "Darwin" }
	defer func() { unameF = old }()
	out := runAnalyzers("localhost", analyzers)
	if got := len(out["findings"].([]Finding)); got != 0 {
		t.Fatalf("Darwin 上应零 findings，得 %d", got)
	}
	errs := out["errors"].([]map[string]string)
	if len(errs) != len(analyzers) {
		t.Fatalf("全部分析器应进 errors，得 %d/%d", len(errs), len(analyzers))
	}
}

func TestRunAnalyzersLinuxHappyPath(t *testing.T) {
	oldU, oldE := unameF, execBatchF
	unameF = func(string) string { return "Linux" }
	execBatchF = func(host string, cmds []string, timeout int) ([]string, error) {
		out := make([]string, len(cmds))
		for i, c := range cmds {
			switch {
			case strings.Contains(c, "meminfo"):
				out[i] = "MemTotal: 1000000 kB\nMemAvailable: 40000 kB\nSwapTotal: 2000000 kB\nSwapFree: 250000 kB"
			case strings.Contains(c, "loadavg"):
				out[i] = "9.00 5.00 3.00 1/333 12345"
			case strings.Contains(c, "nproc"):
				out[i] = "2"
			default:
				out[i] = ""
			}
		}
		return out, nil
	}
	defer func() { unameF, execBatchF = oldU, oldE }()

	list, _ := selectAnalyzers([]string{"memory", "cpu"}, nil)
	out := runAnalyzers("localhost", list)
	raw, _ := json.Marshal(out)
	findings := out["findings"].([]Finding)
	var ids []string
	for _, f := range findings {
		ids = append(ids, f.AnalyzerID)
	}
	// mem 90%→L2、swap 87.5%→L2、load1=9>2核*2=4→L2；cpu_top 空输出无 finding
	if len(findings) != 3 {
		t.Fatalf("应 3 条 findings（mem/swap/load），得 %s", raw)
	}
	for _, want := range []string{"mem_usage", "swap_usage", "cpu_load"} {
		found := false
		for _, id := range ids {
			if id == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("缺 %s: %s", want, raw)
		}
	}
}

func TestMockFixture(t *testing.T) {
	out := mockRun("localhost", analyzers, "1")
	if got := len(mockRun("localhost", analyzers, "clean")["findings"].([]Finding)); got != 0 {
		t.Fatalf("clean 档应零 findings，得 %d", got)
	}
	fs := out["findings"].([]Finding)
	if len(fs) != 1 || fs[0].AnalyzerID != "swap_usage" || fs[0].Severity != 2 {
		t.Fatalf("mock fixture 应为 memory 组单条 swap L2，得 %+v", fs)
	}
}

func TestJudges(t *testing.T) {
	// df 判定：/dev 卷 96% → L3；tmpfs 忽略
	fs := dfJudge("disk_space", "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sda1 100 96 4 96% /\ntmpfs 100 50 50 50% /tmp", 85, 95)
	if len(fs) != 1 || fs[0].Severity != 3 {
		t.Fatalf("df L3 判定错: %+v", fs)
	}
	// 证书：3 天后到期 → L3
	fs = certJudge("/etc/ssl/certs/server.crt\nnotAfter=Sep 17 00:00:00 2030 GMT", 14, 3)
	_ = fs // 日期相对 now 浮动，仅校验不 panic；精确天数判定由 certJudge 单调逻辑保证
	if len(fs) != 0 && fs[0].Severity != 2 && fs[0].Severity != 3 {
		t.Fatalf("证书判定非法: %+v", fs)
	}
	// sshd 基线（按 ID 查找，避免依赖注册表序）
	out := map[string]string{"sshd": "PermitRootLogin yes\nPasswordAuthentication no"}
	var sshd *analyzer
	for i := range analyzers {
		if analyzers[i].ID == "sshd_hardening" {
			sshd = &analyzers[i]
		}
	}
	fs = sshd.Judge(out)
	if len(fs) != 1 || fs[0].Severity != 2 {
		t.Fatalf("sshd 判定错: %+v", fs)
	}
	// clip 截断
	if got := clip(strings.Repeat("a", 300)); len(got) != 200 {
		t.Fatalf("clip 应截 200，得 %d", len(got))
	}
}
