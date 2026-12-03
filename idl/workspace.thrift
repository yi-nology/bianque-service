// workspace.thrift — 控制台工作区面（批次四百五十五，spec docs/CONSOLE_WORKBENCH_DESIGN.md §7）。
//
// 工作区 = **会话诊断目标主机的文件系统视图**（远端树 + 文件内容预览）。
// 与「会话产物 artifact」是**两个不同域**：产物在平台侧（本仓管理的版本化交付物），
// 工作区在**目标主机侧**（远端只读视图）。控制台工作台面板里两者并列（用户拍板）。
//
// 治理：只读面（list/read）；写面不走本域（远端写仍走 terminalx 的受审闸门）。
// 能力词 console.workspace（admin|user；viewer 不持——其语义是「只看平台数据，
// 不碰运维对象」）。

// WorkspaceEntry 目录/文件条目。
struct WorkspaceEntry {
    1: string name        (api.json="name")
    2: string path        (api.json="path")        // 主机内绝对路径
    3: string type        (api.json="type")        // dir|file|link|other
    4: i64 size           (api.json="size")        // 字节；目录为 0
    5: string mode        (api.json="mode")        // 权限位原文（-rwxr-xr-x）
    6: string owner       (api.json="owner")
    7: string group       (api.json="group")
    8: string modified_at (api.json="modified_at") // 原始日期串（ls -la 原样）
    9: bool hidden        (api.json="hidden")      // 点开头（.config 等）
}

// ListWorkspaceFilesReq 列目录请求。
struct ListWorkspaceFilesReq {
    1: required string session_id (api.path="session_id")
    2: optional string path       (api.query="path") // 缺省/空=主机根目录
}

// ListWorkspaceFilesView 列目录结果。
struct ListWorkspaceFilesView {
    1: string path                      (api.json="path")
    2: string host                      (api.json="host")
    3: list<WorkspaceEntry> entries     (api.json="entries")
    4: string note                      (api.json="note") // 降级/提示（如部分解析失败）
}

// ReadWorkspaceFileReq 读文件请求。
struct ReadWorkspaceFileReq {
    1: required string session_id (api.path="session_id")
    2: optional string path       (api.query="path") // 缺省/空=主机根目录
    3: optional i32 max_bytes     (api.query="max_bytes") // 0/缺省=服务端缺省上限
}

// ReadWorkspaceFileView 读文件结果。
struct ReadWorkspaceFileView {
    1: string path        (api.json="path")
    2: string content     (api.json="content")
    3: bool truncated     (api.json="truncated")   // 超过上限被截断
    4: i64 size           (api.json="size")        // 读到的字节数
    5: string mime        (api.json="mime")        // 按扩展名猜
    6: bool binary        (api.json="binary")      // 二进制（不保证可显示）
}

// ── 目标主机文件改动（批次四百五十五，阶段六）──
// Agent 在目标机上改写文件**之前**的「改前内容」由 terminalx 落盘归档
// （tools/workspacearchive；旧内容**不进 LLM 上下文**）。控制台据此算差异。

// WorkspaceChangeView 目标主机上的一次文件改动（归档条目）。
struct WorkspaceChangeView {
    1: string ref        (api.json="ref")        // 归档引用（文件名，不含扩展名）
    2: string path       (api.json="path")       // 目标主机内被改路径
    3: string host       (api.json="host")       // 目标主机（空=本机）
    4: i64 changed_at    (api.json="changed_at") // 捕获时刻（unix 秒）
    5: i32 size          (api.json="size")       // 改前内容字节数
    6: bool truncated    (api.json="truncated")  // 改前内容超限未留全文（只留标记）
}

// ListWorkspaceChangesReq 列改动请求。
struct ListWorkspaceChangesReq {
    1: required string session_id (api.path="session_id")
}

// ListWorkspaceChangesView 列改动结果。
struct ListWorkspaceChangesView {
    1: list<WorkspaceChangeView> changes (api.json="changes")
    2: bool enabled (api.json="enabled") // 归档能力是否开启（关=changes 空且 enabled=false）
}

// ReadWorkspaceChangeReq 读改前内容请求。
struct ReadWorkspaceChangeReq {
    1: required string session_id (api.path="session_id")
    2: required string ref         (api.query="ref")
}

// ReadWorkspaceChangeView 读改前内容结果。
struct ReadWorkspaceChangeView {
    1: string ref      (api.json="ref")
    2: string path     (api.json="path")
    3: string content  (api.json="content")
    4: bool truncated  (api.json="truncated")
}
