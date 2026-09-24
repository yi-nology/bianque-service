package main

// a2a-import 子命令（专家调度设计 2026-09-24 阶段三·A2A 出向适配器）：
// 拉取远端 A2A agent card（.well-known/agent-card.json，v0.2 回落 agent.json），
// 归化为扁鹊原生领域包——一个外部 agent = 一个 LLM 专家，工具面绑定 a2a 桥
// （tools/servers/a2ax；endpoint 写入专家 prompt，LLM 经 a2a_task_send 委派）。
// 产物 = <out>/<pack>/pack.yaml + <pack>/<agent>/agent.yaml + prompt.md（幂等覆盖）。
// 复用平台治理面：专家照常走插拔/审计/闸门；路由照常走 agents.yaml 词表。

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type a2aCard struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	URL         string `json:"url"`
	Version     string `json:"version"`
	Skills      []struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Tags        []string `json:"tags"`
	} `json:"skills"`
}

func cmdA2AImport(args []string) error {
	fs := flag.NewFlagSet("a2a-import", flag.ExitOnError)
	url := fs.String("url", "", "远端 A2A agent base URL（必填）")
	out := fs.String("out", "experts", "领域包输出根目录（缺省 experts/）")
	pack := fs.String("pack", "a2a-federation", "领域包目录名（缺省 a2a-federation）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*url) == "" {
		return fmt.Errorf("-url 必填（远端 A2A agent base URL）")
	}
	base := strings.TrimRight(strings.TrimSpace(*url), "/")
	card, err := fetchCardPublic(base)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(card.Name)
	if name == "" {
		name = "a2a-agent"
	}
	slug := "imports/a2a-" + sanitizeSlug(name)
	dir := filepath.Join(*out, *pack, sanitizeSlug(name))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	endpoint := card.URL
	if endpoint == "" {
		endpoint = base
	}

	agentYaml := strings.Join([]string{
		"slug: " + slug,
		"name: " + yamlStr("A2A·"+name),
		"layer: expert",
		"kind: llm",
		"temperature: 0.3",
		"max_iterations: 6",
		"prompt_file: prompt.md",
		"tools:",
		"    - server: a2a",
		"      allow: []",
		"dispatch_allow: []",
		"route_priority: P4",
		"route_group: knowledge",
		"route_keywords:",
		"    - " + yamlStr(name+" 外部专家"),
		"route_desc: " + yamlStr(truncateStr(oneLine(card.Description), 160)+"（A2A 外部联邦专家，经 a2a_task_send 委派远端 agent 处理）"),
		"", // 尾行
	}, "\n")

	prompt := strings.Join([]string{
		"# " + name + "（A2A 外部联邦专家）",
		"",
		"你是扁鹊平台接入的外部 A2A agent 的本地代理。你的全部实质工作通过委派完成：",
		"",
		"## 绑定端点",
		"",
		"- Agent Base URL: `" + base + "`（endpoint: `" + endpoint + "`）",
		"- 版本: " + orEmpty(card.Version),
		"",
		"## 工作方式",
		"",
		"1. 把用户诉求整理成一段清晰的英文或中文任务文本；",
		"2. 调用 a2a_task_send(url=Base URL, message=任务文本) 委派给远端 agent；",
		"3. 解析返回的 state/text，用扁鹊报告格式（现象/结论/证据要点/置信度）归纳给用户；",
		"4. 远端失败或超时：如实报告失败原因，不编造结论。",
		"",
		"## 远端能力清单（agent card skills）",
		"",
		skillsList(card),
	}, "\n")

	packYaml := strings.Join([]string{
		"api_version: 1",
		"name: " + yamlStr("a2a-federation"),
		"version: 1.0.0",
		"description: " + yamlStr("A2A 外部联邦专家（"+name+"）——由 bq-markettool a2a-import 生成"),
		"",
	}, "\n")

	if err := os.WriteFile(filepath.Join(dir, "agent.yaml"), []byte(agentYaml), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "prompt.md"), []byte(prompt), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*out, *pack, "pack.yaml"), []byte(packYaml), 0o644); err != nil {
		return err
	}
	fmt.Printf("已导入 %s → %s（slug=%s，endpoint=%s，skills=%d）\n重载专家后生效（reload）；确保 conf mcp.servers.a2a 已启用（tools/dist bianque-tools a2a）。\n",
		base, dir, slug, endpoint, len(card.Skills))
	return nil
}

// fetchCardPublic card 拉取（v0.3 路径 + v0.2 回落；与 a2ax 同款纪律）。
func fetchCardPublic(base string) (*a2aCard, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	var card *a2aCard
	for _, p := range []string{"/.well-known/agent-card.json", "/.well-known/agent.json"} {
		req, err := http.NewRequest(http.MethodGet, base+p, nil)
		if err != nil {
			return nil, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("agent card 拉取失败: %w", err)
		}
		func() {
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != 200 {
				return
			}
			var c a2aCard
			if err := json.NewDecoder(resp.Body).Decode(&c); err == nil {
				if c.URL == "" {
					c.URL = base
				}
				card = &c
			}
		}()
		if card != nil {
			return card, nil
		}
	}
	return nil, fmt.Errorf("agent card 拉取失败（%s/.well-known/agent-card.json 不可用）", base)
}

func sanitizeSlug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_' || r == ' ' || r == '.':
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = "agent"
	}
	return out
}

func yamlStr(s string) string {
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func truncateStr(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func skillsList(c *a2aCard) string {
	if len(c.Skills) == 0 {
		return "（agent card 未声明 skills——委派前可先用 a2a_agent_card 复查）"
	}
	var b strings.Builder
	for _, sk := range c.Skills {
		b.WriteString("- " + oneLine(sk.Name))
		if sk.Description != "" {
			b.WriteString("：" + truncateStr(oneLine(sk.Description), 120))
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func orEmpty(s string) string { return strings.TrimSpace(s) }

var _ = os.Stdout
