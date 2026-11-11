// bianque —— Linux 智能运维多智能体平台（Ubuntu/CentOS/麒麟/openEuler 等，见 docs/PHASE1_PLAN.md）。
// 本文件只留进程入口与命令行便利面：装配主流程见 run.go，后台任务见 background.go
// （批次二十七拆分）。
package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/oekit/bootstrap"
	nacosboot "github.com/oekit/bootstrap/nacos"
	"github.com/oekit/concurrency/async"
	"github.com/oekit/logx"
	hdrain "github.com/yi-nology/goagent-kernel/drain"

	"git.enjoye.top/enjoydream/bianque/internal/acp"
	"git.enjoye.top/enjoydream/bianque/internal/agents"
	bianqueauth "git.enjoye.top/enjoydream/bianque/internal/auth"
	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/e2etool"
	"git.enjoye.top/enjoydream/bianque/internal/evaltool"
	"git.enjoye.top/enjoydream/bianque/internal/license"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/markettool"
	"git.enjoye.top/enjoydream/bianque/internal/tooling"
)

// version 由构建注入：-ldflags "-X main.version=$(VERSION)"。
var version = "dev"

// snapStore 引擎快照持有点（专家包热替换的唯一写入点；读侧 atomic 无锁）。
var snapStore agents.SnapshotStore

// initExperts --init-experts 绑定变量：flag 注册在包初始化期完成（conf.Load 的
// flag.Parse 才不会因未知参数退出），Parse 后 initExpertsFlag 直读绑定值——
// 此前注册进 flag 集却又手工二次扫描 os.Args，同一开关两处事实源。
var initExperts = flag.Bool("init-experts", false, "强制补缺 experts 种子文件（不覆盖已有）")

