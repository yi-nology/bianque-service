// 平台灵魂段 + 环境事实速查：内置基座/外置覆盖/注释剥离语义（spec 借鉴 OpenOcta
// prompt-zh 灵魂层，2026-09-18 批次）。
package agents

import (
	"strings"
	"testing"
	"testing/fstest"
)

// soulFS 在最小双包布局上叠加平台级外置文件。
func soulFS(files map[string]string) fstest.MapFS {
	fs := packFS()
	for name, content := range files {
		fs[name] = mf(content)
	}
	return fs
}

// 缺省：无外置文件 → Soul=内置基座 DefaultSoul；env-notes 未配置=空。
func TestSoulDefaultBuiltin(t *testing.T) {
	out, err := LoadExperts(packFS(), 5)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	reg := out.Reg
	if reg.Soul() != DefaultSoul {
		t.Fatalf("缺省应为内置基座: %.80q", reg.Soul())
	}
	if reg.EnvNotes() != "" {
		t.Fatalf("未配置 env-notes 应为空: %q", reg.EnvNotes())
	}
}

// 覆盖：soul.md 整段替换（注释剥离）；env-notes.md 注释剥离后仅留事实正文。
func TestSoulOverrideAndEnvNotes(t *testing.T) {
	out, err := LoadExperts(soulFS(map[string]string{
		"_shared/prompts/soul.md": "<!-- 调性说明，不注入 -->\n自定义灵魂正文\n",
		"_shared/env-notes.md":    "<!--\n模板说明\n-->\n## lab-1\n- 常驻负载 3.0 为固化基线\n",
	}), 5)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	reg := out.Reg
	if got := reg.Soul(); got != "自定义灵魂正文" {
		t.Fatalf("覆盖未生效: %q", got)
	}
	notes := reg.EnvNotes()
	if !strings.Contains(notes, "固化基线") || strings.Contains(notes, "模板说明") {
		t.Fatalf("env-notes 注释剥离/内容不符: %q", notes)
	}
}

// 纯注释文件（种子模板态）= 未覆盖/未配置，不产生注入。
func TestSoulTemplateOnlyFiles(t *testing.T) {
	out, err := LoadExperts(soulFS(map[string]string{
		"_shared/prompts/soul.md": "<!-- 说明 -->\n",
		"_shared/env-notes.md":    "<!-- 说明 -->\n",
	}), 5)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	reg := out.Reg
	if reg.Soul() != DefaultSoul {
		t.Fatalf("纯注释覆盖应回落内置基座: %.80q", reg.Soul())
	}
	if reg.EnvNotes() != "" {
		t.Fatalf("纯注释 env-notes 应视为未配置: %q", reg.EnvNotes())
	}
}
