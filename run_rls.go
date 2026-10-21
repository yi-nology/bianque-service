// run_rls.go — `bianque rls` 子命令（批次三百八十三，P0 纵深防御第一步）：
// status/install/enable/disable 四动作，租户行级安全（RLS）基座。
//
// 定位：RLS 是**纵深防御**（应用层过滤已被实弹证明会漏，§8.21.7 memory_search
// 跨队泄漏），不是补现存漏洞。本命令让运维能回答一个问题：
// **「我的库里，租户行级安全到底咬不咬得住？」**——答不出「咬得住」就是没防护。
//
// ⚠️ **enable 是显式运维动作**，且在当前角色会绕过 RLS（superuser / BYPASSRLS）时
// **拒绝执行**：启用一条永远不生效的策略 = 「以为有防护其实没有」，比没有更坏。
//
// 部署机无 Go 工具链 ⇒ CLI 随主二进制分发（migrate/credentials 同款）。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// rlsMain 子命令入口（返回进程退出码）。用法：
//
//	bianque rls status  [-env local]
//	bianque rls install [-env local]   # 幂等安装读面策略（只装不启用）
//	bianque rls enable  [-env local]   # 启用 RLS（角色会绕过 ⇒ 拒绝）
//	bianque rls disable [-env local]   # 停用 RLS（策略保留）
func rlsMain(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "用法: bianque rls status|install|enable|disable [-env local]")
		return 2
	}
	action, rest := args[0], args[1:]
	fs := flag.NewFlagSet("rls", flag.ContinueOnError)
	env := fs.String("env", "local", "配置环境（etc/config-<env>.yaml）")
	if err := fs.Parse(rest); err != nil {
		return 2
	}
	cfg, err := conf.LoadFrom(*env)
	if err != nil {
		fmt.Fprintf(os.Stderr, "配置加载失败: %v\n", err)
		return 1
	}
	db, err := repo.Open(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "开库失败: %v\n", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	switch action {
	case "status":
		st, err := repo.InspectTenantRLS(ctx, db)
		if err != nil {
			fmt.Fprintf(os.Stderr, "读取 RLS 现状失败: %v\n", err)
			return 1
		}
		printRLSStatus(st)
		// 现状不生效 ⇒ 非零退出：这条命令的用途是「回答咬不咬得住」，
		// 答"不咬得住"必须让脚本/CI 看得见（退出码语义与 e2e/mcpcall 同款）。
		if st.Supported && !st.Effective {
			return 1
		}
		return 0
	case "install":
		installed, err := repo.InstallTenantPolicies(ctx, db)
		if err != nil {
			fmt.Fprintf(os.Stderr, "安装租户策略失败: %v\n", err)
			return 1
		}
		fmt.Printf("已安装 %d 张表的租户读面策略（只装不启用）\n", len(installed))
		for _, t := range installed {
			fmt.Printf("  %s\n", t)
		}
		fmt.Println("提示：启用是显式动作（bianque rls enable）——启用前必须先完成" +
			"调用点的租户上下文传播，否则未设上下文的读会读不到行（fail-closed）。")
		return 0
	case "enable":
		enabled, err := repo.EnableTenantRLS(ctx, db)
		if err != nil {
			fmt.Fprintf(os.Stderr, "启用 RLS 失败: %v\n", err)
			return 1
		}
		fmt.Printf("已启用 %d 张表的行级安全（含 FORCE）\n", len(enabled))
		return 0
	case "disable":
		disabled, err := repo.DisableTenantRLS(ctx, db)
		if err != nil {
			fmt.Fprintf(os.Stderr, "停用 RLS 失败: %v\n", err)
			return 1
		}
		fmt.Printf("已停用 %d 张表的行级安全（策略保留）\n", len(disabled))
		return 0
	default:
		fmt.Fprintf(os.Stderr, "未知动作 %q（status|install|enable|disable）\n", action)
		return 2
	}
}

// printRLSStatus 打印 RLS 现状（人读报告）。
func printRLSStatus(st repo.TenantRLSStatus) {
	if !st.Supported {
		fmt.Println("行级安全：不适用（当前方言不是 PostgreSQL）")
		fmt.Printf("  %s\n", st.Verdict)
		return
	}
	fmt.Printf("当前角色：%s（superuser=%v bypassrls=%v）\n", st.Role, st.RoleSuperuser, st.RoleBypassRLS)
	fmt.Printf("含 team_id 的表（真实 schema）：%d 张\n", len(st.ScopedTables))
	fmt.Printf("策略登记（注册表）：%d 张\n", len(st.RegisteredTables))
	fmt.Printf("策略已装：%d 张\n", len(st.PoliciesInstalled))
	fmt.Printf("RLS 已启用：%d 张\n", len(st.EnabledTables))
	fmt.Printf("已 FORCE：%d 张\n", len(st.ForcedTables))
	if len(st.UnregisteredTables) > 0 {
		fmt.Printf("⚠️ 未登记（无任何保护）：%v\n", st.UnregisteredTables)
	}
	if len(st.PoliciesMissing) > 0 {
		fmt.Printf("⚠️ 应装未装：%v\n", st.PoliciesMissing)
	}
	if st.Effective {
		fmt.Printf("✅ %s\n", st.Verdict)
	} else {
		fmt.Printf("❌ %s\n", st.Verdict)
	}
}