func main() {
	log := logx.NewSlogLogger("bianque")

	// oekit concurrency async 全局 panic 钩子接线（批三百四十三）：GoSafe/FanIn 收编的
	// goroutine panic 走这里落结构化日志（缺省 std log.Printf，带不上会话上下文）。
	// v0.31 起签名带 ctx 与 panic 值本体（批次五百三十收编）。
	async.SetPanicHandler(func(_ context.Context, r any, stack []byte) {
		log.Errorf("后台协程 panic 收编: %v\n%s", r, string(stack))
	})

	// markettool 子命令（批次一百四十二，G8 包化）：内容资产工具随扁鹊二进制分发——
	// 生产/容器部署机无 Go 工具链，`bianque markettool install --upload …` 免 go run
	// 免拷文件。严格 argv[1] 子命令位，不与 -flags 语义混淆。
	if len(os.Args) > 1 && os.Args[1] == "markettool" {
		os.Exit(markettool.Main(os.Args[2:]))
	}

	// tool 子命令（批次三百五十六 cmd 入口收拢）：工具面统一入口——构建期与运维期
	// 工具（架构门禁/知识库治理/路由回归/评测收割…）此前各自锁在 cmd/ 的 package
	// main 里，部署机带不走、每次各编一个二进制。实现下沉为 internal/tooling 可导入
	// 包后，本仓与部署机共用同一份：`bianque tool <子命令>`。严格 argv[1] 子命令位。
	if len(os.Args) > 1 && os.Args[1] == "tool" {
		os.Exit(tooling.Main(os.Args[2:]))
	}

	// eval / e2e 子命令（同批次）：评测面与 e2e 夹具面各自成族。
	// 分族而非并入 tool：评测 runner 花真实 LLM 额度、跑数十分钟且自带隔离数据目录；
	// e2e 夹具被脚本单独构建成独立二进制（jx 高频调用、fakeoidc/fakeidp 长驻）——
	// 形态要求不同，但实现同样下沉为可导入包，入口仍是 argv[1] 严格位。
	if len(os.Args) > 1 && os.Args[1] == "eval" {
		os.Exit(evaltool.Main(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "e2e" {
		os.Exit(e2etool.Main(os.Args[2:]))
	}

	// credentials 子命令（批次二百七十六）：凭证主密钥轮换 rekey（收编原 cmd/cred-rotate
	// go-run 工具——部署机无 Go 工具链；覆盖 bq_credential+llm 档案密封行双面；剧本
	// docs/KEY_ROTATION_RUNBOOK.md）。严格 argv[1] 子命令位，markettool 同款。
	if len(os.Args) > 1 && os.Args[1] == "credentials" {
		os.Exit(credentialsMain(os.Args[2:]))
	}

	// migrate 子命令（批次二百六十九）：版本化迁移 status/up/down（账本
	// bq_schema_migrations，框架见 internal/repo/migrate.go；升级/回滚剧本
	// docs/UPGRADE_ROLLBACK_RUNBOOK.md）。严格 argv[1] 子命令位，markettool 同款。
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		os.Exit(migrateMain(os.Args[2:]))
	}

	// rls 子命令（批次三百八十三，P0 纵深防御第一步）：租户行级安全
	// status/install/enable/disable（基座见 internal/repo/rls.go，策略注册表
	// internal/tenantpolicy）。**启用是显式运维动作**——角色会绕过 RLS 时拒绝
	// 执行（superuser / BYPASSRLS ⇒ 启用即剧场）。严格 argv[1] 子命令位，migrate 同款。
	if len(os.Args) > 1 && os.Args[1] == "rls" {
		os.Exit(rlsMain(os.Args[2:]))
	}

	// license 子命令（商业化前置 §2.7）：私有化授权的 show/verify/keygen/sign。
	// 部署机无 Go 工具链，CLI 随主二进制分发（migrate/credentials 同款）。
	if len(os.Args) > 1 && os.Args[1] == "license" {
		os.Exit(license.Main(os.Args[2:]))
	}

	// -version：打印构建注入版本后退出（ldflags -X main.version；部署溯源用——
	// 此前版本号只存在于 ldflags 与 .bak 文件名考古，运行实例无从查证）。
	if flagValue("version", "") != "" || hasFlag("version") {
		fmt.Println(version)
		return
	}

	// -mint <user>：签发 JWT 后退出（dev 便利；生产由 passport 签发）。参数位置无关。
	if mintUser := flagValue("mint", ""); mintUser != "" {
		cfg, err := conf.LoadFrom(flagValue("env", "local"))
		if err != nil {
			log.Errorf("配置加载失败: %v", err)
			os.Exit(1) // CLI 语义：失败必须非零退出（`tok=$(bianque -mint u)` 否则把空串当成功）
		}
		a := bianqueauth.New(bianqueauth.Config{
			Enabled: true, JWTSecret: cfg.Auth.JWTSecret, TokenTTL: cfg.Auth.TokenTTL.Std(), User: cfg.Auth.User,
		})
		// 显式写 role=admin：校验侧对无 role claim 的 token 按 anonymous 收敛
		//（2026-09-22 安全批），CLI mint 的运维 token 必须自带角色。
		tok, err := a.MintWithRole(mintUser, bianqueauth.RoleAdmin)
		if err != nil {
			log.Errorf("签发失败: %v", err)
			os.Exit(1)
		}
		fmt.Println(tok)
		return
	}

	// -acp：ACP（Agent Client Protocol）入站桥（批次八十一，对标 Octop `octop acp`）——
	// 把指定专家以 stdio JSON-RPC 暴露给 Zed/OpenCode 等 IDE/终端工具。桥接打到运行中
	// 的扁鹊服务 HTTP API（不自起引擎，复用平台治理）；stdout 是协议通道，日志一律 stderr。
	if hasFlag("acp") {
		if err := acp.Serve(os.Stdin, os.Stdout, acp.Options{
			BaseURL: flagValue("acp-base", "http://127.0.0.1:8900"),
			Token:   flagValue("acp-token", ""),
			Expert:  flagValue("acp-expert", "platform/ask-ops"),
			Entry:   flagValue("acp-entry", "incident"),
			Host:    flagValue("acp-host", "localhost"),
		}); err != nil {
			log.Errorf("ACP 桥退出: %v", err)
			os.Exit(1)
		}
		return
	}

	cfg, err := conf.Load()
	if err != nil {
		log.Errorf("配置加载失败: %v", err)
		return
	}

	// Nacos addr 为空 → NNSComponent.Init 自跳过（standalone 零依赖的关键，oekit
	// bootstrap/nacos 的 WithNNS 保留该语义）。bootstrap 拆分后 legacy Run(Config)
	// 移除（批三百四十二 oekit 迁移），改 Bootstrapper 选项形态。
	bs, err := bootstrap.New(
		bootstrap.WithServiceName("bianque"),
		nacosboot.WithNNS(cfg.Nacos, cfg.Server.Port, nil),
		// 优雅关闭单任务预算（批次二百九十四）：turn-drain closer 要等在途轮自然收敛，
		// 默认 10s 远不够（单轮 LLM 调用 5~30s×多环节）——取排水预算+15s 余量。其余
		// closer（hertz/db/mcp-pool）实际关停毫秒级，预算只是上限不拉长正常关停。
		bootstrap.WithShutdownTimeout(drainShutdownBudget(cfg)),
	)
	if err != nil {
		log.Errorf("bootstrap init failed: %v", err)
		return
	}
	if err := bs.Run(func(app *bootstrap.App) error {
		return runApp(cfg, app, log)
	}); err != nil {
		log.Errorf("bootstrap failed: %v", err)
	}
}

// drainShutdownBudget 优雅关闭单任务预算解析：scheduler.drain_timeout（0=缺省 60s、
// 负=排水关闭但存量停机路径仍需收尾余量取缺省值）+15s 资源链余量。缺省口径单源 =
// harness drain.DefaultTimeout（scheduler 侧 harness_facade 同源；批次四百八十二收编
// ——此前本函数裸写 60s，上游调整缺省时会独立漂移）。
//
// 解析走 drain.ShutdownBudget（`d <= 0` 一律归缺省、返回值恒正）——它是**收尾**预算的
// 正确入口。drain.Budget 的负值是「关闭轮排水」语义、必须原样交给 Drain/DetachCtx，
// 两者不可互换（harness#24，上游 docs/USAGE.md §3.8.2 有接线范式与理由）。
//
// 下面那句 `d < 0 → 0` 是边界防御，**保留**：它与 ShutdownBudget 行为一致（都取缺省），
// 冗余但无害，且不依赖上游口径将来怎么变。v0.17.0 起 drain.Budget 返回命名类型
// DrainBudget，误喂 WithTimeout 会是编译错误——本函数因此不用 Budget 取时长。
func drainShutdownBudget(cfg *conf.Config) time.Duration {
	d := time.Duration(cfg.Scheduler.DrainTimeout)
	if d < 0 {
		d = 0
	}
	return hdrain.ShutdownBudget(d) + 15*time.Second
}

// flagValue 手工扫描 flag 值（参数位置无关；flag 包归 conf.Load，故此处自扫 os.Args）。
// name 传 "mint"/"env"；def 为缺省返回（-mint 空=非 mint 模式，-env 空=local）。
// hasFlag 无值开关探测（-version/--version 出现即真；flagValue 只取带值参数不适配）。
func hasFlag(name string) bool {
	dash := "-" + name
	for _, a := range os.Args {
		if a == dash || a == "--"+name || strings.HasPrefix(a, dash+"=") || strings.HasPrefix(a, "--"+name+"=") {
			return true
		}
	}
	return false
}

func flagValue(name, def string) string {
	dash := "-" + name
	for i, a := range os.Args {
		if (a == dash || a == "--"+name) && i+1 < len(os.Args) {
			return os.Args[i+1]
		}
		if strings.HasPrefix(a, dash+"=") {
			return strings.TrimPrefix(a, dash+"=")
		}
		if strings.HasPrefix(a, "--"+name+"=") {
			return strings.TrimPrefix(a, "--"+name+"=")
		}
	}
	return def
}

// initExpertsFlag 读 --init-experts 绑定值（见 initExperts 变量注释）：强制对非空
// experts 目录补缺种子文件（平台升级后找回被删的平台文件，如 _shared/scheduler.yaml）。
func initExpertsFlag() bool { return initExperts != nil && *initExperts }

// seedExperts 把内嵌种子模板落盘到 experts 目录（spec §3 init 种子）：
// 自动模式=目录缺失或为空才落盘；force（--init-experts）=非空目录也补缺（升级后找回
// 被删掉的平台文件）。任何模式都只补缺、绝不覆盖已存在的文件（用户改过的包不被冲掉）。
// 只读文件系统（容器镜像）落盘失败必须清晰报错，不静默降级为空名册。
func seedExperts(dir string, force bool, log logx.Logger) error {
	// 升级路径合并先行（A5/A7 实弹踩坑）：非空目录的补缺会早退，而既有 _shared/agents.yaml
	// 缺新组枚举会让升级后首次加载校验直接失败（route_group 非法）——每次启动都做合并。
	if err := mergeRouteGroups(dir, log); err != nil {
		return err
	}
	empty := true
	if entries, err := os.ReadDir(dir); err == nil {
		empty = len(entries) == 0
	}
	if !empty && !force {
		return nil
	}
	// 社区接管保护（bianque-hub 上游化）：带 provenance.json 的包目录=市场接管包
	//（如社区版 os-basics），force 补缺也不得往里塞种子文件——否则内置版残留文件
	// 会混进社区版造成两源缝合。
	marketPacks := map[string]bool{}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), "_") {
				if _, err := os.Stat(filepath.Join(dir, e.Name(), "provenance.json")); err == nil {
					marketPacks[e.Name()] = true
				}
			}
		}
	}
	log.Infof("落盘内嵌种子参考包到 %s（幂等：只补缺不覆盖已有文件；force=%v；跳过市场接管包 %d 个）", dir, force, len(marketPacks))
	restored := 0
	err := fs.WalkDir(agents.SeedFS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if root := strings.SplitN(p, "/", 2)[0]; p != "." && marketPacks[root] {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dir, p), 0o755)
		}
		target := filepath.Join(dir, p)
		if _, err := os.Stat(target); err == nil {
			return nil // 已存在：绝不覆盖
		}
		data, err := fs.ReadFile(agents.SeedFS(), p)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return err
		}
		restored++
		return nil
	})
	if err != nil {
		return err
	}
	if restored > 0 {
		log.Infof("种子补齐 %d 个文件（read-only FS 部署请挂载可写卷或预置 experts 目录）", restored)
	}
	return nil
}

