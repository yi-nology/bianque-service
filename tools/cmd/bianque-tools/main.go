package main

import (
	"fmt"
	"os"
	"runtime/debug"
	"strings"

	"git.enjoye.top/enjoydream/bianque/tools/catalog"
	"git.enjoye.top/enjoydream/bianque/tools/manifest"
	"git.enjoye.top/enjoydream/bianque/tools/selfcheck"
	"git.enjoye.top/enjoydream/bianque/tools/serverkit"
)

// main 只做装配与分发：server 子命令来自 catalog（唯一扩展点——新增 server
// 无需改本文件），manifest/selfcheck/version 为治理辅助子命令。
func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, "usage: bianque-tools <%s|manifest|selfcheck|version> [flags]\n",
			strings.Join(catalog.Names(), "|"))
		os.Exit(2)
	}
	name, args := os.Args[1], os.Args[2:]

	if spec, ok := catalog.Get(name); ok {
		if err := serverkit.RunNamed(spec.InfoName, spec.Name, spec.APIVersion, spec.Register); err != nil {
			fmt.Fprintln(os.Stderr, "bianque-tools:", err)
			os.Exit(1)
		}
		return
	}

	switch name {
	case "manifest":
		runGovernance("manifest", args, manifest.Emit)
	case "selfcheck":
		runGovernance("selfcheck", args, selfcheck.Run)
	case "version":
		if err := runVersion(); err != nil {
			fmt.Fprintln(os.Stderr, "bianque-tools:", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "bianque-tools: unknown subcommand %q\n", name)
		os.Exit(2)
	}
}

// runGovernance 治理子命令公共通道：首参 server 名，未知/缺失 → stderr + exit 2
// （治理入口不进 err → exit 1 通道）；执行错误 → exit 1。
func runGovernance(name string, args []string, run func(server string) error) {
	if len(args) != 1 || !catalog.Known(args[0]) {
		fmt.Fprintf(os.Stderr, "bianque-tools: %s: unknown server %q（可用：%s）\n",
			name, strings.Join(args, " "), strings.Join(catalog.Names(), ", "))
		os.Exit(2)
	}
	if err := run(args[0]); err != nil {
		fmt.Fprintln(os.Stderr, "bianque-tools:", err)
		os.Exit(1)
	}
}

func runVersion() error {
	ver, commit := "dev", "none"
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" && len(s.Value) >= 12 {
				commit = s.Value[:12]
			}
		}
	}
	fmt.Printf("bianque-tools %s (%s)\n", ver, commit)
	return nil
}
