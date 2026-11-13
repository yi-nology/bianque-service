// Package packlint 是 pack-lint 领域包静态校验器的可导入实现。
//
// pack-lint 领域包静态校验器（完整版规划 Phase F 作者工具链）：与 reload 同一资产矩阵，
// 本地/CI 可跑的只读检查——不改文件、不触 DB/引擎/MCP 进程。
//
// 用法：
//
//	go run ./cmd/tool pack-lint -dir experts     # 校验指定目录
//	go run ./cmd/tool pack-lint -env local       # 复用 etc/config-<env>.yaml 的 experts.dir 与 mcp.servers
//	go run ./cmd/tool pack-lint                  # 无 experts/ 目录时回退校验内嵌 seed（CI 确定性）
//
// 退出码：校验失败（fail 级）=1；仅警告 =0（警告逐条打印，CI 可另行 grep 提升为门禁）。
//
// 入口形态（批次三百五十六 cmd 入口收拢）：实现下沉为可导入包，Main(args) 返回
// 退出码；命令行面由 internal/tooling 族门面分发（bianque tool pack-lint …）。
package packlint

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/oekit/pkg/encoding"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"git.enjoye.top/enjoydream/bianque/tools/catalog"
	"git.enjoye.top/enjoydream/bianque/tools/manifest"
)

// actualToolSurface 本仓实现的 server 的**实际注册工具面**（server → 工具名清单）。
//
// 唯一权威来源是 tools/manifest（serverkit 进程内注册表：零子进程、零握手，
// 不碰 DB/网络/凭证）——这是「实际面」与「纸面声明」分得开的根本原因。
// 外部 server（argus / kylin-insight / zentao-mini / k8sgpt 等）本仓无实现 →
// 不在 catalog 清单里 → 实际面不可得 → 第三面对账整段跳过（不报红）。
//
// 为什么在本层取：internal/service 的 requires 白名单不含 tools/manifest
// （policy 单向），故由 CLI 层注入（同款先例：破坏性工具对账也在本层）。
func actualToolSurface() map[string][]string {
	out := map[string][]string{}
	for _, spec := range catalog.All() {
		tools := manifest.Tools(spec.Name)
		if len(tools) == 0 {
			continue
		}
		names := make([]string, 0, len(tools))
		for _, t := range tools {
			names = append(names, t.Name)
		}
		out[spec.Name] = names
	}
	return out
}

// Main 是命令行入口：解析参数并执行，返回进程退出码（0=成功，1=失败）。
//
// 参数面用独立 FlagSet 而非全局 flag——族门面把多个工具塞进同一个二进制，全局
// flag 集会让同名 flag 互相覆盖（flag redefined panic），且各工具的 flag 语义
// 互不相干。
//
// FlagSet 变量名用 fset 而非 fs：本文件已 import "io/fs"（包名 fs），同名会撞。
func Main(args []string) int {
	fset := flag.NewFlagSet("pack-lint", flag.ExitOnError)
	dir := fset.String("dir", "", "领域包根目录（缺省尝试 ./experts，不存在则回退内嵌 seed）")
	env := fset.String("env", "", "加载 etc/config-<env>.yaml：取 experts.dir 与 mcp.servers（conf 存在性类检查需真实配置）")
	jsonOut := fset.Bool("json", false, "以 JSON 输出结果（CI 消费用）")
	if err := fset.Parse(args); err != nil {
		return 2
	}

	mcpConf := map[string]conf.MCPServer{}
	if *env != "" {
		cfg, err := conf.LoadFrom(*env)
		if err != nil {
			return fatalf("加载配置 etc/config-%s.yaml: %v", *env, err)
		}
		mcpConf = cfg.MCP.Servers
		if *dir == "" {
			*dir = cfg.Experts.Dir
		}
	}

	// 校验源：显式 -dir > ./experts > 内嵌 seed（CI 无运行目录时仍可确定性校验种子）。
	lockDir := "internal/agents/seed" // skills-lock 锚定内嵌 seed 快照（与运行时 experts/ 无关）
	src, fsys := *dir, fs.FS(nil)
	switch {
	case *dir != "":
		if _, err := os.Stat(*dir); err != nil {
			return fatalf("领域包目录 %s 不存在（-dir 或 -env 指定；不指定则回退内嵌 seed）", *dir)
		}
		fsys = os.DirFS(*dir)
	default:
		if _, err := os.Stat("experts"); err == nil {
			src, fsys = "experts", os.DirFS("experts")
		} else {
			src, fsys = "内嵌 seed", agents.SeedFS()
		}
	}
	// skills-lock 一致性（批次九十八，G7）：锁存在时逐条复核 sha256——seed 快照被手工
	// 改动/部分提交时 lint 即红，防「seed 与锁漂移」静默上车。锁缺失=跳过（旧快照兼容）。
	if code := verifySkillsLock(lockDir); code != 0 {
		return code
	}

	res, err := common.LintAssets(fsys, mcpConf, actualToolSurface())
	if err != nil {
		return fatalf("✗ 校验失败 [%s]: %v\n", src, err)
	}
	// 运行目录在位时，比对运行时 _shared 与内嵌 seed（seed 是唯一编辑点）——
	// 漂移意味着实例实际装载的平台层与二进制种子不一致（工具授予缺失等实害，
	// 曾在案：knowledge-base 运行时副本缺 platform/search_knowledge 授予）。
	if src == "experts" {
		if drifts := sharedDrift(); len(drifts) > 0 {
			for _, d := range drifts {
				fmt.Printf("  ✗ %s\n", d)
			}
			return fatalf("✗ 运行时 _shared 与内嵌 seed 漂移（%d 处）：seed 是唯一编辑点，"+
				"同步方向 seed → 运行时（go run ./cmd/bq-markettool seed-sync … 或手抄）；"+
				"反向手改运行时副本不会回流 seed，只会被下次同步覆盖", len(drifts))
		}
	}
	if *jsonOut {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
		return 0
	}
	fmt.Printf("✓ 领域包校验通过 [%s]：%d 包 / %d 专家 / %d 技能 / %d 契约清单；警告 %d 条\n",
		src, res.Packs, res.Experts, res.Skills, res.Manifest, len(res.Warnings))
	for _, w := range res.Warnings {
		fmt.Printf("  ⚠ %s\n", w)
	}
	return 0
}

