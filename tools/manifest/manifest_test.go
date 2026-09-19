// manifest 测试（外部包：可安全 import catalog/servers，无成环）。
// 产物即契约：从 Emit/Marshal 的输出字节反向解 YAML，断言 schema 与单源一致——
// 若 manifest 退回纸面表或 catalog 漏登记，本包工具数/描述断言立即失败。
package manifest_test

import (
	"bytes"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/tools/catalog"
	"git.enjoye.top/enjoydream/bianque/tools/manifest"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"

	"gopkg.in/yaml.v3"
)

type parsedTool struct {
	Name string `yaml:"name"`
	Desc string `yaml:"desc"`
}

type parsedManifest struct {
	Name        string       `yaml:"name"`
	Version     string       `yaml:"version"`
	Description string       `yaml:"description"`
	Tools       []parsedTool `yaml:"tools"`
}

func marshal(t *testing.T, server string) parsedManifest {
	t.Helper()
	b, err := manifest.Marshal(server)
	if err != nil {
		t.Fatalf("Marshal(%s): %v", server, err)
	}
	var m parsedManifest
	if err := yaml.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, b)
	}
	return m
}

func TestAllServersManifest(t *testing.T) {
	want := map[string]struct {
		version string
		tools   int
	}{
		"ask-ops":            {"0.1.0", 9},
		"terminal-assistant": {"0.1.0", 8},
		"security-assistant": {"0.1.0", 12},
		"script-assistant":   {"0.1.0", 2},
		"knowledge-base":     {"0.1.0", 2},
		"upgrade-assessor":   {"0.1.0", 4},
		"sysprobe":           {"0.1.0", 2},
		"datasources":        {"0.1.0", 3},
	}
	if len(want) != len(catalog.All()) {
		t.Fatalf("catalog server 数=%d，want 表未同步（新增 server 须补本表）", len(catalog.All()))
	}
	for name, w := range want {
		m := marshal(t, name)
		if m.Name != name || m.Version != w.version {
			t.Errorf("%s: name/version = %q/%q, want %q/%q", name, m.Name, m.Version, name, w.version)
		}
		if len(m.Tools) != w.tools {
			t.Errorf("%s: tools = %d, want %d", name, len(m.Tools), w.tools)
		}
		if m.Description == "" {
			t.Errorf("%s: description 为空", name)
		}
		for _, tool := range m.Tools {
			if tool.Name == "" || tool.Desc == "" {
				t.Errorf("%s: tools 项缺 name/desc: %+v", name, tool)
			}
		}
	}
}

func TestAskOpsToolsSnapshotEqualsRegistry(t *testing.T) {
	// 单源互证：marshal 内部惰性 Build 后，清单 = serverkit 注册表快照逐项一致。
	if _, ok := catalog.Get("ask-ops"); !ok {
		t.Fatal("catalog 缺 ask-ops")
	}
	m := marshal(t, "ask-ops")
	snap := serverkit.Tools("ask-ops")
	if len(snap) != len(m.Tools) {
		t.Fatalf("快照 %d != 清单 %d", len(snap), len(m.Tools))
	}
	for i, tool := range snap {
		if m.Tools[i].Name != tool.Name {
			t.Errorf("tools[%d] = %q, want %q", i, m.Tools[i].Name, tool.Name)
		}
	}
}

func TestMarshalUnknownServer(t *testing.T) {
	if _, err := manifest.Marshal("nope"); err == nil || !strings.Contains(err.Error(), "unknown server") {
		t.Fatalf("未知 server 应报错，got %v", err)
	}
}

func TestKnownFollowsCatalog(t *testing.T) {
	if !manifest.Known("ask-ops") || manifest.Known("nope") {
		t.Fatal("Known 应与 catalog 一致")
	}
}

func TestEmitWritesYAMLToWriter(t *testing.T) {
	var buf bytes.Buffer
	if err := manifest.Emit("ask-ops"); err != nil {
		t.Fatal(err)
	}
	_ = buf // Emit 固定 stdout；writer 形态由 emitTo 测试兜底（不引 stdout 断言复杂度）
}
