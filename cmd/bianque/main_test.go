package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/oekit/logx"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// TestDrainShutdownBudget 停机预算三档（批次四百八十二收编、harness#24 起走
// hdrain.ShutdownBudget 后钉）：
// 0=缺省（drain.DefaultTimeout 60s+15s）、负=排水关闭仍取缺省、正值透传。
func TestDrainShutdownBudget(t *testing.T) {
	cases := []struct {
		name string
		d    conf.Duration
		want time.Duration
	}{
		{"零取缺省", conf.Duration(0), 75 * time.Second},
		{"负值取缺省（排水关闭）", conf.Duration(-1), 75 * time.Second},
		{"正值透传", conf.Duration(30 * time.Second), 45 * time.Second},
	}
	for _, c := range cases {
		cfg := &conf.Config{}
		cfg.Scheduler.DrainTimeout = c.d
		if got := drainShutdownBudget(cfg); got != c.want {
			t.Errorf("%s: drainShutdownBudget = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestSeedExpertsSkipsMarketPacks 社区接管保护：带 provenance.json 的包目录在
// force 补缺（--init-experts）时也不得被塞入种子文件——否则内置版残留会混进
// 社区版造成两源缝合；非接管目录照常补缺。
func TestSeedExpertsSkipsMarketPacks(t *testing.T) {
	dir := t.TempDir()
	// 预置市场接管包：只有 provenance.json + pack.yaml（模拟社区版 os-basics）。
	comm := filepath.Join(dir, "os-basics")
	if err := os.MkdirAll(comm, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"provenance.json", "pack.yaml"} {
		if err := os.WriteFile(filepath.Join(comm, f), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	log := logx.NewSlogLogger("bianque-test")
	if err := seedExperts(dir, true, log); err != nil {
		t.Fatal(err)
	}

	// _shared 平台层照常补缺。
	if _, err := os.Stat(filepath.Join(dir, "_shared", "agents.yaml")); err != nil {
		t.Fatal("force 补缺应写入 _shared/agents.yaml")
	}
	// 接管包不得被补缺（种子里 os-basics 有 perf-tuning/agent.yaml 等文件）。
	if _, err := os.Stat(filepath.Join(comm, "perf-tuning", "agent.yaml")); err == nil {
		t.Fatal("市场接管包不应被 force 补缺塞入种子文件")
	}
	entries, _ := os.ReadDir(comm)
	if len(entries) != 2 {
		names := []string{}
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("接管包目录应保持 2 个文件，得到 %v", names)
	}
}
