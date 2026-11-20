// Package tooling 是工具面族门面：构建期与运维期工具的统一分发入口。
//
// 为什么收拢（批次三百五十六）：此前 cmd/ 下平铺 14 个独立 main 包，每个工具
// 一份 main.go + 全局 flag 集——实现锁在 package main 里不可导入，于是：
//   - 部署机没有 Go 工具链时，工具只能 go run 源码，带不走；
//   - 每个工具都得单独编译成一个二进制（bin/ 里 28 份 e2e 隔离二进制即此）；
//   - 同一套 flag/退出码/错误处理各写一遍，14 份漂移。
//
// 本包把各工具的实现下沉为 internal/tooling/<tool> 子包（导出 Main(args) int），
// 门面只做子命令分发。参数面一律用各工具独立的 flag.FlagSet——同族多个工具塞进
// 一个二进制后，全局 flag 集会让同名 flag 互相覆盖（flag redefined panic）。
//
// 子命令清单（tools 表）是工具面的单一事实源：既驱动分发，也驱动 `tool` 裸跑时
// 的清单打印，新增工具只需在表里加一行。
package tooling

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/tooling/archcheck"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/chainmigrate"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/configcheck"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/configref"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/decisioncheck"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/deploy"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/effectctl"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/eventcheck"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/eventgen"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/guardcheck"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/kbclean"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/packlint"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/promptsurface"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/ragbench"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/rbaccheck"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/routecheck"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/tenantmanifest"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/tsgen"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/writeowner"
	"git.enjoye.top/enjoydream/bianque/internal/tooling/zentaoshim"
)

// tool 是族内一个子命令的登记项。
type tool struct {
	name string
	desc string
	run  func(args []string) int
}

// tools 是工具面子命令单一事实源。
var tools = []tool{
	{"archcheck", "架构治理门禁（消费 docs/architecture-policy.yaml，判据复用 goagent-kernel）", archcheck.Main},
	{"pack-lint", "领域包静态校验（与 reload 同一矩阵；只读，不改文件/不触 DB）", packlint.Main},
	{"prompt-surface-check", "模型可见文本面门禁（预算 ratchet / 未完成标记 / 未渲染模板 / includes 重复）", promptsurface.Main},
	{"routecheck", "路由 golden 回归检查（重放 golden_routing.yaml，可指向运行时 experts/）", routecheck.Main},
	{"decisioncheck", "决策面门槛标定（重放 golden_decision.yaml，扫门槛档位给推荐值；需真实决策端点）", decisioncheck.Main},
	{"ragbench", "知识检索对拍基准（sparse TF-IDF vs dense Milvus vs hybrid RRF）", ragbench.Main},
	{"kbclean", "知识库 e2e/mock 残留清点与清理（含 Milvus 定点删）", kbclean.Main},
	{"chain-migrate", "链模板模型迁移（v2 树 → v3 图；缺省 dry-run，--apply 才写库；幂等可重跑）", chainmigrate.Main},
	{"effectctl", "副作用队列死信清单与人工重放（缺省只读 list；requeue 需 --id/--all 且 --apply 才写库）", effectctl.Main},
	{"ts-gen", "thrift IDL → 前端 TS 类型生成（--check 只查漂移不落盘）", tsgen.Main},
	{"event-check", "事件载荷字面量门禁（裸 map[string]any 只准出现在 internal/engine/events）", eventcheck.Main},
	{"event-gen", "事件词汇表生成（internal/engine/events → web/src/types/eventkinds.ts；--check 只查漂移）", eventgen.Main},
	{"config-ref", "配置参考文档生成（从 internal/conf 结构体导出；--check 只查漂移不落盘）", configref.Main},
	{"config-check", "配置预检（升级前查配置与当前版本兼容性；纯只读，不连 DB 不起服务）", configcheck.Main},
	{"tenant-manifest", "租户表登记面清单生成（tenantpolicy 注册表 → docs/tenant_tables.txt；一致性由 manifest_sync_test 判，登记面三条由 architecture-check 的 tenant_gate 判）", tenantmanifest.Main},
	{"guard-check", "纪律门禁（锁纪律 / 迁移兼容 / runbook 命令可执行性；批次三百七十二）", guardcheck.Main},
	{"rbac-check", "权限矩阵反漂移门禁（能力词须有生产消费点；矩阵单调/词表闭合；handler 禁裸角色比较）", rbaccheck.Main},
	{"write-owner-check", "状态列写者单源门禁（docs/write-owners.yaml 声明 × AST 扫描；判据 1 违规 / 2 死声明 / 3 空扫描面）", writeowner.Main},
	{"deploy", "一键部署与自检（渲染配置→生成密钥→拉起→探活验收，验收不过即失败）", deploy.Main},
	{"zentao-shim", "zentao-mini MCP 桥 stdio 协议垫片（本地应答 initialize 现代版本，透传 stateless 2026-07-28 请求；退休条件见包注释）", zentaoshim.Main},
}

// Main 是命令行入口：按 argv[1] 分发到族内子命令，返回进程退出码。
func Main(args []string) int {
	if len(args) == 0 {
		usage()
		return 2
	}
	switch args[0] {
	case "-h", "--help", "help":
		usage()
		return 0
	}
	for _, t := range tools {
		if t.name == args[0] {
			return t.run(args[1:])
		}
	}
	fmt.Fprintf(os.Stderr, "tool: 未知子命令 %q\n\n", args[0])
	usage()
	return 2
}

// usage 打印族内子命令清单。
func usage() {
	fmt.Fprintf(os.Stderr, "用法: bianque tool <子命令> [参数...]\n\n可用子命令:\n")
	names := make([]tool, len(tools))
	copy(names, tools)
	sort.Slice(names, func(i, j int) bool { return names[i].name < names[j].name })
	for _, t := range names {
		fmt.Fprintf(os.Stderr, "  %-16s %s\n", t.name, t.desc)
	}
	fmt.Fprintf(os.Stderr, "\n各子命令的参数用 %s 查看。\n", strings.TrimSpace("<子命令> -h"))
}
