package markettool

// update.go outdated 的行动面（批次一百四十二，G5 收尾；对标 npm update/brew
// upgrade）：把已装整包里落后于 hub 的逐个探测升级——远端事实源=pack.yaml 现扫
//（与 outdated 同口径，索引漂移不误升），登记面一次拉取，迷你包互斥在本地判定
//（<pack>. 前缀扫 rows，不逐包打登记面）。专家级迷你包不自动更新（远端无独立
// 条目；源包升级后由 derived_stale 提示重派生）。

import (
	"flag"
	"fmt"
	"sort"

	ekiterrors "github.com/oekit/pkg/errors"
)

// updateAction 单包更新计划行。
type updateAction struct {
	Name   string
	Local  string
	Remote string
	Core   bool
}

// updateSkip 单包跳过行。
type updateSkip struct {
	Name   string
	Reason string
}

// adminPlugin 插件登记面行（outdated/update/list 共用；字段对齐服务端
// PluginAdminView 的 JSON 形制——outdated/update 只读各自子集）。
type adminPlugin struct {
	Name        string   `json:"name"`
	Source      string   `json:"source"`
	Origin      string   `json:"origin,omitempty"`
	Version     string   `json:"version"`
	Description string   `json:"description,omitempty"`
	Disabled    bool     `json:"disabled"`
	Experts     []string `json:"experts,omitempty"`
	InstalledAt string   `json:"installed_at,omitempty"`
	DirPresent  *bool    `json:"dir_present,omitempty"`
	DerivedFrom *struct {
		Pack   string `json:"pack"`
		Expert string `json:"expert"`
	} `json:"derived_from"`
	DerivedStale *bool `json:"derived_stale,omitempty"`
}

// updatePlan 纯函数：登记面行 × hub 远端清单 → 升级候选与跳过清单。只动整包
// （迷你包行按血缘跳过——远端无独立版本）；semver 不可比/本地超前不冒充可升级。
func updatePlan(rows []adminPlugin, remote map[string]hubIndexEntry) ([]updateAction, []updateSkip) {
	local := map[string]adminPlugin{}
	miniPrefix := map[string]bool{}
	for _, r := range rows {
		if r.DerivedFrom != nil && r.DerivedFrom.Pack != "" {
			miniPrefix[r.DerivedFrom.Pack+"."] = true // 迷你包在位=整包互斥
			continue
		}
		local[r.Name] = r
	}
	var acts []updateAction
	var skips []updateSkip
	names := make([]string, 0, len(remote))
	for n := range remote {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		re := remote[n]
		// 互斥先行：迷你包在位即跳过（含整包+迷你包并存的异常态——升级会撞
		// reloadStrict 回滚，与其失败不如指路）。
		if miniPrefix[n+"."] {
			skips = append(skips, updateSkip{n, "迷你包在位（整包互斥）——如需整包先卸迷你包或重派生"})
			continue
		}
		lr, ok := local[n]
		if !ok {
			skips = append(skips, updateSkip{n, "未安装（如需请 install）"})
			continue
		}
		if lr.Version == re.Version {
			continue // 已最新（不打计划不占输出）
		}
		less, comparable := semverLess(lr.Version, re.Version)
		switch {
		case !comparable:
			skips = append(skips, updateSkip{n, fmt.Sprintf("版本不可比（本地 %s / hub %s）请人工比对", lr.Version, re.Version)})
		case !less:
			skips = append(skips, updateSkip{n, fmt.Sprintf("本地超前（%s > hub %s）不回退", lr.Version, re.Version)})
		default:
			acts = append(acts, updateAction{Name: n, Local: lr.Version, Remote: re.Version, Core: lr.Source == "core"})
		}
	}
	return acts, skips
}

