// dispatch_agent 拓扑内通用化 spawn 工具（批次二百零九 R4 二期/GE 二期）：受授专家的
// 可调用面。笼子（spawnable_by 声明制/深度 1/预算）全在 Runner.DispatchAgent 代码钉死，
// 本文件只做参数面与调用方归属（caller 从请求侧 ctx 的 com.bianque/caller 读——Run
// 装配，伪造面=无：ctx 由引擎侧组装非 LLM 可控）。
package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"

	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
)

// DispatchAgentFn 派工执行缝（组合根注入：当前 Runner.DispatchAgent）。
type DispatchAgentFn func(ctx context.Context, sessionID, caller, host, cluster, target, instruction string) (string, error)

// DispatchAgentArgs 入参（schema 自动推导）。
type DispatchAgentArgs struct {
	Target      string `json:"target" jsonschema:"required,description=要派工的专家 slug（仅限名册中声明 spawnable_by 包含你的专家；未声明会被拒绝）"`
	Instruction string `json:"instruction" jsonschema:"required,description=派工指令：一句话说清要该专家查什么、交付什么结论"`
	Host        string `json:"host,omitempty" jsonschema:"description=可选目标机（涉具体主机的诊断派工时填）"`
	Cluster     string `json:"cluster,omitempty" jsonschema:"description=可选目标集群（K8s 派工时填，与 host 互斥）"`
}

// metaCaller 请求侧 ctx 读调用方 slug（Run 装配 MetaCaller；缺失=不可归属，拒绝执行）。
func metaCaller(ctx context.Context) string {
	meta := mcpclient.RequestMetaFromCtx(ctx)
	if meta == nil {
		return ""
	}
	if v, ok := meta[mcpclient.MetaCaller].(string); ok {
		return v
	}
	return ""
}

// NewDispatchAgent 构造 dispatch_agent 工具。
func NewDispatchAgent(fn DispatchAgentFn) (tool.InvokableTool, error) {
	return utils.InferTool("dispatch_agent",
		"拓扑内派工：把一个明确的子任务派给名册中声明可被你 spawn 的专家（spawnable_by 白名单），拿回其结论摘要继续你的工作。子专家用自己的工具面与预算独立执行；变更类动作仍走平台审批，不会因派工放大权限。",
		func(ctx context.Context, args DispatchAgentArgs) (string, error) {
			if fn == nil {
				return dispatchAgentFail("dispatch_agent 未装配执行缝（组合根缺装）")
			}
			caller := metaCaller(ctx)
			if caller == "" {
				return dispatchAgentFail("无法归属调用方（ctx 缺 caller 元数据），拒绝执行")
			}
			sess := metaSessionID(ctx)
			if sess == "" {
				return dispatchAgentFail("无法归属会话（ctx 缺 session 元数据），拒绝执行")
			}
			out, err := fn(ctx, sess, caller, args.Host, args.Cluster, args.Target, args.Instruction)
			if err != nil {
				return dispatchAgentFail("%v", err)
			}
			return out, nil
		})
}

// dispatchAgentFail 失败也走 JSON 文本回包（LLM 可判读，不让工具链报错中断轮次）。
func dispatchAgentFail(format string, a ...any) (string, error) {
	b, _ := json.Marshal(map[string]any{"ok": false, "error": fmt.Sprintf(format, a...)})
	return string(b), nil
}
