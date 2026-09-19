package main

// OpenOcta 官网注册表客户端与数据类型。
// 格式为 2026-09-18 源码级核实 + 实测（spec v2 §1）：列表无分页无鉴权；
// ?category= 是分类中文名；employee 列表 category 字段脏（不可用于过滤）。

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

const (
	// installMaxZipSize 与 OpenOcta 官方安装器同上限（50MB）。
	installMaxZipSize = 50 << 20
	detailMaxSize     = 4 << 20
	defaultBaseURL    = "https://openocta.com"
)

// Category 分类树节点（scope=skill|employee|tool|mcp）。
type Category struct {
	ID       int        `json:"id"`
	Name     string     `json:"name"`
	Scope    string     `json:"scope"`
	ParentID int        `json:"parent_id"`
	Level    int        `json:"level"`
	Path     string     `json:"path"`
	Children []Category `json:"children"`
}

// SkillItem 技能列表条目。
type SkillItem struct {
	Folder      string     `json:"folder"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	LogoURL     string     `json:"logo_url"`
	Emoji       string     `json:"emoji"`
	CategoryCn  string     `json:"categoryCn"`
	Categories  []Category `json:"categories"`
	Tags        string     `json:"tags"`
	OS          string     `json:"os"`
	Status      string     `json:"status"`
}

// SkillDetail 技能详情：frontmatter（扁平键值，含 fingerprint_md5）+ 正文。
type SkillDetail struct {
	Frontmatter map[string]any `json:"frontmatter"`
	Content     string         `json:"content"`
}

// MCPItem 市场 MCP 列表条目。
type MCPItem struct {
	ID          json.Number `json:"id"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Category    string      `json:"category"`
	Categories  []Category  `json:"categories"`
	Tags        string      `json:"tags"`
	Status      string      `json:"status"`
}

// EmployeeItem 数字员工列表条目（category 字段脏，仅展示用）。
type EmployeeItem struct {
	ID          json.Number `json:"id"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	LogoURL     string      `json:"logo_url"`
	Category    string      `json:"category"`
	Status      string      `json:"status"`
}

// McpServerEntry OO 员工/市场 MCP 配置条目（config.json 内嵌形态）。
type McpServerEntry struct {
	Enabled    *bool             `json:"enabled"`
	Command    string            `json:"command"`
	Args       []string          `json:"args"`
	Env        map[string]string `json:"env"`
	URL        string            `json:"url"`
	Service    string            `json:"service"`
	ServiceURL string            `json:"serviceUrl"`
	ToolPrefix string            `json:"toolPrefix"`
}

// EmployeeConfig 员工 zip 内 config.json（OO 员工 manifest 等价物）。
type EmployeeConfig struct {
	ID          string                    `json:"id"`
	Name        string                    `json:"name"`
	Description string                    `json:"description"`
	Prompt      string                    `json:"prompt"`
	Enabled     *bool                     `json:"enabled"`
	SkillIDs    []string                  `json:"skillIds"`
	McpServers  map[string]McpServerEntry `json:"mcpServers"`
}

// registryClient OpenOcta 官网 HTTP 客户端（只读四组端点）。
type registryClient struct {
	base  string
	http  *http.Client
	delay time.Duration
}

func newRegistryClient(base string, delay time.Duration) *registryClient {
	return &registryClient{
		base:  base,
		http:  &http.Client{Timeout: 90 * time.Second},
		delay: delay,
	}
}

func (c *registryClient) getJSON(path string, out any) error {
	req, err := http.NewRequest(http.MethodGet, c.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d", path, res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, detailMaxSize))
	if err != nil {
		return err
	}
	if c.delay > 0 {
		time.Sleep(c.delay)
	}
	return json.Unmarshal(data, out)
}

// downloadZip 拉取 zip（魔数 + 大小上限校验），与 OO 官方安装器同强度。
func (c *registryClient) downloadZip(path string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/zip, application/octet-stream, */*")
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", path, res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, installMaxZipSize+1))
	if err != nil {
		return nil, err
	}
	if c.delay > 0 {
		time.Sleep(c.delay)
	}
	if len(data) > installMaxZipSize {
		return nil, fmt.Errorf("%s: 超过 %dMB 上限", path, installMaxZipSize>>20)
	}
	if len(data) < 4 || data[0] != 'P' || data[1] != 'K' {
		return nil, fmt.Errorf("%s: 非 zip 内容（%d 字节）", path, len(data))
	}
	return data, nil
}

// saveZip 拉取 zip 并落盘（魔数/上限校验在 downloadZip 内）。
func (c *registryClient) saveZip(path, dest string) error {
	data, err := c.downloadZip(path)
	if err != nil {
		return err
	}
	return os.WriteFile(dest, data, 0o644)
}

// collectSubtree 收集分类树中 rootName 节点及其全部子孙的 id 集合。
func collectSubtree(nodes []Category, rootName string) (map[int]bool, bool) {
	for _, n := range nodes {
		if n.Name == rootName {
			ids := map[int]bool{}
			var walk func(c Category)
			walk = func(c Category) {
				ids[c.ID] = true
				for _, ch := range c.Children {
					walk(ch)
				}
			}
			walk(n)
			return ids, true
		}
		if sub, ok := collectSubtree(n.Children, rootName); ok {
			return sub, true
		}
	}
	return nil, false
}

// skillInDevops 技能是否命中 DevOps 子树（优先 categories id 精确匹配，退化按中文名）。
func skillInDevops(s SkillItem, ids map[int]bool, names map[string]bool) bool {
	for _, c := range s.Categories {
		if ids[c.ID] {
			return true
		}
	}
	return names[s.CategoryCn]
}
