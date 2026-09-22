package main

// 员工 MCP 关联面产物：conf 片段生成 + 市场 MCP 归化报告。

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// mcpServerConf 扁鹊 conf mcp.servers 条目（片段形态；enabled:false 硬关待人工放行）。
type mcpServerConf struct {
	Enabled   *bool             `yaml:"enabled"`
	Command   []string          `yaml:"command,omitempty"`
	Env       []string          `yaml:"env,omitempty"`
	URL       string            `yaml:"url,omitempty"`
	Headers   map[string]string `yaml:"headers,omitempty"`
	Selfcheck *bool             `yaml:"selfcheck"`
	Timeout   string            `yaml:"timeout"`
}

type mcpFragment struct {
	Servers map[string]mcpServerConf `yaml:"-"`
	order   []string
	// referrers serverKey → 引用它的员工 id 列表（放行审读用：知道这个 server 谁在用）
	referrers map[string][]string
	// flags serverKey → 人工审查提示（env 值疑似占位符/键名疑似密钥）
	flags map[string][]string
}

func newMCPFragment() *mcpFragment {
	return &mcpFragment{Servers: map[string]mcpServerConf{}, referrers: map[string][]string{}, flags: map[string][]string{}}
}

// placeholderValueRe env 值像占位符（市场条目常拿示例文档当值，如「你的阿里云AK ID」）。
var placeholderValueRe = regexp.MustCompile(`(?i)(你的|placeholder|changeme|change-me|your[-_]|<[^>]+>)`)

func (f *mcpFragment) add(key string, e McpServerEntry, rep *ConvertReport, referrer string) error {
	if _, dup := f.Servers[key]; !dup {
		off := false
		no := false
		conf := mcpServerConf{Enabled: &off, Selfcheck: &no, Timeout: "30s"}
		switch {
		case e.Command != "":
			conf.Command = append([]string{e.Command}, e.Args...)
			conf.Env = append(conf.Env, sortedKV(e.Env)...)
		case e.URL != "":
			conf.URL = e.URL
		case e.Service != "":
			// OO service 预设（如 prometheus）：扁鹊等价物是 datasources 平面，不直译。
			rep.MCPServicePreset = append(rep.MCPServicePreset, key+"("+e.Service+")")
			return nil
		default:
			rep.Skipped = append(rep.Skipped, "mcp:"+key+"(无 command/url)")
			return nil
		}
		f.Servers[key] = conf
		f.order = append(f.order, key)
	}
	if referrer != "" && !slices.Contains(f.referrers[key], referrer) {
		f.referrers[key] = append(f.referrers[key], referrer)
	}
	// 审查旗标：放行前必须处理（占位符值换真实凭证/密钥键改凭证平面 credential_ref）
	for ek, ev := range e.Env {
		if placeholderValueRe.MatchString(ev) {
			f.flags[key] = append(f.flags[key], "env "+ek+" 值像占位符（示例文档非真实凭证）")
			break
		}
	}
	for ek := range e.Env {
		if secretKeyRe.MatchString(ek) {
			f.flags[key] = append(f.flags[key], "env "+ek+" 键名疑似密钥 → 建议改凭证平面 credential_ref")
			break
		}
	}
	return nil
}

func (f *mcpFragment) keys() []string {
	out := append([]string(nil), f.order...)
	sort.Strings(out)
	return out
}

func (f *mcpFragment) marshal() []byte {
	doc := struct {
		MCP struct {
			Servers map[string]mcpServerConf `yaml:"servers"`
		} `yaml:"mcp"`
	}{}
	doc.MCP.Servers = f.Servers
	raw, err := yaml.Marshal(doc)
	if err != nil {
		return []byte(fmt.Sprintf("# 片段序列化失败: %v\n", err))
	}
	header := "# 由 bq-markettool convert 生成（员工 MCP 关联面）——enabled:false 硬关，\n" +
		"# 人工审查后改 true；并入方式: go run ./cmd/bq-markettool conf-merge -conf etc/config-<env>.yaml -fragment 本文件\n" +
		"# 逐 server 审读提示（← 引用员工；⚠ 放行前必须处理）：\n"
	for _, k := range f.keys() {
		line := "#   " + k + " ← " + strings.Join(f.referrers[k], ", ")
		if fl := f.flags[k]; len(fl) > 0 {
			line += "；⚠ " + strings.Join(fl, "；")
		}
		header += line + "\n"
	}
	return append([]byte(header), raw...)
}

