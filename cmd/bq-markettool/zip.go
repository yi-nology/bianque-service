package main

// 员工 zip 解包：config.json / README.md / skill.zip（嵌套技能包）。
// 结构与 OpenOcta 官方 site_install.go installEmployee 同构（zip-slip 清洗同强度）。

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// embeddedSkill 员工内嵌技能（解出的单技能内容）。
type embeddedSkill struct {
	Name        string
	Description string
	Body        string
}

// readEmployeeZip 解员工 zip 三件套。
func readEmployeeZip(zipPath string) (EmployeeConfig, string, []byte, error) {
	var cfg EmployeeConfig
	raw, err := os.ReadFile(zipPath)
	if err != nil {
		return cfg, "", nil, err
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return cfg, "", nil, fmt.Errorf("zip 打开: %w", err)
	}
	var readme []byte
	var skillZip []byte
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		clean := strings.TrimPrefix(filepath.ToSlash(path.Clean(f.Name)), "/")
		if strings.Contains(clean, "..") {
			continue
		}
		base := strings.ToLower(path.Base(clean))
		rc, err := f.Open()
		if err != nil {
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(rc, installMaxZipSize))
		_ = rc.Close()
		switch base {
		case "config.json":
			if err := json.Unmarshal(data, &cfg); err != nil {
				return cfg, "", nil, fmt.Errorf("config.json: %w", err)
			}
		case "readme.md":
			readme = data
		case "skill.zip":
			skillZip = data
		}
	}
	if cfg.ID == "" {
		return cfg, "", nil, fmt.Errorf("config.json 缺 id")
	}
	return cfg, string(readme), skillZip, nil
}

// extractEmployeeSkills 解嵌套 skill.zip：每个内层 <名>.zip 为单技能
// （SKILL.md 在根或一级子目录，与 OO 官方 extractEmployeeSkillsFromZip 同规则）。
func extractEmployeeSkills(skillZip []byte) ([]embeddedSkill, error) {
	zr, err := zip.NewReader(bytes.NewReader(skillZip), int64(len(skillZip)))
	if err != nil {
		return nil, err
	}
	var out []embeddedSkill
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		base := path.Base(strings.ToLower(f.Name))
		if !strings.HasSuffix(base, ".zip") {
			continue
		}
		name := strings.TrimSuffix(path.Base(f.Name), ".zip")
		name = strings.TrimSuffix(name, ".ZIP")
		if name == "" || strings.Contains(name, "..") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		inner, err := io.ReadAll(io.LimitReader(rc, 10<<20))
		_ = rc.Close()
		if err != nil || len(inner) < 4 || inner[0] != 'P' || inner[1] != 'K' {
			continue
		}
		skill, err := readSingleSkillZip(inner, name)
		if err != nil {
			continue // 单技能坏不拖垮整包
		}
		out = append(out, skill)
	}
	return out, nil
}

// readSingleSkillZip 解单技能 zip：找 SKILL.md（根或一级子目录），剥 frontmatter。
func readSingleSkillZip(data []byte, fallbackName string) (embeddedSkill, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return embeddedSkill{}, err
	}
	prefix := ""
	var md []byte
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		clean := strings.TrimPrefix(filepath.ToSlash(path.Clean(f.Name)), "/")
		if strings.Contains(clean, "..") {
			continue
		}
		if strings.EqualFold(path.Base(clean), "skill.md") {
			if dir := path.Dir(clean); dir != "." {
				prefix = dir + "/"
			}
			rc, err := f.Open()
			if err != nil {
				return embeddedSkill{}, err
			}
			md, _ = io.ReadAll(io.LimitReader(rc, 4<<20))
			_ = rc.Close()
			break
		}
	}
	if md == nil {
		return embeddedSkill{}, fmt.Errorf("%s: zip 内无 SKILL.md", fallbackName)
	}
	fm, body := parseFlatFrontmatter(string(md))
	name := fallbackName
	if prefix != "" {
		parts := strings.Split(strings.TrimSuffix(prefix, "/"), "/")
		name = parts[len(parts)-1]
	}
	if n := strings.TrimSpace(fm["name"]); n != "" {
		name = n
	}
	return embeddedSkill{Name: sanitizeSkillName(name), Description: strings.TrimSpace(fm["description"]), Body: body}, nil
}

// parseFlatFrontmatter OO 式扁平 frontmatter 解析（key: value；剥引号）。
func parseFlatFrontmatter(content string) (map[string]string, string) {
	fm := map[string]string{}
	lines := strings.Split(content, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return fm, content
	}
	bodyStart := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			bodyStart = i + 1
			break
		}
		parts := strings.SplitN(lines[i], ":", 2)
		if len(parts) == 2 {
			k := strings.TrimSpace(parts[0])
			v := strings.TrimSpace(parts[1])
			v = strings.Trim(v, `"'`)
			fm[k] = v
		}
	}
	if bodyStart < 0 {
		return fm, content
	}
	return fm, strings.TrimLeft(strings.Join(lines[bodyStart:], "\n"), "\n")
}

func sanitizeSkillName(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = "unnamed-skill"
	}
	if len(out) > 80 {
		out = out[:80]
	}
	return out
}
