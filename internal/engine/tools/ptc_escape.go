// ptc_escape.go —— PTC 未受管逃逸口的**唯一**声明点。
//
// # 背景（取舍全文见 AGENTS.md「编排内核外仓」段的 ptc 条）
//
// PTC 缺省即拒：装了工具绑定却没装判定环 ⇒ 拒绝执行（ErrorKind=unmanaged）。
// 本仓**不开**第二套 invoke.Stage 判定环——程序内的绑定调用本来就逐笔过工具层
// 操作审计门（绑定表快照取自已装饰的工具表，见 runner 的 ptcTableFrom(tools) 与
// tools_plane.go 的 wrapMCPTool），叠上去就是同一个问题问两次（审计记两笔、审批问两次）。
//
// ⇒ 走**逃逸口**（AllowUnmanaged）：显式声明「本层的工具另有一套管控」。
// （原内核规则 harness-ptc-unmanaged-escape 随 ptc 上抛 oagentkit/tools 拆除
// ——kernel#745——治理意图由宿主 policy 本地规则 host-ptc-unmanaged-escape 接管。）
//
// # 逃逸口不是常量：它跟「审计门在不在场」走
//
// 「本层的工具另有一套管控」在某个环节**为假**时（审计门没装），逃逸口就**不能开**
// ——否则程序里的 host.<tool>() 直达宿主工具，披露、审计、权限一个都不经过，
// 而调用方拿到的还是一个正常执行结果（没有任何信号说这次没被审）。
//
// 故它的值取自 ctx 标记：编排侧（runner）在审计门在场时打标记（runner.go 的
// ptc.WithEnv 旁），工具侧每次调用时读；标记不在 ⇒ 不开 ⇒ 内核按「有绑定无判定环」
// 拒绝执行（fail-closed，理由由内核给出，不本仓自己编一句）。
//
// # 为什么单独一个文件
//
// policy 的例外登记按 rule+path+line **精确三元组**匹配 ⇒ 逃逸口字面量所在的行号
// 越稳定，policy 里那条例外就越不容易在日常改动中失效（失效形态是门禁变红，
// 不是变绿——但每次都要人改一行 policy 仍是白付的成本）。
//
// ⚠️ 改了本文件 ⇒ 同步核对 docs/architecture-policy.yaml：本地规则
// host-ptc-unmanaged-escape 与 exceptions 段（path+line 精确指向下面 AllowUnmanaged 行）。
package tools

import (
	"context"

	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"github.com/oagentkit/tools/ptc"
)

// ptcProvider 装配 PTC 执行后端（逃逸口声明见文件头）。
func ptcProvider(ctx context.Context, bindings []ptc.Binding, opts ptc.Options) ptc.Provider {
	return ptc.Provider{
		Bindings:       bindings,
		Discover:       opts.Discover,
		Stages:         opts.Stages,
		AllowUnmanaged: runner.PTCAudited(ctx),
	}
}