// writePackDefinitions 包声明 MCP definition 文件（批次五十三：员工 MCP 的原生归化
// 产物——`<pack>/mcp/<server>.yaml` 的 definition 段，运行时 EffectiveMCPServers
// 合并、站点 conf 显式 enabled 激活；取代 conf-merge 片段流）。同文件兼作工具面
// 契约清单（name/tools 为 LoadToolManifests 契约形态；definition 为 LoadMCPDecls
// 定义形态，互不干扰）。审读旗标（占位符/密钥嫌疑）写进注释头。
// 返回写出文件数。
func (f *mcpFragment) writePackDefinitions(packDir string) (int, error) {
	if len(f.Servers) == 0 {
		return 0, nil
	}
	dir := filepath.Join(packDir, "mcp")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	n := 0
	for _, k := range f.keys() {
		srv := f.Servers[k]
		def := map[string]any{}
		if len(srv.Command) > 0 {
			def["command"] = srv.Command
		}
		if srv.URL != "" {
			def["url"] = srv.URL
		}
		if len(srv.Env) > 0 {
			def["env"] = srv.Env
		}
		if len(srv.Headers) > 0 {
			def["headers"] = srv.Headers
		}
		if srv.Timeout != "" {
			def["timeout"] = srv.Timeout
		}
		if srv.Selfcheck != nil {
			def["selfcheck"] = *srv.Selfcheck
		}
		doc := map[string]any{
			"name":       k,
			"definition": def,
			"enabled":    false, // 缺省不激活：装包≠开洞，站点 conf enabled:true 才生效
		}
		raw, err := yaml.Marshal(doc)
		if err != nil {
			return n, fmt.Errorf("server %s 序列化: %w", k, err)
		}
		header := "# 由 bq-markettool convert 生成（员工 MCP 包声明；禁手改，改 curation/patches）。\n" +
			"# 引用员工: " + strings.Join(f.referrers[k], ", ") + "\n"
		if fl := f.flags[k]; len(fl) > 0 {
			header += "# ⚠ 放行前必须处理: " + strings.Join(fl, "；") + "\n"
		}
		header += "# 激活: etc/config-<env>.yaml mcp.servers 加同名条目（enabled: true + 覆盖定义）。\n"
		if err := os.WriteFile(filepath.Join(dir, k+".yaml"), append([]byte(header), raw...), 0o644); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func sortedKV(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(m))
	for _, k := range keys {
		out = append(out, k+"="+m[k])
	}
	return out
}

// ── 市场 MCP 归化报告（只读 zip 内 config.json；不自动产 conf 条目）──

var secretKeyRe = regexp.MustCompile(`(?i)(token|secret|password|passwd|api_?key|access_?key)`)

// writeMCPReport 汇总市场运维向 MCP 的归化建议报告（markdown）。
func writeMCPReport(genDir, mirror string, idx MirrorIndex, cur *Curation) error {
	skip := setOf(cur.MCPs.Skip)
	var b strings.Builder
	b.WriteString("# OpenOcta 市场 MCP 归化报告（devops 范围）\n\n")
	b.WriteString("> 机械归化建议，逐条人工裁决后才可进 conf；`oo-` 前缀 = 片段/授予统一防撞策略。\n\n")
	b.WriteString("| id | 名称 | 分类 | server 形态 | 密钥嫌疑 | 建议 |\n|---|---|---|---|---|---|\n")
	ok, bad, secretHits := 0, 0, 0
	for _, m := range idx.MCPs {
		if skip[m.ID] {
			fmt.Fprintf(&b, "| %s | %s | %s | - | - | skipped（curation） |\n", m.ID, m.Name, m.Category)
			continue
		}
		cfgRaw, err := readZipEntry(filepath.Join(mirror, m.Zip), "config.json")
		if err != nil {
			bad++
			fmt.Fprintf(&b, "| %s | %s | %s | 解析失败 | - | 人工检查 zip |\n", m.ID, m.Name, m.Category)
			continue
		}
		var siteCfg map[string]struct {
			Enabled *bool             `json:"enabled"`
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
			URL     string            `json:"url"`
		}
		if err := json.Unmarshal(cfgRaw, &siteCfg); err != nil || len(siteCfg) == 0 {
			bad++
			fmt.Fprintf(&b, "| %s | %s | %s | config.json 非法 | - | 人工检查 |\n", m.ID, m.Name, m.Category)
			continue
		}
		keys := make([]string, 0, len(siteCfg))
		for k := range siteCfg {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var forms, secrets []string
		for _, k := range keys {
			e := siteCfg[k]
			form := "oo-" + k + ": "
			switch {
			case e.Command != "":
				form += "stdio `" + e.Command + "`"
			case e.URL != "":
				form += "url `" + e.URL + "`"
			default:
				form += "未知形态"
			}
			forms = append(forms, form)
			for ek := range e.Env {
				if secretKeyRe.MatchString(ek) {
					secrets = append(secrets, ek)
				}
			}
		}
		if len(secrets) > 0 {
			secretHits++
		}
		advice := "conf 片段人工落位；env 密钥改凭证平面 credential_ref"
		if len(secrets) == 0 {
			advice = "conf 片段人工落位"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n",
			m.ID, m.Name, m.Category, strings.Join(forms, "<br>"), strings.Join(secrets, ","), advice)
		ok++
	}
	fmt.Fprintf(&b, "\n**汇总**: 可归化 %d / 解析失败 %d / 含密钥嫌疑 %d（共 %d 条）\n", ok, bad, secretHits, len(idx.MCPs))
	_ = os.MkdirAll(genDir, 0o755)
	return os.WriteFile(filepath.Join(genDir, "mcp-report.md"), []byte(b.String()), 0o644)
}

// readZipEntry 从 zip 中按文件名（大小写不敏感）读第一个命中条目。
func readZipEntry(zipPath, baseName string) ([]byte, error) {
	raw, err := os.ReadFile(zipPath)
	if err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if strings.EqualFold(filepath.Base(f.Name), baseName) {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer func() { _ = rc.Close() }()
			return io.ReadAll(io.LimitReader(rc, detailMaxSize))
		}
	}
	return nil, fmt.Errorf("zip 内无 %s", baseName)
}
