// mcp.thrift — MCP 工具底座契约：server 清单/运行时启停
// （拆分自 bianque.thrift；包名=文件名，见 bianque.thrift 头注）。

struct McpServerView {
    1: string name        (api.json="name")
    2: string command     (api.json="command")
    3: bool enabled       (api.json="enabled")     // 有效状态 = 配置启用 ∧ 运行时未禁用
    4: list<string> tools (api.json="tools")       // 授予关系推导（allow 空=全部工具）
    5: list<string> granted_by (api.json="granted_by")
    6: bool overridden    (api.json="overridden")  // 配置启用但被运行时禁用
    7: list<string> used_by_skills (api.json="used_by_skills") // requires_mcp 反查
    8: string manifest_version (api.json="manifest_version") // tool_manifest 契约版本（无清单为空）
    9: list<string> declared_tools (api.json="declared_tools")     // 清单声明面
    10: list<string> undeclared_tools (api.json="undeclared_tools") // 显式授予但清单未声明（灰色 Tag）
}

struct SetMcpEnabledReq {
    1: string name    (api.json="name")
    2: bool enabled   (api.json="enabled")
}

struct McpToggleView {
    1: string name    (api.json="name")
    2: bool enabled   (api.json="enabled")
}

struct ListMcpView {
    1: list<McpServerView> servers (api.json="servers")
}
