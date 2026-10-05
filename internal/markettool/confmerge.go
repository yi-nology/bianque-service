package markettool

// conf-merge 子命令：把员工 MCP 关联片段幂等并入目标 conf 的 mcp.servers。
// 基于 yaml.Node 操作（保留既有注释与键序）；已存在的 server 键一律不覆盖；
// 写回前自动备份原文件。
//
// ⚠ 批次五十三起退役中（docs/PLUGIN_CONTAINER_SPEC.md §2.3）：包声明 MCP definition
// 段成为员工 MCP 的原生归化产物（convert 直接产 <pack>/mcp/<server>.yaml，运行时
// EffectiveMCPServers 合并、conf 显式 enabled 激活），conf 不再需要收编片段。本命令
// 仅为存量站点与旧镜像工作流保留；新工作流禁用。

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

const confMergeDeprecation = "提示: conf-merge 已进入退役期——批次五十三起员工 MCP 走包声明 definition 段" +
	"（convert 产 <pack>/mcp/<server>.yaml + conf enabled 激活），本命令仅为存量工作流保留。\n"

func cmdConfMerge(args []string) error {
	fs := flag.NewFlagSet("conf-merge", flag.ExitOnError)
	confPath := fs.String("conf", "", "目标 conf 文件（etc/config-<env>.yaml）")
	fragPath := fs.String("fragment", "market/gen/mcp-openocta.yaml", "convert 生成的 MCP 片段")
	dryRun := fs.Bool("dry-run", false, "只报告将并入哪些键，不写文件")
	if err := fs.Parse(args); err != nil {
		return err
	}
	fmt.Fprint(os.Stderr, confMergeDeprecation)
	if *confPath == "" {
		return fmt.Errorf("必须指定 -conf")
	}

	confRaw, err := os.ReadFile(*confPath)
	if err != nil {
		return fmt.Errorf("读取 conf: %w", err)
	}
	fragRaw, err := os.ReadFile(*fragPath)
	if err != nil {
		return fmt.Errorf("读取片段: %w（先跑 convert）", err)
	}

	var confNode yaml.Node
	if err := yaml.Unmarshal(confRaw, &confNode); err != nil {
		return fmt.Errorf("conf 解析: %w", err)
	}
	var fragDoc struct {
		MCP struct {
			Servers yaml.Node `yaml:"servers"`
		} `yaml:"mcp"`
	}
	if err := yaml.Unmarshal(fragRaw, &fragDoc); err != nil {
		return fmt.Errorf("片段解析: %w", err)
	}
	if fragDoc.MCP.Servers.Kind != yaml.MappingNode {
		return fmt.Errorf("片段无 mcp.servers 映射（空片段？）")
	}

	serversNode, err := ensureServersNode(&confNode)
	if err != nil {
		return err
	}
	added, kept := []string{}, []string{}
	for i := 0; i+1 < len(fragDoc.MCP.Servers.Content); i += 2 {
		keyNode := fragDoc.MCP.Servers.Content[i]
		valNode := fragDoc.MCP.Servers.Content[i+1]
		key := keyNode.Value
		if _, exists := mappingKey(serversNode, key); exists {
			kept = append(kept, key)
			continue
		}
		if !*dryRun {
			clone := *valNode // 深拷贝节点子树
			serversNode.Content = append(serversNode.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key, Tag: "!!str"}, &clone)
		}
		added = append(added, key)
	}

	fmt.Printf("将并入 %d 键: %v\n", len(added), added)
	fmt.Printf("已存在跳过 %d 键: %v\n", len(kept), kept)
	if *dryRun || len(added) == 0 {
		fmt.Println("（dry-run 或无新增，未写文件）")
		return nil
	}

	backup := *confPath + ".bak-markettool-" + time.Now().Format("20060102-150405")
	if err := os.WriteFile(backup, confRaw, 0o644); err != nil {
		return fmt.Errorf("写备份: %w", err)
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2) // 与手写 conf 风格一致，压小 diff 噪音
	if err := enc.Encode(&confNode); err != nil {
		return err
	}
	_ = enc.Close()
	if err := os.WriteFile(*confPath, buf.Bytes(), 0o644); err != nil {
		return err
	}
	fmt.Printf("已并入 → %s（原文件备份于 %s）；新 server 仍为 enabled:false，逐个审查后改 true 并重启\n", *confPath, backup)
	return nil
}

// ensureServersNode 定位/创建 root.mcp.servers 映射节点。
func ensureServersNode(root *yaml.Node) (*yaml.Node, error) {
	doc := root
	if doc.Kind == yaml.DocumentNode {
		if len(doc.Content) == 0 {
			return nil, fmt.Errorf("conf 为空文档")
		}
		doc = doc.Content[0]
	}
	if doc.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("conf 根不是映射")
	}
	mcpNode := ensureMappingKey(doc, "mcp")
	return ensureMappingKey(mcpNode, "servers"), nil
}

func mappingKey(m *yaml.Node, key string) (*yaml.Node, bool) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1], true
		}
	}
	return nil, false
}

// ensureMappingKey 取映射键值节点；缺失或为 null 时创建空映射（不破坏既有注释键序）。
func ensureMappingKey(m *yaml.Node, key string) *yaml.Node {
	if v, ok := mappingKey(m, key); ok && v.Kind == yaml.MappingNode {
		return v
	}
	kv := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}
	mv := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	m.Content = append(m.Content, kv, mv)
	return mv
}