func cmdUpdate(args []string) error {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	srcURL := fs.String("url", "", fmt.Sprintf("hub 来源：git URL 或本地路径；缺省=官方 hub（%s）", defaultHubURL))
	ref := fs.String("ref", "", "git 分支/标签")
	api := fs.String("api", "", fmt.Sprintf("扁鹊实例基址（update 只支持 API 模式；缺省自动探测本机 %s）", defaultAPIBase))
	token := fs.String("token", "", "API Bearer token（缺省回落 "+envToken+"）")
	user := fs.String("user", "", "API 登录用户名（缺省回落 "+envUser+"）")
	pass := fs.String("pass", "", "API 登录口令（缺省回落 "+envPass+"）")
	upload := fs.Bool("upload", false, "按值通道直传（远端部署免同机拷文件，同 install --upload）")
	dryRun := fs.Bool("dry-run", false, "只打印计划不执行")
	allowMissingDeps := fs.Bool("allow-missing-deps", false, "缺依赖时强制升级（平台装包闸核 depends_on 环境前提，缺即拒；勾选=明知升的是半残包）")
	allowDestructive := fs.Bool("allow-destructive-tools", false, "知情同意：包带入变更面（破坏性）工具授权时放行升级（平台闸缺省即拒，如 web-ops 的 browser 执行档）")
	consent := consentOpts{allowMissingDeps: *allowMissingDeps, allowDestructiveTools: *allowDestructive}
	fs.Parse(args)
	hubURL, usedDefault := resolveHubURL(*srcURL)
	if usedDefault {
		fmt.Printf("未指定 --url：使用官方 hub 缺省来源 %s\n", hubURL)
	}
	tgt, err := resolveTarget(*api, "", "升级目标实例")
	if err != nil {
		return fmt.Errorf("%w（update 只支持 API 模式；落盘模式请对单包重跑 install --dest --force）", err)
	}
	tgt.announce()
	tok, usr, pwd := resolveCreds(*token, *user, *pass)
	bundle, cleanup, err := resolveBundle(hubURL, *ref)
	if err != nil {
		return err
	}
	defer cleanup()
	entries, notes := scanHubPacks(bundle)
	for _, n := range notes {
		fmt.Println("注意:", n)
	}
	remote := map[string]hubIndexEntry{}
	for _, e := range entries {
		remote[e.Name] = e
	}
	rows, err := apiAdminList(tgt.API, tok, usr, pwd)
	if err != nil {
		return err
	}
	acts, skips := updatePlan(rows, remote)
	if len(acts) == 0 {
		fmt.Println("没有可升级的整包。")
		for _, s := range skips {
			fmt.Printf("  跳过 %s：%s\n", s.Name, s.Reason)
		}
		return nil
	}
	head := gitHead(bundle)
	verb := "升级"
	if *dryRun {
		verb = "[dry-run] 将升级"
	}
	fmt.Printf("hub 远端 @ %s\n", orDash(head))
	for _, a := range acts {
		coreNote := ""
		if a.Core {
			coreNote = "（内置 core：升级=社区接管，旧版入 _trash）"
		}
		fmt.Printf("%s %s %s → %s%s\n", verb, a.Name, a.Local, a.Remote, coreNote)
	}
	for _, s := range skips {
		fmt.Printf("  跳过 %s：%s\n", s.Name, s.Reason)
	}
	if *dryRun {
		fmt.Printf("共 %d 个候选（dry-run 未执行；去掉 --dry-run 实际升级）。\n", len(acts))
		return nil
	}
	failed := 0
	for _, a := range acts {
		packDir, err := findPackDir(bundle, a.Name)
		if err != nil {
			fmt.Printf("失败 %s：%v\n", a.Name, err)
			failed++
			continue
		}
		if err := verifyLockAt(bundle, packDir); err != nil {
			fmt.Printf("失败 %s：%v\n", a.Name, err)
			failed++
			continue
		}
		if err := enrichProvenance(packDir, hubURL, *ref, head, a.Name, remote[a.Name].Version); err != nil {
			fmt.Printf("失败 %s：%v\n", a.Name, err)
			failed++
			continue
		}
		if err := apiInstall(tgt.API, tok, usr, pwd, packDir, a.Name, *upload, consent); err != nil {
			fmt.Printf("失败 %s：%v\n", a.Name, err)
			failed++
		}
	}
	fmt.Printf("完成：升级 %d / 失败 %d / 跳过 %d。\n", len(acts)-failed, failed, len(skips))
	if failed > 0 {
		return ekiterrors.Newf("%d 个包升级失败（其余已生效）", failed)
	}
	return nil
}