// mergeRouteGroups 升级路径合并（A5/A7 实弹踩坑）：experts/_shared/agents.yaml 是用户侧
// 既有文件（补缺永不覆盖），而新版专家 def 的 route_group 枚举可能新增组——不合并则
// 升级后加载校验直接失败（route_group 非法），平台起不来。对既有文件做**只增不改**的
// 组清单合并：种子里有而现文件缺的组追加进 route_groups 块尾部，其余字节不动。
// 无既有文件（首启）= 无需合并，补缺会写入完整种子。
func mergeRouteGroups(dir string, log logx.Logger) error {
	target := filepath.Join(dir, "_shared", "agents.yaml")
	curRaw, err := os.ReadFile(target)
	if err != nil {
		return nil
	}
	seedRaw, err := fs.ReadFile(agents.SeedFS(), "_shared/agents.yaml")
	if err != nil {
		return nil
	}
	groups := func(raw string) (blockAt int, items []string) {
		blockAt = -1
		lines := strings.Split(raw, "\n")
		for i, ln := range lines {
			if strings.TrimSpace(ln) == "route_groups:" {
				blockAt = i
				for j := i + 1; j < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[j]), "- "); j++ {
					items = append(items, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[j]), "- ")))
				}
				break
			}
		}
		return blockAt, items
	}
	curBlock, curItems := groups(string(curRaw))
	if curBlock < 0 {
		return nil // 既有文件无 route_groups 块：无法定位插入点，交由加载校验报错兜底
	}
	_, seedItems := groups(string(seedRaw))
	have := map[string]bool{}
	for _, g := range curItems {
		have[g] = true
	}
	var missing []string
	for _, g := range seedItems {
		if !have[g] {
			missing = append(missing, g)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	lines := strings.Split(string(curRaw), "\n")
	insertAt := curBlock + 1 + len(curItems)
	added := make([]string, 0, len(missing))
	for _, g := range missing {
		added = append(added, "- "+g)
	}
	out := append(lines[:insertAt], append(added, lines[insertAt:]...)...)
	if err := os.WriteFile(target, []byte(strings.Join(out, "\n")), 0o644); err != nil {
		return err
	}
	log.Infof("agents.yaml route_groups 合并 +%v（升级路径：既有文件只增不改）", missing)
	return nil
}

// intentModel mock 模式下意图走关键词表（nil），真实模式用缺省链。
func intentModel(models *llm.ModelRouter) einomodel.BaseChatModel {
	if models.Mock() {
		return nil
	}
	return models.For("intent")
}
