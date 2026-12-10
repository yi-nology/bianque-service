// sandbox_exec —— per-run 沙箱本地命令面（M3-B2，spec §5.2 + §0.2 裁定 a）。
//
// 定位：自由命令面（本地草稿/采集隔离）在沙箱内执行，工作目录/依赖跨调用延续；
// 远端真机/集群操作**不经本工具**（按裁定 a 走宿主侧结构化代理 + 既有 toolgate
// 审批），本工具只碰沙箱环境，因此不携带任何宿主凭据。
//
// 装配纪律：仅 `sandbox.enabled=true` 时注册进 platform 内置注册表；未启用时工具
// 不存在（专家 grant 按名解析时自然缺失，不会出现「工具在但必失败」的空壳）。
// 授予由专家 `server: platform allow: [sandbox_exec]` 声明（默认无授予 = 全站零变化）。
package tools

import (
	"context"
	"encoding/json"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/oagentkit/guardx/sandbox"
	"github.com/yi-nology/goagent-runtime/containerbackend"

	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
	hostsandbox "git.enjoye.top/enjoydream/bianque/internal/sandbox"
)

const (
	// sandboxExecDefaultTimeout 单次调用墙钟缺省（秒）。
	sandboxExecDefaultTimeout = 120 * time.Second
	// sandboxExecMaxTimeout 单次调用墙钟上限（秒）——防一次调用占死会话。
	sandboxExecMaxTimeout = 600 * time.Second
)

// SandboxExecArgs sandbox_exec 入参（argv 形态，不经 shell）。
type SandboxExecArgs struct {
	Args []string `json:"args" jsonschema:"required,description=完整命令 argv（不经 shell；要 shell 语义请写 [\"bash\",\"-lc\",\"…\"]）"`
	// WorkDir 本次调用工作目录（空=会话缺省）。
	WorkDir string `json:"work_dir,omitempty" jsonschema:"可选：本次调用工作目录（空=会话缺省）"`
	// TimeoutSeconds 本次调用墙钟上限（秒；缺省 120，上限 600）。
	TimeoutSeconds int `json:"timeout_seconds,omitempty" jsonschema:"可选：墙钟上限秒数（缺省 120，上限 600）"`
}

// sandboxExecResult 工具出参（成/败两层：error=沙箱基础设施故障；ok=false=命令自身失败）。
type sandboxExecResult struct {
	SessionID string `json:"session_id"`
	SandboxID string `json:"sandbox_id"`
	OK        bool   `json:"ok"`
	ExitCode  int    `json:"exit_code"`
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	Detail    any    `json:"detail,omitempty"`
}

// NewSandboxExec 构造 sandbox_exec（沙箱未启用时拒绝构造——装配面据此不注册）。
func NewSandboxExec(svc *hostsandbox.Svc) (tool.InvokableTool, error) {
	if svc == nil || !svc.Enabled() {
		return nil, ekiterrors.New("sandbox_exec: 沙箱未启用（sandbox.enabled=false）")
	}
	return utils.InferTool("sandbox_exec",
		"在隔离沙箱内执行本地命令（argv，不经 shell；工作目录/依赖跨调用延续）。只能操作沙箱环境，不能访问真机/集群——远端操作请用既有远端工具并走审批。",
		func(ctx context.Context, in SandboxExecArgs) (string, error) {
			if len(in.Args) == 0 {
				return "", ekiterrors.New("sandbox_exec: args 为空（需要完整 argv）")
			}
			// 会话身份只从请求侧 ctx 取（模型改不了归属，同 memory_search 纪律）。
			sid := mcpclient.StringFromCtx(ctx, mcpclient.MetaSessionID)
			if sid == "" {
				return "", ekiterrors.New("sandbox_exec: 无会话上下文（本工具只在会话内可用）")
			}
			limit := sandboxExecDefaultTimeout
			if in.TimeoutSeconds > 0 {
				limit = time.Duration(in.TimeoutSeconds) * time.Second
			}
			if limit > sandboxExecMaxTimeout {
				limit = sandboxExecMaxTimeout
			}
			// 外层 ctx 略宽于调用预算：让后端自己按 Budget 收场并给出结构化结果，
			// 而不是被外层先掐成基础设施故障。
			callCtx, cancel := context.WithTimeout(ctx, limit+30*time.Second)
			defer cancel()
			sess, err := svc.Ensure(callCtx, sid)
			if err != nil {
				return "", ekiterrors.Wrap(err, "sandbox_exec")
			}
			res, err := sess.Exec(callCtx, containerbackend.SessionCall{
				Args:    in.Args,
				WorkDir: in.WorkDir,
				Budget:  sandbox.Budget{WallClock: limit},
			})
			if err != nil {
				return "", ekiterrors.Wrap(err, "sandbox_exec")
			}
			out, merr := json.Marshal(sandboxExecResult{
				SessionID: sid,
				SandboxID: sess.ID(),
				OK:        res.OK,
				ExitCode:  res.ExitCode,
				Stdout:    res.Stdout,
				Stderr:    res.Stderr,
				Detail:    res.Detail,
			})
			if merr != nil {
				return "", ekiterrors.Wrap(merr, "sandbox_exec: 结果序列化失败")
			}
			return string(out), nil
		})
}