// sharedDrift 逐文件比对 内嵌 seed/_shared 与 experts/_shared（字节级）。
func sharedDrift() []string {
	var out []string
	_ = fs.WalkDir(agents.SeedFS(), "_shared", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		seedRaw, rerr := fs.ReadFile(agents.SeedFS(), p)
		if rerr != nil {
			return nil
		}
		rtRaw, oerr := os.ReadFile(filepath.Join("experts", filepath.FromSlash(p)))
		switch {
		case oerr != nil:
			out = append(out, fmt.Sprintf("%s：运行时缺失", p))
		case !bytes.Equal(seedRaw, rtRaw):
			out = append(out, fmt.Sprintf("%s：与 seed 漂移（运行时 %d B ≠ seed %d B）", p, len(rtRaw), len(seedRaw)))
		}
		return nil
	})
	return out
}

// fatalf 打印错误并返回退出码 1。
//
// 为什么不 os.Exit：可导入包不能自行终结进程——族门面（internal/tooling）还要
// 收尾（如释放资源、汇总退出码），退出决策归调用方。
func fatalf(format string, a ...any) int {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
	return 1
}

// verifySkillsLock skills-lock.json 一致性复核（批次九十八）：锁内每条重算 sha256，
// 不一致即 fatal（fail 方向安全）；另报「目录里有而锁里没有」的清单文件计数为警告面。
func verifySkillsLock(dir string) int {
	lockPath := filepath.Join(dir, "skills-lock.json")
	raw, err := os.ReadFile(lockPath)
	if err != nil {
		return 0 // 无锁=旧快照兼容（seed-sync --apply 首跑后即有）
	}
	var lock struct {
		Files map[string]struct {
			SHA256 string `json:"sha256"`
			Size   int64  `json:"size"`
		} `json:"files"`
	}
	if err := json.Unmarshal(raw, &lock); err != nil {
		return fatalf("skills-lock.json 解析失败: %v", err)
	}
	for rel, e := range lock.Files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		data, err := os.ReadFile(p)
		if err != nil {
			return fatalf("skills-lock 指向的文件缺失: %s", rel)
		}
		if encoding.Sha256Hex(data) != e.SHA256 {
			return fatalf("skills-lock 漂移: %s（sha256 不符——seed 被手工改动；跑 bq-markettool seed-sync --hub <hub> --apply 刷新，或同步修锁）", rel)
		}
	}
	return 0
}
