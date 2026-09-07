// Package skills 技能资产加载（PHASE1_PLAN §8）：SKILL.md go:embed + 按 name 注入。
// Phase① 采用静态注入（系统提示追加全文）；Phase② 接 agentkit skill 的 use_skill 决策式加载。
package skills

import (
	"embed"
	"fmt"
	"io/fs"
	"strings"
)

//go:embed library/*/SKILL.md
var libraryFS embed.FS

// Library 技能库（只读）。
type Library struct {
	byName map[string]string
}

// Load 扫描 library/<name>/SKILL.md 构建技能库。
func Load() (*Library, error) {
	lib := &Library{byName: map[string]string{}}
	err := fs.WalkDir(libraryFS, "library", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, "SKILL.md") {
			return nil
		}
		data, err := libraryFS.ReadFile(p)
		if err != nil {
			return fmt.Errorf("读取 %s: %w", p, err)
		}
		parts := strings.Split(p, "/")
		if len(parts) < 3 {
			return nil
		}
		lib.byName[parts[1]] = string(data)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return lib, nil
}

// Get 取技能全文。
func (l *Library) Get(name string) (string, bool) {
	if l == nil {
		return "", false
	}
	s, ok := l.byName[name]
	return s, ok
}

// Names 全部技能名。
func (l *Library) Names() []string {
	if l == nil {
		return nil
	}
	out := make([]string, 0, len(l.byName))
	for n := range l.byName {
		out = append(out, n)
	}
	return out
}
