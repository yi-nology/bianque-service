// Package manifest 输出 MCP server 的 YAML 治理清单（schema 对齐 agentkit
// pack.ToolManifest：name/version/description/tools[{name,desc}]），供 bianque
// 治理层对账（conf 是装配事实源，清单是契约事实源）。
//
// 单一事实源 = catalog：描述符（apiVersion/description）与工具清单（经
// serverkit.Build 惰性注册后取注册表快照）都来自 catalog.Spec——纸面表与实现
// 在结构上不可能漂移。manifest 不 import 任何 server 包（catalog 是唯一组合根）。
//
// stdout 纯净铁律：Emit 只向 stdout 写 YAML 本体，错误一律经返回值走
// main 的 stderr/exit code 通道。
package manifest

import (
	"fmt"
	"io"
	"os"

	"git.enjoye.top/enjoydream/bianque/tools/catalog"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"

	"gopkg.in/yaml.v3"
)

// Tool 清单中的单个工具项；desc 是描述首行（对齐 pack.ManifestTool 的 yaml 键）。
type Tool = serverkit.ToolMeta

// Manifest 对齐 agentkit pack.ToolManifest 的 YAML schema：
// name/version/description/tools[{name,desc}]（yaml.v3；desc 是描述，不是 description）。
type Manifest struct {
	Name        string `yaml:"name"`
	Version     string `yaml:"version"`
	Description string `yaml:"description"`
	Tools       []Tool `yaml:"tools"`
}

// Known 报告 server 是否已登记（main 侧 manifest/selfcheck 参数校验，
// 未知 → stderr + exit 2）。
func Known(server string) bool { return catalog.Known(server) }

// Tools server 的工具清单单源：注册表快照为空时按 Spec 惰性 Build 一次
// （幂等——serve 路径已注册过则直接读快照）。
func Tools(server string) []Tool {
	spec, ok := catalog.Get(server)
	if !ok {
		return nil
	}
	if len(serverkit.Tools(server)) == 0 {
		serverkit.Build(spec.Name, spec.APIVersion, spec.Register)
	}
	return serverkit.Tools(server)
}

// Marshal 生成 server 的 YAML 清单。未知 server 返回 error；工具清单为空时
// 输出 tools: []（治理解析器按列表读）。
func Marshal(server string) ([]byte, error) {
	spec, ok := catalog.Get(server)
	if !ok {
		return nil, fmt.Errorf("manifest: unknown server %q", server)
	}
	tools := Tools(server)
	if tools == nil {
		tools = []Tool{} // nil 经 yaml.v3 会出 tools: null，归一成空列表
	}
	return yaml.Marshal(&Manifest{
		Name:        spec.Name,
		Version:     spec.APIVersion,
		Description: spec.Description,
		Tools:       tools,
	})
}

// emitTo 把 server 的 YAML 清单写到注入 writer（测试可断言产物；Emit 固定 stdout）。
func emitTo(w io.Writer, server string) error {
	b, err := Marshal(server)
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

// Emit 把 server 的 YAML 清单写到 stdout（stdout 纯净铁律：只写 YAML 本体）。
func Emit(server string) error { return emitTo(os.Stdout, server) }
