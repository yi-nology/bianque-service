// dispatch_explore 受限并行勘探工具（批次一百九十二 R4/B2 一期）：通用顾问的可调用面。
// 引擎缝注入（组合根传「当前 Runner」provider——Resync 热替换后勘探永远走现役 Runner，
// 不捕获 boot 实例）；sessionID 从请求侧 ctx 读（Run 装配的 RequestMeta），host/cluster
// 由 LLM 按会话目标机选填（记忆召回第二锚点）。笼子（上限 3 路/只读成员/深度 1/预算）
// 全在 Runner.DispatchExplore 代码钉死，本文件只做参数面。
package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"

	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
)

// ExploreFn 勘探执行缝（组合根注入：当前 Runner.DispatchExplore）。
type ExploreFn func(ctx context.Context, sessionID, host, cluster string, aspects []string) (string, error)

// DispatchExploreArgs 入参（schema 自动推导）。
type DispatchExploreArgs struct {
	Aspects []string `json:"aspects" jsonschema:"required,description=勘探命题列表（1~3 个，每个一个明确子命题，如 [\"K8s 1.31 升级对现有 CSI 插件的影响\",\"业界同类迁移的滚动方案\"])"`
	Host    string   `json:"host,omitempty" jsonschema:"description=可选目标机（涉及具体主机的历史/档案勘探时填）"`
	Cluster string   `json:"cluster,omitempty" jsonschema:"description=可选目标集群（K8s 命题时填，与 host 互斥）"`
}

// metaSessionID 请求侧 ctx 读会话（Run 装配 RequestMeta；缺失=不可归属，拒绝执行）。
func metaSessionID(ctx context.Context) string {
	meta := mcpclient.RequestMetaFromCtx(ctx)
	if meta == nil {
		return ""
	}
	if v, ok := meta[mcpclient.MetaSessionID].(string); ok {
		return v
	}
	return ""
}

// NewDispatchExplore 构造 dispatch_explore 工具。
func NewDispatchExplore(fn ExploreFn) (tool.InvokableTool, error) {
	return utils.InferTool("dispatch_explore",
		"受限并行勘探：把一个评估命题拆成 1~3 个子命题，各派一个只读勘探子任务并行取证（站内知识/会话记忆/已配置服务只读查询/公开资料），返回各路结论摘要供你汇总。子任务永不执行变更动作；需要实际变更的诉求请另行走确认流程。",
		func(ctx context.Context, args DispatchExploreArgs) (string, error) {
			if fn == nil {
				return dispatchExploreFail("dispatch_explore 未装配执行缝（组合根缺装）")
			}
			if len(args.Aspects) == 0 {
				return dispatchExploreFail("aspects 不能为空：请给出 1~3 个明确子命题")
			}
			sess := metaSessionID(ctx)
			if sess == "" {
				return dispatchExploreFail("无法归属会话（ctx 缺 session 元数据），拒绝执行")
			}
			out, err := fn(ctx, sess, args.Host, args.Cluster, args.Aspects)
			if err != nil {
				return dispatchExploreFail("%v", err)
			}
			return out, nil
		})
}

// dispatchExploreFail 失败也走 JSON 文本回包（LLM 可判读，不让工具链报错中断轮次）。
func dispatchExploreFail(format string, a ...any) (string, error) {
	b, _ := json.Marshal(map[string]any{"ok": false, "error": fmt.Sprintf(format, a...)})
	return string(b), nil
}
